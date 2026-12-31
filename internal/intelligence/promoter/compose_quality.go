package promoter

// compose_quality.go — deterministic post-processing for the high-quality
// composition contract (specs/2026-12-21-intel-high-quality-composition.md).
// The writing model plans and synthesizes; these helpers own the parts that
// must never be hallucinated: canonical internal links, validated external
// URLs, licensed image attachment, and SEO metadata extraction.

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/intelligence/extractor"
	intelstores "github.com/jedafe/japa/internal/intelligence/stores"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// composeLinkKeywords builds the small relevance vocabulary used by the
// internal-link provider. It combines title/entity/category terms with the
// high-signal geographic and institutional values already extracted.
func composeLinkKeywords(in ComposeInput) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 20)
	add := func(raw string) {
		for _, tok := range titleBoostTokens(raw) {
			if len(out) >= 20 || seen[tok] {
				continue
			}

			seen[tok] = true
			out = append(out, tok)
		}
	}
	addPhrase := func(raw string) {
		phrase := composeKeywordPhrase(raw)
		if phrase == "" || len(out) >= 20 || seen[phrase] {
			return
		}

		seen[phrase] = true
		out = append(out, phrase)
	}

	add(in.Title)
	add(in.TopicPrompt)
	add(strings.ReplaceAll(in.EntityType, "_", " "))
	add(strings.ReplaceAll(in.ContentType, "_", " "))
	add(strings.ReplaceAll(in.GuideCategory, "_", " "))

	// High-signal extraction keys first — country/institution/title words are
	// what make an internal guide genuinely related rather than generically
	// migration-adjacent.
	priority := []string{
		fieldTitle, "course_title", "job_title", "profession_name", extractionFieldKeyName, "org_name",
		"institution", "university", "employer", extractionFieldKeyCountry, "destination_country",
		"host_country", "origin_country", "eligible_countries", "city", "region", "visa_type", "degree_level",
	}
	for _, key := range priority {
		field, ok := in.Extraction[key]
		if !ok || field.Value == nil {
			continue
		}

		for _, value := range extractionValueStrings(field.Value, 4) {
			if composeCountryExtractionKey(key) {
				if countryName := composeCountryDisplayName(value); countryName != "" {
					// ISO alpha-3 extraction values are precise identifiers but terrible
					// lexical relevance tokens — CAN matches the English modal "can"
					// and ARE matches the verb "are". Match the resolved display name
					// as a phrase instead.
					addPhrase(countryName)
					continue
				}
			}

			add(value)
		}
	}

	return out
}

// composeCountryExtractionKey identifies extraction keys whose scalar values
// carry ISO country codes rather than free text.
func composeCountryExtractionKey(key string) bool {
	return key == extractionFieldKeyCountry || strings.HasSuffix(key, "_country") || strings.HasSuffix(key, "_countries")
}

// composeCountryDisplayName resolves an ISO alpha-2/alpha-3 value (or a
// seeded alias through the intel store normalizer) to its English display
// name. x/text already ships CLDR names, so this avoids a second hand-maintained
// country directory solely for link relevance.
func composeCountryDisplayName(raw string) string {
	alpha2 := intelstores.CountryCodeAlpha2(strings.TrimSpace(raw))
	if alpha2 == "" {
		return ""
	}

	region, err := language.ParseRegion(alpha2)
	if err != nil {
		return ""
	}

	return display.English.Regions().Name(region)
}

// composeKeywordPhrase normalizes a multi-word place/institution name for
// exact phrase matching while retaining word boundaries.
func composeKeywordPhrase(raw string) string {
	parts := strings.FieldsFunc(strings.ToLower(raw), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})

	return strings.Join(parts, " ")
}

