// Package search provides pluggable-engine search for JapaConnect.
// // The handlers file serves search endpoints: multi-index search, autocomplete,
// space-scoped search, tag-scoped search, and admin search analytics.
// When no search engine is configured the handler degrades gracefully
// to empty results so the server always boots and tests run without a search engine.
package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/content/visibility"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/docs"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/features"
	"github.com/jedafe/japa/internal/literals"
	rssmodel "github.com/jedafe/japa/internal/rss/model"
	vkcache "github.com/jedafe/japa/internal/valkey"
	"github.com/jedafe/japa/internal/visitor"
	"github.com/valkey-io/valkey-go/valkeycompat"
)

// defaultSearchLimit is the number of results returned per index when the
// client does not request a specific limit.
const defaultSearchLimit = 20

// maxSearchLimit caps the per-request limit to prevent abuse.
const maxSearchLimit = 100

// searchCacheTTL is the TTL for jc:cache:search:* keys. Short enough that
// new content appears quickly, long enough to absorb burst traffic on
// popular queries (BUG-010).
const searchCacheTTL = 2 * time.Minute

// maxSearchPageDepth mirrors the engine's pagination.maxTotalHits
// (Meilisearch default 1000): the deepest offset+limit window a query
// may request. Requests past it are downgraded, never an engine error.
const maxSearchPageDepth = 1000

// indexTypeByUID maps a search index UID to the result type label
// returned in the API response. Only indexes queried by the search endpoint
// appear here.
var indexTypeByUID = map[string]string{
	IndexPosts:             "content",
	IndexForumThreads:      "forum_thread",
	IndexSpaces:            "space",
	IndexUsers:             "user",
	IndexTags:              "tag",
	IndexKnowledgeArticles: "article",
	IndexAcademyTracks:     "course",
	IndexDocPages:          "doc_page",
	IndexOrganizations:     "organization",
	IndexWikiPages:         "wiki_page",
}

// searchAttributesToRetrieve limits each hit to the fields the response needs,
// keeping payloads small and the mapping logic simple. Includes type-specific
// fields per §54 (avatar_url, username, display_name, name, level,
// member_count, content_count, content_type, slug).
var searchAttributesToRetrieve = []string{
	"id", "title", "excerpt", "url",
	"content_type", "slug", "avatar_url",
	"username", "display_name", "name", "level",
	"member_count", "content_count", "category", "space_slug", "space_name",
	"entity_type", "entity_slug",
	// §07: verified flag + managed badge type surface on user/org results.
	"verified", "verification_type",
	// §41: author_user_id feeds the post-cache mutual-block filter — it is
	// fetched but never serialized (SearchResultItem.AuthorID is json:"-").
	"author_user_id",
}

// indexesWithRelevantCountries is the set of search indexes that carry
// a `relevant_countries` filterable attribute (ADR-064 + ADR-064a). The
// geo-boost filter is applied to these indexes only.
var indexesWithRelevantCountries = map[string]bool{
	IndexPosts:         true,
	IndexAcademyTracks: true,
	IndexWikiPages:     true,
}

// hasRelevantCountries returns true when the given index UID has a
// relevant_countries filterable attribute configured.
func hasRelevantCountries(indexUID string) bool {
	return indexesWithRelevantCountries[indexUID]
}

// publicDocAudiences is the set of doc_pages audiences readable without
// RBAC (§44 AudienceGates) — every audience except the gated admin and
// superadmin sections. The shared search/autocomplete surfaces are public,
// so doc_page hits must be limited to these audiences. Computed from the
// docs package's canonical order and gate map so it stays correct when new
// audiences are added.
var publicDocAudiences = func() []string {
	out := make([]string, 0, len(docs.AudienceOrder))
	for _, aud := range docs.AudienceOrder {
		if _, gated := docs.AudienceGates[aud]; !gated {
			out = append(out, aud)
		}
	}
	return out
}()

// searchSettingsReader is the subset of config.Settings the search handlers need.
type searchSettingsReader interface {
	GetIntOr(ctx context.Context, key string, fallback int) int
}

// literalResolver resolves {{...}} template literals in user-facing text
// fields (§14 Global Template Literals). Implemented by *literals.Catalog;
// nil disables resolution.
type literalResolver interface {
	ResolveFields(ctx context.Context, v any, rc literals.RenderContext)
}

// Handlers holds dependencies for search HTTP handlers.
// searchFeatureChecker is the minimal feature_flags reader contract;
// *features.Checker satisfies it. Local interface keeps search decoupled
// from internal/features (same pattern as searchSettingsReader).
type searchFeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
	EvalFlag(ctx context.Context, key string, sc features.CallerScope) features.EvalResult
}

type Handlers struct {
	engine       Engine
	queries      *gen.Queries
	writeQueries *gen.Queries // nil falls back to queries (tests); prod wires Writer
	settings     searchSettingsReader
	cache        valkeycompat.Cmdable // nil disables caching (tests)
	lit          literalResolver      // nil disables literal resolution (§14)
	flags        searchFeatureChecker // nil disables flag filtering (§42)
}

// NewHandlers creates Handlers backed by the given search engine.
// Pass nil to disable search at runtime — the handler returns empty results
// instead of querying the engine, which keeps tests and dev boot simple.
func NewHandlers(engine Engine) *Handlers {
	return &Handlers{engine: engine}
}

// SetFeatureChecker wires the feature flag resolver so results and
// suggestions belonging to disabled features are dropped (§42). Nil-safe.
func (h *Handlers) SetFeatureChecker(c searchFeatureChecker) {
	h.flags = c
}

// SetQueries injects the database queries for reads (block checks,
// analytics summaries). Bound to the reader pool in production.
func (h *Handlers) SetQueries(q *gen.Queries) {
	h.queries = q
}

// SetWriteQueries injects the writer-pool queries for search_analytics
// INSERTs — LogSearchQuery cannot run on the reader pool.
func (h *Handlers) SetWriteQueries(q *gen.Queries) {
	h.writeQueries = q
}

// SetSettings injects the hot-reloadable settings reader (AUDIT-BE-009).
func (h *Handlers) SetSettings(s searchSettingsReader) {
	h.settings = s
}

// SetCache injects a Valkey client for read-through search result caching
// (jc:cache:search:* per valkey-keys-catalog.md). nil disables caching.
func (h *Handlers) SetCache(c valkeycompat.Cmdable) {
	h.cache = c
}

// SetLiteralResolver injects the template-literal catalog so search and
// autocomplete result titles/excerpts render {{...}} placeholders (§14).
// Resolution happens post-cache so each request gets its own render context.
func (h *Handlers) SetLiteralResolver(l literalResolver) {
	h.lit = l
}

// resolveLiterals resolves {{...}} placeholders on a search DTO or slice.
// Best-effort — failures are logged inside the resolver.
func (h *Handlers) resolveLiterals(r *http.Request, v any) {
	if literals.IsRawRequest(r) {
		return
	}

	if h.lit == nil {
		return
	}

	h.lit.ResolveFields(r.Context(), v, literals.NewRequestContext(r, ""))
}

// searchCacheKey builds jc:cache:search:{}:{query_hash}:{type}:{geo}:{limit}:{page}:{sort}:{auth}:{posts_filter_hash}.
// The query is SHA-256 hashed to keep keys short and avoid storing raw user
// input in Valkey keys. geoCountry is included so visitors from different
// countries don't share a cached result set (ADR-064 geo-boost). page and sort
// are included so different pages/sort orders don't share a cached result set.
// The posts-filter params (content_type, space_id, tag_slug) are hashed into
// the key too — without them a ?content_type= request would be served the
// unfiltered cached set (different filters must never share an entry).
func searchCacheKey(query, typeFilter, geoCountry string, limit, offset int, sortExpr string, authenticated bool, postsFilter string) string {
	h := sha256.Sum256([]byte(query))
	queryHash := hex.EncodeToString(h[:16]) // 32-char hex, enough for uniqueness

	filterHash := sha256.Sum256([]byte(postsFilter))
	postsFilterHash := hex.EncodeToString(filterHash[:8]) // 16-char hex suffix

	// authenticated feeds the key: authed queries include users-index hits
	// while guest queries strip them, so sharing one entry would leak user
	// results to guests (and hide people hits from logged-in users).
	authBit := "0"
	if authenticated {
		authBit = "1"
	}

	return vkcache.MustKey("cache:search:%s:%s:%s:%s:%d:%d:%s:%s:%s", "", queryHash, typeFilter, geoCountry, limit, offset, sortExpr, authBit, postsFilterHash)
}

