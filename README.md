# go-webfetch

A small, embeddable URL-fetch + content-extraction library for Go services.

`webfetch` takes a URL, fetches it over HTTP, extracts the main article body
via the readability algorithm, and returns clean markdown. When the fast HTTP
tier produces too little content (e.g. JS-rendered SPAs), it transparently
escalates to the [Jina Reader API](https://jina.ai/reader/) as a second tier.

Built for the [vAudience.AI](https://vaudience.ai) Go services
(argus, liz, ...). License: Apache-2.0.

## Why it exists

The pattern keeps appearing across our services: an LLM agent needs to fetch
a URL and quote from it. The naive `http.Get` + tag-strip approach loses on
JS-heavy news sites; the paid Firecrawl/Diffbot approach drains the budget.
`webfetch` is the sensible middle ground: fast tier locally, JS-aware tier
via Jina (free tier covers typical traffic, paid tier available).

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
    UserAgent:        "myservice/1.0",
    JinaAPIKey:       os.Getenv("JINA_API_KEY"), // empty → free tier
    MinContentLength: 500, // tier-1-to-tier-2 escalation threshold
})

res, err := f.Fetch(context.Background(), "https://www.spiegel.de/some/article")
if err != nil { panic(err) }

fmt.Println(res.Title)
fmt.Println(res.Content)   // markdown
fmt.Println(res.TierUsed)  // "http" or "jina"
```

To skip the Jina escalation entirely:

```go
res, err := f.FetchHTTPOnly(ctx, url)
```

## Tiers

1. **HTTP** — `net/http` GET with content negotiation
   (`Accept: text/markdown, text/html;q=0.9, ...`), `io.LimitReader` body cap,
   readability extraction (`go-shiori/go-readability`),
   HTML→Markdown (`JohannesKaufmann/html-to-markdown/v2`).
2. **Jina** — Jina Reader API at `https://r.jina.ai/{url}`. JS-rendered.
   Free tier requires no token; paid tier passes `Authorization: Bearer <key>`.

A markdown or plain-text response on tier 1 short-circuits the readability
+ markdown pipeline (we use the body as-is).

## Safety

- **SSRF guard** — requests to `127.0.0.0/8`, `10.0.0.0/8`, `172.16.0.0/12`,
  `192.168.0.0/16`, `169.254.0.0/16`, `::1/128`, `fc00::/7`, `fe80::/10`,
  and the well-known hostnames `localhost` / `localhost.localdomain` are
  rejected. Override with `Config.AllowPrivateAddresses = true` (intended
  for tests against `httptest.NewServer`).
- **Body cap** — `Config.MaxBodyBytes` (default 10 MiB) is enforced on
  both tiers.
- **Timeout** — `Config.HTTPTimeout` (default 20 s) applies via the
  embedded `http.Client`.
- **Scheme allowlist** — only `http://` and `https://` are accepted.

## Configuration

| field                   | default              | meaning |
|-------------------------|----------------------|---------|
| `HTTPTimeout`           | `20s`                | per-request HTTP timeout |
| `MaxBodyBytes`          | `10 * 1024 * 1024`   | hard body cap |
| `UserAgent`             | `vai-webfetch/0.1`   | outbound `User-Agent` header |
| `AllowPrivateAddresses` | `false`              | disable SSRF guard |
| `MinContentLength`      | `500`                | tier-1 → tier-2 escalation threshold |
| `JinaBaseURL`           | `https://r.jina.ai/` | empty → tier 2 disabled |
| `JinaAPIKey`            | `""`                 | empty → Jina free tier |
| `IncludeLinks`          | `true`               | preserve markdown link syntax |
| `IncludeImages`         | `false`              | preserve markdown image syntax |
| `Logger`                | `slog.Default()`     | structured logs of tier results |
| `HTTPClient`            | new client per New() | override for connection pooling/proxies |

## Dependencies

- `github.com/go-shiori/go-readability` — readability extraction
- `github.com/JohannesKaufmann/html-to-markdown/v2` — HTML to markdown
- standard library only otherwise

## License

Apache License 2.0 — see [LICENSE](LICENSE).
