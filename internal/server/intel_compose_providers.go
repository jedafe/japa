package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/sync/singleflight"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/promoter"
	intelstores "github.com/jedafe/japa/internal/intelligence/stores"
	"github.com/jedafe/japa/internal/media"
	"github.com/jedafe/japa/internal/personas"
	"github.com/jedafe/japa/internal/rag"
	"github.com/jedafe/japa/internal/stock"
)

// intelComposeInternalLinkProvider ranks published content as internal-link
// inventory for machine composition. The SQL query intentionally returns a
// bounded recent corpus only; relevance belongs here because the scoring rules
// are editorial logic rather than relational filtering.
type intelComposeInternalLinkProvider struct {
	queries *gen.Queries

	mu          sync.Mutex
	cacheRows   []gen.ListInternalLinkCandidatesRow
	cacheUntil  time.Time
	cacheLoaded bool
	loadGroup   singleflight.Group
}

const (
	intelLinkCorpusLimit = 800
	intelLinkCorpusTTL   = 5 * time.Minute
	intelLinkExcerptMax  = 180
)

func (p *intelComposeInternalLinkProvider) InternalLinks(ctx context.Context, input promoter.InternalLinkRequest) ([]promoter.InternalLink, error) {
	rows, err := p.corpus(ctx)
	if err != nil {
		return nil, err
	}

	type scored struct {
		row   gen.ListInternalLinkCandidatesRow
		score int
	}

	keywords := normalizeLinkKeywords(input.Keywords)
	scoredRows := make([]scored, 0, len(rows))

	for _, row := range rows {
		if input.ExcludeSlug != "" && strings.EqualFold(strings.TrimSpace(row.Slug), strings.TrimSpace(input.ExcludeSlug)) {
			continue
		}

		score := scoreInternalLinkCandidate(row, keywords, input.EntityType, input.GuideCategory)
		if score <= 0 {
			continue
		}

		scoredRows = append(scoredRows, scored{row: row, score: score})
	}

	// corpus() already returns newest first; stable sorting preserves recency
	// as the tie-breaker without an additional timestamp comparison.
	sort.SliceStable(scoredRows, func(i, j int) bool { return scoredRows[i].score > scoredRows[j].score })

	limit := input.Limit
	if limit <= 0 {
		limit = 6
	}

	if limit > len(scoredRows) {
		limit = len(scoredRows)
	}

	links := make([]promoter.InternalLink, 0, limit)
	for _, item := range scoredRows[:limit] {
		excerpt := strings.TrimSpace(item.row.MetaDescription)
		if excerpt == "" {
			excerpt = strings.TrimSpace(rag.ExtractPlainText(item.row.Excerpt))
		}

		excerpt = truncateRunes(excerpt, intelLinkExcerptMax)

		links = append(links, promoter.InternalLink{
			Title:       strings.TrimSpace(item.row.Title),
			URL:         canonicalContentRoute(item.row.ContentType, item.row.Slug),
			ContentType: item.row.ContentType,
			Excerpt:     excerpt,
		})
	}

	return links, nil
}

func (p *intelComposeInternalLinkProvider) corpus(ctx context.Context) ([]gen.ListInternalLinkCandidatesRow, error) {
	now := time.Now()

	p.mu.Lock()
	if p.cacheLoaded && now.Before(p.cacheUntil) {
		rows := append([]gen.ListInternalLinkCandidatesRow(nil), p.cacheRows...)
		p.mu.Unlock()

		return rows, nil
	}
	p.mu.Unlock()

	// Expired-cache misses singleflight: concurrent compositions share one
	// corpus reload instead of stampeding the same bounded query. The key is
	// fixed — there is exactly one corpus. The flight only populates the
	// cache; every caller still reads out through the copy path below, so
	// no caller ever shares backing arrays with the cache or each other.
	_, err, _ := p.loadGroup.Do("corpus", func() (any, error) {
		rows, qerr := p.queries.ListInternalLinkCandidates(ctx, intelLinkCorpusLimit)
		if qerr != nil {
			return nil, fmt.Errorf("list internal-link candidates: %w", qerr)
		}

		p.mu.Lock()

		p.cacheRows = append([]gen.ListInternalLinkCandidatesRow(nil), rows...)
		p.cacheUntil = time.Now().Add(intelLinkCorpusTTL)
		p.cacheLoaded = true
		p.mu.Unlock()

		return nil, nil
	})
	if err != nil {
		return nil, err
	}

	p.mu.Lock()
	rows := append([]gen.ListInternalLinkCandidatesRow(nil), p.cacheRows...)
	p.mu.Unlock()

	return rows, nil
}

