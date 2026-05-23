package webfetch

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------
// SSRF / validation
// ---------------------------------------------------------------------

func TestValidateURL_BlocksPrivateAddresses(t *testing.T) {
	cases := []string{
		"http://127.0.0.1/",
		"http://10.0.0.5/",
		"http://172.16.0.7/",
		"http://192.168.1.4/",
		"http://169.254.169.254/latest/meta-data/", // EC2 IMDS — common SSRF target
		"http://localhost/",
	}
	for _, raw := range cases {
		if err := validateURL(raw, false); err == nil {
			t.Errorf("expected validateURL to reject %q", raw)
		}
	}
}

func TestValidateURL_AllowsPrivateWhenOptedIn(t *testing.T) {
	if err := validateURL("http://127.0.0.1/", true); err != nil {
		t.Errorf("expected AllowPrivateAddresses=true to permit 127.0.0.1, got %v", err)
	}
}

func TestValidateURL_RejectsNonHTTPSchemes(t *testing.T) {
	for _, raw := range []string{"file:///etc/passwd", "ftp://example.com/", "ws://example.com/"} {
		if err := validateURL(raw, false); err == nil {
			t.Errorf("expected validateURL to reject %q", raw)
		}
	}
}

func TestValidateURL_RejectsEmpty(t *testing.T) {
	if err := validateURL("", false); err == nil {
		t.Error("expected validateURL to reject empty input")
	}
}

// ---------------------------------------------------------------------
// HTTP tier — content-type handling
// ---------------------------------------------------------------------

func TestFetchHTTPOnly_PlainTextPassesThrough(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, "Hello world — plain text body.")
	}))
	defer srv.Close()

	f := New(Config{AllowPrivateAddresses: true})
	res, err := f.FetchHTTPOnly(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("FetchHTTPOnly: %v", err)
	}
	if !strings.Contains(res.Content, "Hello world") {
		t.Errorf("expected plain-text body to pass through, got %q", res.Content)
	}
	if res.TierUsed != TierHTTP {
		t.Errorf("expected TierHTTP, got %q", res.TierUsed)
	}
}