// extractionValueStrings flattens scalar/string-array extraction values for
// keyword selection. Nested objects intentionally contribute nothing.
func extractionValueStrings(v any, limit int) []string {
	var out []string

	switch t := v.(type) {
	case string:
		out = append(out, t)
	case []string:
		out = append(out, t...)
	case []any:
		for _, item := range t {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
	}

	if len(out) > limit {
		out = out[:limit]
	}

	return out
}

// ComposeResearchURL chooses the page the composition researcher should
// fetch for one record. Feed/listing sources remain the fallback, but a
// validated per-item extraction URL is the canonical evidence page for
// syndicated news/articles/events and yields a richer corpus than the feed.
func ComposeResearchURL(sourceURL string, ext extractor.Extraction) string {
	for _, key := range []string{extractionFieldKeyArticleURL, "url", "source_url"} {
		field, ok := ext[key]
		if !ok {
			continue
		}

		for _, raw := range extractionValueStrings(field.Value, 1) {
			parsed, err := url.Parse(strings.TrimSpace(raw))
			if err == nil && parsed.Host != "" && (parsed.Scheme == schemeHTTP || parsed.Scheme == schemeHTTPS) {
				return normalizeLink(parsed)
			}
		}
	}

	return strings.TrimSpace(sourceURL)
}

// composeEvidenceLinkCandidates constructs the validated external-link
// inventory. Source passages are strongest because the platform fetched
// them; extraction URLs are next; outbound links discovered on those pages
// are lower-confidence candidates. Everything is deduplicated by normalized
// URL and platform-self links are excluded.
func composeEvidenceLinkCandidates(in ComposeInput, bundle composeContextBundle) []externalLinkCandidate {
	var out []externalLinkCandidate

	add := func(rawURL, title string, score int) {
		candidate, ok := makeExternalLinkCandidate(rawURL, title, score)
		if ok {
			out = append(out, candidate)
		}
	}

	if in.SourceURL != "" {
		title := in.SourceName
		if title == "" {
			title = "Official source"
		}

		add(in.SourceURL, title, 220)
	}

	for i, passage := range bundle.Passages {
		add(passage.URL, linkLabelFromURL(passage.URL), 190-i)
	}

	keys := make([]string, 0, len(in.Extraction))
	for key := range in.Extraction {
		keys = append(keys, key)
	}

	sort.Strings(keys)

	for _, key := range keys {
		if !strings.Contains(key, "url") && !strings.Contains(key, "link") && !strings.Contains(key, "website") {
			continue
		}

		for _, raw := range extractionValueStrings(in.Extraction[key].Value, 3) {
			add(raw, linkLabelFromURL(raw), 175)
		}
	}

	out = mergeExternalLinkCandidates(out, bundle.ExternalLinks, 10)

	filtered := out[:0]
	for _, candidate := range out {
		if !isPlatformHost(candidate.Host) {
			filtered = append(filtered, candidate)
		}
	}

	return filtered
}

// makeExternalLinkCandidate validates and normalizes one external URL.
func makeExternalLinkCandidate(rawURL, title string, score int) (externalLinkCandidate, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != schemeHTTP && parsed.Scheme != schemeHTTPS) {
		return externalLinkCandidate{}, false
	}

	normalized := normalizeLink(parsed)
	host := strings.ToLower(parsed.Hostname())

	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		title = linkLabelFromURL(normalized)
	}

	return externalLinkCandidate{URL: normalized, Title: title, Host: host, Score: score}, true
}

// linkLabelFromURL produces a compact human label without consulting the
// network: host plus the final meaningful path segment.
func linkLabelFromURL(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Hostname() == "" {
		return rawURL
	}

	label := parsed.Hostname()

	parts := strings.FieldsFunc(parsed.Path, func(r rune) bool { return r == '/' })
	if len(parts) > 0 {
		last := strings.ReplaceAll(parts[len(parts)-1], "-", " ")
		last = strings.ReplaceAll(last, "_", " ")

		last = strings.Join(strings.Fields(last), " ")
		if last != "" && !strings.Contains(last, ".") {
			label += " — " + last
		}
	}

	return label
}

// isPlatformHost keeps japa.to URLs out of the external inventory — those
// belong to the internal-link path and must not satisfy external-link coverage.
func isPlatformHost(host string) bool {
	host = strings.ToLower(host)
	return host == "japa.to" || strings.HasSuffix(host, ".japa.to")
}

