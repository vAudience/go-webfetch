package webfetch

import "time"

const (
	TierHTTP = "http"
	TierJina = "jina"
)

const (
	HeaderAccept        = "Accept"
	HeaderContentType   = "Content-Type"
	HeaderUserAgent     = "User-Agent"
	HeaderAuthorization = "Authorization"

	AcceptPreference = "text/markdown, text/html;q=0.9, text/plain;q=0.8, */*;q=0.5"
	JinaAcceptHeader = "text/markdown"
	BearerPrefix     = "Bearer "

	MimeMarkdown = "text/markdown"
	MimeHTML     = "text/html"
	MimePlain    = "text/plain"

	SchemeHTTP  = "http"
	SchemeHTTPS = "https"
)

const (
	DefaultHTTPTimeout      = 20 * time.Second
	DefaultMaxBodyBytes     = 10 * 1024 * 1024
	DefaultMinContentLength = 500
	DefaultMaxConsecBlanks  = 2
	DefaultUserAgent        = "vai-webfetch/0.1 (+https://github.com/vAudience/go-webfetch)"
	DefaultJinaBaseURL      = "https://r.jina.ai/"
)

const (
	errInvalidURL        = "invalid or empty URL"
	errURLParse          = "failed to parse URL"
	errInvalidScheme     = "unsupported URL scheme (only http/https allowed)"
	errPrivateAddress    = "request to private/internal address blocked"
	errHTTPRequest       = "HTTP request failed"
	errHTTPStatus        = "non-success HTTP status"
	errBodyRead          = "failed to read response body"
	errBodyTooLarge      = "response body exceeds maximum size"
	errMarkdownConvert   = "markdown conversion failed"
	errJinaRequest       = "Jina reader API request failed"
	errJinaStatus        = "Jina reader API returned error"
	errAllTiersFailed    = "all fetch tiers failed"
	errEmptyJinaBase     = "jina base URL not configured"
)
