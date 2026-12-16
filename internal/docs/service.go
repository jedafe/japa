package docs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/media"
	slugpkg "github.com/jedafe/japa/internal/slug"
	"github.com/jedafe/japa/internal/slugredirect"
	"github.com/jedafe/japa/internal/valkey"
	"github.com/valkey-io/valkey-go/valkeycompat"
)

// Cache TTLs (VALKEY-003 / catalog: jc:cache:page:docs:nav, jc:cache:page:docs:{audience}:{slug}).
const (
	docNavCacheTTL  = 10 * time.Minute
	docPageCacheTTL = 5 * time.Minute
)

// AIDispatcher is the subset of the AI Gateway the docs service needs to
// generate draft pages (content_generation category).
type AIDispatcher interface {
	Dispatch(ctx context.Context, category string, req ai.Request) (ai.Response, error)
}

// DocPagesSearcher is the contract for Meilisearch-backed doc page search.
// Implementations live in the search package (SEARCH-001, DOC-003).
type DocPagesSearcher interface {
	SearchDocPages(ctx context.Context, query string, audiences []string, limit int32) ([]DocSearchResult, error)
}

// Service provides business logic for documentation pages.
type Service struct {
	store      *Store
	cache      valkeycompat.Cmdable
	dispatcher AIDispatcher
	searcher   DocPagesSearcher
}

// SetCache injects a Valkey cache client for docs page/nav caching
// (VALKEY-003). When nil, the service falls back to direct DB reads.
func (s *Service) SetCache(c valkeycompat.Cmdable) { s.cache = c }

// SetDispatcher injects the AI Gateway dispatcher for draft generation.
func (s *Service) SetDispatcher(d AIDispatcher) { s.dispatcher = d }

// SetSearcher injects a Meilisearch-backed searcher for doc pages (DOC-003).
func (s *Service) SetSearcher(sr DocPagesSearcher) { s.searcher = sr }

// NewService creates a Service backed by the given database pools.
func NewService(database *db.DB) *Service {
	return &Service{
		store: &Store{
			read:  gen.New(database.Reader),
			write: gen.New(database.Writer),
			pool:  database,
		},
	}
}

// GenerateDraftRequest is the input for AI-generated doc page drafts
// (ADR-088, routed from the Content Studio).
type GenerateDraftRequest struct {
	Title       string `json:"title"`
	Slug        string `json:"slug"`
	Audience    string `json:"audience"`
	Prompt      string `json:"prompt"`
	Category    string `json:"category,omitempty"`
	Subcategory string `json:"subcategory,omitempty"`
}

// GenerateDraftResponse is the response from Content Agent draft generation.
type GenerateDraftResponse struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	PageID  string `json:"page_id"`
}

// docLangRe is the accepted lang_code shape (Phase 08.03): ISO-639-1.
var docLangRe = regexp.MustCompile(`^[a-z]{2}$`)

// normalizeDocLang defaults empty lang to 'en' and rejects malformed codes.
func normalizeDocLang(lang string) (string, error) {
	if lang == "" {
		return "en", nil
	}
	if !docLangRe.MatchString(lang) {
		return "", fmt.Errorf("%w: lang %q", errpkg.ErrInvalid, lang)
	}
	return lang, nil
}

// GetDocPageBySlug returns a published page by audience and slug. lang picks
// the translated row — the query falls back to the 'en' source and reports
// content_lang='en' so the reader sees a "not yet translated" notice
// (Phase 08.03). Checks the Valkey cache first
// (jc:cache:page:docs:{audience}:{slug}:{lang}, TTL 5min) and falls back to
// the DB on miss (VALKEY-003). Cache key is platform-scoped to prevent
// cross-platform data bleed (Rule 4, §4.2).
func (s *Service) GetDocPageBySlug(ctx context.Context, audience, slug, lang string) (*DocPage, error) {
	lang, err := normalizeDocLang(lang)
	if err != nil {
		return nil, err
	}
	cacheKey := valkey.MustKey("cache:page:docs:%s:%s:%s:", audience, slug, lang)
	if s.cache != nil {
		if cached, err := s.cache.Get(ctx, cacheKey).Result(); err == nil {
			var page DocPage
			if jsonErr := json.Unmarshal([]byte(cached), &page); jsonErr == nil {
				return &page, nil
			}
		}
	}

	lookupSlug := slug
	page, err := s.store.getBySlug(ctx, audience, lookupSlug, lang)
	if err != nil && errors.Is(err, pgx.ErrNoRows) {
		if renamed, ok := slugredirect.ResolveScoped(ctx, s.store.read, "doc_page", slug, "audience="+audience+";lang="+lang); ok {
			lookupSlug = renamed
			page, err = s.store.getBySlug(ctx, audience, lookupSlug, lang)
		}
	}
	if err != nil {
		return nil, err
	}

	result := toDocPage(page)
	if s.cache != nil {
		canonicalKey := valkey.MustKey("cache:page:docs:%s:%s:%s:", audience, lookupSlug, lang)
		if data, jsonErr := json.Marshal(result); jsonErr == nil {
			if err := s.cache.Set(ctx, canonicalKey, string(data), docPageCacheTTL).Err(); err != nil {
				slog.Warn("docs: failed to cache page", "key", canonicalKey, "error", err)
			}
		}
	}

	return result, nil
}

// GetDocPageByID returns a page by ID.
func (s *Service) GetDocPageByID(ctx context.Context, id pgtype.UUID) (*DocPage, error) {
	page, err := s.store.getByID(ctx, id)
	if err != nil {
		return nil, err
	}

	return toDocPage(page), nil
}

// ListDocPagesByAudience returns published pages for an audience.
func (s *Service) ListDocPagesByAudience(ctx context.Context, audience string) ([]DocPageSummary, error) {
	rows, err := s.store.listByAudience(ctx, audience)
	if err != nil {
		return nil, err
	}

	summaries := make([]DocPageSummary, len(rows))
	for i, r := range rows {
		summaries[i] = DocPageSummary{
			ID:              r.ID.String(),
			Title:           r.Title,
			Slug:            r.Slug,
			Audience:        r.Audience,
			ReviewStatus:    r.ReviewStatus,
			ParentID:        uuidPtr(r.ParentID),
			Position:        r.Position,
			Category:        r.Category,
			Subcategory:     r.Subcategory,
			CreatedAt:       r.CreatedAt.Time.Format(time.RFC3339Nano),
			FeatureImageID:  uuidPtr(r.FeatureImageID),
			FeatureImageURL: docMediaURL(r.FeatureImageBucket, r.FeatureImagePath),
			Excerpt:         extractExcerpt(r.Content, excerptMaxLen),
		}
	}

	return summaries, nil
}

// ListAllDocPagesByAudience returns all pages (any status) for admin listing.
func (s *Service) ListAllDocPagesByAudience(ctx context.Context, audience string) ([]DocPage, error) {
	return s.ListAllDocPagesByAudiencePaged(ctx, audience, "", false, 0, 0)
}

// ListAllDocPagesByAudiencePaged is the limit/offset variant — a 0 limit
// (LIMIT NULL) returns the full list; status "" lists every status (§44
// amendment 2: ?status=draft|in_review|approved|published). showDeleted
// swaps the listing to the trash view (Rule 11: ?deleted=1).
func (s *Service) ListAllDocPagesByAudiencePaged(ctx context.Context, audience, status string, showDeleted bool, limit, offset int32) ([]DocPage, error) {
	rows, err := s.store.listAllByAudience(ctx, audience, status, showDeleted, limit, offset)
	if err != nil {
		return nil, err
	}

	pages := make([]DocPage, len(rows))
	for i, r := range rows {
		pages[i] = DocPage{
			ID:              r.ID.String(),
			Title:           r.Title,
			Slug:            r.Slug,
			Audience:        r.Audience,
			AIGenerated:     r.AiGenerated,
			ReviewStatus:    r.ReviewStatus,
			LastReviewedBy:  uuidPtr(r.LastReviewedBy),
			LastReviewedAt:  timestamptzPtr(r.LastReviewedAt),
			ParentID:        uuidPtr(r.ParentID),
			Position:        r.Position,
			Category:        r.Category,
			Subcategory:     r.Subcategory,
			FeatureImageID:  uuidPtr(r.FeatureImageID),
			FeatureImageURL: docMediaURL(r.FeatureImageBucket, r.FeatureImagePath),
			CreatedAt:       r.CreatedAt.Time.Format(time.RFC3339Nano),
			UpdatedAt:       r.UpdatedAt.Time.Format(time.RFC3339Nano),
			DeletedAt:       timestamptzPtr(r.DeletedAt),
		}
	}

	return pages, nil
}

// ListAllDocPages returns all pages (any status, any audience) for admin listing.
func (s *Service) ListAllDocPages(ctx context.Context) ([]DocPage, error) {
	return s.ListAllDocPagesPaged(ctx, "", false, 0, 0)
}