// finishComposition applies deterministic quality completion after the body
// has passed the substance gate. Link repair runs before image insertion so
// stock-photo credit links can never satisfy the evidence-link requirement.
func (c *GuideComposer) finishComposition(ctx context.Context, in ComposeInput, result ComposeResult, internal []InternalLink, external []externalLinkCandidate) ComposeResult {
	result.Body = stripComposeEmbeddedImages(result.Body)
	result.Body = enforceComposeLinkInventory(result.Body, internal, external)
	result.Body = repairComposeLinks(result.Body, internal, external)
	result = c.attachComposeImages(ctx, in, result, external)
	result.MetaTitle, result.MetaDescription = deriveComposeMeta(in.Title, result.Body)

	return result
}

// Extraction field keys probed by the composition quality passes. Centralized
// because the same key names decide which facts become lexical relevance
// tokens and which URLs become research targets.
const (
	extractionFieldKeyCountry    = "country"
	extractionFieldKeyName       = "name"
	extractionFieldKeyArticleURL = "article_url"
)

var markdownLinkTargetPattern = regexp.MustCompile(`\[[^\]\n]+\]\(([^)\s]+)`)

// canonicalLinkKey normalizes relative and absolute link targets for coverage
// comparison. Root trailing slashes, fragments, and duplicate trailing slashes
// never create false misses.
func canonicalLinkKey(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "/") {
		return strings.TrimRight(raw, "/")
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return strings.TrimRight(raw, "/")
	}

	return strings.TrimRight(normalizeLink(parsed), "/")
}

var (
	markdownImagePattern = regexp.MustCompile(`!\[[^\]\n]*\]\([^)]*\)`)
	htmlImgTagPattern    = regexp.MustCompile(`(?is)<img\b[^>]*>`)
)

// stripComposeEmbeddedImages removes model-supplied embedded imagery before
// link validation. Source-page hotlinks are rights-unsafe and model-selected
// media URLs are unverifiable; licensed platform-imported stock imagery is
// inserted deterministically after this pass.
func stripComposeEmbeddedImages(body string) string {
	body = markdownImagePattern.ReplaceAllString(body, "")
	return htmlImgTagPattern.ReplaceAllString(body, "")
}

var (
	markdownFullTargetLinkPattern = regexp.MustCompile(`\[([^\]\n]+)\]\(([^)\s]+)(?:\s+[^)]*)?\)`)
	htmlAnchorLinkPattern         = regexp.MustCompile(`(?is)<a\b[^>]*\bhref=["']([^"']+)["'][^>]*>(.*?)</a>`)
	htmlURLAttrPattern            = regexp.MustCompile(`(?is)\b(?:href|src)=["']([^"']+)["']`)
	bareHTTPURLPattern            = regexp.MustCompile(`(?i)https?://[^\s<>"')\]]+`)
)

// enforceComposeLinkInventory removes hyperlinks the platform cannot validate
// while preserving their anchor text as plain prose. The model is instructed
// not to invent URLs, but instructions are not a security/truth boundary —
// deterministic validation is. Only supplied canonical internal candidates,
// validated external evidence targets, and same-document fragments survive.
// Image attribution links are inserted after this pass and are therefore not
// affected.
func enforceComposeLinkInventory(body string, internal []InternalLink, external []externalLinkCandidate) string {
	internalValid := make(map[string]bool, len(internal))
	for _, candidate := range internal {
		internalValid[canonicalLinkKey(candidate.URL)] = true
	}

	externalValid := make(map[string]bool, len(external))
	for _, candidate := range external {
		externalValid[canonicalLinkKey(candidate.URL)] = true
	}

	body = markdownFullTargetLinkPattern.ReplaceAllStringFunc(body, func(match string) string {
		parts := markdownFullTargetLinkPattern.FindStringSubmatch(match)
		if len(parts) < 3 {
			return match
		}

		if composeLinkTargetAllowed(strings.TrimSpace(parts[2]), internalValid, externalValid) {
			return match
		}

		return parts[1]
	})

	body = htmlAnchorLinkPattern.ReplaceAllStringFunc(body, func(match string) string {
		parts := htmlAnchorLinkPattern.FindStringSubmatch(match)
		if len(parts) < 3 {
			return match
		}

		if composeLinkTargetAllowed(strings.TrimSpace(parts[1]), internalValid, externalValid) {
			return match
		}

		return parts[2]
	})

	return enforceBareComposeLinkInventory(body, internalValid, externalValid)
}