// SearchResultItem holds the type-specific fields for a search result. Per
// §54, each result type exposes its own field set. Fields are optional — only
// the fields relevant to the type are populated.
// //nolint:revive // exported: stutter naming is intentional.
type SearchResultItem struct {
	ID string `json:"id"`
	// AuthorID is the hit's author_user_id (content/forum_thread) or the
	// user id (user type). It backs §41 mutual-block filtering — applied
	// AFTER the shared result cache — and is never serialized.
	AuthorID     string `json:"-"`
	Title        string `json:"title,omitempty"`
	Excerpt      string `json:"excerpt,omitempty"`
	URL          string `json:"url,omitempty"`
	ContentType  string `json:"content_type,omitempty"`
	Slug         string `json:"slug,omitempty"`
	Username     string `json:"username,omitempty"`
	DisplayName  string `json:"display_name,omitempty"`
	AvatarURL    string `json:"avatar_url,omitempty"`
	Name         string `json:"name,omitempty"`
	Level        string `json:"level,omitempty"`
	MemberCount  *int32 `json:"member_count,omitempty"`
	ContentCount *int32 `json:"content_count,omitempty"`
	// §07 verification — populated on user/organization/space hits.
	Verified         bool   `json:"verified,omitempty"`
	VerificationType string `json:"verification_type,omitempty"`
	// §80 wiki metadata — populated only for wiki_page results.
	Category  string `json:"category,omitempty"`
	SpaceName string `json:"space_name,omitempty"`
}

// SearchResult represents a single search result. Per §54 the response shape
// is { type, item } where item holds the type-specific fields.
type SearchResult struct { //nolint:revive // stuttering type name preserved for API compatibility
	Type string           `json:"type"`
	Item SearchResultItem `json:"item"`
}

// ResultGroup holds a grouped bucket of results for one type (ADR-017).
// When grouping is active, the response contains top 2–3 results per category
// instead of a flat cross-index merge.
type ResultGroup struct {
	Type    string         `json:"type"`
	Results []SearchResult `json:"results"`
	Total   int            `json:"total"`
}

// SearchResponse is the API response for search. Per §54 + ADR-017 the
// response contains grouped results (top 2–3 per category) when no type
// filter is active, or a flat results list when a specific type is requested.
type SearchResponse struct { //nolint:revive // stuttering type name preserved for API compatibility
	Results []SearchResult `json:"results"`
	Groups  []ResultGroup  `json:"groups,omitempty"`
	Total   int            `json:"total"`
	TookMs  int64          `json:"took_ms"`
}

// searchPayload is the cacheable form of a multi-search response: the flat
// result list plus the per-type estimated totals. Totals are viewer-agnostic
// engine estimates so they are safe to share in the read-through cache —
// post-cache filters (§41 blocks, §42 feature flags) only shrink the result
// list, never the underlying match count.
type searchPayload struct {
	Results []SearchResult   `json:"results"`
	Totals  map[string]int64 `json:"totals"`
}

// Search handles GET /api/v1/search?q=...&type=...&limit=20.
// // It resolves the authenticated user and platform from the request context,
// validates the query and limit, then runs a multi-index engine search
// scoped to the platform. The optional type parameter filters which indexes
// are queried. Results are logged to search_analytics asynchronously.
func (h *Handlers) Search(w http.ResponseWriter, r *http.Request) {
	// OptionalAuth: guests can search published content (Phase 10.01 public
	// SSR search). A nil user is valid — user-scoped features (analytics
	// logging) are skipped. Ref: sections/13-search.md
	user := auth.FromContext(r.Context())

	query := r.URL.Query().Get("q")
	if query == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_query", "Query parameter 'q' is required")
		return
	}

	if len([]rune(query)) < 2 {
		errpkg.WriteError(w, http.StatusBadRequest, "query_too_short", "Query must be at least 2 characters")
		return
	}

	limit := parseLimit(r.URL.Query().Get("limit"))
	offset := parsePage(r.URL.Query().Get("page"), limit)
	sortExprs := parseSort(r.URL.Query().Get("sort"))
	typeFilter := typeFromParam(r.URL.Query().Get("type"))
	geoCountry := visitor.FromContext(r.Context()).ContentCountry

	// §54: ?geo=NG override takes precedence over the visitor's resolved
	// ContentCountry (used by the public search API for testing/locale).
	// ?geo=all is the explicit-global sentinel (ADR-064 §2): an empty
	// geoCountry skips the relevant_countries filter entirely — "ALL"
	// must never reach it, or only globally-tagged documents would match.
	if geoParam := r.URL.Query().Get("geo"); geoParam != "" {
		if strings.EqualFold(strings.TrimSpace(geoParam), "all") {
			geoCountry = ""
		} else if cc := visitor.NormalizeCountry(geoParam); cc != "" {
			geoCountry = cc
		}
		// Invalid values are ignored — same rule as the visitor resolver:
		// a malformed ?geo= is "no override", not a filter for a
		// nonexistent country.
	}

	// §54: build the extra posts-index filter from content_type, space_id,
	// and tag_slug params. These only apply to the posts index.
	extraPostFilter := buildPostFilter(r.URL.Query().Get("content_type"), r.URL.Query().Get("space_id"), r.URL.Query().Get("tag_slug"))

	// §54 RBAC: the users index requires authentication (privacy). Guests
	// can search content, spaces, tags, organizations, etc. but NOT users.
	// Enforcement strips IndexUsers AFTER index resolution so a guest
	// cannot smuggle it back via comma-separated types (e.g. ?type=content,user).
	authenticated := user != nil && user.UserID != (pgtype.UUID{})

	// Graceful degradation: no search engine configured or reachable.
	if h.engine == nil {
		errpkg.WriteJSON(w, http.StatusOK, map[string]any{
			"data": SearchResponse{Results: []SearchResult{}},
		})

		return
	}

	// Read-through Valkey cache (jc:cache:search:*, BUG-010). The cache key
	// includes the query hash, type filter, geo, limit, offset, sort, auth
	// flag, and posts-filter hash so identical queries are served from
	// cache. Uses distributed lock stampede protection (BUG-008) to
	// prevent thundering herd on popular queries.
	postsFilterKey := strings.Join([]string{ // \x1f (unit separator) cannot appear in user input, so joined values can never collide the way a "|" join could (e.g. "a|b"+"c" vs "a"+"b|c")
		r.URL.Query().Get("content_type"),
		r.URL.Query().Get("space_id"),
		r.URL.Query().Get("tag_slug"),
	}, "\x1f")
	// The canonical sort expression feeds the key, not the raw param —
	// ?sort=relevant, ?sort=, and ?sort=<garbage> all resolve to nil and
	// must share one cache entry rather than duplicate it.
	cacheKey := searchCacheKey(query, typeFilter, geoCountry, limit, offset, strings.Join(sortExprs, ","), authenticated, postsFilterKey)

	searchStart := time.Now()

	payload, err := vkcache.GetOrComputeCompat(r.Context(), h.cache, cacheKey, searchCacheTTL, func(ctx context.Context) (searchPayload, error) {
		indexes := searchTypeIndexes(typeFilter)
		// §54: guests cannot search the users index — strip it after type
		// resolution so no ?type= combination can smuggle it back in.
		if !authenticated {
			indexes = slices.DeleteFunc(indexes, func(uid string) bool { return uid == IndexUsers })
		}

		results, totals, err := h.runMultiSearchFiltered(ctx, query, limit, offset, sortExprs, indexes, geoCountry, extraPostFilter, nil)
		if err != nil {
			return searchPayload{}, err
		}

		return searchPayload{Results: results, Totals: totals}, nil
	})
	if err != nil {
		slog.Warn("search query failed", "query", query, "error", err)
		errpkg.WriteError(w, http.StatusServiceUnavailable, "search_unavailable", "Search is temporarily unavailable")

		return
	}

	results := payload.Results
	if results == nil {
		results = []SearchResult{}
	}

	// §41 (BLK-006): drop results authored by users with a mutual block
	// against the viewer. Applied AFTER the shared cache because the cached
	// slice is viewer-agnostic. Best-effort: a lookup failure keeps results.
	if authenticated {
		results = h.filterBlockedAuthors(r.Context(), user.UserID, results)
	}

	// §42: drop results belonging to disabled features — indexed content
	// from a feature that was switched off must not keep surfacing in
	// search (the routes it links to return 404).
	results = h.filterDisabledFeatureResults(r.Context(), features.ScopeForRequest(h.flags, r), results)

	tookMs := time.Since(searchStart).Milliseconds()

	// ADR-017: when no type filter is active, group results by type (top 2-3
	// per category) instead of returning a flat cross-index merge. When a
	// specific type is requested, return a flat results list. `total` is the
	// engine's estimated match count (sum of per-index estimatedTotalHits),
	// not the fetched hit count — clients use it for "See all N" links and
	// pagination, so it must reflect the true match size.
	total := 0
	for _, n := range payload.Totals {
		total += int(n)
	}

	resp := SearchResponse{
		Results: results,
		Total:   total,
		TookMs:  tookMs,
	}
	if typeFilter == "" {
		resp.Groups = groupResults(results, payload.Totals)
		// When grouping, results is still populated for clients that prefer
		// the flat view, but groups is the canonical field per ADR-017.
	}

	// §14: resolve post-cache so each request renders literals with its own
	// geo/time context — the cached payload must stay unresolved.
	h.resolveLiterals(r, &resp)

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": resp,
	})

	// Log search analytics asynchronously (fire-and-forget). Guests have a
	// zero UUID — the analytics row is still written for aggregate metrics.
	var userID pgtype.UUID
	if user != nil && user.UserID != (pgtype.UUID{}) {
		userID = user.UserID
	}

	// §54: results_count is the match count (TotalHits), not the fetched
	// slice length — a paginated request past the last page must not log
	// results_count=0 or the admin zero-result report fills with false
	// positives.
	h.logSearchAsync(r.Context(), query, total, userID, typeFilter)
}

