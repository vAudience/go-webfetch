// Command wfsmoke is a tiny smoke-test harness for the webfetch
// library — it runs Fetch against a small set of real news URLs and
// prints the resulting tier / source / length / title. NOT a unit
// test (real network calls). Intended for manual operator-style
// verification when tuning the fallback chain.
//
// Run:  go run ./cmd/wfsmoke [-url=https://example.com/article]
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	webfetch "github.com/vAudience/go-webfetch"
)

func main() {
	urlFlag := flag.String("url", "", "single URL to fetch (overrides built-in list)")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	f := webfetch.New(webfetch.Config{Logger: logger})

	urls := []string{
		"https://www.tagesschau.de/inland/innenpolitik/index.html",
		"https://www.spiegel.de/politik/",
		"https://www.heise.de/news/",
		"https://www.zeit.de/politik/index",
	}
	if *urlFlag != "" {
		urls = []string{*urlFlag}
	}

	for _, u := range urls {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		t0 := time.Now()
		res, err := f.Fetch(ctx, u)
		elapsed := time.Since(t0)
		cancel()
		if err != nil {
			fmt.Printf("FAIL %-60s  %v\n", u, err)
			continue
		}
		preview := res.Content
		if len(preview) > 80 {
			preview = preview[:80] + "…"
		}
		fmt.Printf("OK   %-60s  tier=%-6s source=%-12s bytes=%6d  attempts=%d  %v\n  title: %s\n  body : %s\n\n",
			u, res.TierUsed, res.SourceUsed, res.ContentLength, res.AttemptsMade, elapsed, res.Title, preview)
	}
}