// AdminDocListParams is the parsed GET /admin/docs/pages contract:
// audiences is already gate-resolved by the handler (a single audience when
// ?audience= is scoped, or the caller's accessible set otherwise).
type AdminDocListParams struct {
	Audiences   []string
	Status      string
	ShowDeleted bool
	Search      string
	Sort        string
	Desc        bool
	Limit       int32
	Offset      int32
}

// AdminDocList carries the page slice plus the filtered row count so the
// admin table can render accurate pagination (meta.total / total_pages).
type AdminDocList struct {
	Pages []DocPage
	Total int64
}

// ListAdminDocPages is the database-backed admin list — filtering, audience
// gating, search, sort, and pagination all run in one SQL statement so
// totals and pages reflect exactly the rows the caller may see.
func (s *Service) ListAdminDocPages(ctx context.Context, p AdminDocListParams) (*AdminDocList, error) {
	rows, total, err := s.store.listAdminPaged(ctx, adminListFilter{
		Audiences:   p.Audiences,
		Status:      p.Status,
		ShowDeleted: p.ShowDeleted,
		Search:      p.Search,
		Sort:        p.Sort,
		Desc:        p.Desc,
		Limit:       p.Limit,
		Offset:      p.Offset,
	})
	if err != nil {
		return nil, err
	}

	pages := make([]DocPage, len(rows))
	for i, r := range rows {
		pages[i] = DocPage{
			ID:              r.ID.String(),
			Title:           r.Title,
			Slug:            r.Slug,
			Audience:        r.Audience,
			AIGenerated:     r.AiGenerated,
			AIModel:         r.AiModel,
			AIGeneratedAt:   timestamptzPtr(r.AiGeneratedAt),
			HitlReviewedBy:  uuidPtr(r.HitlReviewedBy),
			HitlReviewedAt:  timestamptzPtr(r.HitlReviewedAt),
			ReviewStatus:    r.ReviewStatus,
			LastReviewedBy:  uuidPtr(r.LastReviewedBy),
			LastReviewedAt:  timestamptzPtr(r.LastReviewedAt),
			ParentID:        uuidPtr(r.ParentID),
			Position:        r.Position,
			Category:        r.Category,
			Subcategory:     r.Subcategory,
			FeatureImageID:  uuidPtr(r.FeatureImageID),
			FeatureImageURL: docMediaURL(r.FeatureImageBucket, r.FeatureImagePath),
			CreatedAt:       r.CreatedAt.Time.Format(time.RFC3339Nano),
			UpdatedAt:       r.UpdatedAt.Time.Format(time.RFC3339Nano),
			DeletedAt:       timestamptzPtr(r.DeletedAt),
		}
	}

	return &AdminDocList{Pages: pages, Total: total}, nil
}

// ListDocSummaries returns published summaries across the given
// gate-resolved audiences — one query for the docs landing changelog,
// replacing the per-audience /docs/{audience} fan-out.
func (s *Service) ListDocSummaries(ctx context.Context, audiences []string) ([]DocPageSummary, error) {
	rows, err := s.store.listSummaries(ctx, audiences)
	if err != nil {
		return nil, err
	}

	summaries := make([]DocPageSummary, len(rows))
	for i, r := range rows {
		summaries[i] = DocPageSummary{
			ID:              r.ID.String(),
			Title:           r.Title,
			Slug:            r.Slug,
			Audience:        r.Audience,
			ReviewStatus:    "published",
			ParentID:        uuidPtr(r.ParentID),
			Position:        r.Position,
			Category:        r.Category,
			Subcategory:     r.Subcategory,
			CreatedAt:       r.CreatedAt.Time.Format(time.RFC3339Nano),
			FeatureImageID:  uuidPtr(r.FeatureImageID),
			FeatureImageURL: docMediaURL(r.FeatureImageBucket, r.FeatureImagePath),
			Excerpt:         extractExcerpt(r.Content, excerptMaxLen),
		}
	}

	return summaries, nil
}

// SwapDocPagePositions atomically exchanges the positions of two live pages
// in the same audience — the single-statement replacement for the old
// two-PATCH move that could leave a half-swapped order on mid-failure.
func (s *Service) SwapDocPagePositions(ctx context.Context, idA, idB pgtype.UUID) error {
	if idA == idB {
		return errpkg.ErrInvalid
	}

	a, err := s.store.getByID(ctx, idA)
	if err != nil {
		return fmt.Errorf("fetching page: %w", err)
	}
	b, err := s.store.getByID(ctx, idB)
	if err != nil {
		return fmt.Errorf("fetching target page: %w", err)
	}

	if a.DeletedAt.Valid || b.DeletedAt.Valid {
		return errPageDeleted
	}
	if a.Audience != b.Audience {
		return fmt.Errorf("%w: pages must be in the same audience to reorder", errpkg.ErrInvalid)
	}

	if err := s.store.swapPositions(ctx, idA, idB); err != nil {
		return fmt.Errorf("swapping positions: %w", err)
	}

	s.invalidateCache(ctx, a.Audience, a.Slug)
	s.invalidateCache(ctx, b.Audience, b.Slug)

	return nil
}

// ListAllDocPagesPaged is the limit/offset variant of ListAllDocPages;
// status "" lists every status (§44 amendment 2: ?status= filter).
// showDeleted swaps the listing to the trash view (Rule 11: ?deleted=1).
func (s *Service) ListAllDocPagesPaged(ctx context.Context, status string, showDeleted bool, limit, offset int32) ([]DocPage, error) {
	rows, err := s.store.listAll(ctx, status, showDeleted, limit, offset)
	if err != nil {
		return nil, err
	}

	pages := make([]DocPage, len(rows))
	for i, r := range rows {
		pages[i] = DocPage{
			ID:              r.ID.String(),
			Title:           r.Title,
			Slug:            r.Slug,
			Audience:        r.Audience,
			AIGenerated:     r.AiGenerated,
			ReviewStatus:    r.ReviewStatus,
			LastReviewedBy:  uuidPtr(r.LastReviewedBy),
			LastReviewedAt:  timestamptzPtr(r.LastReviewedAt),
			ParentID:        uuidPtr(r.ParentID),
			Position:        r.Position,
			Category:        r.Category,
			Subcategory:     r.Subcategory,
			FeatureImageID:  uuidPtr(r.FeatureImageID),
			FeatureImageURL: docMediaURL(r.FeatureImageBucket, r.FeatureImagePath),
			CreatedAt:       r.CreatedAt.Time.Format(time.RFC3339Nano),
			UpdatedAt:       r.UpdatedAt.Time.Format(time.RFC3339Nano),
			DeletedAt:       timestamptzPtr(r.DeletedAt),
		}
	}

	return pages, nil
}

// GetDocNav returns the published-pages navigation tree grouped by audience,
// filtered to only the specified audiences. Checks the Valkey cache first
// (jc:cache:page:docs:nav:{}, TTL 10min) and falls back to the DB
// on miss (VALKEY-003). Cache key is platform-scoped (Rule 4, §4.2).
func (s *Service) GetDocNav(ctx context.Context, allowedAudiences []string) ([]DocNavTree, error) {
	cacheKey := valkey.MustKey("cache:page:docs:nav:")
	if s.cache != nil {
		if cached, err := s.cache.Get(ctx, cacheKey).Result(); err == nil {
			var trees []DocNavTree
			if jsonErr := json.Unmarshal([]byte(cached), &trees); jsonErr == nil {
				return filterNavTrees(trees, allowedAudiences), nil
			}
		}
	}

	rows, err := s.store.listPublished(ctx)
	if err != nil {
		return nil, err
	}

	trees := buildDocNavTree(rows)
	if s.cache != nil {
		if data, jsonErr := json.Marshal(trees); jsonErr == nil {
			if err := s.cache.Set(ctx, cacheKey, string(data), docNavCacheTTL).Err(); err != nil {
				slog.Warn("docs: failed to cache nav", "key", cacheKey, "error", err)
			}
		}
	}

	return filterNavTrees(trees, allowedAudiences), nil
}

// filterNavTrees returns only the trees whose audience is in the allowed set.
func filterNavTrees(trees []DocNavTree, allowed []string) []DocNavTree {
	if len(allowed) == 0 {
		return nil
	}

	allowedSet := make(map[string]bool, len(allowed))
	for _, a := range allowed {
		allowedSet[a] = true
	}

	filtered := make([]DocNavTree, 0, len(trees))

	for _, t := range trees {
		if allowedSet[t.Audience] {
			filtered = append(filtered, t)
		}
	}

	return filtered
}

