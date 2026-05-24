package webfetch

import "strings"

// candidate is one of the parallel extraction attempts on a single
// fetched HTML body. The orchestrator picks the longest candidate per
// attempt; ties resolve toward readability (the highest-fidelity
// extractor) and then meta (more semantic than raw noscript).
type candidate struct {
	title       string
	content     string
	publishedAt string
	source      string
	priority    int // higher = preferred in ties
}

const (
	prioReadability = 4
	prioJSONLD      = 3
	prioNoscript    = 2
	prioMeta        = 1
)

// pickBestCandidate runs all extractors over a single HTML body and
// returns the winner as a partially-populated Result (URL / TierUsed /
// StatusCode are filled by the caller). Returns nil only when every
// extractor came up completely empty.
func pickBestCandidate(rawHTML, pageURL string, includeLinks, includeImages bool) *Result {
	var cands []candidate

	// 1. Readability + html→markdown.
	readTitle, readHTML, readErr := extractReadable(rawHTML, pageURL)
	if readErr == nil && readHTML != "" {
		if md, mdErr := htmlToMarkdown(readHTML, includeLinks, includeImages); mdErr == nil {
			md = strings.TrimSpace(md)
			if md != "" {
				cands = append(cands, candidate{
					title:    readTitle,
					content:  md,
					source:   SourceReadability,
					priority: prioReadability,
				})
			}
		}
	}

	// 2. Meta harvest (OG / Twitter / JSON-LD).
	meta := harvestMeta(rawHTML)
	if meta.content != "" {
		prio := prioMeta
		if meta.source == SourceJSONLD {
			prio = prioJSONLD
		}
		cands = append(cands, candidate{
			title:       meta.title,
			content:     meta.content,
			publishedAt: meta.publishedAt,
			source:      meta.source,
			priority:    prio,
		})
	}

	// 3. noscript body.
	if ns := harvestNoscript(rawHTML, pageURL, includeLinks, includeImages); ns != "" {
		cands = append(cands, candidate{
			title:    meta.title, // best-effort title from meta
			content:  ns,
			source:   SourceNoscript,
			priority: prioNoscript,
		})
	}

	if len(cands) == 0 {
		return nil
	}

	best := cands[0]
	for _, c := range cands[1:] {
		// Primary key: content length. Tie-break: priority.
		if len(c.content) > len(best.content) {
			best = c
		} else if len(c.content) == len(best.content) && c.priority > best.priority {
			best = c
		}
	}

	// Resolve title: prefer meta og:title (cleanest), then readability,
	// then plain <title>, then whatever the winning candidate carried.
	title := firstNonEmpty(meta.title, best.title)

	return &Result{
		Title:         title,
		Content:       best.content,
		ContentLength: len(best.content),
		PublishedAt:   firstNonEmpty(best.publishedAt, meta.publishedAt),
		SourceUsed:    best.source,
	}
}