// enforceBareComposeLinkInventory removes bare http(s) URLs that would
// otherwise become clickable through goldmark linkify after validation.
// Targets inside markdown links and HTML attributes are masked so the primary
// markdown/HTML pass remains responsible for those positions.
func enforceBareComposeLinkInventory(body string, internalValid, externalValid map[string]bool) string {
	masked := composeLinkTargetMask(body)

	matches := bareHTTPURLPattern.FindAllStringIndex(body, -1)
	if len(matches) == 0 {
		return body
	}

	var out strings.Builder
	out.Grow(len(body))

	last := 0

	for _, loc := range matches {
		start, end := loc[0], loc[1]
		if start < last {
			continue
		}

		out.WriteString(body[last:start])
		out.WriteString(validatedBareLinkText(body[start:end], start < len(masked) && masked[start], internalValid, externalValid))
		last = end
	}

	out.WriteString(body[last:])

	return out.String()
}

func composeLinkTargetMask(body string) []bool {
	masked := make([]bool, len(body))
	mark := func(start, end int) {
		if start < 0 || end > len(masked) {
			return
		}

		for i := start; i < end; i++ {
			masked[i] = true
		}
	}

	for _, idx := range markdownFullTargetLinkPattern.FindAllStringSubmatchIndex(body, -1) {
		if len(idx) >= 6 {
			mark(idx[4], idx[5])
		}
	}

	for _, idx := range htmlURLAttrPattern.FindAllStringSubmatchIndex(body, -1) {
		if len(idx) >= 4 {
			mark(idx[2], idx[3])
		}
	}

	return masked
}

func validatedBareLinkText(raw string, masked bool, internalValid, externalValid map[string]bool) string {
	if masked {
		return raw
	}

	trimmed := strings.TrimRight(raw, ".,;:!?")

	trailing := raw[len(trimmed):]
	if composeLinkTargetAllowed(trimmed, internalValid, externalValid) {
		return raw
	}

	return trailing
}

// composeLinkTargetAllowed is the shared markdown/HTML whitelist decision.
func composeLinkTargetAllowed(target string, internalValid, externalValid map[string]bool) bool {
	if strings.HasPrefix(target, "#") {
		return true
	}

	if strings.HasPrefix(target, "/") {
		return internalValid[canonicalLinkKey(target)]
	}

	parsed, err := url.Parse(target)
	if err != nil || parsed.Host == "" {
		return false
	}

	if isPlatformHost(parsed.Hostname()) {
		return internalValid[canonicalLinkKey(parsed.EscapedPath())] || internalValid[canonicalLinkKey(parsed.Path)]
	}

	return externalValid[canonicalLinkKey(target)]
}

// repairComposeLinks verifies coverage against the supplied candidate
// inventories and appends compact fallback sections when the writing turn
// omitted required links. Only validated candidates are used.
func repairComposeLinks(body string, internal []InternalLink, external []externalLinkCandidate) string {
	usedInternal, usedExternal := collectComposeLinkUsage(body)
	matchedInternal := countUsedInternalLinks(internal, usedInternal)
	matchedExternal := countUsedExternalLinks(external, usedExternal)
	needInternal := minInt(2, len(internal)) - matchedInternal

	needExternal := minInt(2, len(external)) - matchedExternal
	if needInternal <= 0 && needExternal <= 0 {
		return body
	}

	insert := buildComposeLinkRepair(internal, external, usedInternal, usedExternal, needInternal, needExternal)
	if strings.TrimSpace(insert) == "" {
		return body
	}

	// FAQ accordions conventionally close the article; resource links belong
	// before them rather than inside or after the interactive block.
	if idx := strings.Index(body, `<div data-type="faq"`); idx >= 0 {
		return strings.TrimRight(body[:idx], "\n") + insert + "\n\n" + body[idx:]
	}

	return strings.TrimRight(body, "\n") + insert + "\n"
}