// SearchDocPages returns published pages matching the query, with a plain-text excerpt.
// When audience is non-empty, results are filtered to that audience section.
// Uses Meilisearch when a searcher is wired, otherwise falls back to SQL.
func (s *Service) SearchDocPages(ctx context.Context, query, audience string, limit int32) ([]DocSearchResult, error) {
	audiences := []string{}
	if audience != "" {
		audiences = []string{audience}
	}

	if s.searcher != nil {
		return s.searcher.SearchDocPages(ctx, query, audiences, limit)
	}

	var audiencePtr *string
	if audience != "" {
		audiencePtr = &audience
	}

	rows, err := s.store.search(ctx, query, audiencePtr, limit)
	if err != nil {
		return nil, err
	}

	results := make([]DocSearchResult, len(rows))
	for i, r := range rows {
		results[i] = DocSearchResult{
			ID:          r.ID.String(),
			Title:       r.Title,
			Slug:        r.Slug,
			Audience:    r.Audience,
			Category:    r.Category,
			Subcategory: r.Subcategory,
			Excerpt:     extractExcerpt(r.Content, excerptMaxLen),
		}
	}

	return results, nil
}

// SearchDocPagesInAudiences returns published pages matching the query,
// restricted to the given set of audiences (§44 — audience-filtered search).
// Uses Meilisearch when a searcher is wired, otherwise falls back to SQL.
func (s *Service) SearchDocPagesInAudiences(ctx context.Context, query string, audiences []string, limit int32) ([]DocSearchResult, error) {
	if len(audiences) == 0 {
		return []DocSearchResult{}, nil
	}

	if s.searcher != nil {
		return s.searcher.SearchDocPages(ctx, query, audiences, limit)
	}

	// §44 amendment 2: single query over the allowed set — JSON keys stripped
	// by the SQL so structural keys can't produce false positives.
	rows, err := s.store.searchInAudiences(ctx, query, audiences, limit)
	if err != nil {
		return nil, err
	}

	results := make([]DocSearchResult, len(rows))
	for i, r := range rows {
		results[i] = DocSearchResult{
			ID:          r.ID.String(),
			Title:       r.Title,
			Slug:        r.Slug,
			Audience:    r.Audience,
			Category:    r.Category,
			Subcategory: r.Subcategory,
			Excerpt:     extractExcerpt(r.Content, excerptMaxLen),
		}
	}

	return results, nil
}

// SubmitDocPageFeedback records the user's vote for a published doc page
// (DOC-011 + §44 amendment 2). Votes are per-user and idempotent: a repeat
// vote is a no-op, a changed vote moves the aggregate counters. Returns the
// post-vote feedback state.
func (s *Service) SubmitDocPageFeedback(ctx context.Context, audience, slug, vote string, userID pgtype.UUID) (*DocFeedback, error) {
	if vote != "up" && vote != "down" {
		return nil, fmt.Errorf("%w: vote must be 'up' or 'down'", errpkg.ErrInvalid)
	}

	if !ValidAudiences[audience] {
		return nil, fmt.Errorf("%w: audience %q", errpkg.ErrInvalid, audience)
	}

	// Resolve the published page — feedback on missing/draft pages is 404.
	// Votes live on the canonical 'en' row regardless of display language.
	page, err := s.store.getBySlug(ctx, audience, slug, "en")
	if err != nil {
		return nil, err
	}

	// Re-posting the current vote retracts it (same toggle as wiki page
	// feedback, §80); a different vote switches in place.
	current, _ := s.getDocPageFeedback(ctx, audience, slug, userID, true)
	if current != nil && current.MyVote != nil && *current.MyVote == vote {
		if err := s.store.deleteVote(ctx, page.ID, userID); err != nil {
			return nil, err
		}
	} else {
		rows, err := s.store.setVote(ctx, page.ID, userID, vote)
		if err != nil {
			return nil, err
		}

		if rows == 0 {
			return nil, errpkg.ErrNotFound
		}
	}

	// Read back on the writer pool — replica lag must not serve pre-vote
	// counts in the POST response.
	return s.getDocPageFeedback(ctx, audience, slug, userID, true)
}

// ListAudiences returns the canonical ordered list of documentation audience slugs.
func (s *Service) ListAudiences() []string {
	return AudienceOrder
}

// ListStatuses returns the canonical ordered list of doc page review statuses.
func (s *Service) ListStatuses() []string {
	return StatusOrder
}

// excerptMaxLen caps search excerpts at a sidebar-friendly length.
const excerptMaxLen = 140

// buildDocNavTree groups published pages by audience (in canonical order) and
// nests child pages one level deep under their parents. Children whose parent
// is not published are promoted to roots so they stay reachable.
func buildDocNavTree(rows []gen.ListPublishedDocPagesRow) []DocNavTree {
	byAudience := make(map[string][]gen.ListPublishedDocPagesRow)
	for _, r := range rows {
		byAudience[r.Audience] = append(byAudience[r.Audience], r)
	}

	trees := make([]DocNavTree, 0, len(byAudience))

	for _, audience := range AudienceOrder {
		group, ok := byAudience[audience]
		if !ok {
			continue
		}

		trees = append(trees, DocNavTree{Audience: audience, Items: buildAudienceNavItems(group)})
	}

	return trees
}

// buildAudienceNavItems nests one audience's pages by parent_id, preserving
// the position/title ordering of the input rows.
func buildAudienceNavItems(group []gen.ListPublishedDocPagesRow) []DocNavItem {
	roots := make([]DocNavItem, 0, len(group))
	rootIdx := make(map[string]int, len(group))

	for _, r := range group {
		if r.ParentID.Valid {
			continue
		}

		item := navItemFromRow(r)
		rootIdx[item.ID] = len(roots)
		roots = append(roots, item)
	}

	for _, r := range group {
		if !r.ParentID.Valid {
			continue
		}

		if idx, ok := rootIdx[r.ParentID.String()]; ok {
			roots[idx].Children = append(roots[idx].Children, navItemFromRow(r))
		} else {
			roots = append(roots, navItemFromRow(r))
		}
	}

	return roots
}

// navItemFromRow converts a published-page row to a nav item.
func navItemFromRow(r gen.ListPublishedDocPagesRow) DocNavItem {
	return DocNavItem{
		ID:              r.ID.String(),
		Title:           r.Title,
		Slug:            r.Slug,
		Audience:        r.Audience,
		ParentID:        uuidPtr(r.ParentID),
		Position:        r.Position,
		Category:        r.Category,
		Subcategory:     r.Subcategory,
		FeatureImageURL: docMediaURL(r.FeatureImageBucket, r.FeatureImagePath),
	}
}

// extractExcerpt walks TipTap-style JSON content and joins its text nodes
// into a single plain-text excerpt, truncated to maxLen runes.
func extractExcerpt(content []byte, maxLen int) string {
	var doc any
	if err := json.Unmarshal(content, &doc); err != nil {
		return ""
	}

	var b strings.Builder

	collectText(doc, &b)

	text := strings.Join(strings.Fields(b.String()), " ")

	runes := []rune(text)
	if len(runes) > maxLen {
		text = string(runes[:maxLen]) + "…"
	}

	return text
}

// collectText recursively gathers "text" values from TipTap JSON nodes.
func collectText(node any, b *strings.Builder) {
	switch v := node.(type) {
	case map[string]any:
		if s, ok := v["text"].(string); ok {
			b.WriteString(s)
			b.WriteString(" ")
		}

		if c, ok := v["content"]; ok {
			collectText(c, b)
		}
	case []any:
		for _, item := range v {
			collectText(item, b)
		}
	}
}

// invalidateCache clears the docs nav cache and optionally a specific page
// cache after create/update/delete operations (VALKEY-003). All keys are
// platform-scoped to prevent cross-platform cache bleed (Rule 4, §4.2).
// Best-effort: errors are logged.
func (s *Service) invalidateCache(ctx context.Context, audience, slug string) {
	if s.cache == nil {
		return
	}

	keys := []string{valkey.MustKey("cache:page:docs:nav:")}
	if err := s.cache.Del(ctx, keys...).Err(); err != nil {
		slog.Warn("docs: failed to invalidate cache", "keys", keys, "error", err)
	}

	if audience == "" || slug == "" {
		return
	}
	// Page caches are keyed per language (…:{slug}:{lang}) — a write must
	// flush every variant, so scan the slug prefix rather than one key.
	pattern := valkey.MustKey("cache:page:docs:%s:%s:*", audience, slug)
	var cursor uint64
	for {
		found, next, err := s.cache.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			slog.Warn("docs: failed to scan page cache for invalidation", "pattern", pattern, "error", err)
			return
		}
		if len(found) > 0 {
			s.cache.Del(ctx, found...)
		}
		if next == 0 {
			return
		}
		cursor = next
	}
}

