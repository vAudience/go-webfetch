# go-webfetch

A self-contained URL-fetch + content-extraction library for Go services.

`webfetch` takes a URL, fetches it from its **own origin** (no third-party
reader API, no AMP cache, no Wayback Machine), runs a parallel extraction
pipeline (readability + OpenGraph/Twitter/JSON-LD meta + `<noscript>` body),
and returns the best candidate as clean markdown. When the desktop attempt
falls short, the fetcher transparently escalates within the **same origin**:
the `<link rel="amphtml">` variant first, then a retry with a mobile
User-Agent.

Built for the [vAudience.AI](https://vaudience.ai) Go services
(argus, liz, ...). License: Apache-2.0.

## Why it exists

The pattern keeps appearing across our services: an LLM agent needs to fetch
a URL and quote from it. Plain `http.Get` + tag-strip loses on JS-heavy news
sites; paid Firecrawl/Diffbot drains the budget; even free-tier Jina Reader
is an external service dependency that adds latency, rate limits, and a
third-party trust boundary. `webfetch` does the work locally with smart
same-origin fallbacks — covering the long tail of real-world HTML without
calling out.

## Install

```bash
go get github.com/vAudience/go-webfetch
```

## Usage

```go
import (
    "context"
    "github.com/vAudience/go-webfetch"
)

f := webfetch.New(webfetch.Config{
    // All fields optional — defaults apply when zero.
    UserAgent: "myservice/1.0",
    MinContentLength: 500, // escalation threshold
})

res, err := f.Fetch(context.Background(), "https://www.spiegel.de/some/article")
if err != nil { panic(err) }

fmt.Println(res.Title)        // og:title > readability > <title>
fmt.Println(res.Content)      // markdown
fmt.Println(res.PublishedAt)  // RFC3339 from JSON-LD or article:published_time
fmt.Println(res.TierUsed)     // "http", "amp", or "mobile"
fmt.Println(res.SourceUsed)   // "readability", "json-ld", "meta", "noscript", "raw-html"
```

## Pipeline

Each attempt fetches the URL with one User-Agent and produces **multiple
candidates** in parallel. The longest candidate wins; on ties, the
higher-priority extractor (readability > json-ld > noscript > meta) takes
the slot.

```
fetch(URL, desktop UA)
  ├─ candidate A: readability.FromReader + html-to-markdown
  ├─ candidate B: JSON-LD articleBody (NewsArticle / BlogPosting / ...)
  ├─ candidate C: <noscript> blocks + readability
  └─ candidate D: og:description / twitter:description / meta description
  → pick longest (tie-break by priority)
  → if shorter than MinContentLength AND <link rel="amphtml"> discovered:
      fetch(AMP URL, desktop UA) → repeat → keep longest overall
  → if still shorter AND MobileUserAgent set:
      fetch(URL, mobile UA) → repeat → keep longest overall
```

A `Content-Type: text/markdown` or `text/plain` response short-circuits the
whole pipeline (we return the body as-is, after whitespace cleanup).

## Safety

- **SSRF guard** — `127.0.0.0/8`, `10.0.0.0/8`, `172.16.0.0/12`,
  `192.168.0.0/16`, `169.254.0.0/16`, `::1/128`, `fc00::/7`, `fe80::/10`,
  plus the literals `localhost` / `localhost.localdomain`. Override with
  `Config.AllowPrivateAddresses = true` (intended for tests against
  `httptest.NewServer`).
- **Body cap** — `Config.MaxBodyBytes` (default 10 MiB) enforced on every
  HTTP attempt.
- **Timeout** — `Config.HTTPTimeout` (default 20 s) applied via the
  embedded `http.Client`.
- **Scheme allowlist** — only `http://` and `https://`.
- **Same-origin escalation** — AMP discovery rejects cross-origin
  amphtml links; mobile retry never changes the URL.

## Configuration

| field                   | default                              | meaning |
|-------------------------|--------------------------------------|---------|
| `HTTPTimeout`           | `20s`                                | per-request HTTP timeout |
| `MaxBodyBytes`          | `10 * 1024 * 1024`                   | hard body cap |
| `UserAgent`             | Firefox 128 desktop UA               | outbound `User-Agent` (attempt 1) |
| `MobileUserAgent`       | Chrome Mobile Android 14 UA          | outbound `User-Agent` (mobile retry) |
| `AcceptLanguage`        | `""` (header omitted)                | `Accept-Language` header per request |
| `AllowPrivateAddresses` | `false`                              | disable SSRF guard |
| `MinContentLength`      | `500`                                | escalation threshold |
| `IncludeLinks`          | `true`                               | preserve markdown link syntax |
| `IncludeImages`         | `false`                              | preserve markdown image syntax |
| `DisableAMP`            | `false`                              | skip `<link rel="amphtml">` discovery |
| `DisableMobileRetry`    | `false`                              | skip mobile-UA retry |
| `Logger`                | `slog.Default()`                     | per-attempt structured logs |
| `HTTPClient`            | new client per `New()`               | override for proxies/pooling |

## Dependencies

- `github.com/go-shiori/go-readability` — readability extraction
- `github.com/JohannesKaufmann/html-to-markdown/v2` — HTML to markdown
- standard library otherwise (regex-driven meta + noscript + AMP harvest)

## Smoke test

A tiny harness under `./cmd/wfsmoke` runs the library against a small set
of real URLs:

```bash
go run ./cmd/wfsmoke
go run ./cmd/wfsmoke -url=https://www.tagesschau.de/some/article
```

## License

Apache License 2.0 — see [LICENSE](LICENSE).