func collectComposeLinkUsage(body string) (map[string]bool, map[string]bool) {
	usedInternal := map[string]bool{}
	usedExternal := map[string]bool{}

	recordLink := func(target string) {
		recordComposeLinkUsage(strings.TrimSpace(target), usedInternal, usedExternal)
	}

	for _, match := range markdownLinkTargetPattern.FindAllStringSubmatch(body, -1) {
		if len(match) >= 2 {
			recordLink(match[1])
		}
	}

	for _, match := range htmlAnchorLinkPattern.FindAllStringSubmatch(body, -1) {
		if len(match) >= 2 {
			recordLink(match[1])
		}
	}

	// Bare validated URLs are links too once goldmark linkify renders the
	// body; counting them prevents needless fallback-section duplication.
	for _, loc := range bareHTTPURLPattern.FindAllStringIndex(body, -1) {
		recordLink(strings.TrimRight(body[loc[0]:loc[1]], ".,;:!?"))
	}

	return usedInternal, usedExternal
}

func recordComposeLinkUsage(target string, usedInternal, usedExternal map[string]bool) {
	if strings.HasPrefix(target, "/") {
		usedInternal[canonicalLinkKey(target)] = true
		return
	}

	parsed, err := url.Parse(target)
	if err != nil || parsed.Host == "" {
		return
	}

	if isPlatformHost(parsed.Hostname()) {
		usedInternal[canonicalLinkKey(parsed.Path)] = true
		return
	}

	usedExternal[canonicalLinkKey(target)] = true
}

func countUsedInternalLinks(candidates []InternalLink, used map[string]bool) int {
	count := 0

	for _, candidate := range candidates {
		if used[canonicalLinkKey(candidate.URL)] {
			count++
		}
	}

	return count
}

func countUsedExternalLinks(candidates []externalLinkCandidate, used map[string]bool) int {
	count := 0

	for _, candidate := range candidates {
		if used[canonicalLinkKey(candidate.URL)] {
			count++
		}
	}

	return count
}

func buildComposeLinkRepair(internal []InternalLink, external []externalLinkCandidate, usedInternal, usedExternal map[string]bool, needInternal, needExternal int) string {
	var addition strings.Builder
	if needInternal > 0 {
		addition.WriteString("\n\n## Related reading\n\n")
		appendInternalRepairLinks(&addition, internal, usedInternal, needInternal)
	}

	if needExternal > 0 {
		addition.WriteString("\n\n## Official and external resources\n\n")
		appendExternalRepairLinks(&addition, external, usedExternal, needExternal)
	}

	return addition.String()
}

func appendInternalRepairLinks(addition *strings.Builder, candidates []InternalLink, used map[string]bool, needed int) {
	for _, candidate := range candidates {
		if needed == 0 {
			return
		}

		key := canonicalLinkKey(candidate.URL)
		if used[key] {
			continue
		}

		label := fallbackLabel(candidate.Title, "Related guide")
		fmt.Fprintf(addition, "- [%s](%s)\n", markdownLinkText(label), candidate.URL)

		used[key] = true
		needed--
	}
}

func appendExternalRepairLinks(addition *strings.Builder, candidates []externalLinkCandidate, used map[string]bool, needed int) {
	for _, candidate := range candidates {
		if needed == 0 {
			return
		}

		key := canonicalLinkKey(candidate.URL)
		if used[key] {
			continue
		}

		label := fallbackLabel(candidate.Title, "Official resource")
		fmt.Fprintf(addition, "- [%s](%s)\n", markdownLinkText(label), candidate.URL)

		used[key] = true
		needed--
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}

	return b
}

func fallbackLabel(label, fallback string) string {
	label = strings.TrimSpace(label)
	if label == "" {
		return fallback
	}

	return label
}

func markdownLinkText(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "[", "\\["), "]", "\\]")
}

// composeImageryQuery distills the article title into the terse subject
// phrasing visual search and generation prompts reward. Years carry
// research freshness signal but are pure noise for stock imagery, whose
// tags are not time-indexed — and carry no editorial meaning for
// generation either.
func composeImageryQuery(in ComposeInput) string {
	query := stripYearTokens(distillSearchQuery(in.Title, composeImageQueryTerms))
	if query == "" {
		query = strings.TrimSpace(strings.ReplaceAll(in.EntityType, "_", " "))
	}

	return query
}

