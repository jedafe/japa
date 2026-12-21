package promoter

// compose_context.go — platform-side research for guide composition.
//
// Production validation (2026-12-21) settled the architecture: inviting the
// writing agent to fetch official sources itself fails twice over. Official
// sites bot-wall the agent's webfetch (every chevening.org fetch failed in
// the live simulation while the platform's own crawler captures them fine),
// and the agent responds to unreachable sources with unbounded hunting —
// 18 tool calls, zero words written in a 10-minute turn. Research is
// deterministic work; it belongs in the platform, not in the turn.
//
// The context builder fetches the source landing page plus its highest-value
// same-host detail pages (eligibility, how to apply, timeline, benefits) with
// the same SSRF-safe client the crawler uses, reduces each to visible text
// with the extraction pipeline's own textprep, and returns bounded passages.
// The composition prompt inlines them as the authoritative corpus and forbids
// further research — turns become synthesis-only, fast, and predictable.

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/jedafe/japa/internal/intelligence/fetcher"
	"github.com/jedafe/japa/internal/intelligence/textprep"
)

const (
	// composeFetchTimeout bounds each page fetch. Detail-page fetches run
	// sequentially, so the worst-case context build is ~(1 + maxDetailPages)
	// times this — inside the promote task's own generous ceiling.
	composeFetchTimeout = 20 * time.Second
	// composeMaxDetailPages bounds how many detail pages supplement the
	// landing page. Quality saturates fast — the priority keywords surface
	// the apply/eligibility/benefit pages first.
	composeMaxDetailPages = 4
	// composeLandingMaxChars / composeDetailMaxChars bound each passage.
	// Total worst case ≈ 10k + 4×7k = 38k chars ≈ 9.5k tokens — large but
	// tolerable for a once-per-record composition turn.
	composeLandingMaxChars = 10000
	composeDetailMaxChars  = 7000
	composeMaxBodyBytes    = 2 << 20 // 2 MiB raw HTML cap per page
)

// composePassage is one visible-text passage with its provenance URL.
type composePassage struct {
	URL  string
	Text string
}

// detailLinkKeywords score same-host links for detail-page selection. The
// ordering is deliberate: application process first — it is what readers
// most need and what landing pages most omit.
var detailLinkKeywords = []string{
	"how-to-apply", "how_to_apply", "application-timeline", "application_timeline",
	"apply", "application", "eligib", "who-can-apply", "requirements",
	"timeline", "deadline", "dates", "benefit", "cover", "funding", "award",
	"faq", "guidance",
}

// composeContextBuilder fetches composition source material. It is a field
// on GuideComposer so tests can substitute a fixture-backed builder.
type composeContextBuilder struct {
	client *http.Client
	now    func() time.Time
}

func newComposeContextBuilder() *composeContextBuilder {
	return &composeContextBuilder{
		client: fetcher.NewSafeClient(composeFetchTimeout, composeMaxBodyBytes),
		now:    time.Now,
	}
}

// build fetches the landing page and the best same-host detail pages,
// returning visible-text passages in priority order. title tokens boost
// detail links that name this specific offer — critical when several
// records share one program-listing source page (four Commonwealth
// variants on the CSCUK hub): the generic keyword ranking alone surfaces
// sibling-program pages instead of this record's own detail page.
// Failures are per-page graceful: a walled or missing detail page drops
// out, and even a total failure returns an empty slice rather than an
// error — the composer then writes from the extraction alone, which the
// truthfulness contract bounds.
func (b *composeContextBuilder) build(ctx context.Context, sourceURL, title string) []composePassage {
	if sourceURL == "" || b == nil {
		return nil
	}

	landingBody, landingType, landingDoc, err := b.fetchPage(ctx, sourceURL)
	if err != nil || len(landingBody) == 0 {
		slog.Info("composer: landing page unfetchable — composing from extraction only",
			"url", sourceURL, "error", err)
		return nil
	}

	passages := []composePassage{{
		URL:  sourceURL,
		Text: textprep.SourceText(string(landingBody), landingType, composeLandingMaxChars),
	}}

	base, err := url.Parse(sourceURL)
	if err != nil {
		return passages
	}

	for _, link := range selectDetailLinks(landingDoc, base, composeMaxDetailPages, title) {
		select {
		case <-ctx.Done():
			return passages
		default:
		}

		body, ctype, _, ferr := b.fetchPage(ctx, link)
		if ferr != nil || len(body) == 0 {
			continue
		}
		text := textprep.SourceText(string(body), ctype, composeDetailMaxChars)
		if len([]rune(text)) < 400 {
			continue // near-empty pages (JS shells, duplicates of the landing) add noise
		}
		passages = append(passages, composePassage{URL: link, Text: text})
	}

	return passages
}