func TestFetchHTTPOnly_HTMLRunsReadabilityAndMarkdown(t *testing.T) {
	html := `<!doctype html><html><head><title>Article Headline</title></head><body>
<nav>Home About Contact</nav>
<header><h1>Site brand</h1></header>
<article>
<h1>Article Headline</h1>
<p>This is the first substantive paragraph of the article. It contains enough text that the readability heuristics should latch onto it as the main content and discard the surrounding chrome.</p>
<p>Second paragraph with more detail, more keywords, more body. Readability scores by paragraph density and link density — this block should win.</p>
<p>Third paragraph providing additional context. Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua.</p>
</article>
<footer>Copyright 2026</footer>
</body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, html)
	}))
	defer srv.Close()

	f := New(Config{AllowPrivateAddresses: true})
	res, err := f.FetchHTTPOnly(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("FetchHTTPOnly: %v", err)
	}
	if res.Title == "" {
		t.Error("expected non-empty title")
	}
	if !strings.Contains(res.Content, "first substantive paragraph") {
		t.Errorf("expected article body to be present, got %q", res.Content)
	}
	if strings.Contains(res.Content, "Copyright 2026") {
		t.Errorf("expected footer to be stripped, got %q", res.Content)
	}
}

func TestFetchHTTPOnly_HonoursBodyCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		// Stream more bytes than the cap.
		_, _ = io.WriteString(w, strings.Repeat("x", 4096))
	}))
	defer srv.Close()

	f := New(Config{AllowPrivateAddresses: true, MaxBodyBytes: 1024})
	_, err := f.FetchHTTPOnly(context.Background(), srv.URL)
	if err == nil {
		t.Error("expected over-sized body to error")
	}
}

// ---------------------------------------------------------------------
// Tier escalation
// ---------------------------------------------------------------------

func TestFetch_EscalatesToJinaWhenTier1Short(t *testing.T) {
	// Tier 1 server returns near-empty HTML (no article body).
	tier1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<html><body>chrome only</body></html>")
	}))
	defer tier1.Close()

	// Tier 2 (Jina) server returns a juicy markdown body.
	body := strings.Repeat("# Header\n\nLong rich article content. ", 50)
	tier2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(HeaderAccept) != JinaAcceptHeader {
			t.Errorf("expected Jina Accept header, got %q", r.Header.Get(HeaderAccept))
		}
		w.Header().Set("Content-Type", "text/markdown")
		fmt.Fprint(w, body)
	}))
	defer tier2.Close()

	f := New(Config{
		AllowPrivateAddresses: true,
		JinaBaseURL:           tier2.URL + "/",
		MinContentLength:      500,
	})
	res, err := f.Fetch(context.Background(), tier1.URL)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.TierUsed != TierJina {
		t.Errorf("expected escalation to TierJina, got %q", res.TierUsed)
	}
	if res.ContentLength < 500 {
		t.Errorf("expected Jina body to exceed MinContentLength, got %d", res.ContentLength)
	}
}

func TestFetch_FallsBackToShortHTTPWhenJinaUnreachable(t *testing.T) {
	tier1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "tiny but present")
	}))
	defer tier1.Close()

	f := New(Config{
		AllowPrivateAddresses: true,
		JinaBaseURL:           "http://127.0.0.1:1/", // unreachable
		MinContentLength:      500,
	})
	res, err := f.Fetch(context.Background(), tier1.URL)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !strings.Contains(res.Content, "tiny but present") {
		t.Errorf("expected fallback to HTTP-tier content, got %q", res.Content)
	}
	if res.TierUsed != TierHTTP {
		t.Errorf("expected TierHTTP fallback, got %q", res.TierUsed)
	}
}

func TestFetch_DisablesJinaWhenBaseURLEmpty(t *testing.T) {
	tier1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "tiny")
	}))
	defer tier1.Close()

	f := New(Config{
		AllowPrivateAddresses: true,
		JinaBaseURL:           "",
		MinContentLength:      500,
		HTTPTimeout:           DefaultHTTPTimeout,
		MaxBodyBytes:          DefaultMaxBodyBytes,
		UserAgent:             DefaultUserAgent,
	})
	// JinaBaseURL "" stays empty (applyDefaults will populate it with the
	// default URL unless we explicitly want to opt out — which is the
	// caller contract). For this test we explicitly want it empty, so we
	// re-zero the field after construction.
	f.cfg.JinaBaseURL = ""

	res, err := f.Fetch(context.Background(), tier1.URL)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.TierUsed != TierHTTP {
		t.Errorf("expected TierHTTP only, got %q", res.TierUsed)
	}
}

// ---------------------------------------------------------------------
// Markdown post-processing
// ---------------------------------------------------------------------

func TestStripMarkdownLinks_PreservesImages(t *testing.T) {
	in := "See [this link](https://example.com) and ![alt](https://example.com/img.png)."
	out := stripMarkdownLinks(in)
	if !strings.Contains(out, "this link") {
		t.Errorf("expected link text preserved, got %q", out)
	}
	if strings.Contains(out, "https://example.com)") {
		t.Errorf("expected link URL stripped, got %q", out)
	}
	if !strings.Contains(out, "![alt](https://example.com/img.png)") {
		t.Errorf("expected image untouched, got %q", out)
	}
}

func TestStripMarkdownImages_RemovesImage(t *testing.T) {
	in := "Before ![alt](https://example.com/x.png) after."
	out := stripMarkdownImages(in)
	if strings.Contains(out, "![") {
		t.Errorf("expected image removed, got %q", out)
	}
}

func TestCleanupWhitespace_CapsConsecutiveBlanks(t *testing.T) {
	in := "a\n\n\n\n\nb"
	out := cleanupWhitespace(in)
	if strings.Contains(out, "\n\n\n\n") {
		t.Errorf("expected at most %d consecutive blank lines, got %q", DefaultMaxConsecBlanks, out)
	}
}