func normalizeLinkKeywords(values []string) []string {
	seen := make(map[string]bool, len(values))

	out := make([]string, 0, len(values))
	for _, value := range values {
		value = normalizeKeywordPhrase(value)
		if len([]rune(value)) < 3 || seen[value] || genericInternalLinkKeyword(value) {
			continue
		}

		seen[value] = true
		out = append(out, value)
	}

	return out
}

// genericInternalLinkKeyword filters terms that match almost every migration
// article. Relevance must come from the specific offer, place, institution, or
// audience — otherwise the composer weaves nominally present but editorially
// useless links.
func genericInternalLinkKeyword(keyword string) bool {
	switch keyword {
	case schemas.EntityTypeScholarship, "scholarships", "fellowship", "grant", "grants", "program", "programme",
		"visa", schemas.EntityTypeJob, "jobs", content.TypeGuide, "guides", "student", "students", "international",
		"the", "and", "for", "with", "from", "into", "how", "what", "when", "where", "why",
		"can", "could", "are", "was", "were", "you", "your", "yours", "their", "theirs", "this", "that":
		return true
	default:
		return false
	}
}

func normalizeKeywordPhrase(value string) string {
	parts := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(value)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})

	return strings.Join(parts, " ")
}

func keywordSearchText(value string) string {
	return " " + normalizeKeywordPhrase(value) + " "
}

func containsKeyword(haystack, keyword string) bool {
	if keyword == "" {
		return false
	}

	return strings.Contains(haystack, " "+keyword+" ")
}

func scoreInternalLinkCandidate(row gen.ListInternalLinkCandidatesRow, keywords []string, entityType, guideCategory string) int {
	title := keywordSearchText(row.Title)
	meta := keywordSearchText(row.MetaDescription)
	excerpt := keywordSearchText(rag.ExtractPlainText(row.Excerpt))

	keywordScore := 0

	for _, keyword := range keywords {
		switch {
		case containsKeyword(title, keyword):
			keywordScore += 12
		case containsKeyword(meta, keyword):
			keywordScore += 5
		case containsKeyword(excerpt, keyword):
			keywordScore += 3
		}
	}

	categoryMatch := guideCategory != "" && row.GuideCategory != nil && strings.EqualFold(*row.GuideCategory, guideCategory)
	if keywordScore == 0 && !categoryMatch {
		return 0
	}

	score := keywordScore
	if categoryMatch {
		score += 8
	}
	// A same-family target is usually a better reader continuation, but this
	// is only a tie-breaking boost — it never makes an otherwise irrelevant
	// page eligible on its own.
	if strings.EqualFold(row.ContentType, entityType) || (entityType != "" && strings.EqualFold(row.ContentType, content.TypeGuide)) {
		score += 2
	}

	return score
}

// canonicalContentRoutePrefixes mirrors the public route-family contract in
// apps/main/src/lib/utils/contentLink.ts. Composition must never invent these
// URLs — this is the single backend mapping used for validated candidates.
var canonicalContentRoutePrefixes = map[string]string{
	content.TypeBlogPost:       "/blog",
	content.TypeGuide:          "/guide",
	content.TypeDiscussion:     "/thread",
	content.TypeForumThread:    "/thread",
	content.TypeComparison:     "/comparisons",
	content.TypeStory:          "/story",
	content.TypeAchievement:    "/achievements",
	content.TypePage:           "/pages",
	content.TypeJobListing:     "/jobs",
	content.TypeServiceListing: "/services",
	content.TypeVideo:          "/video",
	content.TypeList:           "/list",
	content.TypeNews:           "/news",
	content.TypeReview:         "/review",
}

func canonicalContentRoute(contentType, slug string) string {
	prefix, ok := canonicalContentRoutePrefixes[strings.TrimSpace(contentType)]
	if !ok {
		prefix = "/content"
	}

	return prefix + "/" + url.PathEscape(strings.TrimSpace(slug))
}