// fetchPage GETs one page through the SSRF-safe client and returns its raw
// body, content type, and parsed document for link extraction. Error and
// bot-wall responses surface as errors — the caller drops the page.
func (b *composeContextBuilder) fetchPage(ctx context.Context, pageURL string) ([]byte, string, *goquery.Document, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, "", nil, fmt.Errorf("composer fetch: new request: %w", err)
	}
	req.Header.Set("User-Agent", "JapaConnect-Intelligence/1.0 (+https://japa.to)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")

	resp, err := b.client.Do(req)
	if err != nil {
		return nil, "", nil, fmt.Errorf("composer fetch: do: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, composeMaxBodyBytes))
	if err != nil {
		return nil, "", nil, fmt.Errorf("composer fetch: read: %w", err)
	}

	contentType := resp.Header.Get("Content-Type")

	if resp.StatusCode >= 400 {
		return nil, contentType, nil, fmt.Errorf("composer fetch: status %d", resp.StatusCode)
	}

	if sig, ok := fetcher.DetectWall(resp.StatusCode, resp.Header, body, contentType); ok {
		return nil, contentType, nil, fmt.Errorf("composer fetch: bot wall (%s)", sig)
	}

	doc, _ := goquery.NewDocumentFromReader(strings.NewReader(string(body)))

	return body, contentType, doc, nil
}

// genericTitleTokens never boost a link — they appear on every page of a
// program site and carry no per-record signal.
var genericTitleTokens = map[string]bool{
	"scholarship": true, "scholarships": true, "fellowship": true, "fellowships": true,
	"program": true, "programme": true, "grant": true, "grants": true, "award": true,
	"the": true, "for": true, "and": true, "joint": true, "student": true,
}

// titleBoostTokens extracts the distinctive lowercase tokens (>=3 chars) of
// an offer title — "phd", "masters", "startup", "shared" — so detail links
// naming this specific offer outrank sibling-program pages.
func titleBoostTokens(title string) []string {
	var out []string
	for _, tok := range strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return r < 'a' || r > 'z'
	}) {
		if len(tok) >= 3 && !genericTitleTokens[tok] {
			out = append(out, tok)
		}
	}
	return out
}

// selectDetailLinks ranks same-host anchors by the keyword list and returns
// the top n distinct normalized URLs, excluding the landing page itself and
// non-content links (login, media files, API endpoints). Links whose paths
// carry distinctive title tokens outrank keyword-only matches — the offer's
// own detail page beats the generic application page.
func selectDetailLinks(doc *goquery.Document, base *url.URL, n int, title string) []string {
	if doc == nil {
		return nil
	}

	type scored struct {
		url   string
		score int
	}

	titleTokens := titleBoostTokens(title)
	seen := map[string]bool{normalizeLink(base): true}
	var candidates []scored

	doc.Find("a[href]").Each(func(_ int, s *goquery.Selection) {
		href, _ := s.Attr("href")
		link, err := base.Parse(href)
		if err != nil {
			return
		}
		if !strings.EqualFold(link.Host, base.Host) {
			return // same-host only — external links are other sites' business
		}
		key := normalizeLink(link)
		if seen[key] {
			return
		}

		probe := strings.ToLower(link.Path + " " + link.RawQuery)
		score := 0
		for i, kw := range detailLinkKeywords {
			if strings.Contains(probe, kw) {
				// Earlier keywords score higher; first match wins.
				score = len(detailLinkKeywords) - i
				break
			}
		}
		// Distinctive title tokens dominate the generic keyword ranking:
		// each match is worth more than any keyword score.
		for _, tok := range titleTokens {
			if strings.Contains(probe, tok) {
				score += 100
			}
		}
		if score == 0 {
			return
		}
		// Skip obvious non-content endpoints.
		if strings.Contains(probe, "login") || strings.Contains(probe, "signin") ||
			strings.HasSuffix(link.Path, ".pdf") || strings.HasSuffix(link.Path, ".jpg") ||
			strings.HasSuffix(link.Path, ".png") || strings.Contains(probe, "wp-json") {
			return
		}

		seen[key] = true
		candidates = append(candidates, scored{url: link.String(), score: score})
	})

	// Selection-pass over the small candidate set for the highest scores.
	var out []string
	for len(out) < n && len(candidates) > 0 {
		topIdx := 0
		for i := range candidates {
			if candidates[i].score > candidates[topIdx].score {
				topIdx = i
			}
		}
		out = append(out, candidates[topIdx].url)
		candidates = append(candidates[:topIdx], candidates[topIdx+1:]...)
	}

	return out
}

// normalizeLink strips fragments and trailing slashes for dedup.
func normalizeLink(u *url.URL) string {
	c := *u
	c.Fragment = ""
	c.RawFragment = ""
	p := strings.TrimSuffix(c.Path, "/")
	if p == "" {
		p = "/"
	}
	c.Path = p
	return c.String()
}