// parseSpaceSearchFilter parses the §05/§54 SpaceCombobox filter parameter.
// The documented form is filter=level:city; comma-separated levels are the
// geo-picker extension (filter=level:country,state,city). Unknown filter keys
// are rejected rather than silently ignored — a typo would otherwise broaden
// the picker to every space and look like a search-quality bug.
func parseSpaceSearchFilter(raw string) (FilterExpr, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if !strings.HasPrefix(raw, "level:") {
		return nil, fmt.Errorf("unsupported space search filter %q", raw)
	}
	parts := strings.Split(strings.TrimPrefix(raw, "level:"), ",")
	levels := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		level := strings.ToLower(strings.TrimSpace(part))
		if level == "" {
			continue
		}
		if !seen[level] {
			seen[level] = true
			levels = append(levels, level)
		}
	}
	if len(levels) == 0 {
		return nil, fmt.Errorf("space search level filter is empty")
	}
	if len(levels) == 1 {
		return Eq{Field: "level", Value: levels[0]}, nil
	}
	return In{Field: "level", Values: levels}, nil
}

// SearchSpaces handles GET /api/v1/spaces/search — the same multi-search
// pipeline as Search, with the type filter pinned to "space".
// // §54: space search is public (guests can search). Uses OptionalAuth so a
// nil user is valid — analytics logging is skipped for guests.
func (h *Handlers) SearchSpaces(w http.ResponseWriter, r *http.Request) {
	user := auth.FromContext(r.Context())

	query := r.URL.Query().Get("q")
	if query == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_query", "Query parameter 'q' is required")
		return
	}

	if len([]rune(query)) < 2 {
		errpkg.WriteError(w, http.StatusBadRequest, "query_too_short", "Query must be at least 2 characters")
		return
	}

	limit := parseLimit(r.URL.Query().Get("limit"))
	offset := parsePage(r.URL.Query().Get("page"), limit)
	sortExprs := parseSort(r.URL.Query().Get("sort"))
	spaceFilter, err := parseSpaceSearchFilter(r.URL.Query().Get("filter"))
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_filter", "filter must use level:<level> (comma-separated levels are supported)")
		return
	}

	if h.engine == nil {
		errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": SearchResponse{Results: []SearchResult{}}})
		return
	}

	results, totals, err := h.runMultiSearchFiltered(r.Context(), query, limit, offset, sortExprs, []string{IndexSpaces}, "", nil, spaceFilter)
	if err != nil {
		slog.Warn("space search query failed", "query", query, "error", err)
		errpkg.WriteError(w, http.StatusServiceUnavailable, "search_unavailable", "Search is temporarily unavailable")

		return
	}

	h.resolveLiterals(r, &results)

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": SearchResponse{Results: results, Total: int(totals["space"])}})

	// Analytics logging — skip for guests (nil or zero UUID). Match count,
	// not fetched-slice length (same §54 results_count rule as Search).
	if user != nil && user.UserID != (pgtype.UUID{}) {
		h.logSearchAsync(r.Context(), query, int(totals["space"]), user.UserID, "space")
	}
}

// contentTypeFilterExpr builds the posts-index content_type filter. §54
// shows single values, but comma-separated content_type is a natural
// extension — e.g. "discussion,forum_thread" covers both anchored
// discussion containers and real forum threads (both are contents rows
// in the posts index). Multiple values become an IN. Returns nil when
// every segment is blank.
func contentTypeFilterExpr(contentType string) FilterExpr {
	values := make([]string, 0, 4)

	for _, p := range strings.Split(contentType, ",") {
		if v := strings.TrimSpace(p); v != "" {
			values = append(values, v)
		}
	}

	switch len(values) {
	case 0:
		return nil
	case 1:
		return Eq{Field: "content_type", Value: values[0]}
	default:
		return In{Field: "content_type", Values: values}
	}
}

// buildPostFilter builds the extra posts-index filter for the §54
// ?content_type, ?space_id, and ?tag_slug params. Returns nil when none are
// set so no extra filter is applied. tag_slugs is an array attribute — Eq is
// membership on array fields.
func buildPostFilter(contentType, spaceID, tagSlug string) FilterExpr {
	var parts []FilterExpr
	if f := contentTypeFilterExpr(contentType); f != nil {
		parts = append(parts, f)
	}

	if spaceID != "" {
		parts = append(parts, Eq{Field: "space_id", Value: spaceID})
	}

	if tagSlug != "" {
		parts = append(parts, Eq{Field: "tag_slugs", Value: tagSlug})
	}

	return andAll(parts...)
}

// runMultiSearchFiltered queries indexes filtered by type. When typeFilter
// is empty, all indexes are queried (original behavior). geoCountry, when
// non-empty, adds a soft boost for academy_tracks results whose
// relevant_countries array contains the visitor's country (ADR-064).
// extraPostFilter, when non-nil, is appended to the posts index filter
// (supports §54 ?content_type, ?space_id, ?tag_slug params). extraSpaceFilter,
// when non-nil, is appended to the spaces index filter (§05/§54
// ?filter=level:...). offset is the zero-based pagination offset (§54 ?page=).
// sortExprs, when non-nil, is passed to the engine as the sort expression
// (§54 ?sort=).
func (h *Handlers) runMultiSearchFiltered(ctx context.Context, query string, limit, offset int, sortExprs []string, indexes []string, geoCountry string, extraPostFilter FilterExpr, extraSpaceFilter FilterExpr) ([]SearchResult, map[string]int64, error) {
	// A type filter with no backing index (e.g. "organization" before its
	// index is provisioned) yields no queries. Short-circuit to empty
	// results instead of issuing a zero-query multi-search, which engines
	// may reject.
	if len(indexes) == 0 {
		return []SearchResult{}, map[string]int64{}, nil
	}

	queries := make([]Query, len(indexes))

	for i, idx := range indexes {
		filters := []FilterExpr{}
		// BUG-045: the spaces index carries `status` — never surface
		// suspended/archived/draft spaces in search (visibility is not an
		// index attribute; non-public spaces are simply never indexed).
		if idx == IndexSpaces {
			filters = append(filters, Eq{Field: "status", Value: "active"})
			if extraSpaceFilter != nil {
				filters = append(filters, extraSpaceFilter)
			}
		}

		// Posts index: never surface drafts, scheduled, archived, or
		// auto-hidden content. Index-time gating keeps non-published rows
		// out, but stale docs indexed before the gate must stay hidden.
		if idx == IndexPosts {
			filters = append(filters, Eq{Field: "status", Value: "published"})
		}

		// Organizations and wiki pages remove ineligible rows at index time;
		// the filter also hides stale docs indexed before lifecycle changes.
		if idx == IndexOrganizations || idx == IndexWikiPages {
			filters = append(filters, Eq{Field: "status", Value: "active"})
		}

		// Doc pages index: gated audiences (admin/superadmin docs) are only
		// readable with admin.panel.access — the shared search surface is
		// public, so restrict to public audiences plus published status.
		if idx == IndexDocPages {
			filters = append(filters,
				Eq{Field: "review_status", Value: "published"},
				In{Field: "audience", Values: publicDocAudiences},
			)
		}

		// §54: apply content_type / space_id / tag_slug filters to the
		// posts index only. These attributes don't exist on other indexes.
		if idx == IndexPosts && extraPostFilter != nil {
			filters = append(filters, extraPostFilter)
		}

		// A real forum thread is indexed twice — its contents row lands in
		// the posts index (content_type='forum_thread') and its dedicated
		// document in forum_threads. When both indexes are queried, exclude
		// the posts copy at the engine so the thread surfaces once under
		// the forum_thread group — keeping totals and page counts honest
		// (post-hoc suppression would inflate totals["content"] and shrink
		// the effective page). Anchored 'discussion' containers have no
		// thread document and are unaffected.
		if idx == IndexPosts && slices.Contains(indexes, IndexForumThreads) {
			filters = append(filters, Ne{Field: "content_type", Value: "forum_thread"})
		}
		// ADR-064 + ADR-064a: for indexes that carry a relevant_countries
		// filterable attribute (posts, academy_tracks), boost results
		// relevant to the visitor's country. The OR keeps globally-relevant
		// content (empty relevant_countries) eligible.
		// // `relevant_countries` is an array of ISO codes — Eq is membership
		// on array fields. Do NOT use substring/contains operators here:
		// engines may reject the whole multi-search, breaking search for
		// every user with a non-empty ContentCountry.
		if geoCountry != "" && hasRelevantCountries(idx) {
			filters = append(filters, orAny(
				IsEmpty{Field: "relevant_countries"},
				Eq{Field: "relevant_countries", Value: geoCountry},
			))
		}
		// §54 ?sort=: "top" uses engagement_score which only exists on the
		// posts index. For other indexes, fall back to created_at:desc.
		sort := sortExprs
		if sort != nil && idx != IndexPosts {
			sort = []string{"created_at:desc"}
		}

		queries[i] = Query{
			IndexUID:             idx,
			Text:                 query,
			Limit:                limit,
			Offset:               offset,
			Filter:               andAll(filters...),
			Sort:                 sort,
			AttributesToRetrieve: searchAttributesToRetrieve,
		}
	}

	// Meilisearch rejects offset+limit beyond pagination.maxTotalHits
	// (default 1000) with a 400, which would surface as a misleading 503
	// "search_unavailable". Deep pages instead degrade gracefully: the
	// tail window (offset<depth<offset+limit) is capped to what the engine
	// can serve, and past-depth pages fetch the cheapest window then drop
	// the hits — a true limit=0 never reaches the engine (the SDK tags it
	// omitempty) — so the response is an honest empty page with real totals.
	pastDepth := offset >= maxSearchPageDepth
	for i := range queries {
		switch {
		case pastDepth:
			queries[i].Offset = 0
			queries[i].Limit = 1
		case offset+limit > maxSearchPageDepth:
			queries[i].Limit = maxSearchPageDepth - offset
		}
	}

	results, err := h.engine.MultiSearch(ctx, queries)
	if err != nil {
		return nil, nil, fmt.Errorf("multi-search: %w", err)
	}

	if pastDepth {
		for i := range results {
			results[i].Hits = nil
		}
	}

	mapped, totals := mapSearchResults(results)

	return mapped, totals, nil
}