// invalidateAllPageCaches flushes the nav cache and all page caches for a
// platform. Used after update/delete when we don't know the specific page's
// audience+slug (BUG-016 fix — stale page content after update).
func (s *Service) invalidateAllPageCaches(ctx context.Context) {
	if s.cache == nil {
		return
	}
	// Delete the nav cache.
	navKey := valkey.MustKey("cache:page:docs:nav:")
	if err := s.cache.Del(ctx, navKey).Err(); err != nil {
		slog.Warn("docs: failed to invalidate nav cache", "key", navKey, "error", err)
	}
	// Best-effort: scan and delete all page caches for this platform.
	// Pattern: jc:cache:page:docs:*:*:{}
	pattern := valkey.MustKey("cache:page:docs:*:*:")

	var cursor uint64

	for {
		keys, nextCursor, err := s.cache.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			slog.Warn("docs: scan failed during cache invalidation", "pattern", pattern, "error", err)
			return
		}

		if len(keys) > 0 {
			s.cache.Del(ctx, keys...)
		}

		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
}

// maxTaxonomyLen caps free-text category/subcategory labels (§44 amendment).
const maxTaxonomyLen = 120

// maxDocContentBytes caps the raw content blob (TipTap JSON) on create/update
// (§44 amendment 2).
const maxDocContentBytes = 512 << 10 // 512 KiB

// docSlugRe is the canonical slug shape: lowercase alnum segments joined by
// single dashes (§44 amendment 2).
var docSlugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// reservedSlugs are docs-app route segments that can never be page slugs —
// a page using one would be shadowed by a static route and unreachable.
// `new` is reserved in every audience (the /{audience}/new create route);
// the api audience additionally serves /docs/api/keys and
// /docs/api/playground (§44 amendment 2). `history` is NOT reserved:
// /{audience}/{slug}/history is a three-segment route, so a page slugged
// "history" at the two-segment page route is unreachable only in
// appearance — the deeper route wins only for a real third segment.
var reservedSlugs = map[string]map[string]bool{
	"*":   {"new": true},
	"api": {"keys": true, "playground": true},
}

// validateDocSlug checks slug shape and the reserved list for an audience.
func validateDocSlug(audience, slug string) error {
	if !docSlugRe.MatchString(slug) {
		return fmt.Errorf("%w: slug must be lowercase alphanumeric segments joined by dashes", errpkg.ErrInvalid)
	}

	if reservedSlugs["*"][slug] || reservedSlugs[audience][slug] {
		return fmt.Errorf("%w: slug %q is reserved in audience %q", errpkg.ErrInvalid, slug, audience)
	}

	return nil
}

// createAllowedStatuses are the only review_status values a page may be
// created with — pages cannot be born approved or published (§44 amendment 2).
var createAllowedStatuses = map[string]bool{"draft": true, "in_review": true}

// patchAllowedStatuses are the statuses UpdateDocPage may set directly.
// approved/published require the dedicated approve/publish endpoints so
// reviewer metadata stays truthful (§44 amendment 2).
var patchAllowedStatuses = map[string]bool{"draft": true, "in_review": true}

// validateParent checks a parent_id assignment: the parent must exist, live
// in the same audience, and must not be the page itself or one of its
// descendants (cycle guard — walks the ancestor chain; §44 amendment 2).
func (s *Service) validateParent(ctx context.Context, pageID, parentID pgtype.UUID, audience string) error {
	return s.validateParentQ(ctx, s.store.write, pageID, parentID, audience)
}

// validateParentQ is the tx-composable form of validateParent — the chain
// walk reads through q so a batch move validates against the transaction's
// own earlier writes, not pre-batch state.
func (s *Service) validateParentQ(ctx context.Context, q *gen.Queries, pageID, parentID pgtype.UUID, audience string) error {
	if pageID.Valid && parentID.String() == pageID.String() {
		return fmt.Errorf("%w: a page cannot be its own parent", errpkg.ErrInvalid)
	}

	parent, err := getByIDQ(ctx, q, parentID)
	if err != nil {
		return fmt.Errorf("%w: parent page not found", errpkg.ErrInvalid)
	}

	if parent.Audience != audience {
		return fmt.Errorf("%w: parent page belongs to audience %q", errpkg.ErrInvalid, parent.Audience)
	}

	// Walk the ancestor chain — if we reach pageID, this assignment would
	// create a cycle.
	ancestor := parent
	for range 100 {
		if !ancestor.ParentID.Valid {
			return nil
		}

		if pageID.Valid && ancestor.ParentID.String() == pageID.String() {
			return fmt.Errorf("%w: parent is a descendant of this page (cycle)", errpkg.ErrInvalid)
		}

		ancestor, err = getByIDQ(ctx, q, ancestor.ParentID)
		if err != nil {
			// Dangling ancestor reference — treat the chain as terminated
			// rather than failing the assignment.
			return nil
		}
	}

	return fmt.Errorf("%w: parent chain too deep", errpkg.ErrInvalid)
}

// docContentEqual compares two content blobs semantically: JSON documents
// (TipTap) are compared structurally so key order/whitespace differences in
// a re-sent doc don't count as an edit (§44 amendment 3); anything that
// isn't parseable JSON falls back to byte comparison.
func docContentEqual(a, b []byte) bool {
	var va, vb any
	if json.Unmarshal(a, &va) != nil || json.Unmarshal(b, &vb) != nil {
		return bytes.Equal(bytes.TrimSpace(a), bytes.TrimSpace(b))
	}

	return reflect.DeepEqual(va, vb)
}

// normalizeTaxonomy trims a category/subcategory label. Empty or absent input
// normalizes to nil (stored NULL); overlong labels are rejected.
func normalizeTaxonomy(s *string) (*string, error) {
	if s == nil {
		return nil, nil
	}

	v := strings.TrimSpace(*s)
	if v == "" {
		return nil, nil
	}

	if len([]rune(v)) > maxTaxonomyLen {
		return nil, fmt.Errorf("category/subcategory exceeds %d characters", maxTaxonomyLen)
	}

	return &v, nil
}

// CreateDocPage inserts a new documentation page and returns its ID.
// Pages can only be created as draft or in_review — approved/published must
// go through the review workflow (§44 amendment 2).
func (s *Service) CreateDocPage(ctx context.Context, req CreateDocPageRequest) (pgtype.UUID, error) {
	if !ValidAudiences[req.Audience] {
		return pgtype.UUID{}, fmt.Errorf("%w: audience %q", errpkg.ErrInvalid, req.Audience)
	}

	status := req.ReviewStatus
	if status == "" {
		status = "draft"
	}

	if !ValidReviewStatuses[status] {
		return pgtype.UUID{}, fmt.Errorf("%w: review_status %q", errpkg.ErrInvalid, status)
	}

	if !createAllowedStatuses[status] {
		return pgtype.UUID{}, fmt.Errorf("%w: pages cannot be created with status %q — use approve/publish", errpkg.ErrInvalidStatusTransition, status)
	}

	if strings.TrimSpace(req.Slug) != "" {
		req.Slug = slugify(req.Slug)
	}
	if err := validateDocSlug(req.Audience, req.Slug); err != nil {
		return pgtype.UUID{}, err
	}

	category, err := normalizeTaxonomy(req.Category)
	if err != nil {
		return pgtype.UUID{}, err
	}

	subcategory, err := normalizeTaxonomy(req.Subcategory)
	if err != nil {
		return pgtype.UUID{}, err
	}

	contentBytes := []byte(req.Content)
	if len(contentBytes) == 0 {
		contentBytes = []byte(`""`)
	}

	if len(contentBytes) > maxDocContentBytes {
		return pgtype.UUID{}, fmt.Errorf("%w: content exceeds %d bytes", errpkg.ErrInvalid, maxDocContentBytes)
	}

	var parentID pgtype.UUID
	if req.ParentID != nil && *req.ParentID != "" {
		if err := parentID.Scan(*req.ParentID); err != nil {
			return pgtype.UUID{}, fmt.Errorf("%w: parent_id %q", errpkg.ErrInvalid, *req.ParentID)
		}

		if err := s.validateParent(ctx, pgtype.UUID{}, parentID, req.Audience); err != nil {
			return pgtype.UUID{}, err
		}
	}

	featureImage, err := s.resolveFeatureImage(ctx, req.FeatureImageID, pgtype.UUID{})
	if err != nil {
		return pgtype.UUID{}, err
	}

	var createdBy pgtype.UUID
	if u := auth.FromContext(ctx); u != nil {
		createdBy = u.UserID
	}

	langCode, err := normalizeDocLang("")
	if req.LangCode != nil {
		langCode, err = normalizeDocLang(*req.LangCode)
	}
	if err != nil {
		return pgtype.UUID{}, err
	}

	// Page insert + the v1 revision snapshot share one transaction (§44
	// amendment 5) — a revision must never exist without its page write.
	var id pgtype.UUID
	err = s.withWriteTx(ctx, func(q *gen.Queries) error {
		var cerr error
		id, cerr = q.CreateDocPage(ctx, gen.CreateDocPageParams{
			CreatedBy:      createdBy,
			Title:          req.Title,
			Slug:           req.Slug,
			Audience:       req.Audience,
			Content:        contentBytes,
			AiGenerated:    req.AIGenerated,
			AiModel:        req.AIModel,
			ReviewStatus:   status,
			ParentID:       parentID,
			Position:       req.Position,
			Category:       category,
			Subcategory:    subcategory,
			FeatureImageID: featureImage,
			LangCode:       &langCode,
		})
		if cerr != nil {
			return fmt.Errorf("creating doc page: %w", mapWriteErr(cerr))
		}

		return insertRevisionPruned(ctx, q, gen.InsertDocPageRevisionParams{
			DocPageID:      id,
			Title:          req.Title,
			Content:        contentBytes,
			FeatureImageID: featureImage,
			Summary:        req.Summary,
			CreatedBy:      createdBy,
		})
	})
	if err != nil {
		return pgtype.UUID{}, err
	}

	s.invalidateCache(ctx, req.Audience, req.Slug)

	return id, nil
}

