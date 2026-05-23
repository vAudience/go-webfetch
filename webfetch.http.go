package webfetch

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// validateURL rejects empty / malformed URLs, non-http(s) schemes, and
// (unless explicitly allowed) hosts that resolve to a private IP range.
// DNS-only hostnames pass through — resolving them here would require
// I/O we want to keep on the http.Client path.
func validateURL(targetURL string, allowPrivate bool) error {
	if targetURL == "" {
		return fmt.Errorf("%s", errInvalidURL)
	}
	parsed, err := url.Parse(targetURL)
	if err != nil {
		return fmt.Errorf("%s: %w", errURLParse, err)
	}
	if parsed.Scheme != SchemeHTTP && parsed.Scheme != SchemeHTTPS {
		return fmt.Errorf("%s: %s", errInvalidScheme, parsed.Scheme)
	}
	if !allowPrivate {
		host := parsed.Hostname()
		if isPrivateHost(host) {
			return fmt.Errorf("%s: %s", errPrivateAddress, host)
		}
	}
	return nil
}

// isPrivateHost returns true for well-known private hostnames and IPs
// in private/internal CIDR ranges. Returns false for DNS names that
// don't parse as IPs — we don't resolve here.
func isPrivateHost(host string) bool {
	lower := strings.ToLower(host)
	if slices.Contains(blockedHosts, lower) {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, cidr := range privateRanges {
		if cidr.Contains(ip) {
			return true
		}
	}
	return false
}

var blockedHosts = []string{
	"localhost",
	"localhost.localdomain",
}

var privateRanges = func() []*net.IPNet {
	cidrs := []string{
		"127.0.0.0/8",
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"169.254.0.0/16",
		"::1/128",
		"fc00::/7",
		"fe80::/10",
	}
	var nets []*net.IPNet
	for _, cidr := range cidrs {
		_, ipNet, _ := net.ParseCIDR(cidr)
		if ipNet != nil {
			nets = append(nets, ipNet)
		}
	}
	return nets
}()

// fetchHTTPTier performs the fast tier: HTTP GET with content
// negotiation, body cap, and tier-appropriate post-processing. HTML
// responses run through readability + html-to-markdown; markdown and
// plain-text responses are returned as-is.
func (f *Fetcher) fetchHTTPTier(ctx context.Context, targetURL string) (*Result, error) {
	body, contentType, statusCode, err := f.httpGet(ctx, targetURL)
	if err != nil {
		return nil, err
	}

	res := &Result{
		URL:        targetURL,
		TierUsed:   TierHTTP,
		StatusCode: statusCode,
	}

	ct := detectContentType(contentType)
	rawContent := string(body)
	switch ct {
	case MimeMarkdown, MimePlain:
		res.Content = strings.TrimSpace(rawContent)
		res.ContentLength = len(res.Content)
		return res, nil
	}

	title, articleHTML, readErr := extractReadable(rawContent, targetURL)
	if readErr != nil {
		articleHTML = rawContent
	} else {
		res.Title = title
	}

	md, mdErr := htmlToMarkdown(articleHTML, f.cfg.IncludeLinks, f.cfg.IncludeImages)
	if mdErr != nil {
		return nil, fmt.Errorf("%s: %w", errMarkdownConvert, mdErr)
	}
	res.Content = md
	res.ContentLength = len(md)
	return res, nil
}

func (f *Fetcher) httpGet(ctx context.Context, targetURL string) ([]byte, string, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, "", 0, fmt.Errorf("%s: %w", errHTTPRequest, err)
	}
	req.Header.Set(HeaderAccept, AcceptPreference)
	req.Header.Set(HeaderUserAgent, f.cfg.UserAgent)

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, "", 0, fmt.Errorf("%s: %w", errHTTPRequest, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, "", resp.StatusCode, fmt.Errorf("%s: HTTP %d", errHTTPStatus, resp.StatusCode)
	}

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, f.cfg.MaxBodyBytes+1))
	if readErr != nil {
		return nil, "", resp.StatusCode, fmt.Errorf("%s: %w", errBodyRead, readErr)
	}
	if int64(len(body)) > f.cfg.MaxBodyBytes {
		return nil, "", resp.StatusCode, fmt.Errorf("%s", errBodyTooLarge)
	}
	return body, resp.Header.Get(HeaderContentType), resp.StatusCode, nil
}

// detectContentType classifies a Content-Type header value into one
// of the MIME constants. Unknown values fall through to HTML.
func detectContentType(contentType string) string {
	ct := strings.ToLower(contentType)
	switch {
	case strings.Contains(ct, MimeMarkdown):
		return MimeMarkdown
	case strings.Contains(ct, MimeHTML):
		return MimeHTML
	case strings.Contains(ct, MimePlain):
		return MimePlain
	default:
		return MimeHTML
	}
}
