package webfetch

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------
// Validation / SSRF
// ---------------------------------------------------------------------

func TestValidateURL_BlocksPrivateAddresses(t *testing.T) {
	cases := []string{
		"http://127.0.0.1/",
		"http://10.0.0.5/",
		"http://172.16.0.7/",
		"http://192.168.1.4/",
		"http://169.254.169.254/latest/meta-data/",
		"http://localhost/",
		"http://[::1]/",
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

func TestValidateURL_RejectsEmptyAndMalformed(t *testing.T) {
	for _, raw := range []string{"", "not-a-url", "://nohost"} {
		if err := validateURL(raw, false); err == nil {
			t.Errorf("expected validateURL to reject %q", raw)
		}
	}
}

// ---------------------------------------------------------------------
// Tier-1 happy path — clean HTML article via readability
// ---------------------------------------------------------------------

const richArticleHTML = `<!doctype html><html lang="de"><head>
<meta charset="utf-8">
<title>Bundesregierung beschließt neues Klimagesetz | Tagesblatt</title>
<meta name="description" content="Das Kabinett hat am Donnerstag das überarbeitete Klimagesetz beschlossen.">
<meta property="og:title" content="Bundesregierung beschließt neues Klimagesetz">
<meta property="og:description" content="Das Kabinett hat das überarbeitete Klimagesetz beschlossen — Ziel: 65 % CO2-Reduktion bis 2035.">
<meta property="article:published_time" content="2026-05-23T08:15:00+02:00">
</head><body>
<nav>Politik · Wirtschaft · Sport</nav>
<header><h1>Tagesblatt</h1></header>
<article>
<h1>Bundesregierung beschließt neues Klimagesetz</h1>
<p class="lede">Das Kabinett hat am Donnerstag das überarbeitete Klimagesetz mit deutlicher Mehrheit beschlossen.</p>
<p>Mit dem neuen Gesetz verpflichtet sich die Bundesrepublik auf eine CO2-Reduktion von 65 Prozent gegenüber 1990 bis zum Jahr 2035. Damit zieht Berlin die im Koalitionsvertrag vereinbarten Klimaziele um fünf Jahre vor.</p>
<p>Der Beschluss folgt monatelangen Verhandlungen zwischen den Koalitionspartnern. Wirtschaftsverbände kritisieren das Tempo der Umstellung; Umweltverbände begrüßen die schärferen Zielvorgaben, mahnen aber gleichzeitig Nachschärfungen im Verkehrssektor an.</p>
<p>Eine besondere Rolle spielt die geplante Reform des Emissionshandels. Künftig sollen auch der Gebäudesektor und der innerdeutsche Flugverkehr einbezogen werden. Ökonomen rechnen mit signifikanten Preiseffekten an der Tankstelle und beim Heizöl.</p>
<p>Wirtschaftsministerin Lange kündigte ein Begleitprogramm mit Härtefallregelungen für einkommensschwache Haushalte an. Details soll der Bundestag in der kommenden Sitzungswoche beraten.</p>
</article>
<footer>Copyright 2026 Tagesblatt</footer>
</body></html>`

func newServerWith(html string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, html)
	}))
}

