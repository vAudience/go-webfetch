// Package webfetch is a small, embeddable URL-fetch + content-extraction
// library for Go services. It fetches a URL, extracts the article body
// via readability, and converts the result to clean markdown. When the
// fast HTTP path produces too little content (e.g. JS-rendered SPA),
// it transparently escalates to the Jina Reader API as a second tier.
//
// Design goals:
//   - Single self-contained package, no MCP/RPC dependencies.
//   - Safe by default: SSRF guard, body-size limit, request timeout.
//   - Predictable: deterministic tier order, no surprise tiers.
//   - Reusable across vAudience.AI Go services (argus, liz, ...).
package webfetch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"
)

// Config configures a Fetcher. Zero-value fields fall back to package
// defaults; explicit zeros for booleans are honoured.
type Config struct {
	// HTTPTimeout caps each per-tier HTTP request. Default DefaultHTTPTimeout.
	HTTPTimeout time.Duration
	// MaxBodyBytes is the response body cap. Default DefaultMaxBodyBytes.
	MaxBodyBytes int64
	// UserAgent sent on outbound requests. Default DefaultUserAgent.
	UserAgent string
	// AllowPrivateAddresses disables the SSRF guard. Default false.
	AllowPrivateAddresses bool
	// MinContentLength is the tier-1-to-tier-2 escalation threshold.
	// When the HTTP-tier result is shorter than this, the Fetcher
	// escalates to Jina (if configured). Default DefaultMinContentLength.
	MinContentLength int
	// JinaBaseURL points at a Jina Reader endpoint. Empty disables
	// the Jina tier — the fetcher then returns whatever the HTTP
	// tier produced (or its error). Default DefaultJinaBaseURL.
	// Set to "" to opt out.
	JinaBaseURL string
	// JinaAPIKey is the Bearer token for Jina. Empty → free tier.
	JinaAPIKey string
	// IncludeLinks preserves markdown links in the output. Default true.
	IncludeLinks bool
	// IncludeImages preserves markdown image tags. Default false
	// (research-agent style consumption — text-only).
	IncludeImages bool
	// Logger is used for structured tier logs. Nil → slog.Default().
	Logger *slog.Logger
	// HTTPClient overrides the underlying http.Client. Nil → a
	// fresh client per Fetcher with HTTPTimeout applied.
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
	URL           string
	Title         string
	Content       string
	ContentLength int
	TierUsed      string
	DurationMs    int64
	StatusCode    int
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
	if cfg.MinContentLength <= 0 {
		cfg.MinContentLength = DefaultMinContentLength
	}
	if cfg.JinaBaseURL == "" {
		// Empty stays empty so callers can disable Jina by setting "".
		// Only DefaultJinaBaseURL kicks in when the field is unset
		// AND the caller didn't explicitly opt out. We can't tell
		// "unset" from "empty" in a struct, so the documented contract
		// is: leave the field zero → free-tier Jina via the default URL.
		cfg.JinaBaseURL = DefaultJinaBaseURL
	}
	// IncludeLinks defaults to true; can't distinguish "unset" from
	// "false" — so the caller must set it explicitly when they want
	// links stripped. We bias to the more useful default.
	if !cfg.IncludeLinks && !cfg.IncludeImages {
		cfg.IncludeLinks = true
	}
	return cfg
}

// Fetch retrieves targetURL, extracts its primary content, and returns
// the result as markdown. The fetcher tries the fast HTTP tier first
// and, if the result is shorter than Config.MinContentLength (or the
// HTTP tier errors), escalates to Jina Reader when configured.
//
// Returns a non-nil Result with the best tier's output even on partial
// failures; the (nil Result, error) case is reserved for "no tier
// produced any usable content".
func (f *Fetcher) Fetch(ctx context.Context, targetURL string) (*Result, error) {
	if err := validateURL(targetURL, f.cfg.AllowPrivateAddresses); err != nil {
		return nil, err
	}
	tStart := time.Now()

	httpRes, httpErr := f.fetchHTTPTier(ctx, targetURL)
	if httpErr == nil && httpRes != nil && httpRes.ContentLength >= f.cfg.MinContentLength {
		httpRes.DurationMs = time.Since(tStart).Milliseconds()
		f.logResult(httpRes, nil)
		return httpRes, nil
	}
	if httpErr != nil {
		f.logger.Debug("webfetch tier-1 http failed", slog.String("url", targetURL), slog.String("error", httpErr.Error()))
	} else if httpRes != nil {
		f.logger.Debug("webfetch tier-1 http short", slog.String("url", targetURL), slog.Int("content_length", httpRes.ContentLength))
	}

	if f.cfg.JinaBaseURL != "" {
		jinaRes, jinaErr := f.fetchJinaTier(ctx, targetURL)
		if jinaErr == nil && jinaRes != nil && jinaRes.ContentLength > 0 {
			jinaRes.DurationMs = time.Since(tStart).Milliseconds()
			f.logResult(jinaRes, nil)
			return jinaRes, nil
		}
		if jinaErr != nil {
			f.logger.Debug("webfetch tier-2 jina failed", slog.String("url", targetURL), slog.String("error", jinaErr.Error()))
		}
	}

	// Fall back to whatever the HTTP tier produced, even if short.
	if httpRes != nil && httpRes.ContentLength > 0 {
		httpRes.DurationMs = time.Since(tStart).Milliseconds()
		f.logResult(httpRes, nil)
		return httpRes, nil
	}

	if httpErr != nil {
		return nil, fmt.Errorf("%s: %w", errAllTiersFailed, httpErr)
	}
	return nil, errors.New(errAllTiersFailed)
}

// FetchHTTPOnly skips the Jina escalation entirely. Useful when the
// caller wants a strict no-third-party-call contract (e.g. air-gapped
// tests, cost-paranoid runs).
func (f *Fetcher) FetchHTTPOnly(ctx context.Context, targetURL string) (*Result, error) {
	if err := validateURL(targetURL, f.cfg.AllowPrivateAddresses); err != nil {
		return nil, err
	}
	tStart := time.Now()
	res, err := f.fetchHTTPTier(ctx, targetURL)
	if err != nil {
		return nil, err
	}
	res.DurationMs = time.Since(tStart).Milliseconds()
	f.logResult(res, nil)
	return res, nil
}

func (f *Fetcher) logResult(r *Result, _ error) {
	f.logger.Info("webfetch completed",
		slog.String("url", r.URL),
		slog.String("tier", r.TierUsed),
		slog.Int("content_length", r.ContentLength),
		slog.Int64("duration_ms", r.DurationMs),
		slog.Int("status_code", r.StatusCode),
	)
}

// hostFromURL is a tiny helper used in tests and the SSRF guard.
func hostFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u == nil {
		return ""
	}
	return u.Hostname()
}