// mapSearchResults flattens an engine multi-search response into a single
// type-tagged result list plus a per-type map of estimated total hits.
// Results from unknown indexes are skipped so a misconfigured engine cannot
// corrupt the response shape. Per §54, each result includes a nested item
// with type-specific fields. The totals map keys are the result-type labels
// (indexTypeByUID is 1:1 with indexes today; the += keeps the map correct if
// a type is ever backed by two indexes again).
func mapSearchResults(indexResults []IndexResult) ([]SearchResult, map[string]int64) {
	results := []SearchResult{}
	totals := make(map[string]int64, len(indexResults))

	for _, sr := range indexResults {
		resultType, ok := indexTypeByUID[sr.IndexUID]
		if !ok {
			continue
		}

		totals[resultType] += sr.EstimatedTotalHits

		for _, hit := range sr.Hits {
			results = append(results, SearchResult{
				Type: resultType,
				Item: mapHitToItem(resultType, hit),
			})
		}
	}

	return results, totals
}

// mapHitToItem builds a SearchResultItem from a search hit, populating
// only the fields relevant to the result type (§54 autocomplete/search
// type-specific fields).
func mapHitToItem(resultType string, hit Hit) SearchResultItem {
	item := SearchResultItem{
		ID:      stringField(hit, "id"),
		Title:   stringField(hit, "title"),
		Excerpt: stringField(hit, "excerpt"),
		URL:     stringField(hit, "url"),
	}

	switch resultType {
	case "content", "forum_thread":
		item.ContentType = stringField(hit, "content_type")
		item.Slug = stringField(hit, "slug")
		item.AuthorID = stringField(hit, "author_user_id")
	case "user":
		// User documents store username in "title" and display_name in
		// "excerpt" for backward compatibility with the uniform mapper, but
		// §54 wants explicit username/display_name/avatar_url fields.
		item.Username = stringField(hit, "title")
		item.DisplayName = stringField(hit, "excerpt")
		item.AvatarURL = stringField(hit, "avatar_url")
		// Canonical profile route is /u/{username} — older index docs carry
		// /users/{username}, which 404s on the frontend. Rewrite at read time
		// so stale docs resolve correctly until the index is rebuilt.
		if item.Username != "" {
			item.URL = "/u/" + item.Username
		}
		// Clear title/excerpt since we've mapped them to type-specific fields.
		item.Title = ""
		item.Excerpt = ""
		item.AuthorID = item.ID
		item.Verified = boolField(hit, "verified")
		item.VerificationType = stringField(hit, "verification_type")
	case "space":
		// Space documents store name in "title" for backward compatibility.
		// §54 wants explicit name/slug/level/member_count fields.
		item.Name = stringField(hit, "title")
		item.Slug = stringField(hit, "slug")
		item.Level = stringField(hit, "level")

		if mc := int32Field(hit, "member_count"); mc != nil {
			item.MemberCount = mc
		}

		// §07 space verification badge (001236).
		item.Verified = boolField(hit, "verified")
		item.VerificationType = stringField(hit, "verification_type")

		item.Title = ""
	case "tag":
		// Tag documents store name in "title" for backward compatibility.
		// §54 wants explicit name/slug/content_count fields.
		item.Name = stringField(hit, "title")
		item.Slug = stringField(hit, "slug")

		if cc := int32Field(hit, "content_count"); cc != nil {
			item.ContentCount = cc
		}

		item.Title = ""
	case "organization":
		item.Name = stringField(hit, "title")
		item.Slug = stringField(hit, "slug")

		if mc := int32Field(hit, "member_count"); mc != nil {
			item.MemberCount = mc
		}

		item.Verified = boolField(hit, "verified")
		item.VerificationType = stringField(hit, "verification_type")
		item.Title = ""
	case "wiki_page":
		item.Category = stringField(hit, "category")
		item.SpaceName = stringField(hit, "space_name")
		item.Slug = stringField(hit, "slug")
	case "course":
		// indexTypeByUID maps the academy_tracks index to the "course"
		// result type — this case must match that label.
		item.Slug = stringField(hit, "slug")
	}

	return item
}

// int32Field extracts an int32 value from a search hit by key. Returns
// nil when the field is absent or not a number.
func int32Field(hit Hit, key string) *int32 {
	raw, ok := hit[key]
	if !ok || len(raw) == 0 {
		return nil
	}

	var n int32
	if err := json.Unmarshal(raw, &n); err != nil {
		// Engines may return numbers as float64 in some cases.
		var f float64
		if err2 := json.Unmarshal(raw, &f); err2 == nil {
			n = int32(f)
			return &n
		}

		return nil
	}

	return &n
}

// boolField extracts a boolean value from a search hit by key. Returns
// false when the field is absent or not a bool (unverified default).
func boolField(hit Hit, key string) bool {
	raw, ok := hit[key]
	if !ok || len(raw) == 0 {
		return false
	}

	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false
	}

	return b
}

// groupResults groups flat search results by type, keeping at most
// maxPerGroup results per category (ADR-017: "top 2-3 per category"). The
// group order follows the canonical type order for consistent responses.
// Results within each group preserve the engine's relevance order.
const maxPerGroup = 3

// canonicalTypeOrder is the display order for grouped results.
var canonicalTypeOrder = []string{
	"content", "forum_thread", "space", "user", "tag",
	"organization", "wiki_page", "course", "article", "doc_page",
}

func groupResults(flat []SearchResult, totals map[string]int64) []ResultGroup {
	buckets := make(map[string][]SearchResult)
	for _, r := range flat {
		buckets[r.Type] = append(buckets[r.Type], r)
	}

	groups := make([]ResultGroup, 0, len(buckets))
	// Emit groups in canonical order for stable responses.
	for _, t := range canonicalTypeOrder {
		rs, ok := buckets[t]
		if !ok || len(rs) == 0 {
			continue
		}

		// Group total is the engine's estimated match count for the type's
		// backing index(es) — the fetched hit count is capped by the request
		// limit and must not be presented as the total (§54).
		total := len(rs)
		if totals != nil && totals[t] > 0 {
			total = int(totals[t])
		}
		if len(rs) > maxPerGroup {
			rs = rs[:maxPerGroup]
		}

		groups = append(groups, ResultGroup{
			Type:    t,
			Results: rs,
			Total:   total,
		})
	}

	return groups
}

// stringField extracts a string value from a search hit by key. Returns
// an empty string when the field is absent or not a string, so a missing
// excerpt never breaks the response.
func stringField(hit Hit, key string) string {
	raw, ok := hit[key]
	if !ok || len(raw) == 0 {
		return ""
	}

	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}

	return s
}

// parseLimit resolves the limit query parameter, falling back to the default
// when it is missing, non-numeric, zero, negative, or above the maximum.
func parseLimit(raw string) int {
	if raw == "" {
		return defaultSearchLimit
	}

	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed <= 0 || parsed > maxSearchLimit {
		return defaultSearchLimit
	}

	return parsed
}

// parsePage resolves the ?page= query parameter (§54: ?page=1&limit=20,
// offset pagination). Returns the zero-based offset for the engine. page
// starts at 1; invalid values default to page 1 (offset 0).
func parsePage(raw string, limit int) int {
	if raw == "" {
		return 0
	}

	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed <= 1 {
		return 0
	}

	return (parsed - 1) * limit
}

// parseSort resolves the ?sort= query parameter (§54: relevant|latest|top).
// Returns an engine sort expression slice in the shared "field:dir" form.
// "relevant" (default) returns nil so the engine uses its native relevance
// ranking. "latest" sorts by created_at descending. "top" sorts by
// engagement_score descending (posts index only — other indexes fall back
// to created_at:desc).
func parseSort(raw string) []string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "latest":
		return []string{"created_at:desc"}
	case "top":
		return []string{"engagement_score:desc", "created_at:desc"}
	default:
		// "relevant" or unrecognized — use the engine's native relevance.
		return nil
	}
}