// UpdateDocPage modifies an existing documentation page. Pointer fields
// preserve stored values when absent (§44 amendment 2). Status transitions
// are enforced: PATCH may move a page to draft/in_review only — approving or
// publishing requires the dedicated endpoints so reviewer metadata stays
// truthful. last_reviewed_by/at are never written here.
// docPageUpdateOutcome carries what the post-commit invalidation needs to
// know about a committed page update.
type docPageUpdateOutcome struct {
	rows         int64
	oldAudience  string
	oldSlug      string
	newAudience  string
	newSlug      string
	coordsChange bool
}

// updateDocPageQ is the tx-composable core of UpdateDocPage — every read
// (existing row, parent chain, feature image) and every write (page update,
// revision snapshot) runs through q, so a batch of moves commits as one
// transaction and validates against its own earlier writes.
func (s *Service) updateDocPageQ(ctx context.Context, q *gen.Queries, id pgtype.UUID, req UpdateDocPageRequest) (docPageUpdateOutcome, error) {
	var out docPageUpdateOutcome

	// Single fetch drives fallbacks, transition checks, hierarchy validation,
	// and cache invalidation.
	existing, err := getByIDQ(ctx, q, id)
	if err != nil {
		return out, fmt.Errorf("fetching existing page: %w", err)
	}

	// Trashed pages are read-only — restore before editing (Rule 11).
	if existing.DeletedAt.Valid {
		return out, errPageDeleted
	}

	// Status: absent preserves the stored status (§44 amendment 2 — an absent
	// status silently resetting to draft was the unpublish bug).
	status := existing.ReviewStatus

	if req.ReviewStatus != "" {
		if !ValidReviewStatuses[req.ReviewStatus] {
			return out, fmt.Errorf("%w: review_status %q", errpkg.ErrInvalid, req.ReviewStatus)
		}

		if req.ReviewStatus != existing.ReviewStatus && !patchAllowedStatuses[req.ReviewStatus] {
			return out, fmt.Errorf("%w: %q requires the approve/publish endpoints", errpkg.ErrInvalidStatusTransition, req.ReviewStatus)
		}

		status = req.ReviewStatus
	}

	// Preserve existing content when the request doesn't include it (e.g. status-only toggle).
	// BUG-011 fix: use req.Content directly as []byte (same as CreateDocPage),
	// do NOT double-encode with json.Marshal(string(...)).
	contentBytes := req.Content
	if contentBytes == nil {
		contentBytes = existing.Content
	}

	if len(contentBytes) > maxDocContentBytes {
		return out, fmt.Errorf("%w: content exceeds %d bytes", errpkg.ErrInvalid, maxDocContentBytes)
	}

	title := req.Title
	if title == "" {
		title = existing.Title
	}

	// Audience: absent preserves; a move re-validates and invalidates both
	// audience caches.
	audience := existing.Audience

	if req.Audience != nil && *req.Audience != "" && *req.Audience != existing.Audience {
		if !ValidAudiences[*req.Audience] {
			return out, fmt.Errorf("%w: audience %q", errpkg.ErrInvalid, *req.Audience)
		}

		audience = *req.Audience
	}

	// Slug: absent preserves; a rename is re-validated (including the
	// reserved list) against the target audience.
	slug := existing.Slug

	if req.Slug != nil && strings.TrimSpace(*req.Slug) != "" {
		candidate := slugify(*req.Slug)
		if candidate != existing.Slug {
			if err := validateDocSlug(audience, candidate); err != nil {
				return out, err
			}

			slug = candidate
		}
	}

	position := existing.Position
	if req.Position != nil {
		position = *req.Position
	}

	parentID := existing.ParentID
	if req.ParentID != nil {
		parentID = pgtype.UUID{}

		if *req.ParentID != "" {
			if err := parentID.Scan(*req.ParentID); err != nil {
				return out, fmt.Errorf("%w: parent_id %q", errpkg.ErrInvalid, *req.ParentID)
			}
		}
	}

	// Same-audience-parent invariant: validate whenever an effective parent
	// exists AND it was just supplied OR the audience moved — an audience
	// change must not silently leave a cross-audience parent behind (the
	// caller must clear parent_id or pick one in the new audience).
	if parentID.Valid && (req.ParentID != nil || audience != existing.Audience) {
		if err := s.validateParentQ(ctx, q, id, parentID, audience); err != nil {
			return out, err
		}
	}

	// Optimistic lock: expected_updated_at must still match the stored row.
	var expectedUpdatedAt pgtype.Timestamptz

	if req.ExpectedUpdatedAt != nil && *req.ExpectedUpdatedAt != "" {
		t, err := time.Parse(time.RFC3339, *req.ExpectedUpdatedAt)
		if err != nil {
			return out, fmt.Errorf("%w: expected_updated_at must be RFC3339", errpkg.ErrInvalid)
		}

		expectedUpdatedAt = pgtype.Timestamptz{Time: t, Valid: true}
	}

	// §44 amendment 3: editing an approved page's title or content voids the
	// approval — the reviewer approved a different artifact. The page demotes
	// to in_review and the review stamp clears so "Last reviewed" never
	// describes content that wasn't actually reviewed. Organizational moves
	// (slug/category/parent/position/audience) don't demote. Published pages
	// are unaffected — published edits go live by design.
	clearReview := false

	if existing.ReviewStatus == "approved" &&
		(title != existing.Title || !docContentEqual(contentBytes, existing.Content)) {
		if status == "approved" {
			status = "in_review"
		}

		clearReview = true
	}

	// Taxonomy: a nil field preserves the stored value; "" clears it (§44
	// amendment). Subcategory is independent of category — a page may move to
	// a different category while keeping or clearing its subcategory.
	category := existing.Category

	if req.Category != nil {
		if category, err = normalizeTaxonomy(req.Category); err != nil {
			return out, err
		}
	}

	subcategory := existing.Subcategory

	if req.Subcategory != nil {
		if subcategory, err = normalizeTaxonomy(req.Subcategory); err != nil {
			return out, err
		}
	}

	featureImage, err := s.resolveFeatureImageQ(ctx, q, req.FeatureImageID, existing.FeatureImageID)
	if err != nil {
		return out, err
	}

	// §44 amendment 5: snapshot the write as a revision only when the
	// history-captured fields actually changed — organizational moves
	// (slug/category/parent/position/audience) never version.
	writeRevision := revisionRequired(existing.DocPage, title, contentBytes, featureImage)

	rows, uerr := q.UpdateDocPage(ctx, gen.UpdateDocPageParams{
		ID: id,

		Title:             title,
		Content:           contentBytes,
		ReviewStatus:      status,
		Slug:              slug,
		ParentID:          parentID,
		Position:          position,
		Audience:          audience,
		Category:          category,
		Subcategory:       subcategory,
		FeatureImageID:    featureImage,
		ExpectedUpdatedAt: expectedUpdatedAt,
		ClearReview:       &clearReview,
	})
	if uerr != nil {
		return out, fmt.Errorf("updating doc page: %w", mapWriteErr(uerr))
	}

	if rows == 0 {
		out.rows = 0
		return out, nil // stale-write guard handled by the caller
	}

	if writeRevision {
		var createdBy pgtype.UUID
		if u := auth.FromContext(ctx); u != nil {
			createdBy = u.UserID
		}

		if err := insertRevisionPruned(ctx, q, gen.InsertDocPageRevisionParams{
			DocPageID:      id,
			Title:          title,
			Content:        contentBytes,
			FeatureImageID: featureImage,
			Summary:        req.Summary,
			CreatedBy:      createdBy,
		}); err != nil {
			return out, err
		}
	}

	out.rows = rows
	out.oldAudience = existing.Audience
	out.oldSlug = existing.Slug
	out.newAudience = audience
	out.newSlug = slug
	out.coordsChange = audience != existing.Audience || slug != existing.Slug

	return out, nil
}

