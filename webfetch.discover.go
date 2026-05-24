package webfetch

import (
	"net/url"
	"regexp"
	"strings"
)

// discoverAMPLink finds the canonical AMP version of a page from a
// <link rel="amphtml" href="..."> element. AMP pages are stripped-down
// server-rendered HTML — when the desktop page is JS-heavy, the AMP
// variant is usually fetchable without a browser. Returns an absolute
// URL (resolved against the base page) or "" when no AMP link exists.
func discoverAMPLink(rawHTML, baseURL string) string {
	matches := ampLinkRE.FindStringSubmatch(rawHTML)
	if len(matches) < 2 {
		// Try the reversed attribute order.
		matches = ampLinkReverseRE.FindStringSubmatch(rawHTML)
		if len(matches) < 2 {
			return ""
		}
	}
	href := strings.TrimSpace(matches[1])
	if href == "" {
		return ""
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	ref, err := url.Parse(href)
	if err != nil {
		return ""
	}
	// Defensively reject AMP links that try to send us off-origin (e.g.
	// `cdn.ampproject.org`). Sticking to same-origin keeps the "no
	// external services" contract honest.
	resolved := base.ResolveReference(ref)
	if !sameOrigin(base, resolved) {
		return ""
	}
	return resolved.String()
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

var (
	ampLinkRE        = regexp.MustCompile(`(?is)<link\s+[^>]*?rel\s*=\s*["']amphtml["'][^>]*?href\s*=\s*["']([^"']+)["'][^>]*/?>`)
	ampLinkReverseRE = regexp.MustCompile(`(?is)<link\s+[^>]*?href\s*=\s*["']([^"']+)["'][^>]*?rel\s*=\s*["']amphtml["'][^>]*/?>`)
)