// composeImageryInventory assembles the screenshot leg's subject inventory:
// the authoritative-page set the article is grounded in — the research
// seed plus the validated external candidates. The leg never invents URLs;
// an empty inventory simply yields no captures (spec 2026-12-31 §8.2).
func composeImageryInventory(in ComposeInput, external []externalLinkCandidate) []ComposeSourcePage {
	inventory := make([]ComposeSourcePage, 0, len(external)+1)
	if strings.TrimSpace(in.SourceURL) != "" {
		inventory = append(inventory, ComposeSourcePage{URL: in.SourceURL, Title: in.SourceName})
	}

	for _, cand := range external {
		inventory = append(inventory, ComposeSourcePage{URL: cand.URL, Title: cand.Title})
	}

	return inventory
}

// attachComposeImages imports/selects licensed imagery and attaches it to the
// result. The first asset is the feature image; a second is inserted inline
// only for substantive articles that do not already contain an image.
func (c *GuideComposer) attachComposeImages(ctx context.Context, in ComposeInput, result ComposeResult, external []externalLinkCandidate) ComposeResult {
	if c == nil || c.images == nil {
		return result
	}

	count := 1
	if composeWordCount(result.Body) >= 650 {
		count = 2
	}

	assets, err := c.images.ComposeImages(ctx, ComposeImageRequest{
		Query:       composeImageryQuery(in),
		EntityType:  in.EntityType,
		Title:       in.Title,
		Count:       count,
		SourcePages: citationRankedImageryPages(result.Body, composeImageryInventory(in, external)),
	})
	if err != nil {
		slog.Warn("composer: image enrichment failed — continuing without images", "entity_type", in.EntityType, "error", err)
		return result
	}

	valid := make([]ComposeImage, 0, len(assets))

	seen := map[string]bool{}
	for _, asset := range assets {
		if asset.URL == "" || seen[asset.URL] {
			continue
		}

		seen[asset.URL] = true
		valid = append(valid, asset)
	}

	if len(valid) == 0 {
		return result
	}

	if len(valid) > 2 {
		valid = valid[:2]
	}

	result.Images = valid
	result.FeaturedImageID = valid[0].MediaID

	if len(valid) > 1 && composeWordCount(result.Body) >= 650 && !composeBodyHasImage(result.Body) {
		result.Body = insertInlineComposeImage(result.Body, valid[1])
	}

	return result
}

func composeWordCount(body string) int {
	// Count reader-visible prose, not markdown syntax/HTML tags. The SEO gate
	// is about substance; FAQ markup and heading markers must not masquerade
	// as useful words.
	return len(strings.Fields(content.SanitizeText(content.RenderBodyHTML(body))))
}

func composeBodyHasImage(body string) bool {
	return strings.Contains(body, "![") || strings.Contains(strings.ToLower(body), "<img")
}

// composeScreenshotCredit renders editorial capture attribution (spec
// 2026-12-31 §3.1): the source page host, linked for verifiability, plus
// the capture month as the freshness signal readers need to judge a
// portal capture's currency. The credit keys off the FINAL capture URL
// (spec §8.3) — the page actually captured after redirects — falling
// back to the cited source page when the capture predates the field.
func composeScreenshotCredit(image ComposeImage) string {
	creditURL := image.FinalURL
	if creditURL == "" {
		creditURL = image.SourcePageURL
	}

	host := composeSourcePageHost(creditURL)
	if host == "" {
		return ""
	}

	var credit strings.Builder
	if creditURL != "" {
		fmt.Fprintf(&credit, "*Screenshot: [%s](%s)", markdownLinkText(host), strings.ReplaceAll(creditURL, ")", "%29"))
	} else {
		fmt.Fprintf(&credit, "*Screenshot: %s", host)
	}

	if !image.CapturedAt.IsZero() {
		fmt.Fprintf(&credit, " — captured %s", image.CapturedAt.Format("January 2006"))
	}

	credit.WriteString(".*")

	return credit.String()
}