// maxAutocompleteLimit caps autocomplete results.
const maxAutocompleteLimit = 8

// AutocompleteSuggestion is a single autocomplete suggestion. Per §54,
// each suggestion type exposes type-specific fields.
type AutocompleteSuggestion struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	// AuthorID feeds the §41 mutual-block filter for content/forum_thread
	// suggestions — fetched from the hit but never serialized.
	AuthorID     string `json:"-"`
	Title        string `json:"title,omitempty"`
	Excerpt      string `json:"excerpt,omitempty"`
	URL          string `json:"url,omitempty"`
	ContentType  string `json:"content_type,omitempty"`
	Level        string `json:"level,omitempty"`
	Slug         string `json:"slug,omitempty"`
	Username     string `json:"username,omitempty"`
	DisplayName  string `json:"display_name,omitempty"`
	AvatarURL    string `json:"avatar_url,omitempty"`
	Name         string `json:"name,omitempty"`
	MemberCount  *int32 `json:"member_count,omitempty"`
	ContentCount *int32 `json:"content_count,omitempty"`
	// §07 verification — populated on user/organization/space suggestions.
	Verified         bool   `json:"verified,omitempty"`
	VerificationType string `json:"verification_type,omitempty"`
	// §80 wiki metadata — populated only for wiki_page results.
	Category  string `json:"category,omitempty"`
	SpaceName string `json:"space_name,omitempty"`
}

// AutocompleteResponse is the API response for autocomplete.
type AutocompleteResponse struct {
	Suggestions []AutocompleteSuggestion `json:"suggestions"`
}

// Autocomplete handles GET /api/v1/search/autocomplete?q=...&limit=5.
// // Returns lightweight suggestions across users, spaces, tags, and content.
// Maximum 8 results. NOT logged to search analytics per Section 54.
func (h *Handlers) Autocomplete(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	if query == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_query", "Query parameter 'q' is required")
		return
	}

	if len([]rune(query)) < 2 {
		errpkg.WriteError(w, http.StatusBadRequest, "query_too_short", "Query must be at least 2 characters")
		return
	}

	limit := parseLimit(r.URL.Query().Get("limit"))

	cap := maxAutocompleteLimit
	if h.settings != nil {
		cap = h.settings.GetIntOr(r.Context(), "search.autocomplete_max", maxAutocompleteLimit)
		// §54/autocomplete settings catalog: the configured cap is valid only
		// in the inclusive 0–8 range. Clamp invalid values rather than letting
		// a negative setting reach slicing below (which panics) or a large
		// setting exceed the API's hard maximum. Zero intentionally disables
		// autocomplete.
		if cap < 0 {
			cap = 0
		}
		if cap > maxAutocompleteLimit {
			cap = maxAutocompleteLimit
		}
	}

	if limit > cap {
		limit = cap
	}

	// §54: ?type=user|space|tag|content (default: all). Filter the
	// autocomplete indexes accordingly. An unrecognized value defaults
	// to all indexes.
	typeFilter := r.URL.Query().Get("type")

	if limit == 0 || h.engine == nil {
		errpkg.WriteJSON(w, http.StatusOK, map[string]any{
			"data": AutocompleteResponse{Suggestions: []AutocompleteSuggestion{}},
		})

		return
	}

	autocompleteUser := auth.FromContext(r.Context())
	authenticated := autocompleteUser != nil && autocompleteUser.UserID != (pgtype.UUID{})

	callerScope := features.ScopeForRequest(h.flags, r)

	suggestions, err := h.runAutocomplete(r.Context(), query, limit, typeFilter, authenticated, callerScope)
	if err != nil {
		slog.Warn("autocomplete query failed", "query", query, "error", err)
		errpkg.WriteError(w, http.StatusServiceUnavailable, "search_unavailable", "Search is temporarily unavailable")

		return
	}

	// Section 41 — filter out blocked users from @mention autocomplete
	// suggestions. A user should not see (and therefore @mention) someone
	// who has blocked them or whom they have blocked — and a blocked
	// user's content must not surface as a suggestion either (BLK-006).
	// Best-effort: a database error degrades to unfiltered results.
	if authenticated && h.queries != nil {
		suggestions = h.filterBlockedSuggestions(r.Context(), autocompleteUser.UserID, suggestions)
	}

	// §42: drop suggestions belonging to disabled features.
	suggestions = h.filterDisabledFeatureSuggestions(r.Context(), callerScope, suggestions)

	// §54: the response cap applies after visibility, feature-flag, and block
	// filtering. Applying it inside runAutocomplete would let filtered-out hits
	// consume slots even though later eligible hits were already fetched.
	if len(suggestions) > limit {
		suggestions = suggestions[:limit]
	}

	h.resolveLiterals(r, &suggestions)

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": AutocompleteResponse{Suggestions: suggestions},
	})
}

// contentTypeFeatureFlag maps posts-index content_type values to the
// feature_flags key that gates them — canonical map lives in
// rssmodel.ContentTypeFeatureFlag (§42).
var contentTypeFeatureFlag = rssmodel.ContentTypeFeatureFlag

// searchTypeFeatureFlag maps whole search result types (index-level) to
// their feature flag — gated indexes drop out entirely when the flag is off.
var searchTypeFeatureFlag = map[string]string{
	"forum_thread": "feature.forum",
	"article":      "feature.academy",
	"course":       "feature.academy",
	"wiki_page":    "wiki.enabled",
}

// searchIndexFeatureFlag is the index-level form of searchTypeFeatureFlag,
// used to prune disabled feature indexes before autocomplete queries.
var searchIndexFeatureFlag = map[string]string{
	IndexForumThreads:      "feature.forum",
	IndexKnowledgeArticles: "feature.academy",
	IndexAcademyTracks:     "feature.academy",
	IndexWikiPages:         "wiki.enabled",
}

// featureResultDisabled reports whether a search hit should be suppressed
// because its feature flag is off for this caller. Result-type gating wins
// over the content-type gating (a forum thread is gated by feature.forum
// regardless of content_type).
func (h *Handlers) featureResultDisabled(ctx context.Context, sc features.CallerScope, resultType, contentType string) bool {
	if h.flags == nil {
		return false
	}
	if flag, ok := searchTypeFeatureFlag[resultType]; ok && !featureVisible(ctx, h.flags, flag, sc) {
		return true
	}
	if flag, ok := contentTypeFeatureFlag[contentType]; ok && !featureVisible(ctx, h.flags, flag, sc) {
		return true
	}
	return false
}

// featureVisible reports whether a flag is enabled AND visible for this
// caller — the same contract menus and gamification use for entity-level
// flag filtering (§42).
func featureVisible(ctx context.Context, c searchFeatureChecker, key string, sc features.CallerScope) bool {
	res := c.EvalFlag(ctx, key, sc)
	return res.Enabled && res.Visible
}

// filterDisabledFeatureResults drops SearchResult entries whose feature flag
// is off. Applied post-cache so flag changes take effect immediately.
func (h *Handlers) filterDisabledFeatureResults(ctx context.Context, sc features.CallerScope, results []SearchResult) []SearchResult {
	if h.flags == nil || len(results) == 0 {
		return results
	}
	filtered := results[:0]
	for _, r := range results {
		if h.featureResultDisabled(ctx, sc, r.Type, r.Item.ContentType) {
			continue
		}
		filtered = append(filtered, r)
	}
	return filtered
}

// filterDisabledFeatureSuggestions is the Autocomplete variant.
func (h *Handlers) filterDisabledFeatureSuggestions(ctx context.Context, sc features.CallerScope, suggestions []AutocompleteSuggestion) []AutocompleteSuggestion {
	if h.flags == nil || len(suggestions) == 0 {
		return suggestions
	}
	filtered := suggestions[:0]
	for _, s := range suggestions {
		if h.featureResultDisabled(ctx, sc, s.Type, s.ContentType) {
			continue
		}
		filtered = append(filtered, s)
	}
	return filtered
}

// filterBlockedSuggestions removes suggestions a blocked user should
// never see: user-type suggestions for someone with a block relationship
// to the viewer, and content/thread suggestions authored by one (§41,
// BLK-006). One batch query resolves all candidate ids — the suggested
// users and every suggestion's author — so the filter never degrades
// into per-suggestion IsBlocked lookups.
func (h *Handlers) filterBlockedSuggestions(ctx context.Context, viewerID pgtype.UUID, suggestions []AutocompleteSuggestion) []AutocompleteSuggestion {
	if h.queries == nil || len(suggestions) == 0 {
		return suggestions
	}

	var candidates []pgtype.UUID
	seen := map[pgtype.UUID]struct{}{}

	collect := func(raw string) {
		if raw == "" {
			return
		}

		var uid pgtype.UUID
		if err := uid.Scan(raw); err != nil {
			return
		}
		if _, dup := seen[uid]; dup {
			return
		}

		seen[uid] = struct{}{}
		candidates = append(candidates, uid)
	}

	for _, s := range suggestions {
		if s.Type == "user" {
			collect(s.ID)
		}
		collect(s.AuthorID)
	}

	blockedSet := h.blockedAuthorSet(ctx, viewerID, candidates)
	if blockedSet == nil {
		return suggestions
	}

	isBlocked := func(raw string) bool {
		if raw == "" {
			return false
		}

		var uid pgtype.UUID
		if err := uid.Scan(raw); err != nil {
			return false
		}

		_, blocked := blockedSet[uid.String()]

		return blocked
	}

	filtered := suggestions[:0]
	for _, s := range suggestions {
		if s.Type == "user" && isBlocked(s.ID) {
			continue
		}
		if isBlocked(s.AuthorID) {
			continue
		}

		filtered = append(filtered, s)
	}

	return filtered
}

