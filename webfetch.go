// Package webfetch is a self-contained URL-fetch + content-extraction
// library for Go services. It fetches a URL with smart same-origin
// fallbacks (mobile UA retry, AMP-link discovery, OpenGraph / Twitter /
// JSON-LD meta harvest, <noscript> body mining) and returns the best
// candidate as clean markdown.
//
// Design goals:
//   - No external services. Every fetch attempt goes to the article's
//     own origin — no third-party reader API, no AMP cache, no
//     Wayback Machine.
//   - Predictable: deterministic candidate ranking by content length
//     with tie-break preferring readability > meta > noscript.
//   - Safe by default: SSRF guard, body cap, request timeout, scheme
//     allowlist.
//   - Reusable across vAudience.AI Go services (argus, liz, ...).
package webfetch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

// Config configures a Fetcher. Zero-valued fields fall back to package
// defaults.
type Config struct {
	// HTTPTimeout caps each per-attempt HTTP request. Default DefaultHTTPTimeout.
	HTTPTimeout time.Duration
	// MaxBodyBytes is the response body cap. Default DefaultMaxBodyBytes.
	MaxBodyBytes int64
	// UserAgent sent on the desktop attempt. Default DefaultUserAgent.
	UserAgent string
	// MobileUserAgent sent on the mobile-retry attempt when the desktop
	// attempt produces less than MinContentLength chars. Default
	// DefaultMobileUserAgent. Set to "" to disable mobile retry.
	MobileUserAgent string
	// AcceptLanguage is the `Accept-Language` header sent on every
	// outbound request. Empty (the default) omits the header so the
	// library stays language-neutral by default; set it explicitly
	// per consuming service (e.g. "de,en;q=0.7,*;q=0.5" for argus).
	AcceptLanguage string
	// AllowPrivateAddresses disables the SSRF guard. Default false.
	AllowPrivateAddresses bool
	// MinContentLength is the "good enough" threshold. Below this, the
	// Fetcher tries additional same-origin tiers (AMP, mobile UA).
	// Default DefaultMinContentLength.
	MinContentLength int
	// IncludeLinks preserves markdown links in the output. Default true.
	IncludeLinks bool
	// IncludeImages preserves markdown image tags. Default false.
	IncludeImages bool
	// DisableAMP turns off the <link rel="amphtml"> discovery + refetch.
	// Default false (AMP enabled).
	DisableAMP bool
	// DisableMobileRetry turns off the mobile-UA retry. Default false.
	DisableMobileRetry bool
	// Logger is used for structured per-attempt logs. Nil → slog.Default().
	Logger *slog.Logger
	// HTTPClient overrides the underlying http.Client. Nil → a fresh
	// client per Fetcher with HTTPTimeout applied.
	HTTPClient *http.Client
}

// Fetcher is the entry-point of the library. Construct one per service
// (or per logical scope) and reuse it across calls — the embedded
// http.Client is safe for concurrent use.
type Fetcher struct {
	cfg        Config
	httpClient *http.Client
	logger     *slog.Logger
}

// Result is the output of a single Fetch call.
type Result struct {
	// URL is the final URL used to produce the winning content
	// (e.g. the AMP URL when AMP discovery won).
	URL string
	// RequestedURL is the URL the caller asked for.
	RequestedURL string
	// Title is the best title we could resolve (og:title >
	// twitter:title > readability title > <title>).
	Title string
	// Content is the cleaned markdown body.
	Content string
	// ContentLength is len(Content).
	ContentLength int
	// PublishedAt is best-effort RFC3339 from JSON-LD or meta tags.
	// Empty when not discoverable.
	PublishedAt string
	// TierUsed is one of TierHTTP, TierAMP, TierMobile — which
	// attempt produced the winning candidate.
	TierUsed string
	// SourceUsed is the extractor that produced the winning content:
	// SourceReadability, SourceMeta, SourceNoscript, SourceJSONLD,
	// or SourceRawHTML when readability/meta/noscript all came up empty.
	SourceUsed string
	// DurationMs is the total wall-clock time for the call.
	DurationMs int64
	// StatusCode is the HTTP status of the final fetch that produced
	// the winning candidate.
	StatusCode int
	// AttemptsMade is the number of HTTP requests issued (>=1).
	AttemptsMade int
}

// New constructs a Fetcher with the supplied config. Missing fields
// are filled with package defaults.
func New(cfg Config) *Fetcher {
	cfg = applyDefaults(cfg)
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: cfg.HTTPTimeout}
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Fetcher{cfg: cfg, httpClient: client, logger: logger}
}