func composeImageCredit(image ComposeImage) string {
	// Screenshot imagery carries editorial capture attribution instead of
	// photographer credit (spec 2026-12-31 §3.1): the source page host,
	// linked for verifiability, plus the capture month as the freshness
	// signal readers need to judge a portal capture's currency.
	if image.Kind == ComposeImageKindScreenshot {
		return composeScreenshotCredit(image)
	}

	if image.Photographer == "" {
		return ""
	}

	var credit strings.Builder
	if image.PhotographerURL != "" {
		fmt.Fprintf(&credit, "*Photo by [%s](%s)", markdownLinkText(image.Photographer), strings.ReplaceAll(image.PhotographerURL, ")", "%29"))
	} else {
		fmt.Fprintf(&credit, "*Photo by %s", image.Photographer)
	}

	if image.Provider != "" {
		credit.WriteString(composeImageProviderCredit(image))
	}

	credit.WriteString(".*")

	return credit.String()
}

func composeImageProviderCredit(image ComposeImage) string {
	if image.ProviderURL != "" {
		return fmt.Sprintf(" via [%s](%s)", markdownLinkText(image.Provider), strings.ReplaceAll(image.ProviderURL, ")", "%29"))
	}

	return " via " + image.Provider
}

// insertInlineComposeImage inserts the image near the middle of the article,
// before a later H2 so it does not interrupt the opening key-facts block.
func insertInlineComposeImage(body string, image ComposeImage) string {
	alt := fallbackLabel(image.Alt, "Editorial image")
	alt = strings.ReplaceAll(alt, "[", "")
	alt = strings.ReplaceAll(alt, "]", "")
	imageURL := strings.ReplaceAll(image.URL, ")", "%29")

	credit := composeImageCredit(image)

	block := "\n\n![" + alt + "](" + imageURL + ")\n"
	if credit != "" {
		block += credit + "\n"
	}

	block += "\n"

	// Citation-anchored placement (spec 2026-12-31 §8.3): a screenshot
	// belongs immediately after the paragraph that first links its source
	// page — the reader sees the capture exactly where the prose tells
	// them to go look at the thing. Pages without a citation anchor fall
	// through to the section-position heuristic.
	if image.SourcePageURL != "" {
		if anchor := composeCitationAnchorPosition(body, image.SourcePageURL); anchor >= 0 {
			end := strings.Index(body[anchor:], "\n\n")
			if end >= 0 {
				insertAt := anchor + end
				return strings.TrimRight(body[:insertAt], "\n") + block + strings.TrimLeft(body[insertAt:], "\n")
			}
		}
	}

	positions := []int{}

	searchFrom := 0
	for {
		idx := strings.Index(body[searchFrom:], "\n## ")
		if idx < 0 {
			break
		}

		positions = append(positions, searchFrom+idx+1)
		searchFrom += idx + 4
	}

	insertAt := -1
	if len(positions) >= 3 {
		insertAt = positions[2]
	} else if len(positions) >= 2 {
		insertAt = positions[len(positions)-1]
	}

	if insertAt > 0 && insertAt < len(body) {
		return strings.TrimRight(body[:insertAt], "\n") + block + strings.TrimLeft(body[insertAt:], "\n")
	}

	if idx := strings.Index(body, `<div data-type="faq"`); idx > 0 {
		return strings.TrimRight(body[:idx], "\n") + block + body[idx:]
	}

	return strings.TrimRight(body, "\n") + block
}

var (
	markdownFullLinkPattern = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	htmlTagPattern          = regexp.MustCompile(`<[^>]+>`)
)

