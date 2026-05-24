package webfetch

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
)

// metaHarvest mines title, description, body, and published-at hints
// from a page's <head>. Three sources, scored in priority order:
//
//  1. JSON-LD `articleBody` (richest — full article text on most
//     SEO-conscious news sites).
//  2. OpenGraph + Twitter Card meta tags (almost universal).
//  3. <meta name="description"> / "article:body".
//
// Returns the strongest signal as a Result-shaped triple
// (title, content, publishedAt) plus the source label that produced
// the content body.
type metaResult struct {
	title       string
	content     string
	publishedAt string
	source      string
}

func harvestMeta(rawHTML string) metaResult {
	out := metaResult{}

	// Phase 1: JSON-LD articleBody — strongest signal.
	jsonLD := extractJSONLDArticle(rawHTML)
	if jsonLD.articleBody != "" {
		out.title = jsonLD.headline
		out.content = jsonLD.articleBody
		out.publishedAt = jsonLD.datePublished
		out.source = SourceJSONLD
		return out
	}
	// Even if articleBody is missing, JSON-LD often carries headline +
	// publish date — keep those for the title/publishedAt fallback.
	if jsonLD.headline != "" {
		out.title = jsonLD.headline
	}
	if jsonLD.datePublished != "" {
		out.publishedAt = jsonLD.datePublished
	}

	// Phase 2: OG / Twitter / standard meta tags.
	og := extractMetaTags(rawHTML)
	if out.title == "" {
		out.title = firstNonEmpty(og.ogTitle, og.twitterTitle, og.metaTitle)
	}
	if out.publishedAt == "" {
		out.publishedAt = firstNonEmpty(og.articlePublished, og.metaPublished, og.ogUpdated)
	}

	// Phase 3: body fallback — OG description is the closest thing to
	// an "abstract" on most news pages.
	desc := firstNonEmpty(og.ogDescription, og.twitterDescription, og.metaDescription)
	if desc != "" {
		out.content = desc
		out.source = SourceMeta
	}

	return out
}

// ---------------------------------------------------------------------
// JSON-LD extraction
// ---------------------------------------------------------------------

type jsonLDArticle struct {
	headline      string
	articleBody   string
	datePublished string
}

var jsonLDBlockRE = regexp.MustCompile(`(?is)<script[^>]+type\s*=\s*["']application/ld\+json["'][^>]*>(.*?)</script>`)

// extractJSONLDArticle walks every JSON-LD block in the page and
// returns the first one that looks like an Article / NewsArticle /
// BlogPosting. JSON-LD ranges from "small inline metadata" to "full
// article body as a single string" — we extract whichever is present.
func extractJSONLDArticle(rawHTML string) jsonLDArticle {
	matches := jsonLDBlockRE.FindAllStringSubmatch(rawHTML, -1)
	var best jsonLDArticle
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		body := html.UnescapeString(m[1])
		// JSON-LD blocks can be a single object, a list of objects,
		// or a graph wrapped in {"@graph": [...]}.
		var asObj map[string]any
		var asArr []map[string]any
		if err := json.Unmarshal([]byte(body), &asObj); err == nil {
			if best = articleFromAny(asObj); best.articleBody != "" {
				return best
			}
		} else if err := json.Unmarshal([]byte(body), &asArr); err == nil {
			for _, o := range asArr {
				if cand := articleFromAny(o); cand.articleBody != "" {
					return cand
				} else if best.headline == "" && cand.headline != "" {
					best = cand
				}
			}
		}
	}
	return best
}

func articleFromAny(o map[string]any) jsonLDArticle {
	// @graph wrapping.
	if graph, ok := o["@graph"].([]any); ok {
		for _, g := range graph {
			if gm, ok := g.(map[string]any); ok {
				if cand := articleFromAny(gm); cand.articleBody != "" || cand.headline != "" {
					return cand
				}
			}
		}
	}
	if !isArticleType(o["@type"]) {
		return jsonLDArticle{}
	}
	return jsonLDArticle{
		headline:      cleanText(strFromAny(o["headline"])),
		articleBody:   cleanText(strFromAny(o["articleBody"])),
		datePublished: strFromAny(o["datePublished"]),
	}
}