func applyDefaults(cfg Config) Config {
	if cfg.HTTPTimeout <= 0 {
		cfg.HTTPTimeout = DefaultHTTPTimeout
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = DefaultUserAgent
	}
	if cfg.MobileUserAgent == "" {
		cfg.MobileUserAgent = DefaultMobileUserAgent
	}
	if cfg.MinContentLength <= 0 {
		cfg.MinContentLength = DefaultMinContentLength
	}
	// IncludeLinks default true is biased — caller must explicitly
	// disable both link- and image-preservation to get the strip-all
	// behaviour.
	if !cfg.IncludeLinks && !cfg.IncludeImages {
		cfg.IncludeLinks = true
	}
	return cfg
}

// Fetch retrieves targetURL, runs the same-origin smart-fallback chain,
// and returns the best candidate as markdown.
//
// Order of operations:
//  1. Desktop UA GET → extract via readability + meta + noscript →
//     pick the longest candidate.
//  2. If candidate is shorter than MinContentLength AND the page
//     advertised an <link rel="amphtml">, GET the AMP URL → extract
//     → pick longest among all candidates so far.
//  3. If still shorter than MinContentLength AND MobileUserAgent is
//     set, retry with mobile UA → extract → pick longest.
//  4. Return whichever candidate has the most content (even if all
//     three tiers came up short).
func (f *Fetcher) Fetch(ctx context.Context, targetURL string) (*Result, error) {
	if err := validateURL(targetURL, f.cfg.AllowPrivateAddresses); err != nil {
		return nil, err
	}
	tStart := time.Now()
	attempts := 0

	best, ampURL, err1 := f.attempt(ctx, targetURL, f.cfg.UserAgent, TierHTTP)
	attempts++
	if best != nil {
		best.RequestedURL = targetURL
	}

	if (best == nil || best.ContentLength < f.cfg.MinContentLength) && !f.cfg.DisableAMP && ampURL != "" {
		ampRes, _, ampErr := f.attempt(ctx, ampURL, f.cfg.UserAgent, TierAMP)
		attempts++
		if ampErr == nil && ampRes != nil {
			ampRes.RequestedURL = targetURL
			if best == nil || ampRes.ContentLength > best.ContentLength {
				best = ampRes
			}
		}
	}

	if (best == nil || best.ContentLength < f.cfg.MinContentLength) && !f.cfg.DisableMobileRetry && f.cfg.MobileUserAgent != "" {
		mobileRes, _, mobileErr := f.attempt(ctx, targetURL, f.cfg.MobileUserAgent, TierMobile)
		attempts++
		if mobileErr == nil && mobileRes != nil {
			mobileRes.RequestedURL = targetURL
			if best == nil || mobileRes.ContentLength > best.ContentLength {
				best = mobileRes
			}
		}
	}

	if best == nil {
		if err1 != nil {
			return nil, fmt.Errorf("%s: %w", errAllTiersFailed, err1)
		}
		return nil, errors.New(errAllTiersFailed)
	}

	best.DurationMs = time.Since(tStart).Milliseconds()
	best.AttemptsMade = attempts
	f.logResult(best)
	return best, nil
}

// attempt issues a single HTTP GET with the supplied User-Agent and
// runs the full candidate pipeline (readability + meta + noscript +
// JSON-LD). Returns the best candidate from this attempt and the
// discovered amphtml URL (if any). The caller decides whether to
// escalate to further attempts.
func (f *Fetcher) attempt(ctx context.Context, targetURL, ua, tier string) (*Result, string, error) {
	body, contentType, status, err := f.httpGet(ctx, targetURL, ua)
	if err != nil {
		return nil, "", err
	}

	// Markdown / plain-text passthrough — no need to extract.
	ct := detectContentType(contentType)
	if ct == MimeMarkdown || ct == MimePlain {
		content := trimAndCleanup(string(body))
		return &Result{
			URL:           targetURL,
			Content:       content,
			ContentLength: len(content),
			TierUsed:      tier,
			SourceUsed:    SourceRawHTML,
			StatusCode:    status,
		}, "", nil
	}

	html := string(body)
	ampURL := discoverAMPLink(html, targetURL)

	best := pickBestCandidate(html, targetURL, f.cfg.IncludeLinks, f.cfg.IncludeImages)
	if best == nil {
		return nil, ampURL, nil
	}
	best.URL = targetURL
	best.TierUsed = tier
	best.StatusCode = status
	return best, ampURL, nil
}

func (f *Fetcher) logResult(r *Result) {
	f.logger.Info("webfetch completed",
		slog.String("url", r.RequestedURL),
		slog.String("final_url", r.URL),
		slog.String("tier", r.TierUsed),
		slog.String("source", r.SourceUsed),
		slog.Int("content_length", r.ContentLength),
		slog.Int("attempts", r.AttemptsMade),
		slog.Int64("duration_ms", r.DurationMs),
		slog.Int("status_code", r.StatusCode),
	)
}
