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

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/intelligence/fetcher"
	"github.com/jedafe/japa/internal/intelligence/textprep"
)

const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"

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
	// Freeform topic research is deliberately narrower than source-channel
	// research: enough independent authoritative context to orient the draft,
	// never an unbounded web crawl inside a generation job.
	composeTopicMaxResults  = 6
	composeTopicMaxPassages = 3
)

// composePassage is one visible-text passage with its provenance URL.
type composePassage struct {
	URL  string
	Text string
}

// externalLinkCandidate is a validated non-platform URL the writing turn may
// cite. Title is human-readable anchor text when the source page supplied it.
type externalLinkCandidate struct {
	URL   string
	Title string
	Host  string
	Score int
}

// composeContextBundle is the full platform-research output: the passage
// corpus plus the outbound-link inventory harvested while reading it.
type composeContextBundle struct {
	Passages      []composePassage
	ExternalLinks []externalLinkCandidate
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
	return b.buildBundle(ctx, sourceURL, title).Passages
}

// buildBundle is build plus the outbound-link inventory. The legacy passage
// wrapper remains because enrich turns and existing tests only need text.
func (b *composeContextBuilder) buildBundle(ctx context.Context, sourceURL, title string) composeContextBundle {
	if sourceURL == "" || b == nil {
		return composeContextBundle{}
	}

	landingBody, landingType, landingDoc, err := b.fetchPage(ctx, sourceURL)
	if err != nil || len(landingBody) == 0 {
		slog.Info("composer: landing page unfetchable — composing from extraction only",
			"url", sourceURL, "error", err)

		return composeContextBundle{}
	}

	passages := []composePassage{{
		URL:  sourceURL,
		Text: textprep.SourceText(string(landingBody), landingType, composeLandingMaxChars),
	}}

	base, err := url.Parse(sourceURL)
	if err != nil {
		return composeContextBundle{Passages: passages}
	}

	external := selectExternalLinks(landingDoc, base, 8)

	for _, link := range selectDetailLinks(landingDoc, base, composeMaxDetailPages, title) {
		select {
		case <-ctx.Done():
			return composeContextBundle{Passages: passages, ExternalLinks: external}
		default:
		}

		body, ctype, detailDoc, ferr := b.fetchPage(ctx, link)
		if ferr != nil || len(body) == 0 {
			continue
		}
		text := textprep.SourceText(string(body), ctype, composeDetailMaxChars)
		if len([]rune(text)) < 400 {
			continue // near-empty pages (JS shells, duplicates of the landing) add noise
		}
		passages = append(passages, composePassage{URL: link, Text: text})
		if detailBase, derr := url.Parse(link); derr == nil {
			external = mergeExternalLinkCandidates(external, selectExternalLinks(detailDoc, detailBase, 4), 8)
		}
	}

	return composeContextBundle{Passages: passages, ExternalLinks: external}
}

// buildTopicBundle fetches a bounded set of provider-ranked web-search
// results for a freeform topic. Search results are discovery only: a URL
// becomes a passage/citation candidate only after the platform successfully
// fetches enough visible text from it. Fetch failures simply drop out.
func (b *composeContextBuilder) buildTopicBundle(ctx context.Context, results []ai.WebSearchResult) composeContextBundle {
	if b == nil || len(results) == 0 {
		return composeContextBundle{}
	}

	// Fetch budget is bounded — authoritative sources (government, academic,
	// intergovernmental) must not starve behind aggregators that merely rank
	// better. Stable-partition preserves engine order within each class.
	results = preferAuthoritativeResearchResults(results)

	seen := map[string]bool{}
	passages := make([]composePassage, 0, composeTopicMaxPassages)
	external := make([]externalLinkCandidate, 0, 8)
	attempts := 0

	for _, result := range results {
		if attempts >= composeTopicMaxResults || len(passages) >= composeTopicMaxPassages {
			break
		}

		key, parsed, ok := topicResearchResultURL(result.URL, seen)
		if !ok {
			continue
		}

		seen[key] = true
		attempts++

		select {
		case <-ctx.Done():
			return composeContextBundle{Passages: passages, ExternalLinks: external}
		default:
		}

		page, ok := b.fetchTopicResearchPage(ctx, key, parsed, result.Title, 180-(len(passages)+1))
		if !ok {
			continue
		}

		passages = append(passages, page.passage)
		if page.self.URL != "" {
			external = mergeExternalLinkCandidates(external, []externalLinkCandidate{page.self}, 8)
		}

		external = mergeExternalLinkCandidates(external, page.outbound, 8)
	}

	return composeContextBundle{Passages: passages, ExternalLinks: external}
}