func isArticleType(v any) bool {
	switch t := v.(type) {
	case string:
		return isArticleTypeString(t)
	case []any:
		for _, s := range t {
			if str, ok := s.(string); ok && isArticleTypeString(str) {
				return true
			}
		}
	}
	return false
}

func isArticleTypeString(s string) bool {
	switch strings.TrimSpace(s) {
	case "Article", "NewsArticle", "BlogPosting", "Report", "ScholarlyArticle", "TechArticle", "OpinionNewsArticle", "AnalysisNewsArticle", "BackgroundNewsArticle", "ReportageNewsArticle", "ReviewNewsArticle":
		return true
	}
	return false
}

func strFromAny(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		// Headline can be an array; join with " · ".
		parts := make([]string, 0, len(t))
		for _, e := range t {
			if s, ok := e.(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, " · ")
	}
	return ""
}

// ---------------------------------------------------------------------
// OpenGraph / Twitter / standard meta tag extraction
// ---------------------------------------------------------------------

type metaTags struct {
	ogTitle            string
	ogDescription      string
	ogUpdated          string
	twitterTitle       string
	twitterDescription string
	metaTitle          string
	metaDescription    string
	metaPublished      string
	articlePublished   string
}

// We work over the raw HTML rather than building a full DOM — meta
// tags are flat key/value pairs, and a regex pass is dramatically
// faster (and dependency-free) than parsing megabytes of body to
// reach the head. The patterns accept both property= and name=,
// single- and double-quoted attribute values, and either ordering
// (content first or attribute first).
var (
	metaPropertyRE = regexp.MustCompile(`(?is)<meta\s+[^>]*?(?:property|name)\s*=\s*["']([^"']+)["'][^>]*?content\s*=\s*["']([^"']*)["'][^>]*/?>`)
	metaReverseRE  = regexp.MustCompile(`(?is)<meta\s+[^>]*?content\s*=\s*["']([^"']*)["'][^>]*?(?:property|name)\s*=\s*["']([^"']+)["'][^>]*/?>`)
	titleTagRE     = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
)

func extractMetaTags(rawHTML string) metaTags {
	t := metaTags{}
	// Plain <title>...</title> as the last-resort title.
	if m := titleTagRE.FindStringSubmatch(rawHTML); len(m) > 1 {
		t.metaTitle = cleanText(html.UnescapeString(m[1]))
	}
	apply := func(key, value string) {
		v := cleanText(html.UnescapeString(value))
		switch strings.ToLower(key) {
		case "og:title":
			t.ogTitle = v
		case "og:description":
			t.ogDescription = v
		case "og:updated_time":
			t.ogUpdated = v
		case "twitter:title":
			t.twitterTitle = v
		case "twitter:description":
			t.twitterDescription = v
		case "description":
			t.metaDescription = v
		case "article:published_time", "article:published":
			t.articlePublished = v
		case "date", "dc.date", "dc.date.issued", "pubdate":
			t.metaPublished = v
		}
	}
	for _, m := range metaPropertyRE.FindAllStringSubmatch(rawHTML, -1) {
		if len(m) >= 3 {
			apply(m[1], m[2])
		}
	}
	for _, m := range metaReverseRE.FindAllStringSubmatch(rawHTML, -1) {
		if len(m) >= 3 {
			apply(m[2], m[1])
		}
	}
	return t
}

// ---------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		v = strings.TrimSpace(v)
		if v != "" {
			return v
		}
	}
	return ""
}

// cleanText strips leading/trailing whitespace and collapses internal
// runs of whitespace to single spaces. Useful for one-line meta values.
func cleanText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