// deriveComposeMeta produces concise SEO metadata deterministically from the
// final article. It deliberately uses the article text rather than asking the
// model for extra output channels — fewer channels, fewer contract failures.
func deriveComposeMeta(title, body string) (metaTitle, metaDescription string) {
	metaTitle = strings.TrimSpace(title)
	if metaTitle == "" {
		metaTitle = firstMarkdownHeading(body)
	}

	if metaTitle == "" {
		metaTitle = "JapaConnect guide"
	}

	metaTitle = truncateAtWord(metaTitle, 60)

	description := ""

	for _, block := range strings.Split(body, "\n\n") {
		trimmed := strings.TrimSpace(block)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "|") ||
			strings.HasPrefix(trimmed, "-") || strings.HasPrefix(trimmed, "1.") || strings.HasPrefix(trimmed, "!") ||
			strings.HasPrefix(trimmed, "<div") || strings.HasPrefix(trimmed, "<details") {
			continue
		}

		description = trimmed

		break
	}

	if description == "" {
		description = metaTitle
	}

	description = markdownFullLinkPattern.ReplaceAllString(description, "$1")
	description = htmlTagPattern.ReplaceAllString(description, " ")
	description = strings.NewReplacer("**", "", "__", "", "*", "", "`", "", "#", "").Replace(description)
	description = strings.Join(strings.Fields(description), " ")
	metaDescription = truncateAtWord(description, 155)

	return metaTitle, metaDescription
}

func firstMarkdownHeading(body string) string {
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			return strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
		}
	}

	return ""
}

func truncateAtWord(s string, maxRunes int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= maxRunes {
		return string(runes)
	}

	cut := string(runes[:maxRunes])
	if idx := strings.LastIndex(cut, " "); idx > maxRunes/2 {
		cut = cut[:idx]
	}

	return strings.TrimRight(cut, " ,;:-") + "…"
}

// ---------------------------------------------------------------------------
// Screenshot imagery helpers (spec 2026-12-31-content-imagery §8)
// ---------------------------------------------------------------------------

var htmlHrefTargetPattern = regexp.MustCompile(`(?i)href="([^"]+)"`)

// citationRankedImageryPages orders the authoritative-page inventory for
// screenshot capture: pages the final body actually cites come first in
// citation order, followed by uncited inventory in research rank order.
// Capture effort goes to the pages readers are actually sent to.
func citationRankedImageryPages(body string, inventory []ComposeSourcePage) []ComposeSourcePage {
	if len(inventory) == 0 {
		return nil
	}

	canonical := map[string]ComposeSourcePage{}
	orderedKeys := make([]string, 0, len(inventory))

	for _, page := range inventory {
		page.URL = strings.TrimSpace(page.URL)
		if page.URL == "" {
			continue
		}

		key := canonicalLinkKey(page.URL)
		if key == "" {
			continue
		}

		if _, dup := canonical[key]; dup {
			continue
		}

		canonical[key] = page
		orderedKeys = append(orderedKeys, key)
	}

	cited := map[string]bool{}
	out := make([]ComposeSourcePage, 0, len(orderedKeys))

	emitCited := func(target string) {
		page, ok := canonical[canonicalLinkKey(target)]
		if !ok || cited[page.URL] {
			return
		}

		cited[page.URL] = true
		out = append(out, page)
	}

	for _, m := range markdownLinkTargetPattern.FindAllStringSubmatch(body, -1) {
		emitCited(m[1])
	}

	for _, m := range htmlHrefTargetPattern.FindAllStringSubmatch(body, -1) {
		emitCited(m[1])
	}

	for _, key := range orderedKeys {
		if page := canonical[key]; !cited[page.URL] {
			out = append(out, page)
		}
	}

	return out
}

// composeCitationAnchorPosition locates the first link in the body whose
// target canonicalizes to the given source page — the insertion anchor for
// that page's screenshot. Returns -1 when the page is never linked.
func composeCitationAnchorPosition(body, sourcePageURL string) int {
	want := canonicalLinkKey(sourcePageURL)
	if want == "" {
		return -1
	}

	for _, m := range markdownLinkTargetPattern.FindAllStringSubmatchIndex(body, -1) {
		if canonicalLinkKey(body[m[2]:m[3]]) == want {
			return m[0]
		}
	}

	for _, m := range htmlHrefTargetPattern.FindAllStringSubmatchIndex(body, -1) {
		if canonicalLinkKey(body[m[2]:m[3]]) == want {
			return m[0]
		}
	}

	return -1
}

// composeSourcePageHost derives the display host for screenshot credit
// lines — www-prefix stripped so "canada.ca" reads cleanly.
func composeSourcePageHost(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u == nil {
		return ""
	}

	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}