// UpdateDocPage applies a single page edit in its own writer transaction.
func (s *Service) UpdateDocPage(ctx context.Context, id pgtype.UUID, req UpdateDocPageRequest) error {
	var out docPageUpdateOutcome

	err := s.withWriteTx(ctx, func(q *gen.Queries) error {
		var uerr error
		out, uerr = s.updateDocPageQ(ctx, q, id, req)
		return uerr
	})
	if err != nil {
		return err
	}

	if out.rows == 0 {
		// The WHERE guard rejected the write. If the page still exists, the
		// expected_updated_at precondition failed — stale write.
		if _, gerr := s.store.getByID(ctx, id); gerr != nil {
			return fmt.Errorf("fetching existing page: %w", gerr)
		}

		return fmt.Errorf("%w: page was modified since %s", errpkg.ErrStaleWrite, *req.ExpectedUpdatedAt)
	}

	// Invalidate nav + the page caches at both the old and new coordinates
	// (BUG-016 fix extended to slug/audience moves).
	s.invalidateCache(ctx, out.oldAudience, out.oldSlug)

	if out.coordsChange {
		s.invalidateCache(ctx, out.newAudience, out.newSlug)
	}

	return nil
}

// OrganizeEntry is one nav-tree move in a batch reorganization.
type OrganizeEntry struct {
	ID       pgtype.UUID
	ParentID *pgtype.UUID
	Position int32
}

// OrganizeDocPages applies a batch of nav-tree moves in ONE writer
// transaction — the agent's docs.organize tool reorganizes many pages at
// once, and a mid-batch failure must roll the whole reorganization back
// rather than strand a partial tree behind an error result. Parent-chain
// validation reads through the transaction, so moves within one batch see
// each other (a batch that swaps two subtrees validates correctly, and a
// batch that creates a cycle across two moves is rejected).
func (s *Service) OrganizeDocPages(ctx context.Context, entries []OrganizeEntry) error {
	outcomes := make([]docPageUpdateOutcome, 0, len(entries))

	err := s.withWriteTx(ctx, func(q *gen.Queries) error {
		for _, e := range entries {
			req := UpdateDocPageRequest{Position: &e.Position}

			if e.ParentID != nil {
				str := e.ParentID.String()
				req.ParentID = &str
			}

			out, uerr := s.updateDocPageQ(ctx, q, e.ID, req)
			if uerr != nil {
				return uerr
			}

			if out.rows == 0 {
				return fmt.Errorf("%w: page %s no longer exists", errpkg.ErrInvalid, e.ID)
			}

			outcomes = append(outcomes, out)
		}

		return nil
	})
	if err != nil {
		return err
	}

	seen := make(map[string]bool)
	for _, out := range outcomes {
		for _, coords := range [][2]string{{out.oldAudience, out.oldSlug}, {out.newAudience, out.newSlug}} {
			key := coords[0] + "/" + coords[1]
			if !seen[key] {
				seen[key] = true
				s.invalidateCache(ctx, coords[0], coords[1])
			}
		}
	}

	return nil
}

// GetDocPageBySlugAnyStatus returns a page regardless of review status.
// Editor preview only — callers must hold docs.admin (§44 amendment 2).
// Never cached: preview must reflect the latest row.
func (s *Service) GetDocPageBySlugAnyStatus(ctx context.Context, audience, slug, lang string) (*DocPage, error) {
	lang, err := normalizeDocLang(lang)
	if err != nil {
		return nil, err
	}
	page, err := s.store.getBySlugAnyStatus(ctx, audience, slug, lang)
	if err != nil {
		return nil, err
	}

	return toDocPage(page), nil
}

// GetDocPageFeedback returns aggregate helpful counters plus the requesting
// user's recorded vote for a published page (§44 amendment 2). userID may be
// invalid for guests — my_vote is simply nil.
func (s *Service) GetDocPageFeedback(ctx context.Context, audience, slug string, userID pgtype.UUID) (*DocFeedback, error) {
	return s.getDocPageFeedback(ctx, audience, slug, userID, false)
}

// getDocPageFeedback backs both feedback reads; write=true routes to the
// writer pool so a POST response reflects the just-recorded vote.
func (s *Service) getDocPageFeedback(ctx context.Context, audience, slug string, userID pgtype.UUID, write bool) (*DocFeedback, error) {
	row, err := s.store.getFeedback(ctx, audience, slug, userID, write)
	if err != nil {
		return nil, err
	}

	return &DocFeedback{
		PageID:     row.PageID.String(),
		HelpfulYes: row.HelpfulYes,
		HelpfulNo:  row.HelpfulNo,
		MyVote:     row.MyVote,
	}, nil
}

// ApproveDocPage sets review_status to 'approved' and records the reviewer
// (§44). Allowed from draft/in_review (and is a no-op when already approved);
// approving a published page would silently demote it, so that is rejected
// (§44 amendment 2). AI-generated pages may be self-reviewed — the approval
// transition additionally stamps hitl_reviewed_* for ADR-088 provenance.
func (s *Service) ApproveDocPage(ctx context.Context, id, reviewerID pgtype.UUID) error {
	statusRow, err := s.store.getStatus(ctx, id)
	if err != nil {
		return fmt.Errorf("fetching current status: %w", err)
	}

	// Trashed pages can't transition — restore first (Rule 11).
	if statusRow.DeletedAt.Valid {
		return errPageDeleted
	}

	currentStatus := statusRow.ReviewStatus

	if currentStatus == "published" {
		return fmt.Errorf("%w: page is already published — unpublish to draft first", errpkg.ErrInvalidStatusTransition)
	}

	if err := s.store.updateStatus(ctx, gen.UpdateDocPageStatusParams{
		ID: id,

		ReviewStatus:   "approved",
		LastReviewedBy: reviewerID,
	}); err != nil {
		return err
	}

	// Invalidate caches for this page.
	existing, err := s.store.getByID(ctx, id)
	if err == nil {
		s.invalidateCache(ctx, existing.Audience, existing.Slug)
	} else {
		s.invalidateAllPageCaches(ctx)
	}

	return nil
}

// PublishDocPage sets review_status to 'published'. Requires current status = 'approved' (§44).
func (s *Service) PublishDocPage(ctx context.Context, id, reviewerID pgtype.UUID) error {
	// Validate status transition: must be 'approved' before publishing.
	statusRow, err := s.store.getStatus(ctx, id)
	if err != nil {
		return fmt.Errorf("fetching current status: %w", err)
	}

	// Trashed pages can't transition — restore first (Rule 11).
	if statusRow.DeletedAt.Valid {
		return errPageDeleted
	}

	currentStatus := statusRow.ReviewStatus

	if currentStatus != "approved" {
		return fmt.Errorf("%w: cannot publish status %q, must be 'approved'", errpkg.ErrInvalidStatusTransition, currentStatus)
	}

	if err := s.store.updateStatus(ctx, gen.UpdateDocPageStatusParams{
		ID: id,

		ReviewStatus:   "published",
		LastReviewedBy: reviewerID,
	}); err != nil {
		return err
	}

	// Invalidate caches for this page.
	existing, err := s.store.getByID(ctx, id)
	if err == nil {
		s.invalidateCache(ctx, existing.Audience, existing.Slug)
	} else {
		s.invalidateAllPageCaches(ctx)
	}

	return nil
}

// DeleteDocPage soft-deletes a documentation page (Rule 11): the row keeps
// its (audience, slug) claim, drops out of every public read path, and stays
// restorable until an admin.hard_delete-gated ?force=true call removes it.
func (s *Service) DeleteDocPage(ctx context.Context, id pgtype.UUID) error {
	existing, err := s.store.getByID(ctx, id)
	if err != nil {
		return err // ErrNoRows → 404: the page genuinely doesn't exist.
	}

	// Idempotent: already trashed is the desired end state — a repeat
	// soft-delete (or a bulk op raced by another admin) is a no-op success,
	// not a failure. Invalidate again anyway: the first deleter's
	// invalidation is best-effort and a redundant DEL is cheap.
	if existing.DeletedAt.Valid {
		s.invalidateCache(ctx, existing.Audience, existing.Slug)
		return nil
	}

	rows, err := s.store.softDelete(ctx, id)
	if err != nil {
		return err
	}
	if rows == 0 {
		// Lost a race between the read and the update — distinguish
		// "trashed by the racing delete" (goal achieved) from "hard-deleted
		// out from under us" (truly gone).
		latest, gerr := s.store.getByID(ctx, id)
		if gerr != nil || !latest.DeletedAt.Valid {
			return pgx.ErrNoRows
		}

		return nil
	}

	s.invalidateCache(ctx, existing.Audience, existing.Slug)

	return nil
}

// HardDeleteDocPage permanently removes a page — Rule 11 restricts this to
// rows already in the trash; the route additionally gates on admin.hard_delete
// via rbac.RequireForceDelete. Revisions and votes cascade with the row.
func (s *Service) HardDeleteDocPage(ctx context.Context, id pgtype.UUID) error {
	existing, err := s.store.getByID(ctx, id)
	if err != nil {
		return err
	}
	if !existing.DeletedAt.Valid {
		return errpkg.ErrNotDeleted
	}

	s.invalidateCache(ctx, existing.Audience, existing.Slug)

	return s.store.hardDelete(ctx, id)
}