// intelComposeStockImageProvider turns the composition image request into
// imported media rows. Importing at composition time keeps the published body
// independent of hot-linked provider URLs and records attribution metadata in
// the media library.
type intelComposeStockImageProvider struct {
	stock      *stock.Service
	media      *media.Service
	uploaderID pgtype.UUID
}

func (p *intelComposeStockImageProvider) ComposeImages(ctx context.Context, req promoter.ComposeImageRequest) ([]promoter.ComposeImage, error) {
	if p == nil || p.stock == nil || p.media == nil || !p.uploaderID.Valid {
		return nil, nil
	}

	limit := composeImageLimit(req.Count)
	queries := composeStockQueries(req, limit+2)
	used := map[string]bool{}
	images := make([]promoter.ComposeImage, 0, limit)

	for _, query := range queries {
		if len(images) >= limit {
			break
		}

		image, ok := p.importComposeStockImage(ctx, query, req.Title, req.Query, used)
		if ok {
			images = append(images, image)
		}
	}

	return images, nil
}

func composeImageLimit(count int) int {
	if count <= 0 {
		return 1
	}

	if count > 2 {
		return 2 // the composer consumes at most feature + one inline image
	}

	return count
}

func (p *intelComposeStockImageProvider) importComposeStockImage(ctx context.Context, query, title, scoreTerms string, used map[string]bool) (promoter.ComposeImage, bool) {
	result, err := p.stock.Search(ctx, query, "", 1, 6)
	if err != nil {
		slog.Warn("intel composition: stock image search failed", "query", query, "error", err)
		return promoter.ComposeImage{}, false
	}

	if result == nil || len(result.Photos) == 0 {
		return promoter.ComposeImage{}, false
	}

	photo, ok := selectComposeStockPhoto(result.Photos, used, title+query, scoreTerms)
	if !ok {
		return promoter.ComposeImage{}, false
	}

	mediaID, err := p.stock.ImportPhoto(ctx, p.uploaderID, photo.Provider, photo.ID)
	if err != nil {
		slog.Warn("intel composition: stock image import failed", "provider", photo.Provider, "photo", photo.ID, "error", err)
		return promoter.ComposeImage{}, false
	}

	used[photo.Provider+":"+photo.ID] = true

	row, err := p.media.GetMediaWriter(ctx, mediaID)
	if err != nil {
		slog.Warn("intel composition: imported image lookup failed", "media_id", uuid.UUID(mediaID.Bytes).String(), "error", err)
		return promoter.ComposeImage{}, false
	}

	// Body persistence needs the stable serving URL, not an imgproxy
	// signature — media.MediaURL is explicitly a serialization-time URL and
	// must never be cached in contents.body. syncCreateMediaRefs recognizes
	// /media/serve/ references and keeps media linkage/fields consistent.
	imageURL := media.ServeURL(row.StorageBucket, row.StoragePath)
	if imageURL == "" {
		return promoter.ComposeImage{}, false
	}

	return promoter.ComposeImage{
		MediaID:         mediaID,
		URL:             imageURL,
		Alt:             composeStockAlt(photo, query, title),
		Photographer:    strings.TrimSpace(photo.Photographer),
		PhotographerURL: strings.TrimSpace(photo.PhotographerURL),
		Provider:        strings.TrimSpace(photo.Provider),
		ProviderURL:     composeStockProviderURL(photo),
	}, true
}

func composeStockQueries(req promoter.ComposeImageRequest, limit int) []string {
	queries := make([]string, 0, limit)
	seen := map[string]bool{}
	add := func(query string) {
		query = strings.Join(strings.Fields(strings.TrimSpace(query)), " ")
		if query == "" || seen[strings.ToLower(query)] || len(queries) >= limit {
			return
		}

		seen[strings.ToLower(query)] = true
		queries = append(queries, query)
	}

	add(req.Query)

	// Stock indexes AND-match strictly — beyond two or three significant
	// terms hit rates collapse (observed live: every ≥3-term variant of a
	// toronto-winter query returned zero while 2-term variants hit). Cascade
	// through progressive truncation so specificity is attempted before the
	// broader subject is reached for.
	terms := strings.Fields(req.Query)
	if len(terms) > 3 {
		add(strings.Join(terms[:3], " "))
	}

	if len(terms) > 2 {
		add(strings.Join(terms[:2], " "))
	}

	add(composeEntityVisualSubject(req.EntityType))
	add("international relocation travel")

	return queries
}