// filterBlockedAuthors removes search results whose author has a mutual
// user_blocks relationship with the viewer (§41: blocked users' content is
// hidden from each other's search results, BLK-006). One batch query
// resolves all candidate ids — no N+1. Results without an author id (spaces,
// tags, orgs, tracks) always pass through.
func (h *Handlers) filterBlockedAuthors(ctx context.Context, viewerID pgtype.UUID, results []SearchResult) []SearchResult {
	if h.queries == nil || len(results) == 0 {
		return results
	}

	var candidates []pgtype.UUID

	for _, r := range results {
		if r.Item.AuthorID == "" {
			continue
		}

		var uid pgtype.UUID
		if err := uid.Scan(r.Item.AuthorID); err != nil {
			continue
		}

		candidates = append(candidates, uid)
	}

	blockedSet := h.blockedAuthorSet(ctx, viewerID, candidates)
	if blockedSet == nil {
		return results
	}

	filtered := results[:0]
	for _, r := range results {
		if r.Item.AuthorID != "" {
			// Normalize to the canonical UUID form before lookup —
			// blockedAuthorSet keys by uid.String(), so a raw hit value
			// in a different representation would silently pass through.
			var uid pgtype.UUID
			if err := uid.Scan(r.Item.AuthorID); err == nil {
				if _, isBlocked := blockedSet[uid.String()]; isBlocked {
					continue
				}
			}
		}

		filtered = append(filtered, r)
	}

	return filtered
}

// blockedAuthorSet resolves which candidate user IDs have a mutual
// user_blocks relationship with the viewer (§41). Returns nil when there
// is nothing to check or the lookup fails — both degrade to unfiltered.
func (h *Handlers) blockedAuthorSet(ctx context.Context, viewerID pgtype.UUID, candidates []pgtype.UUID) map[string]struct{} {
	if len(candidates) == 0 {
		return nil
	}

	blockedIDs, err := h.queries.GetMutuallyBlockedUserIDs(ctx, gen.GetMutuallyBlockedUserIDsParams{
		ViewerID:     viewerID,
		CandidateIds: candidates,
	})
	if err != nil || len(blockedIDs) == 0 {
		return nil
	}

	blockedSet := make(map[string]struct{}, len(blockedIDs))
	for _, id := range blockedIDs {
		blockedSet[id.String()] = struct{}{}
	}

	return blockedSet
}

// runAutocomplete queries the omnibox indexes (users, spaces, tags, posts,
// doc_pages, organizations, wiki_pages) with a small limit for typeahead suggestions.
// typeFilter restricts which indexes are queried; empty means the full set.
func (h *Handlers) runAutocomplete(ctx context.Context, query string, limit int, typeFilter string, authenticated bool, sc features.CallerScope) ([]AutocompleteSuggestion, error) {
	// Build the index list from the type filter. Default: the full omnibox
	// index set (users, spaces, tags, posts, doc_pages, organizations, wiki_pages).
	var indexes []string

	switch typeFilter {
	case "user":
		indexes = []string{IndexUsers}
	case "space":
		indexes = []string{IndexSpaces}
	case "tag":
		indexes = []string{IndexTags}
	case "content":
		indexes = []string{IndexPosts}
	case "forum_thread":
		indexes = []string{IndexForumThreads}
	case "organization":
		indexes = []string{IndexOrganizations}
	case "wiki_page":
		indexes = []string{IndexWikiPages}
	case "article":
		indexes = []string{IndexKnowledgeArticles}
	case "course":
		indexes = []string{IndexAcademyTracks}
	case "doc", "doc_page":
		indexes = []string{IndexDocPages}
	default:
		// DOC-016: include doc_pages in omnibox autocomplete; organizations
		// are a first-class result type on the /search page, so the omnibox
		// must surface them too.
		indexes = []string{IndexUsers, IndexSpaces, IndexTags, IndexPosts, IndexDocPages, IndexOrganizations, IndexWikiPages}
	}

	// The users index is authenticated-only (§54): strip it AFTER type
	// resolution so a guest cannot reach it via ?type=user either.
	if !authenticated {
		indexes = slices.DeleteFunc(indexes, func(uid string) bool { return uid == IndexUsers })
	}

	// §42: prune whole indexes whose feature is disabled before querying the
	// engine. Post-query filtering remains as defense in depth, but excluding
	// them here keeps disabled types from consuming the small per-index
	// candidate window needed to fill the final omnibox cap.
	if h.flags != nil {
		indexes = slices.DeleteFunc(indexes, func(idx string) bool {
			flag, ok := searchIndexFeatureFlag[idx]
			return ok && !featureVisible(ctx, h.flags, flag, sc)
		})
	}

	// A type filter with no backing index after gating (guest ?type=user)
	// yields no queries — short-circuit to empty instead of issuing a
	// zero-query multi-search, which engines may reject.
	if len(indexes) == 0 {
		return []AutocompleteSuggestion{}, nil
	}

	queries := make([]Query, len(indexes))
	for i, idx := range indexes {
		// Per-index visibility filters: the omnibox must never surface
		// drafts, suspended spaces, or unreviewed doc pages even if a stale
		// document lingers in the index (same gating as runMultiSearchFiltered).
		var filter FilterExpr
		switch idx {
		case IndexPosts:
			postFilters := []FilterExpr{Eq{Field: "status", Value: "published"}}
			if h.flags != nil {
				hiddenTypes := make([]string, 0, len(contentTypeFeatureFlag))
				for contentType, flag := range contentTypeFeatureFlag {
					if !featureVisible(ctx, h.flags, flag, sc) {
						hiddenTypes = append(hiddenTypes, contentType)
					}
				}
				slices.Sort(hiddenTypes)
				for _, contentType := range hiddenTypes {
					postFilters = append(postFilters, Ne{Field: "content_type", Value: contentType})
				}
			}
			filter = andAll(postFilters...)
		case IndexSpaces:
			filter = Eq{Field: "status", Value: "active"}
		case IndexDocPages:
			// Same gating as the docs surface: published only, and never
			// gated-audience (admin/superadmin) pages in the public omnibox.
			filter = andAll(
				Eq{Field: "review_status", Value: "published"},
				In{Field: "audience", Values: publicDocAudiences},
			)
		case IndexOrganizations, IndexWikiPages:
			// Same gating as runMultiSearchFiltered: ineligible rows are
			// removed at index time, but stale docs must not surface either.
			filter = Eq{Field: "status", Value: "active"}
		}

		queries[i] = Query{
			IndexUID:             idx,
			Text:                 query,
			Limit:                limit,
			Filter:               filter,
			AttributesToRetrieve: searchAttributesToRetrieve,
		}
	}

	results, err := h.engine.MultiSearch(ctx, queries)
	if err != nil {
		return nil, fmt.Errorf("autocomplete multi-search: %w", err)
	}

	suggestions := mapAutocompleteResults(results)
	// The final response cap is applied by Autocomplete after post-query
	// filtering (§41/§42); runAutocomplete intentionally returns the full
	// diversity-aware candidate window so filtered-out hits do not starve
	// later eligible suggestions.
	return suggestions, nil
}