// RestoreDocPage clears deleted_at, returning the page to its prior
// audience/slug/nav position. The handler re-enqueues a search index for
// published pages after a successful restore.
func (s *Service) RestoreDocPage(ctx context.Context, id pgtype.UUID) (*DocPage, error) {
	existing, err := s.store.getByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !existing.DeletedAt.Valid {
		return nil, fmt.Errorf("%w: page is not in the trash", errpkg.ErrInvalidStatusTransition)
	}

	if _, err := s.store.restore(ctx, id); err != nil {
		return nil, err
	}

	s.invalidateCache(ctx, existing.Audience, existing.Slug)

	// Re-fetch so the returned DTO reflects the cleared deleted_at rather
	// than the pre-restore row read above.
	restored, err := s.store.getByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return toDocPage(restored), nil
}

// toDocPage converts a docPageRow to our API type, resolving the media
// join columns to a served feature image URL (§44 amendment 5).
func toDocPage(r docPageRow) *DocPage {
	p := r.DocPage
	var content json.RawMessage
	if len(p.Content) > 0 {
		content = p.Content
	}

	return &DocPage{
		ID:              p.ID.String(),
		Title:           p.Title,
		Slug:            p.Slug,
		Audience:        p.Audience,
		Content:         content,
		AIGenerated:     p.AiGenerated,
		AIModel:         p.AiModel,
		AIGeneratedAt:   timestamptzPtr(p.AiGeneratedAt),
		HitlReviewedBy:  uuidPtr(p.HitlReviewedBy),
		HitlReviewedAt:  timestamptzPtr(p.HitlReviewedAt),
		ReviewStatus:    p.ReviewStatus,
		LastReviewedBy:  uuidPtr(p.LastReviewedBy),
		LastReviewedAt:  timestamptzPtr(p.LastReviewedAt),
		ParentID:        uuidPtr(p.ParentID),
		Position:        p.Position,
		Category:        p.Category,
		Subcategory:     p.Subcategory,
		HelpfulYes:      p.HelpfulYes,
		HelpfulNo:       p.HelpfulNo,
		FeatureImageID:  uuidPtr(p.FeatureImageID),
		FeatureImageURL: docMediaURL(r.FeatureImageBucket, r.FeatureImagePath),
		// Phase 08.03: the row's actual language — 'en' when the query fell
		// back to the source row, which the docs app reads as "not yet
		// translated".
		ContentLang: p.LangCode,
		CreatedAt:   p.CreatedAt.Time.Format(time.RFC3339Nano),
		UpdatedAt:   p.UpdatedAt.Time.Format(time.RFC3339Nano),
		DeletedAt:   timestamptzPtr(p.DeletedAt),
	}
}

// uuidPtr returns a string pointer from a pgtype.UUID, or nil if the UUID is zero.
func uuidPtr(u pgtype.UUID) *string {
	if !u.Valid {
		return nil
	}

	s := u.String()

	return &s
}

// timestamptzPtr returns a formatted time string pointer, or nil if not valid.
func timestamptzPtr(t pgtype.Timestamptz) *string {
	if !t.Valid {
		return nil
	}

	// RFC3339Nano keeps microsecond precision — updated_at round-trips through
	// PATCH expected_updated_at and must compare equal to the stored
	// timestamptz (§44 amendment 2).
	s := t.Time.Format(time.RFC3339Nano)

	return &s
}

// nonSlugChars matches runs of characters that are not valid slug segments —
// slugify output always satisfies docSlugRe (or is empty).
var nonSlugChars = regexp.MustCompile(`[^a-z0-9]+`)

// slugify converts a title into a URL-safe slug: lowercase alphanumeric
// segments joined by single dashes (the docSlugRe shape).
func slugify(s string) string {
	return slugpkg.Slugify(s)
}

// GenerateDraft creates a doc page draft via the Content Agent (ADR-088).
// The draft is inserted with ai_generated=true, review_status='in_review'
// (§44 amendment 2) — it lands directly in the HITL review queue and
// requires human approval before publication.
// // When an AI dispatcher is wired (SetDispatcher), the method calls the AI
// Gateway via the "content_generation" category. If the dispatcher is nil,
// the draft is still created with the prompt as content so a reviewer can
// fill it manually (graceful degradation).
func (s *Service) GenerateDraft(ctx context.Context, input GenerateDraftRequest) (GenerateDraftResponse, error) {
	if input.Title == "" {
		return GenerateDraftResponse{}, errors.New("title is required")
	}

	slug := input.Slug
	if slug == "" {
		slug = slugify(input.Title)
	}

	audience := input.Audience
	if audience == "" {
		audience = "users"
	}

	// Build the prompt sent to the Content Agent.
	prompt := input.Prompt
	if prompt == "" {
		prompt = fmt.Sprintf("Generate documentation for: %s (audience: %s)", input.Title, audience)
	}

	// ai_prompt_hash = SHA256(prompt) for audit traceability.
	sum := sha256.Sum256([]byte(prompt))
	promptHash := hex.EncodeToString(sum[:])
	_ = promptHash // stored in content for audit; doc_pages has no ai_prompt_hash column

	// Call the AI Gateway when a dispatcher is wired.
	generatedText := prompt
	aiModel := "content-agent"

	if s.dispatcher != nil {
		resp, aiErr := s.dispatcher.Dispatch(ctx, "content_generation", ai.Request{
			Category: "content_generation",
			Payload: map[string]any{
				"prompt": prompt,

				"guide_type": "doc_page",
			},
		})
		if aiErr != nil {
			return GenerateDraftResponse{}, fmt.Errorf("docs: AI generation failed: %w", aiErr)
		}

		if text, ok := resp.Raw["text"].(string); ok {
			generatedText = text
		} else if text, ok := resp.Raw["content"].(string); ok {
			generatedText = text
		} else if text, ok := resp.Raw["output"].(string); ok {
			generatedText = text
		}

		// ADR-088 provenance: record the producing model when the gateway
		// reports it, falling back to the pipeline name.
		if m, ok := resp.Raw["model"].(string); ok && m != "" {
			aiModel = m
		} else if m, ok := resp.Raw["model_used"].(string); ok && m != "" {
			aiModel = m
		}

		slog.Info("docs: AI Gateway generated draft", "title", input.Title, "audience", audience)
	}

	// Store the generated markdown as a JSON string body, not a TipTap doc:
	// the Content Agent emits markdown, and stuffing it into a single
	// paragraph node rendered the raw `##`/`-`/fence characters as one
	// run-on paragraph. The docs renderer's string-content path (marked +
	// sanitize) produces real headings/lists/code blocks, the admin editor
	// round-trips string bodies verbatim ('markdown' kind), and the docs
	// editor seeds from the rendered HTML — so structure survives the whole
	// authoring loop.
	contentBytes, err := json.Marshal(generatedText)
	if err != nil {
		return GenerateDraftResponse{}, fmt.Errorf("docs: marshal draft content: %w", err)
	}

	// Create the draft through CreateDocPage so slug/audience/taxonomy/
	// content-size validation and cache invalidation stay in one place —
	// a direct store write here previously skipped all of it.
	id, err := s.CreateDocPage(ctx, CreateDocPageRequest{
		Title:        input.Title,
		Slug:         slug,
		Audience:     audience,
		Content:      contentBytes,
		AIGenerated:  true,
		AIModel:      &aiModel,
		ReviewStatus: "in_review",
		Position:     0,
		Category:     &input.Category,
		Subcategory:  &input.Subcategory,
	})
	if err != nil {
		return GenerateDraftResponse{}, fmt.Errorf("docs: generate draft: %w", err)
	}

	return GenerateDraftResponse{
		Status:  "accepted",
		Message: "Content Agent draft created in 'in_review' status. Review and approve to publish.",
		PageID:  id.String(),
	}, nil
}

// ---------------------------------------------------------------------------
// §44 amendment 5 — feature image + revision history
// ---------------------------------------------------------------------------

// docMediaURL builds the served image URL for a media row's storage coords —
// same mediaURL helper pattern as blog's cover_image_url.
func docMediaURL(bucket, path *string) string {
	if bucket == nil || path == nil || *bucket == "" || *path == "" {
		return ""
	}

	return media.MediaURL(*bucket, *path, media.ImageProxyOpts{})
}

// resolveFeatureImage validates a request's feature_image_id: nil preserves
// the fallback, "" clears (NULL), a uuid must reference a live media row.
func (s *Service) resolveFeatureImage(ctx context.Context, raw *string, fallback pgtype.UUID) (pgtype.UUID, error) {
	return s.resolveFeatureImageQ(ctx, s.store.read, raw, fallback)
}