func TestFetch_ReadabilityTier_ExtractsArticleBody(t *testing.T) {
	srv := newServerWith(richArticleHTML)
	defer srv.Close()

	f := New(Config{AllowPrivateAddresses: true})
	res, err := f.Fetch(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.SourceUsed != SourceReadability {
		t.Errorf("expected SourceReadability, got %q", res.SourceUsed)
	}
	if !strings.Contains(res.Content, "65 Prozent") {
		t.Errorf("expected article body in markdown, got %q", res.Content[:min(400, len(res.Content))])
	}
	if strings.Contains(res.Content, "Copyright 2026 Tagesblatt") {
		t.Errorf("expected footer to be stripped from readability output")
	}
	if res.Title == "" {
		t.Error("expected non-empty title (from og:title or readability)")
	}
	if res.PublishedAt != "2026-05-23T08:15:00+02:00" {
		t.Errorf("expected article:published_time to surface in PublishedAt, got %q", res.PublishedAt)
	}
}

// ---------------------------------------------------------------------
// JSON-LD harvest — articleBody is the strongest meta signal
// ---------------------------------------------------------------------

const jsonLDArticleHTML = `<!doctype html><html><head>
<title>SPA shell</title>
<script type="application/ld+json">
{
  "@context": "https://schema.org",
  "@type": "NewsArticle",
  "headline": "EZB hebt Leitzins auf 4,5 Prozent an",
  "datePublished": "2026-05-22T14:00:00Z",
  "articleBody": "Die Europäische Zentralbank hat den Leitzins überraschend um 25 Basispunkte auf nun 4,5 Prozent angehoben. EZB-Präsidentin Lagarde begründete den Schritt mit anhaltend hartnäckiger Kerninflation im Euroraum. Analysten hatten überwiegend mit einer Pause gerechnet. Die Märkte reagierten mit fallenden Aktienkursen und einem stärkeren Euro. Wirtschaftsverbände warnten vor zusätzlichem Druck auf die Investitionstätigkeit in Deutschland und Frankreich. Lagarde stellte für die kommende Sitzung weitere Schritte in Aussicht, sollte sich die Inflationsdynamik nicht abschwächen."
}
</script>
</head><body><div id="root"></div></body></html>`

func TestFetch_JSONLDSource_BeatsEmptyReadability(t *testing.T) {
	srv := newServerWith(jsonLDArticleHTML)
	defer srv.Close()

	f := New(Config{AllowPrivateAddresses: true})
	res, err := f.Fetch(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.SourceUsed != SourceJSONLD {
		t.Errorf("expected SourceJSONLD, got %q", res.SourceUsed)
	}
	if !strings.Contains(res.Content, "Leitzins") {
		t.Errorf("expected JSON-LD articleBody in content, got %q", res.Content)
	}
	if res.Title != "EZB hebt Leitzins auf 4,5 Prozent an" {
		t.Errorf("expected JSON-LD headline as title, got %q", res.Title)
	}
	if res.PublishedAt != "2026-05-22T14:00:00Z" {
		t.Errorf("expected JSON-LD datePublished, got %q", res.PublishedAt)
	}
}

func TestFetch_JSONLDGraphWrapping_IsParsed(t *testing.T) {
	html := `<!doctype html><html><head><title>x</title>
<script type="application/ld+json">
{"@context":"https://schema.org","@graph":[
  {"@type":"WebSite","name":"Site"},
  {"@type":"NewsArticle","headline":"Reform der Bahnstruktur","articleBody":"Die Bundesregierung plant eine umfassende Reform der Bahn-Struktur. Im Zentrum steht die Trennung von Netz und Betrieb, die seit Jahren von Wettbewerbern gefordert wird. Verkehrsminister Wissmann kündigte für das dritte Quartal ein Gesetzespaket an, das die rechtliche Eigenständigkeit der DB Netz AG festschreibt.","datePublished":"2026-05-21T10:00:00Z"}
]}
</script></head><body></body></html>`
	srv := newServerWith(html)
	defer srv.Close()

	f := New(Config{AllowPrivateAddresses: true})
	res, err := f.Fetch(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !strings.Contains(res.Content, "Trennung von Netz und Betrieb") {
		t.Errorf("expected @graph-wrapped JSON-LD articleBody to be extracted, got %q", res.Content)
	}
	if res.PublishedAt != "2026-05-21T10:00:00Z" {
		t.Errorf("expected JSON-LD datePublished from @graph, got %q", res.PublishedAt)
	}
}

// ---------------------------------------------------------------------
// noscript body harvest — SEO fallback inside JS-heavy SPAs
// ---------------------------------------------------------------------

const noscriptHTML = `<!doctype html><html><head><title>JS SPA</title></head>
<body><div id="root"></div>
<noscript>
<article>
<h1>Streiks im Nahverkehr ausgeweitet</h1>
<p>Verdi hat die Warnstreiks im öffentlichen Nahverkehr auf 27 Städte ausgeweitet. Betroffen sind insbesondere Berlin, Hamburg, München und Köln. Der Ausstand soll bis Freitagmorgen andauern.</p>
<p>Die Gewerkschaft fordert eine Tariferhöhung von 10,5 Prozent bei einer Laufzeit von zwölf Monaten. Arbeitgeber hatten zuletzt 5,2 Prozent über zwei Jahre angeboten. Die nächste Verhandlungsrunde ist für kommende Woche angesetzt.</p>
<p>Fahrgastverbände kritisieren die Eskalation und warnen vor wirtschaftlichen Folgen für Pendler. Verkehrsministerien der Länder mahnen einen schnellen Kompromiss an.</p>
</article>
</noscript>
</body></html>`

func TestFetch_NoscriptSource_RecoversArticle(t *testing.T) {
	srv := newServerWith(noscriptHTML)
	defer srv.Close()

	f := New(Config{AllowPrivateAddresses: true})
	res, err := f.Fetch(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !strings.Contains(res.Content, "Verdi") {
		t.Errorf("expected noscript article body in content, got %q", res.Content)
	}
	// Either readability succeeded over the noscript content (preferred)
	// or we surfaced it as SourceNoscript — both are correct paths.
	if res.SourceUsed != SourceNoscript && res.SourceUsed != SourceReadability {
		t.Errorf("expected SourceNoscript or SourceReadability, got %q", res.SourceUsed)
	}
}

// ---------------------------------------------------------------------
// OpenGraph meta as last-resort body when nothing else exists
// ---------------------------------------------------------------------

const ogOnlyHTML = `<!doctype html><html><head>
<title>Loading…</title>
<meta property="og:title" content="Olaf Scholz tritt zurück">
<meta property="og:description" content="Bundeskanzler Scholz hat am Mittwochabend seinen Rücktritt erklärt. Hintergrund sind die anhaltenden Auseinandersetzungen innerhalb der Ampelkoalition über die geplante Steuerreform. Vizekanzler Habeck wird die Amtsgeschäfte kommissarisch übernehmen, bis das Parlament einen Nachfolger wählt.">
<meta property="article:published_time" content="2026-05-22T19:30:00+02:00">
</head><body><div id="app"></div></body></html>`

func TestFetch_MetaTagFallback_WhenSPAIsEmpty(t *testing.T) {
	srv := newServerWith(ogOnlyHTML)
	defer srv.Close()

	f := New(Config{AllowPrivateAddresses: true})
	res, err := f.Fetch(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !strings.Contains(res.Content, "Scholz") {
		t.Errorf("expected og:description in content, got %q", res.Content)
	}
	if res.Title != "Olaf Scholz tritt zurück" {
		t.Errorf("expected og:title as Title, got %q", res.Title)
	}
	if res.PublishedAt != "2026-05-22T19:30:00+02:00" {
		t.Errorf("expected article:published_time, got %q", res.PublishedAt)
	}
}

// ---------------------------------------------------------------------
// AMP discovery — same-origin amphtml link is fetched & wins on length
// ---------------------------------------------------------------------

func TestFetch_AMPDiscovery_BeatsShortMainPage(t *testing.T) {
	// Mux serves a short SPA at /, a juicy AMP variant at /amp.
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head>
<title>Empty SPA</title>
<link rel="amphtml" href="/amp">
</head><body><div id="root"></div></body></html>`)
	})
	mux.HandleFunc("/amp", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, richArticleHTML)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	f := New(Config{AllowPrivateAddresses: true})
	res, err := f.Fetch(context.Background(), srv.URL+"/")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.TierUsed != TierAMP {
		t.Errorf("expected TierAMP to win, got %q (content=%d)", res.TierUsed, res.ContentLength)
	}
	if !strings.Contains(res.Content, "65 Prozent") {
		t.Errorf("expected AMP body content, got %q", res.Content)
	}
	if res.AttemptsMade < 2 {
		t.Errorf("expected at least 2 attempts (main + amp), got %d", res.AttemptsMade)
	}
}

func TestDiscoverAMPLink_RejectsCrossOrigin(t *testing.T) {
	html := `<link rel="amphtml" href="https://cdn.ampproject.org/c/s/example.com/article">`
	got := discoverAMPLink(html, "https://example.com/article")
	if got != "" {
		t.Errorf("expected cross-origin AMP link to be rejected, got %q", got)
	}
}

func TestDiscoverAMPLink_ResolvesRelative(t *testing.T) {
	html := `<link rel="amphtml" href="/amp/article-1">`
	got := discoverAMPLink(html, "https://example.com/article-1")
	if got != "https://example.com/amp/article-1" {
		t.Errorf("expected resolved AMP URL, got %q", got)
	}
}

// ---------------------------------------------------------------------
// Mobile-UA retry — desktop returns short, mobile returns full
// ---------------------------------------------------------------------

func TestFetch_MobileRetry_BeatsShortDesktop(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		ua := r.Header.Get(HeaderUserAgent)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if strings.Contains(ua, "Mobile") {
			fmt.Fprint(w, richArticleHTML)
			return
		}
		// Desktop variant — empty SPA, no AMP link.
		fmt.Fprint(w, `<!doctype html><html><head><title>App</title></head><body><div id="root"></div></body></html>`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	f := New(Config{AllowPrivateAddresses: true})
	res, err := f.Fetch(context.Background(), srv.URL+"/")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.TierUsed != TierMobile {
		t.Errorf("expected TierMobile to win, got %q", res.TierUsed)
	}
	if !strings.Contains(res.Content, "65 Prozent") {
		t.Errorf("expected mobile-UA body content, got %q", res.Content)
	}
}

// ---------------------------------------------------------------------
// Markdown content negotiation — passthrough, no extraction
// ---------------------------------------------------------------------

func TestFetch_MarkdownPassthrough(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		fmt.Fprint(w, "# Direct markdown\n\nThis is a markdown source served directly. No HTML, no extraction needed. Just passed through with whitespace cleanup applied.")
	}))
	defer srv.Close()

	f := New(Config{AllowPrivateAddresses: true})
	res, err := f.Fetch(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.SourceUsed != SourceRawHTML {
		t.Errorf("expected raw passthrough source, got %q", res.SourceUsed)
	}
	if !strings.Contains(res.Content, "Direct markdown") {
		t.Errorf("expected markdown body, got %q", res.Content)
	}
}

// ---------------------------------------------------------------------
// Accept-Language header — configurable, off by default
// ---------------------------------------------------------------------

func TestFetch_AcceptLanguageHeader_SentWhenSet(t *testing.T) {
	var seenAcceptLanguage string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAcceptLanguage = r.Header.Get("Accept-Language")
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	f := New(Config{
		AllowPrivateAddresses: true,
		AcceptLanguage:        "fr,en;q=0.7",
		DisableAMP:            true,
		DisableMobileRetry:    true,
	})
	_, _ = f.Fetch(context.Background(), srv.URL)
	if seenAcceptLanguage != "fr,en;q=0.7" {
		t.Errorf("expected Accept-Language to be propagated, got %q", seenAcceptLanguage)
	}
}

func TestFetch_AcceptLanguageHeader_OmittedWhenEmpty(t *testing.T) {
	var saw bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Header["Accept-Language"]; ok {
			saw = true
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	f := New(Config{
		AllowPrivateAddresses: true,
		DisableAMP:            true,
		DisableMobileRetry:    true,
	})
	_, _ = f.Fetch(context.Background(), srv.URL)
	if saw {
		t.Error("expected no Accept-Language header when Config.AcceptLanguage is empty")
	}
}

// ---------------------------------------------------------------------
// Body cap enforcement
// ---------------------------------------------------------------------

func TestFetch_HonoursBodyCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(strings.Repeat("x", 4096)))
	}))
	defer srv.Close()

	f := New(Config{AllowPrivateAddresses: true, MaxBodyBytes: 1024, DisableAMP: true, DisableMobileRetry: true})
	_, err := f.Fetch(context.Background(), srv.URL)
	if err == nil {
		t.Error("expected body-cap exceeded to error")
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

// ---------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