// mapAutocompleteResults flattens multi-search response into suggestions.
func mapAutocompleteResults(indexResults []IndexResult) []AutocompleteSuggestion {
	suggestions := []AutocompleteSuggestion{}

	for _, sr := range indexResults {
		resultType, ok := indexTypeByUID[sr.IndexUID]
		if !ok {
			continue
		}

		for _, hit := range sr.Hits {
			s := AutocompleteSuggestion{
				Type:     resultType,
				ID:       stringField(hit, "id"),
				URL:      stringField(hit, "url"),
				AuthorID: stringField(hit, "author_user_id"),
				// Slug feeds the client-side href fallback for any type
				// whose url is missing — populate it uniformly instead of
				// only on tag/org/course.
				Slug: stringField(hit, "slug"),
			}

			// §54: populate type-specific fields per suggestion type.
			switch resultType {
			case "content":
				s.Title = stringField(hit, "title")
				s.ContentType = stringField(hit, "content_type")
			case "user":
				s.Username = stringField(hit, "title")
				s.DisplayName = stringField(hit, "excerpt")
				s.AvatarURL = stringField(hit, "avatar_url")
				s.Verified = boolField(hit, "verified")
				s.VerificationType = stringField(hit, "verification_type")
				// Canonical profile route is /u/{username} — rewrite stale
				// /users/{username} index URLs so suggestions never 404.
				if s.Username != "" {
					s.URL = "/u/" + s.Username
				}
			case "space":
				s.Name = stringField(hit, "title")
				s.Level = stringField(hit, "level")
				s.Verified = boolField(hit, "verified")
				s.VerificationType = stringField(hit, "verification_type")

				if mc := int32Field(hit, "member_count"); mc != nil {
					s.MemberCount = mc
				}
			case "tag":
				s.Name = stringField(hit, "title")

				if cc := int32Field(hit, "content_count"); cc != nil {
					s.ContentCount = cc
				}
			case "organization":
				s.Name = stringField(hit, "title")
				s.Verified = boolField(hit, "verified")
				s.VerificationType = stringField(hit, "verification_type")
			case "wiki_page":
				s.Title = stringField(hit, "title")
				s.Excerpt = stringField(hit, "excerpt")
				s.Category = stringField(hit, "category")
				s.SpaceName = stringField(hit, "space_name")
			case "course":
				s.Title = stringField(hit, "title")
			default:
				// forum_thread, article, doc_page — use the uniform
				// title/excerpt shape.
				s.Title = stringField(hit, "title")
				s.Excerpt = stringField(hit, "excerpt")
			}

			suggestions = append(suggestions, s)
		}
	}

	// §54 omnibus — merge type-first rounds rather than whole-type groups:
	// canonical read destinations lead each round, but no type may consume
	// every low-cap omnibox slot before the other types contribute their
	// top hit. Engine ranking is preserved within each type bucket.
	suggestions = orderAutocompleteSuggestions(suggestions)

	return suggestions
}

// autocompleteTypePriority is the §54 type order used for each round of the
// omnibox merge. Content and wiki pages lead as canonical read destinations;
// forum threads and knowledge articles are last because the default omnibox
// does not query those indexes today, but keeping them explicit makes the
// merge deterministic if they are added.
var autocompleteTypePriority = []string{
	"content",
	"wiki_page",
	"user",
	"space",
	"tag",
	"doc_page",
	"organization",
	"course",
	"forum_thread",
	"article",
}

// orderAutocompleteSuggestions interleaves suggestions one type at a time in
// autocompleteTypePriority order. Round zero takes the top hit from every
// available type, round one takes the second hit in the same type order, and
// so on. This keeps canonical destinations first while preserving type
// diversity when the response cap is smaller than the number of content hits.
func orderAutocompleteSuggestions(suggestions []AutocompleteSuggestion) []AutocompleteSuggestion {
	if len(suggestions) < 2 {
		return suggestions
	}

	byType := make(map[string][]AutocompleteSuggestion, len(autocompleteTypePriority))
	typeOrder := make([]string, 0, len(autocompleteTypePriority))
	seenType := make(map[string]bool, len(autocompleteTypePriority))
	maxDepth := 0
	for _, s := range suggestions {
		byType[s.Type] = append(byType[s.Type], s)
		if !seenType[s.Type] {
			seenType[s.Type] = true
			typeOrder = append(typeOrder, s.Type)
		}
		if len(byType[s.Type]) > maxDepth {
			maxDepth = len(byType[s.Type])
		}
	}

	prioritized := make(map[string]bool, len(autocompleteTypePriority))
	for _, resultType := range autocompleteTypePriority {
		prioritized[resultType] = true
	}

	ordered := make([]AutocompleteSuggestion, 0, len(suggestions))
	for depth := 0; depth < maxDepth; depth++ {
		for _, resultType := range autocompleteTypePriority {
			bucket := byType[resultType]
			if depth < len(bucket) {
				ordered = append(ordered, bucket[depth])
			}
		}
		for _, resultType := range typeOrder {
			if prioritized[resultType] {
				continue
			}
			bucket := byType[resultType]
			if depth < len(bucket) {
				ordered = append(ordered, bucket[depth])
			}
		}
	}

	return ordered
}

// SearchSpace handles GET /api/v1/spaces/:id/search?q=...&content_type=.
// // Runs a content search scoped to a specific space via the space_id filter.
func (h *Handlers) SearchSpace(w http.ResponseWriter, r *http.Request) {
	user := auth.FromContext(r.Context())
	if user == nil {
		errpkg.WriteError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	spaceID := r.PathValue("id")
	if spaceID == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_param", "Space ID is required")
		return
	}

	query := r.URL.Query().Get("q")
	if query == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_query", "Query parameter 'q' is required")
		return
	}

	limit := parseLimit(r.URL.Query().Get("limit"))

	if h.engine == nil {
		errpkg.WriteJSON(w, http.StatusOK, map[string]any{
			"data": SearchResponse{Results: []SearchResult{}},
		})

		return
	}

	filters := []FilterExpr{
		Eq{Field: "space_id", Value: spaceID},
		// The posts index is upserted on every content create/update —
		// drafts and scheduled rows are indexed too, so status must be
		// filtered explicitly (§14).
		Eq{Field: "status", Value: "published"},
	}

	if f := contentTypeFilterExpr(r.URL.Query().Get("content_type")); f != nil {
		filters = append(filters, f)
	}

	resp, err := h.engine.Search(r.Context(), IndexPosts, Query{
		IndexUID:             IndexPosts,
		Text:                 query,
		Limit:                limit,
		Filter:               andAll(filters...),
		AttributesToRetrieve: searchAttributesToRetrieve,
	})
	if err != nil {
		slog.Warn("space search failed", "space_id", spaceID, "error", err)
		errpkg.WriteError(w, http.StatusServiceUnavailable, "search_unavailable", "Search is temporarily unavailable")

		return
	}

	results := make([]SearchResult, 0, len(resp.Hits))
	for _, hit := range h.filterContentHits(r, resp.Hits) {
		results = append(results, SearchResult{
			Type: "content",
			Item: mapHitToItem("content", hit),
		})
	}

	// §41 (BLK-006): drop content authored by users with a mutual block
	// against the viewer — same rule as the global Search handler.
	results = h.filterBlockedAuthors(r.Context(), user.UserID, results)

	h.resolveLiterals(r, &results)

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": SearchResponse{Results: results, Total: int(resp.EstimatedTotalHits)},
	})
}

// filterContentHits drops posts-index hits the requester may not see. The
// index carries no `visibility` attribute, so hits are post-filtered through
// the visibility-gated ListContentsByIDs query (§14) — members-only and
// private content never leaks to viewers without access. When the queries
// dependency is not wired (tests) hits pass through unfiltered; on a
// post-filter error the result set is emptied (fail closed).
func (h *Handlers) filterContentHits(r *http.Request, hits []Hit) []Hit {
	if h.queries == nil || len(hits) == 0 {
		return hits
	}

	requesterID, canSeeUnpublished, canSeeMembers, canSeePrivate := visibility.VisibilityFilterFromRequest(r).Params()

	ids := make([]pgtype.UUID, 0, len(hits))

	for _, hit := range hits {
		var id pgtype.UUID
		if err := id.Scan(stringField(hit, "id")); err == nil {
			ids = append(ids, id)
		}
	}

	if len(ids) == 0 {
		return hits
	}

	rows, err := h.queries.ListContentsByIDs(r.Context(), gen.ListContentsByIDsParams{
		Ids:               ids,
		CanSeeUnpublished: canSeeUnpublished,
		CanSeePrivate:     canSeePrivate,
		RequesterID:       requesterID,
		CanSeeMembers:     canSeeMembers,
		PageLimit:         int32(len(ids)), // #nosec G115 -- slice length bounded by request-scoped data
	})
	if err != nil {
		slog.Warn("content hit visibility filter failed", "error", err)
		return []Hit{}
	}

	allowed := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		allowed[row.ID.String()] = struct{}{}
	}

	filtered := hits[:0]

	for _, hit := range hits {
		if _, ok := allowed[stringField(hit, "id")]; !ok {
			continue
		}
		// §42: posts-index hits for disabled content types are dropped —
		// space/tag-scoped searches must not surface gated content either.
		if h.featureResultDisabled(r.Context(), features.ScopeForRequest(h.flags, r), "content", stringField(hit, "content_type")) {
			continue
		}
		filtered = append(filtered, hit)
	}

	return filtered
}

// SearchTag handles GET /api/v1/tags/:slug/search?q=.
// // Runs a content search filtered by tag slug via the content_tags junction.
func (h *Handlers) SearchTag(w http.ResponseWriter, r *http.Request) {
	user := auth.FromContext(r.Context())
	if user == nil {
		errpkg.WriteError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	tagSlug := r.PathValue("slug")
	if tagSlug == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_param", "Tag slug is required")
		return
	}

	query := r.URL.Query().Get("q")
	if query == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_query", "Query parameter 'q' is required")
		return
	}

	limit := parseLimit(r.URL.Query().Get("limit"))

	if h.engine == nil {
		errpkg.WriteJSON(w, http.StatusOK, map[string]any{
			"data": SearchResponse{Results: []SearchResult{}},
		})

		return
	}

	resp, err := h.engine.Search(r.Context(), IndexPosts, Query{
		IndexUID: IndexPosts,
		Text:     query,
		Limit:    limit,
		Filter: andAll(

			Eq{Field: "tag_slugs", Value: tagSlug},
			// Drafts and scheduled rows are indexed alongside published
			// content — status must be filtered explicitly (§14).
			Eq{Field: "status", Value: "published"},
		),
		AttributesToRetrieve: searchAttributesToRetrieve,
	})
	if err != nil {
		slog.Warn("tag search failed", "tag_slug", tagSlug, "error", err)
		errpkg.WriteError(w, http.StatusServiceUnavailable, "search_unavailable", "Search is temporarily unavailable")

		return
	}

	results := make([]SearchResult, 0, len(resp.Hits))
	for _, hit := range h.filterContentHits(r, resp.Hits) {
		results = append(results, SearchResult{
			Type: "content",
			Item: mapHitToItem("content", hit),
		})
	}

	// §41 (BLK-006): drop content authored by users with a mutual block
	// against the viewer — same rule as the global Search handler.
	results = h.filterBlockedAuthors(r.Context(), user.UserID, results)

	h.resolveLiterals(r, &results)

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": SearchResponse{Results: results, Total: int(resp.EstimatedTotalHits)},
	})
}