// resolveFeatureImageQ is the tx-composable form of resolveFeatureImage.
func (s *Service) resolveFeatureImageQ(ctx context.Context, q *gen.Queries, raw *string, fallback pgtype.UUID) (pgtype.UUID, error) {
	if raw == nil {
		return fallback, nil
	}

	if *raw == "" {
		return pgtype.UUID{}, nil
	}

	var id pgtype.UUID
	if err := id.Scan(*raw); err != nil {
		return pgtype.UUID{}, fmt.Errorf("%w: feature_image_id %q", errpkg.ErrInvalid, *raw)
	}

	if _, err := q.GetMediaByID(ctx, id); err != nil {
		return pgtype.UUID{}, fmt.Errorf("%w: feature_image_id %q", errpkg.ErrInvalid, *raw)
	}

	return id, nil
}

// withWriteTx runs fn inside a writer-pool transaction so the page write and
// its revision snapshot commit or roll back together. When the store has no
// pool (unit tests), fn runs directly on the write queries.
func (s *Service) withWriteTx(ctx context.Context, fn func(q *gen.Queries) error) error {
	if s.store.pool == nil {
		return fn(s.store.write)
	}

	tx, err := s.store.BeginTx(ctx)
	if err != nil {
		return err
	}

	defer func() { _ = tx.Rollback(ctx) }()

	if err := fn(s.store.write.WithTx(tx)); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// revisionRequired reports whether a write changed the fields history
// captures — title, content, or feature image. Organizational moves
// (slug/category/parent/position/audience) never version; content compares
// semantically (§44 amendment 3) so a re-sent unchanged doc doesn't count.
func revisionRequired(existing gen.DocPage, title string, content []byte, featureImage pgtype.UUID) bool {
	if title != existing.Title {
		return true
	}

	if !docContentEqual(content, existing.Content) {
		return true
	}

	return featureImage != existing.FeatureImageID
}

// insertRevisionPruned writes a revision snapshot and prunes the page's
// history to the retention window in the same tx (§44 amendment 5: keep
// the 5 newest — current edition + last 4).
func insertRevisionPruned(ctx context.Context, q *gen.Queries, p gen.InsertDocPageRevisionParams) error {
	if _, err := q.InsertDocPageRevision(ctx, p); err != nil {
		return err
	}

	return q.PruneDocPageRevisions(ctx, p.DocPageID)
}

// docRevisionFromRow maps a revision row to the API DTO; includeContent
// controls whether the full content blob is returned (single-revision GET).
func docRevisionFromRow(r gen.DocPageRevision, maxVersion int32, includeContent bool) DocRevision {
	rev := DocRevision{
		ID:             r.ID.String(),
		DocPageID:      r.DocPageID.String(),
		Version:        r.Version,
		Title:          r.Title,
		Summary:        r.Summary,
		FeatureImageID: uuidPtr(r.FeatureImageID),
		CreatedBy:      uuidPtr(r.CreatedBy),
		CreatedAt:      r.CreatedAt.Time.Format(time.RFC3339Nano),
		Excerpt:        extractExcerpt(r.Content, excerptMaxLen),
		IsLatest:       r.Version == maxVersion,
	}
	if includeContent {
		rev.Content = r.Content
	}
	return rev
}

// ListDocPageRevisions returns a page's history newest-first (§44 amendment
// 5). items carry excerpt + is_latest; content stays on the single-get.
func (s *Service) ListDocPageRevisions(ctx context.Context, pageID pgtype.UUID, page, limit int32) ([]DocRevision, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if page <= 0 {
		page = 1
	}

	total, err := s.store.read.CountDocPageRevisions(ctx, pageID)
	if err != nil {
		return nil, 0, fmt.Errorf("counting revisions: %w", err)
	}

	maxV, err := s.store.read.GetDocPageMaxRevisionVersion(ctx, pageID)
	if err != nil {
		return nil, 0, fmt.Errorf("getting max revision version: %w", err)
	}

	rows, err := s.store.read.ListDocPageRevisions(ctx, gen.ListDocPageRevisionsParams{
		DocPageID:    pageID,
		ResultLimit:  limit,
		ResultOffset: (page - 1) * limit,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("listing revisions: %w", err)
	}

	items := make([]DocRevision, len(rows))
	for i, r := range rows {
		items[i] = docRevisionFromRow(r, maxV, false)
	}

	return items, total, nil
}

// GetDocPageRevision returns a single revision with its full content.
func (s *Service) GetDocPageRevision(ctx context.Context, revID pgtype.UUID) (*DocRevision, error) {
	r, err := s.store.read.GetDocPageRevision(ctx, revID)
	if err != nil {
		return nil, errpkg.ErrNotFound
	}

	maxV, err := s.store.read.GetDocPageMaxRevisionVersion(ctx, r.DocPageID)
	if err != nil {
		return nil, fmt.Errorf("getting max revision version: %w", err)
	}

	rev := docRevisionFromRow(r, maxV, true)

	return &rev, nil
}

// RestoreDocPageRevision copies a revision's title/content/feature_image
// back onto the page and snapshots the restore itself as a new revision —
// history is append-only, so the restore is auditable (§44 amendment 5).
// The amendment-3 demotion applies: restoring over an approved page voids
// the approval.
func (s *Service) RestoreDocPageRevision(ctx context.Context, pageID, revID pgtype.UUID, summary string, userID pgtype.UUID) error {
	existing, err := s.store.getByID(ctx, pageID)
	if err != nil {
		return fmt.Errorf("fetching existing page: %w", err)
	}

	rev, err := s.store.read.GetDocPageRevision(ctx, revID)
	if err != nil || rev.DocPageID != pageID {
		return errpkg.ErrNotFound
	}

	if summary == "" {
		summary = fmt.Sprintf("Restored from v%d", rev.Version)
	}

	status := existing.ReviewStatus
	clearReview := false

	if existing.ReviewStatus == "approved" &&
		(rev.Title != existing.Title || !docContentEqual(rev.Content, existing.Content)) {
		status = "in_review"
		clearReview = true
	}

	err = s.withWriteTx(ctx, func(q *gen.Queries) error {
		rows, uerr := q.UpdateDocPage(ctx, gen.UpdateDocPageParams{
			ID:             pageID,
			Title:          rev.Title,
			Content:        rev.Content,
			ReviewStatus:   status,
			Slug:           existing.Slug,
			ParentID:       existing.ParentID,
			Position:       existing.Position,
			Audience:       existing.Audience,
			Category:       existing.Category,
			Subcategory:    existing.Subcategory,
			FeatureImageID: rev.FeatureImageID,
			ClearReview:    &clearReview,
		})
		if uerr != nil {
			return fmt.Errorf("restoring doc page: %w", mapWriteErr(uerr))
		}

		if rows == 0 {
			return errpkg.ErrStaleWrite
		}

		return insertRevisionPruned(ctx, q, gen.InsertDocPageRevisionParams{
			DocPageID:      pageID,
			Title:          rev.Title,
			Content:        rev.Content,
			FeatureImageID: rev.FeatureImageID,
			Summary:        &summary,
			CreatedBy:      userID,
		})
	})
	if err != nil {
		return err
	}

	s.invalidateCache(ctx, existing.Audience, existing.Slug)

	return nil
}

// errRevisionIsLatest is returned when deleting a page's newest revision —
// the latest anchors history to the live page and is undeletable. The
// handler maps it to 409 revision_is_latest.
var errRevisionIsLatest = errors.New("latest revision cannot be deleted")

// errPageDeleted marks writes against a trashed page (Rule 11) — mapped to
// 409 doc_page_deleted in handleServiceError. The inverse check uses the
// shared errpkg.ErrNotDeleted sentinel.
var errPageDeleted = errors.New("page is in the trash — restore it first")

// DeleteDocPageRevision removes a non-latest revision (§44 amendment 5).
func (s *Service) DeleteDocPageRevision(ctx context.Context, revID pgtype.UUID) error {
	rev, err := s.store.read.GetDocPageRevision(ctx, revID)
	if err != nil {
		return errpkg.ErrNotFound
	}

	maxV, err := s.store.read.GetDocPageMaxRevisionVersion(ctx, rev.DocPageID)
	if err != nil {
		return fmt.Errorf("getting max revision version: %w", err)
	}

	if rev.Version >= maxV {
		return errRevisionIsLatest
	}

	rows, err := s.store.write.DeleteDocPageRevision(ctx, revID)
	if err != nil {
		return fmt.Errorf("deleting revision: %w", err)
	}

	if rows == 0 {
		return errpkg.ErrNotFound
	}

	return nil
}

// ClearDocPageRevisions wipes a page's entire history (§44 amendment 5).
// The next content-changing write restarts versioning at v1.
func (s *Service) ClearDocPageRevisions(ctx context.Context, pageID pgtype.UUID) error {
	if err := s.store.write.DeleteDocPageRevisions(ctx, pageID); err != nil {
		return fmt.Errorf("clearing revisions: %w", err)
	}

	return nil
}
