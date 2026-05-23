package webfetch

import (
	"net/url"
	"strings"

	readability "github.com/go-shiori/go-readability"
)

// extractReadable applies the readability algorithm to an HTML page and
// returns the page title and the main-article HTML content. Used
// internally by the HTTP tier — exported for callers who already have
// raw HTML in hand and just want the readability pass.
func extractReadable(htmlContent string, pageURL string) (title string, articleHTML string, err error) {
	parsedURL, parseErr := url.Parse(pageURL)
	if parseErr != nil {
		parsedURL = &url.URL{}
	}
	article, readErr := readability.FromReader(strings.NewReader(htmlContent), parsedURL)
	if readErr != nil {
		return "", "", readErr
	}
	return article.Title, article.Content, nil
}