func topicResearchResultURL(rawURL string, seen map[string]bool) (string, *url.URL, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != schemeHTTP && parsed.Scheme != schemeHTTPS) || isPlatformHost(parsed.Hostname()) {
		return "", nil, false
	}

	if unextractableResearchHost(parsed.Hostname()) {
		return "", nil, false
	}

	key := normalizeLink(parsed)
	if seen[key] {
		return "", nil, false
	}

	return key, parsed, true
}

// unextractableResearchHosts are social/video platforms whose pages are both
// unextractable (login-walled or media-only) and unauthoritative as citations.
var unextractableResearchHosts = []string{
	"instagram.com", "facebook.com", "tiktok.com", "youtube.com",
	"twitter.com", "x.com", "pinterest.com", "snapchat.com", "fb.watch", "youtu.be",
}

// unextractableResearchHost filters discovery candidates on those platforms:
// they surface heavily in search results — observed live: instagram reels
// dominating a winter-clothing research query — and every one admitted burns
// bounded fetch budget that a real source could have used.
func unextractableResearchHost(host string) bool {
	host = strings.ToLower(host)

	for _, blocked := range unextractableResearchHosts {
		if host == blocked || strings.HasSuffix(host, "."+blocked) {
			return true
		}
	}

	return false
}

type topicResearchPage struct {
	passage  composePassage
	self     externalLinkCandidate
	outbound []externalLinkCandidate
}

