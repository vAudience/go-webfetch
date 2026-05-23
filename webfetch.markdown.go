package webfetch

import (
	"strings"

	htmltomd "github.com/JohannesKaufmann/html-to-markdown/v2"
)

// htmlToMarkdown converts HTML to clean markdown. The two switches
// give callers cheap control over the most output-shaping decisions:
// strip hyperlinks (so the LLM-facing text is a plain prose body) and
// strip images (research agents almost never quote them).
func htmlToMarkdown(htmlContent string, includeLinks, includeImages bool) (string, error) {
	md, err := htmltomd.ConvertString(htmlContent)
	if err != nil {
		return "", err
	}
	if !includeLinks {
		md = stripMarkdownLinks(md)
	}
	if !includeImages {
		md = stripMarkdownImages(md)
	}
	return cleanupWhitespace(md), nil
}

// stripMarkdownLinks converts `[text](url)` to `text`, preserving
// `![alt](src)` image tags untouched (those are handled separately).
func stripMarkdownLinks(md string) string {
	var b strings.Builder
	b.Grow(len(md))
	i := 0
	for i < len(md) {
		if md[i] == '[' {
			if i > 0 && md[i-1] == '!' {
				b.WriteByte(md[i])
				i++
				continue
			}
			closeBracket := strings.Index(md[i:], "](")
			if closeBracket == -1 {
				b.WriteByte(md[i])
				i++
				continue
			}
			closeBracket += i
			closeParen := strings.Index(md[closeBracket:], ")")
			if closeParen == -1 {
				b.WriteByte(md[i])
				i++
				continue
			}
			closeParen += closeBracket
			b.WriteString(md[i+1 : closeBracket])
			i = closeParen + 1
			continue
		}
		b.WriteByte(md[i])
		i++
	}
	return b.String()
}

// stripMarkdownImages drops `![alt](src)` blocks entirely.
func stripMarkdownImages(md string) string {
	var b strings.Builder
	b.Grow(len(md))
	i := 0
	for i < len(md) {
		if i+1 < len(md) && md[i] == '!' && md[i+1] == '[' {
			closeBracket := strings.Index(md[i+1:], "](")
			if closeBracket == -1 {
				b.WriteByte(md[i])
				i++
				continue
			}
			closeBracket += i + 1
			closeParen := strings.Index(md[closeBracket:], ")")
			if closeParen == -1 {
				b.WriteByte(md[i])
				i++
				continue
			}
			closeParen += closeBracket
			i = closeParen + 1
			continue
		}
		b.WriteByte(md[i])
		i++
	}
	return b.String()
}

// cleanupWhitespace collapses runs of blank lines down to at most
// DefaultMaxConsecBlanks consecutive blanks. Trims leading and
// trailing whitespace.
func cleanupWhitespace(md string) string {
	lines := strings.Split(md, "\n")
	out := make([]string, 0, len(lines))
	blankCount := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			blankCount++
			if blankCount <= DefaultMaxConsecBlanks {
				out = append(out, "")
			}
		} else {
			blankCount = 0
			out = append(out, line)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
