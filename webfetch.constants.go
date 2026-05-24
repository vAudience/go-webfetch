package webfetch

import "time"

const (
	// TierHTTP is the fast same-origin tier (HTTP + readability + meta + noscript).
	TierHTTP = "http"
	// TierAMP is set when the winning candidate came from a <link rel="amphtml">
	// alternative URL on the same origin (AMP pages are usually pre-rendered).
	TierAMP = "amp"
	// TierMobile is set when the winning candidate came from a retry with
	// a mobile User-Agent (mobile pages are often less JS-dependent).
	TierMobile = "mobile"
)

// Per-candidate source labels. Bubble up into Result.SourceUsed so the
// caller can see which extractor produced the chosen text.
const (
	SourceReadability = "readability"
	SourceMeta        = "meta"
	SourceNoscript    = "noscript"
	SourceJSONLD      = "json-ld"
	SourceRawHTML     = "raw-html"
)

const (
	HeaderAccept        = "Accept"
	HeaderContentType   = "Content-Type"
	HeaderUserAgent     = "User-Agent"
	HeaderAuthorization = "Authorization"
	HeaderCacheControl  = "Cache-Control"

	AcceptPreference = "text/markdown, text/html;q=0.9, text/plain;q=0.8, application/xhtml+xml;q=0.9, */*;q=0.5"

	MimeMarkdown = "text/markdown"
	MimeHTML     = "text/html"
	MimePlain    = "text/plain"
	MimeXHTML    = "application/xhtml+xml"

	SchemeHTTP  = "http"
	SchemeHTTPS = "https"
)

const (
	// DefaultUserAgent is a modern Firefox desktop UA. Some news sites
	// 403/404 anything that looks like a bot — a real browser UA
	// gets us through their basic gating.
	DefaultUserAgent = "Mozilla/5.0 (X11; Linux x86_64; rv:128.0) Gecko/20100101 Firefox/128.0"
	// DefaultMobileUserAgent triggers the mobile rendering branch on
	// many sites — often a leaner, pre-rendered HTML version that
	// doesn't depend on JS for the article body.
	DefaultMobileUserAgent = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/127.0.0.0 Mobile Safari/537.36"

	DefaultHTTPTimeout      = 20 * time.Second
	DefaultMaxBodyBytes     = 10 * 1024 * 1024
	DefaultMinContentLength = 500
	DefaultMaxConsecBlanks  = 2
	DefaultMaxRedirects     = 10
)

const (
	errInvalidURL      = "invalid or empty URL"
	errURLParse        = "failed to parse URL"
	errInvalidScheme   = "unsupported URL scheme (only http/https allowed)"
	errPrivateAddress  = "request to private/internal address blocked"
	errHTTPRequest     = "HTTP request failed"
	errHTTPStatus      = "non-success HTTP status"
	errBodyRead        = "failed to read response body"
	errBodyTooLarge    = "response body exceeds maximum size"
	errMarkdownConvert = "markdown conversion failed"
	errAllTiersFailed  = "all fetch tiers failed"
)