// SearchAdminAnalytics handles GET /api/v1/admin/search/analytics.
// // Returns search analytics: top queries, zero-result queries, and daily volume.
// Requires admin.analytics.search RBAC permission (enforced at router level).
func (h *Handlers) SearchAdminAnalytics(w http.ResponseWriter, r *http.Request) {
	if h.queries == nil {
		errpkg.WriteError(w, http.StatusServiceUnavailable, "analytics_unavailable", "Analytics not configured")
		return
	}

	period := r.URL.Query().Get("period")
	if period == "" {
		period = "7d"
	}

	// The admin frontend sends explicit from/to date params for custom
	// date ranges. When both are present, they take precedence over the
	// period preset. When only one is present, the other bound is open.
	// The sqlc query uses nullable timestamptz bounds ($2 = since, $3 = until).
	fromStr := r.URL.Query().Get("from")
	toStr := r.URL.Query().Get("to")

	var since, until time.Time

	var sinceValid, untilValid bool

	if fromStr != "" {
		if parsed, err := time.Parse("2006-01-02", fromStr); err == nil {
			since = parsed
			sinceValid = true
		}
	}

	if toStr != "" {
		if parsed, err := time.Parse("2006-01-02", toStr); err == nil {
			// "to" is inclusive — set to end of that day.
			until = parsed.Add(24*time.Hour - time.Second)
			untilValid = true
		}
	}

	// Fall back to period-based bounds when no explicit from/to dates.
	if !sinceValid && !untilValid {
		switch period {
		case "24h":
			since = time.Now().Add(-24 * time.Hour)
		case "7d":
			since = time.Now().AddDate(0, 0, -7)
		case "30d":
			since = time.Now().AddDate(0, 0, -30)
		case "90d":
			since = time.Now().AddDate(0, 0, -90)
		case "1y":
			since = time.Now().AddDate(-1, 0, 0)
		default:
			since = time.Now().AddDate(0, 0, -7)
		}

		sinceValid = true
	}

	limit := int32(20)

	topQueries, err := h.queries.GetSearchAnalyticsSummary(r.Context(), gen.GetSearchAnalyticsSummaryParams{
		Column1: pgtype.Timestamptz{Time: since, Valid: sinceValid}, Column2: pgtype.Timestamptz{Time: until, Valid: untilValid}, Limit: limit,
		Offset: 0,
	})
	if err != nil {
		slog.Warn("failed to fetch search analytics", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "analytics_error", "Failed to fetch analytics")

		return
	}

	zeroResultQueries, err := h.queries.GetZeroResultQueries(r.Context(), gen.GetZeroResultQueriesParams{
		Column1: pgtype.Timestamptz{Time: since, Valid: sinceValid}, Column2: pgtype.Timestamptz{Time: until, Valid: untilValid}, Limit: limit,
		Offset: 0,
	})
	if err != nil {
		slog.Warn("failed to fetch zero-result queries", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "analytics_error", "Failed to fetch analytics")

		return
	}

	dailyVolume, err := h.queries.GetSearchVolumeByDay(r.Context(), gen.GetSearchVolumeByDayParams{Column1: pgtype.Timestamptz{Time: since, Valid: sinceValid}, Column2: pgtype.Timestamptz{Time: until, Valid: untilValid}})
	if err != nil {
		slog.Warn("failed to fetch search volume", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "analytics_error", "Failed to fetch analytics")

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"period":              period,
			"top_queries":         topQueries,
			"zero_result_queries": zeroResultQueries,
			"daily_volume":        dailyVolume,
		},
	})
}

// logSearchAsync logs a search query to search_analytics asynchronously.
// Fire-and-forget — failures are logged but never block the response.
func (h *Handlers) logSearchAsync(ctx context.Context, query string, resultsCount int, userID pgtype.UUID, contentType string) {
	pool := h.writeQueries
	if pool == nil {
		pool = h.queries
	}
	if pool == nil {
		return
	}

	var contentTypePtr *string
	if contentType != "" {
		contentTypePtr = &contentType
	}

	go func() { // #nosec G118 -- fire-and-forget: request ctx is cancelled on HTTP return (Rule 8)
		bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := pool.LogSearchQuery(bgCtx, gen.LogSearchQueryParams{
			Query:        query,
			ResultsCount: int32(resultsCount), // #nosec G115 -- search result count, bounded by page size
			UserID:       userID,
			ContentType:  contentTypePtr,
		}); err != nil {
			slog.Warn("failed to log search query", "error", err)
		}
	}()
}

// typeFromParam extracts and validates the type filter parameter.
// // Recognized values must match the `?type=` keys the frontend filter bar
// emits (apps/main /search: all, content, user, space, forum_thread,
// organization) plus the backend-only surfaces (tag, course, doc).
// §54 allows comma-separated values (e.g. "content,user"); this function
// returns a comma-joined string of validated types, or "" for "all indexes".
// An unrecognized value falls back to "" which means "all indexes".
func typeFromParam(raw string) string {
	if raw == "" {
		return ""
	}

	parts := strings.Split(raw, ",")
	valid := make([]string, 0, len(parts))

	for _, p := range parts {
		p = strings.TrimSpace(p)
		switch p {
		case "content", "user", "space", "tag", "doc", "doc_page", "course", "forum_thread", "organization", "article", "wiki_page":
			valid = append(valid, p)
		}
	}

	// Sort so type=a,b and type=b,a resolve to one canonical filter — the
	// raw string feeds the cache key, and order permutations must share an
	// entry rather than duplicate the same index set under two keys.
	slices.Sort(valid)

	return strings.Join(valid, ",")
}

// searchTypeIndexes maps a type filter to the indexes to query.
// // Recognized values match the ?type= keys the frontend filter bar emits
// (apps/main /search: all, content, user, space, forum_thread, organization)
// plus the backend-only surfaces (tag, course, doc). §54 allows comma-
// separated values (e.g. "content,user") — these are split and the index
// sets are merged. An unrecognized/empty value means "all indexes".
func searchTypeIndexes(typeFilter string) []string {
	if typeFilter == "" || strings.Contains(typeFilter, ",") {
		// Comma-separated: merge index sets for each type.
		if typeFilter == "" {
			return []string{IndexPosts, IndexForumThreads, IndexSpaces, IndexUsers, IndexTags, IndexKnowledgeArticles, IndexAcademyTracks, IndexDocPages, IndexOrganizations, IndexWikiPages}
		}

		seen := map[string]bool{}

		var out []string

		for _, p := range strings.Split(typeFilter, ",") {
			for _, idx := range singleTypeIndexes(strings.TrimSpace(p)) {
				if !seen[idx] {
					seen[idx] = true

					out = append(out, idx)
				}
			}
		}

		return out
	}

	return singleTypeIndexes(typeFilter)
}

// singleTypeIndexes maps a single type value to its indexes.
func singleTypeIndexes(typeFilter string) []string {
	switch typeFilter {
	case "content":
		// Posts index only — every real forum thread already has a contents
		// row (forum_threads.content_id) indexed into posts, so querying the
		// forum_threads index here would surface the same thread twice.
		return []string{IndexPosts}
	case "user":
		return []string{IndexUsers}
	case "space":
		return []string{IndexSpaces}
	case "tag":
		return []string{IndexTags}
	case "course":
		return []string{IndexAcademyTracks}
	case "doc", "doc_page":
		return []string{IndexDocPages}
	case "forum_thread":
		return []string{IndexForumThreads}
	case "organization":
		return []string{IndexOrganizations}
	case "wiki_page":
		return []string{IndexWikiPages}
	case "article":
		return []string{IndexKnowledgeArticles}
	case "all_no_users":
		// §54: guests get all indexes EXCEPT the users index (privacy).
		return []string{IndexPosts, IndexForumThreads, IndexSpaces, IndexTags, IndexKnowledgeArticles, IndexAcademyTracks, IndexDocPages, IndexOrganizations}
	default:
		return []string{IndexPosts, IndexForumThreads, IndexSpaces, IndexUsers, IndexTags, IndexKnowledgeArticles, IndexAcademyTracks, IndexDocPages, IndexOrganizations}
	}
}