func (b *composeContextBuilder) fetchTopicResearchPage(ctx context.Context, key string, parsed *url.URL, title string, selfScore int) (topicResearchPage, bool) {
	body, contentType, doc, fetchErr := b.fetchPage(ctx, key)
	if fetchErr != nil || len(body) == 0 {
		return topicResearchPage{}, false
	}

	text := textprep.SourceText(string(body), contentType, composeDetailMaxChars)
	if len([]rune(text)) < 400 {
		return topicResearchPage{}, false
	}

	page := topicResearchPage{
		passage:  composePassage{URL: key, Text: text},
		outbound: selectExternalLinks(doc, parsed, 3),
	}
	if candidate, ok := makeExternalLinkCandidate(key, title, selfScore); ok {
		page.self = candidate
	}

	return page, true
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

// selectExternalLinks ranks outbound links that are plausible citation
// targets. Social/share/login/media endpoints are excluded; authoritative
// and application-oriented links score highest. This is a candidate
// inventory, not an assertion that every linked page is evidence — the
// writing contract still limits factual claims to the fetched corpus.
func selectExternalLinks(doc *goquery.Document, base *url.URL, n int) []externalLinkCandidate {
	if doc == nil || base == nil || n <= 0 {
		return nil
	}

	seen := map[string]bool{}

	var out []externalLinkCandidate

	doc.Find("a[href]").Each(func(_ int, sel *goquery.Selection) {
		candidate, key, ok := externalLinkFromSelection(sel, base, seen)
		if !ok {
			return
		}

		seen[key] = true

		out = append(out, candidate)
	})

	sortExternalLinkCandidates(out)

	if len(out) > n {
		out = out[:n]
	}

	return out
}

func externalLinkFromSelection(sel *goquery.Selection, base *url.URL, seen map[string]bool) (externalLinkCandidate, string, bool) {
	href, _ := sel.Attr("href")

	link, err := base.Parse(href)
	if err != nil || (link.Scheme != schemeHTTP && link.Scheme != schemeHTTPS) || strings.EqualFold(link.Host, base.Host) {
		return externalLinkCandidate{}, "", false
	}

	key := normalizeLink(link)
	if seen[key] {
		return externalLinkCandidate{}, "", false
	}

	probe := strings.ToLower(link.String() + " " + sel.Text())
	if excludedExternalLinkProbe(probe, link.Path) {
		return externalLinkCandidate{}, "", false
	}

	host := strings.ToLower(link.Hostname())
	title := externalLinkTitle(sel.Text(), host)

	return externalLinkCandidate{
		URL:   key,
		Title: title,
		Host:  host,
		Score: externalLinkScore(probe, link.Scheme, host),
	}, key, true
}

func excludedExternalLinkProbe(probe, path string) bool {
	for _, blocked := range []string{
		"share", "login", "signin", "subscribe", "facebook.com", "twitter.com", "x.com/", "linkedin.com/share",
	} {
		if strings.Contains(probe, blocked) {
			return true
		}
	}

	return strings.HasSuffix(path, ".jpg") || strings.HasSuffix(path, ".png") || strings.HasSuffix(path, ".pdf")
}

func externalLinkScore(probe, scheme, host string) int {
	score := 1
	if authoritativeExternalHost(host) {
		score += 100
	}

	for _, kw := range []string{"apply", "application", "official", "portal", "form", "eligib", "visa", "immigration", "guidance", "requirements"} {
		if strings.Contains(probe, kw) {
			score += 15
			break
		}
	}

	if scheme == "https" {
		score += 2
	}

	return score
}

func authoritativeExternalHost(host string) bool {
	if strings.HasSuffix(host, ".gov") || strings.Contains(host, ".gov.") ||
		strings.HasSuffix(host, ".edu") || strings.Contains(host, ".ac.") ||
		strings.HasSuffix(host, ".int") {
		return true
	}

	// Canada is the structural outlier among the platform's core destination
	// corridors: its federal government publishes under canada.ca and gc.ca
	// rather than any .gov pattern, and IRCC/ServiceCanada are the canonical
	// sources for exactly the high-stakes immigration facts composition must
	// prefer.
	for _, official := range []string{"canada.ca", "gc.ca"} {
		if host == official || strings.HasSuffix(host, "."+official) {
			return true
		}
	}

	return false
}

// preferAuthoritativeResearchResults stable-partitions discovery results so
// authoritative-host candidates are fetched within the bounded attempt
// budget ahead of aggregators, without otherwise disturbing engine ranking.
func preferAuthoritativeResearchResults(results []ai.WebSearchResult) []ai.WebSearchResult {
	authoritative := make([]ai.WebSearchResult, 0, len(results))
	rest := make([]ai.WebSearchResult, 0, len(results))

	for _, result := range results {
		parsed, err := url.Parse(strings.TrimSpace(result.URL))
		if err == nil && authoritativeExternalHost(strings.ToLower(parsed.Hostname())) {
			authoritative = append(authoritative, result)

			continue
		}

		rest = append(rest, result)
	}

	return append(authoritative, rest...)
}

func externalLinkTitle(rawTitle, host string) string {
	title := strings.Join(strings.Fields(rawTitle), " ")
	if len([]rune(title)) > 90 {
		title = string([]rune(title)[:90])
	}

	if title == "" {
		return host
	}

	return title
}

// sortExternalLinkCandidates orders highest score first while preserving
// encounter order within a score.
func sortExternalLinkCandidates(candidates []externalLinkCandidate) {
	for i := 0; i < len(candidates); i++ {
		for j := i + 1; j < len(candidates); j++ {
			if candidates[j].Score > candidates[i].Score {
				candidates[i], candidates[j] = candidates[j], candidates[i]
			}
		}
	}
}

// mergeExternalLinkCandidates deduplicates two inventories by normalized URL,
// preferring the higher-scored copy, and caps the merged result.
func mergeExternalLinkCandidates(base, extra []externalLinkCandidate, limit int) []externalLinkCandidate {
	byURL := make(map[string]externalLinkCandidate, len(base)+len(extra))

	order := make([]string, 0, len(base)+len(extra))
	for _, list := range [][]externalLinkCandidate{base, extra} {
		for _, candidate := range list {
			key := strings.TrimSuffix(candidate.URL, "/")
			if existing, ok := byURL[key]; ok {
				if candidate.Score > existing.Score {
					byURL[key] = candidate
				}

				continue
			}

			byURL[key] = candidate
			order = append(order, key)
		}
	}

	out := make([]externalLinkCandidate, 0, len(order))
	for _, key := range order {
		out = append(out, byURL[key])
	}

	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Score > out[i].Score {
				out[i], out[j] = out[j], out[i]
			}
		}
	}

	if len(out) > limit {
		out = out[:limit]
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
