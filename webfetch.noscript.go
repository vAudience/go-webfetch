package webfetch

import (
	"regexp"
	"strings"
)

// harvestNoscript pulls the contents of every <noscript>...</noscript>
// block in the page, concatenates them, and runs them through the
// readability + markdown pipeline. Many JS-heavy news sites embed the
// full article body inside a noscript block for SEO — this often
// recovers the article without touching JS.
//
// Returns the markdown body (or "" if no useful noscript content
// was found).
func harvestNoscript(rawHTML string, pageURL string, includeLinks, includeImages bool) string {
	blocks := noscriptBlockRE.FindAllStringSubmatch(rawHTML, -1)
	if len(blocks) == 0 {
		return ""
	}
	var inner strings.Builder
	for _, m := range blocks {
		if len(m) >= 2 {
			inner.WriteString(m[1])
			inner.WriteByte('\n')
		}
	}
	combined := inner.String()
	if strings.TrimSpace(combined) == "" {
		return ""
	}

	// Try the readability pipeline on the noscript content. If it
	// produces something substantive, return that. Otherwise fall
	// back to a raw html-to-markdown conversion of the noscript
	// blocks.
	if title, article, err := extractReadable(combined, pageURL); err == nil && len(article) > 100 {
		md, mdErr := htmlToMarkdown(article, includeLinks, includeImages)
		if mdErr == nil {
			if title != "" {
				return strings.TrimSpace("# " + title + "\n\n" + md)
			}
			return md
		}
	}
	md, mdErr := htmlToMarkdown(combined, includeLinks, includeImages)
	if mdErr != nil {
		return ""
	}
	return strings.TrimSpace(md)
}

var noscriptBlockRE = regexp.MustCompile(`(?is)<noscript[^>]*>(.*?)</noscript>`)