func composeEntityVisualSubject(entityType string) string {
	switch strings.TrimSpace(entityType) {
	case schemas.EntityTypeScholarship, "admission", "university", "university_course", "internship":
		return "international students university campus"
	case schemas.EntityTypeJob, "work_career":
		return "professional work office"
	case "visa", "travel_routes":
		return "passport visa airport travel"
	case "housing":
		return "city apartment housing"
	case "banking", "remittance", schemas.EntityTypeTaxObligation:
		return "finance banking documents"
	case "health_insurance":
		return "healthcare insurance documents"
	case "culture_lifestyle":
		return "city community culture"
	case "import_export":
		return "shipping cargo logistics"
	case schemas.EntityTypeCredentialPathway:
		return "professional credentials documents"
	default:
		return "migration journey"
	}
}

func selectComposeStockPhoto(photos []stock.StockPhoto, used map[string]bool, seed, scoreTerms string) (stock.StockPhoto, bool) {
	if len(photos) == 0 {
		return stock.StockPhoto{}, false
	}

	// Eligibility screen: archival photography is the dominant embarrassment
	// class for practical guides — a 1962 street scene in a 2026 winter-
	// clothing guide is editorially worse than no image. Provider titles carry
	// capture dates for archival collections, so a dated-title token well
	// before the contemporary stock era marks them cheaply.
	eligible := make([]stock.StockPhoto, 0, len(photos))
	for _, photo := range photos {
		key := photo.Provider + ":" + photo.ID
		if used[key] || photo.ID == "" || photo.Provider == "" || composeStockPhotoIsArchival(photo) {
			continue
		}

		eligible = append(eligible, photo)
	}

	if len(eligible) == 0 {
		return stock.StockPhoto{}, false
	}

	// Score by overlap with the full distilled term set, not just the winning
	// cascade query — strict AND-matching means every hit satisfies its query,
	// but cascade truncation can drift to audience terms ("nigerian students")
	// while the visual subject ("toronto winter") lives in the untruncated
	// remainder. Hits whose titles carry more of the total subject matter are
	// the better editorial match. Titles are the only metadata the providers
	// guarantee, so this is a weak-but-positive signal layered under rotation.
	cohort := composeStockTopCohort(eligible, strings.Fields(strings.ToLower(strings.TrimSpace(scoreTerms))))

	// Rotate within the top-scoring cohort deterministically by topic so
	// repeated guides about the same broad subject do not all reuse one
	// provider's top photo.
	// #nosec G115 -- len(cohort) is a tiny provider result-page length; the
	// conversion cannot overflow in practice and only chooses a rotation offset.
	pick := cohort[int(fnv32(seed)%uint32(len(cohort)))]

	return eligible[pick], true
}

// composeStockTopCohort indexes the photos whose titles carry the most query
// terms. Rotation for anti-repetition then applies within this top-scoring
// cohort, so ties still vary but subject-poor hits never win on rotation alone.
func composeStockTopCohort(photos []stock.StockPhoto, terms []string) []int {
	best := 0

	scored := make([]int, len(photos))

	for i, photo := range photos {
		tokens := composeStockTitleTokens(photo.Description)
		score := 0

		for _, term := range terms {
			if len(term) > 2 && composeStockTermMatchesTokenSet(term, tokens) {
				score++
			}
		}

		scored[i] = score

		if score > best {
			best = score
		}
	}

	cohort := make([]int, 0, len(photos))

	for i, score := range scored {
		if score == best {
			cohort = append(cohort, i)
		}
	}

	return cohort
}

