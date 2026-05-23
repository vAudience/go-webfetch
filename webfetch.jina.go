package webfetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// fetchJinaTier calls the Jina Reader API to convert a URL to markdown.
// Jina's API accepts the target URL as a path suffix: {baseURL}{url}.
// Auth is optional — without a Bearer token, Jina serves a rate-limited
// free tier; with a token, paid-tier rate limits apply.
func (f *Fetcher) fetchJinaTier(ctx context.Context, targetURL string) (*Result, error) {
	if f.cfg.JinaBaseURL == "" {
		return nil, errors.New(errEmptyJinaBase)
	}
	jinaURL := f.cfg.JinaBaseURL + targetURL

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jinaURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errJinaRequest, err)
	}
	req.Header.Set(HeaderAccept, JinaAcceptHeader)
	req.Header.Set(HeaderUserAgent, f.cfg.UserAgent)
	if f.cfg.JinaAPIKey != "" {
		req.Header.Set(HeaderAuthorization, BearerPrefix+f.cfg.JinaAPIKey)
	}

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errJinaRequest, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("%s: HTTP %d", errJinaStatus, resp.StatusCode)
	}

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, f.cfg.MaxBodyBytes+1))
	if readErr != nil {
		return nil, fmt.Errorf("%s: %w", errJinaRequest, readErr)
	}
	if int64(len(body)) > f.cfg.MaxBodyBytes {
		return nil, fmt.Errorf("%s", errBodyTooLarge)
	}

	content := strings.TrimSpace(string(body))
	return &Result{
		URL:           targetURL,
		Content:       content,
		ContentLength: len(content),
		TierUsed:      TierJina,
		StatusCode:    resp.StatusCode,
	}, nil
}