// composeStockTitleTokens splits a provider title into lowercase word tokens
// on every non-alphanumeric boundary.
func composeStockTitleTokens(title string) []string {
	return strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// composeStockTermMatchesTokenSet reports whether the query term matches any
// title token as a whole word. Substring matching is rejected on purpose:
// short terms like "can" otherwise inflate scores through unrelated words
// ("canada", "candle"). Simple plural inflection in either direction counts
// as a match — stock titles oscillate freely between "student" and
// "students", and a hard exact-match rule would throw away the strongest
// relevance signal the titles carry.
func composeStockTermMatchesTokenSet(term string, tokens []string) bool {
	for _, token := range tokens {
		if token == term || token == term+"s" || token+"s" == term {
			return true
		}
	}

	return false
}

// composeStockPhotoIsArchival reports whether the photo's title carries a
// capture-year token predating the contemporary stock era. Archival
// collections (museum scans, historical archives) dominate the embarrassment
// class for practical guidance imagery; modern stock essentially never
// titles photos with a bare year.
func composeStockPhotoIsArchival(photo stock.StockPhoto) bool {
	for _, token := range composeStockTitleTokens(photo.Description) {
		if len(token) != 4 {
			continue
		}

		year, err := strconv.Atoi(token)
		if err != nil {
			continue
		}

		if year >= 1900 && year <= 2015 {
			return true
		}
	}

	return false
}

func fnv32(value string) uint32 {
	var hash uint32 = 2166136261
	for _, b := range []byte(value) {
		hash ^= uint32(b)
		hash *= 16777619
	}

	return hash
}

func composeStockAlt(photo stock.StockPhoto, query, title string) string {
	alt := strings.TrimSpace(photo.Description)
	if alt == "" {
		alt = strings.TrimSpace(query)
	}

	if alt == "" {
		alt = strings.TrimSpace(title)
	}

	return truncateRunes(alt, 150)
}

func composeStockProviderURL(photo stock.StockPhoto) string {
	switch strings.ToLower(strings.TrimSpace(photo.Provider)) {
	case "unsplash":
		return "https://unsplash.com"
	case "pexels":
		return "https://www.pexels.com"
	case "pixabay":
		return "https://pixabay.com"
	case "openverse":
		return "https://openverse.org"
	default:
		return ""
	}
}

// intelComposeVoiceResolver resolves the persona voice for a composition call.
// An explicit source persona wins; intel.default_persona_id is the fallback.
// Retired/non-active personas are skipped rather than resurrected through
// machine generation.
type intelComposeVoiceResolver struct {
	intel    *intelstores.Store
	personas *personas.Store
	settings *config.Settings
}

func (r *intelComposeVoiceResolver) ResolvePersonaVoice(ctx context.Context, sourceID string) (string, error) {
	if r == nil || r.personas == nil || r.settings == nil {
		return "", nil
	}

	return r.firstActivePersonaVoice(ctx, r.personaCandidates(ctx, sourceID)), nil
}

func (r *intelComposeVoiceResolver) personaCandidates(ctx context.Context, sourceID string) []pgtype.UUID {
	var candidates []pgtype.UUID
	if id, ok := r.sourcePersonaCandidate(ctx, sourceID); ok {
		candidates = append(candidates, id)
	}

	if id, ok := configuredPersonaCandidate(r.settings.GetStringOr(ctx, "intel.default_persona_id", "")); ok {
		candidates = append(candidates, id)
	}

	return candidates
}

func (r *intelComposeVoiceResolver) sourcePersonaCandidate(ctx context.Context, sourceID string) (pgtype.UUID, bool) {
	if r.intel == nil || strings.TrimSpace(sourceID) == "" {
		return pgtype.UUID{}, false
	}

	id, ok := parsePersonaUUID(sourceID)
	if !ok {
		return pgtype.UUID{}, false
	}

	source, err := r.intel.GetIntelSource(ctx, id)
	if err != nil {
		slog.Warn("intel composition: source persona lookup failed", "source_id", sourceID, "error", err)
		return pgtype.UUID{}, false
	}

	if !source.PersonaID.Valid {
		return pgtype.UUID{}, false
	}

	return source.PersonaID, true
}

func configuredPersonaCandidate(raw string) (pgtype.UUID, bool) {
	return parsePersonaUUID(strings.TrimSpace(raw))
}

func parsePersonaUUID(raw string) (pgtype.UUID, bool) {
	var id pgtype.UUID
	if err := id.Scan(strings.TrimSpace(raw)); err != nil || !id.Valid {
		return pgtype.UUID{}, false
	}

	return id, true
}

func (r *intelComposeVoiceResolver) firstActivePersonaVoice(ctx context.Context, candidates []pgtype.UUID) string {
	seen := map[uuid.UUID]bool{}

	for _, id := range candidates {
		key := uuid.UUID(id.Bytes)
		if seen[key] {
			continue
		}

		seen[key] = true

		persona, err := r.personas.GetAIPersonaByID(ctx, id)
		if err != nil {
			slog.Warn("intel composition: persona voice lookup failed", "persona_id", key.String(), "error", err)
			continue
		}

		if persona.Status != personas.StatusActive {
			continue
		}

		if voice := strings.TrimSpace(persona.VoicePrompt); voice != "" {
			return voice
		}
	}

	return ""
}

// intelComposeHumanizeResolver reads the platform-wide humanization settings
// at turn time. Admin changes therefore apply to the next composition without
// a deploy or worker restart.
func intelComposeHumanizeResolver(settings *config.Settings) promoter.ComposeHumanizeResolver {
	return func(ctx context.Context) (bool, ai.HumanizeLevel) {
		if settings == nil {
			return false, ai.HumanizeOff
		}

		enabled := settings.GetBoolOr(ctx, "ai.humanize.enabled", false)
		level := ai.HumanizeLevel(settings.GetStringOr(ctx, "ai.humanize.level", string(ai.HumanizeMedium)))

		return enabled, level
	}
}

// ---------------------------------------------------------------------------
// Spec-grounded generation (spec 2026-12-22-spec-grounded-generation.md)
// ---------------------------------------------------------------------------

// specGroundingFeatureChecker is the narrow flag surface the grounding
// resolver needs — satisfied by features.Checker in server wiring.
type specGroundingFeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// specGroundingRetriever adapts §121 privileged spec-corpus retrieval to the
// composer's narrow SpecRetriever contract. Injection is a second caller of
// the same hardened retrieval path the spec.search tool uses — never a new
// retrieval surface.
type specGroundingRetriever struct {
	svc *rag.Service
}

// RetrieveSpecs maps privileged spec_doc chunks onto composer SpecChunks;
// the corpus path rides in Slug per the §121 indexing contract.
func (r *specGroundingRetriever) RetrieveSpecs(ctx context.Context, query string, topK int32) ([]promoter.SpecChunk, error) {
	if r == nil || r.svc == nil {
		return nil, nil
	}

	// "en" matches the index-time language stamp and the interactive
	// spec.search tool exactly, so injection reuses the same privileged
	// retrieval cache entries instead of forking them.
	chunks, err := r.svc.RetrievePrivileged(ctx, query, "en", "", topK)
	if err != nil {
		return nil, err
	}

	out := make([]promoter.SpecChunk, 0, len(chunks))
	for _, chunk := range chunks {
		out = append(out, promoter.SpecChunk{
			Path:       chunk.Slug,
			Text:       chunk.ChunkText,
			Similarity: chunk.Similarity,
		})
	}

	return out, nil
}

// specGroundingResolver resolves the capability gate and knobs at turn time:
// both feature flags must be on (master reachability + corpus reachability),
// and the three numeric knobs hot-reload from system_settings with the spec
// defaults as fallback. The composer applies the clamps; the elevation and
// relevance gates live outside this resolver.
func specGroundingResolver(fc specGroundingFeatureChecker, settings *config.Settings) promoter.SpecGroundingResolver {
	return func(ctx context.Context) promoter.SpecGroundingConfig {
		cfg := promoter.SpecGroundingConfig{
			TopK:          6,
			MinSimilarity: 0.35,
			MaxTokens:     2400,
		}

		if fc == nil || settings == nil {
			return cfg
		}

		cfg.Enabled = fc.IsEnabled(ctx, "generation.spec_grounding") && fc.IsEnabled(ctx, "rag.spec_corpus")
		cfg.TopK = settings.GetIntOr(ctx, "generation.spec_grounding.topk", cfg.TopK)
		cfg.MinSimilarity = settings.GetFloatOr(ctx, "generation.spec_grounding.min_similarity", cfg.MinSimilarity)
		cfg.MaxTokens = settings.GetIntOr(ctx, "generation.spec_grounding.max_tokens", cfg.MaxTokens)

		return cfg
	}
}
