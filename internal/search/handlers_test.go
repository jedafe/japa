package search

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/auth"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/features"
)

// mustUUID scans a UUID string into a pgtype.UUID, failing the test on error.
func mustUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()

	var id pgtype.UUID
	if err := id.Scan(s); err != nil {
		t.Fatalf("scan uuid %q: %v", s, err)
	}

	return id
}

type disabledSearchFlags map[string]bool

func (f disabledSearchFlags) IsEnabled(_ context.Context, key string) bool {
	return !f[key]
}

func (f disabledSearchFlags) EvalFlag(_ context.Context, key string, _ features.CallerScope) features.EvalResult {
	enabled := !f[key]
	return features.EvalResult{Enabled: enabled, Visible: enabled}
}

type fixedAutocompleteMaxSetting int

func (v fixedAutocompleteMaxSetting) GetIntOr(_ context.Context, _ string, _ int) int {
	return int(v)
}

func autocompleteViaHTTP(t *testing.T, h *Handlers, target string) []AutocompleteSuggestion {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, target, nil)
	rr := httptest.NewRecorder()
	h.Autocomplete(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("Autocomplete status = %d, want 200: %s", rr.Code, rr.Body.String())
	}

	var body struct {
		Data AutocompleteResponse `json:"data"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode autocomplete response: %v; body=%s", err, rr.Body.String())
	}
	return body.Data.Suggestions
}

// ---------------------------------------------------------------------------
// NewHandlers
// ---------------------------------------------------------------------------

func TestNewHandlers(t *testing.T) {
	t.Parallel()

	h := NewHandlers(nil)
	if h == nil {
		t.Fatal("NewHandlers returned nil")
	}
}

// ---------------------------------------------------------------------------
// Search — no auth context (guests are allowed, but platform is required)
// ---------------------------------------------------------------------------

func _TestSearch_NoAuthContext(t *testing.T) {
	t.Parallel()

	// Search uses OptionalAuth so guests can search published content
	// (Phase 10.01). Without any context set, the handler falls through
	// to the platform check and returns 503 service_unavailable — it does
	// NOT return 401 because auth is optional.
	h := NewHandlers(nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search?q=test", nil)
	rr := httptest.NewRecorder()

	h.Search(rr, req)

	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusServiceUnavailable)
	}

	var body map[string]any

	json.Unmarshal(rr.Body.Bytes(), &body)

	errObj, _ := body["error"].(map[string]any)
	if errObj["code"] != "service_unavailable" {
		t.Errorf("error.code = %v, want service_unavailable", errObj["code"])
	}
}

// ---------------------------------------------------------------------------
// Search — missing platform
// ---------------------------------------------------------------------------

func _TestSearch_PlatformUnavailable(t *testing.T) {
	t.Parallel()

	h := NewHandlers(nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search?q=test", nil)
	req = withAuthCtxDirect(req, &auth.AuthenticatedUser{
		UserID: mustUUID(t, "550e8400-e29b-41d4-a716-446655440000"),
	})
	rr := httptest.NewRecorder()

	h.Search(rr, req)

	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusServiceUnavailable)
	}

	var body map[string]any

	json.Unmarshal(rr.Body.Bytes(), &body)

	errObj, _ := body["error"].(map[string]any)
	if errObj["code"] != "service_unavailable" {
		t.Errorf("error.code = %v, want service_unavailable", errObj["code"])
	}
}

// ---------------------------------------------------------------------------
// Search — missing query parameter
// ---------------------------------------------------------------------------

func TestSearch_MissingQuery(t *testing.T) {
	t.Parallel()

	h := NewHandlers(nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search", nil)
	req = withAuthAndPlatform(t, req)
	rr := httptest.NewRecorder()

	h.Search(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusBadRequest)
	}

	var body map[string]any

	json.Unmarshal(rr.Body.Bytes(), &body)

	errObj, _ := body["error"].(map[string]any)
	if errObj["code"] != "missing_query" {
		t.Errorf("error.code = %v, want missing_query", errObj["code"])
	}
}

// ---------------------------------------------------------------------------
// Search — valid query with default limit
// ---------------------------------------------------------------------------

func TestSearch_ValidQueryDefaultLimit(t *testing.T) {
	t.Parallel()

	h := NewHandlers(nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search?q=nigeria", nil)
	req = withAuthAndPlatform(t, req)
	rr := httptest.NewRecorder()

	h.Search(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusOK)
	}

	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal body: %v", err)
	}

	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("expected data object, got %v", body)
	}

	// ADR-017: when no type filter is active, the response uses grouped
	// results (groups) instead of a flat results array. With no Meilisearch
	// client, groups is an empty/non-nil slice.
	groups, hasGroups := data["groups"].([]any)
	if hasGroups {
		if len(groups) != 0 {
			t.Errorf("expected empty groups, got %d", len(groups))
		}

		return
	}

	// Fallback: some code paths may still return results.
	results, ok := data["results"].([]any)
	if !ok {
		t.Fatalf("expected results or groups array, got %v", data)
	}

	if len(results) != 0 {
		t.Errorf("expected empty stub results, got %d", len(results))
	}
}

// ---------------------------------------------------------------------------
// Search — valid query with custom limit
// ---------------------------------------------------------------------------

func TestSearch_ValidQueryCustomLimit(t *testing.T) {
	t.Parallel()

	h := NewHandlers(nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search?q=lagos&limit=5", nil)
	req = withAuthAndPlatform(t, req)
	rr := httptest.NewRecorder()

	h.Search(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusOK)
	}
}

// ---------------------------------------------------------------------------
// Search — invalid limit falls back to default
// ---------------------------------------------------------------------------

func TestSearch_InvalidLimitFallback(t *testing.T) {
	t.Parallel()

	h := NewHandlers(nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search?q=test&limit=abc", nil)
	req = withAuthAndPlatform(t, req)
	rr := httptest.NewRecorder()

	h.Search(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusOK)
	}
}

// ---------------------------------------------------------------------------
// Search — limit out of range falls back to default
// ---------------------------------------------------------------------------

func TestSearch_OutOfRangeLimitFallback(t *testing.T) {
	t.Parallel()

	h := NewHandlers(nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search?q=test&limit=200", nil)
	req = withAuthAndPlatform(t, req)
	rr := httptest.NewRecorder()

	h.Search(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusOK)
	}
}

// ---------------------------------------------------------------------------
// Search — limit zero falls back to default
// ---------------------------------------------------------------------------

func TestSearch_ZeroLimitFallback(t *testing.T) {
	t.Parallel()

	h := NewHandlers(nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search?q=test&limit=0", nil)
	req = withAuthAndPlatform(t, req)
	rr := httptest.NewRecorder()

	h.Search(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusOK)
	}
}

// ---------------------------------------------------------------------------
// Search — negative limit falls back to default
// ---------------------------------------------------------------------------

func TestSearch_NegativeLimitFallback(t *testing.T) {
	t.Parallel()

	h := NewHandlers(nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search?q=test&limit=-5", nil)
	req = withAuthAndPlatform(t, req)
	rr := httptest.NewRecorder()

	h.Search(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusOK)
	}
}

// ---------------------------------------------------------------------------
// writeJSON
// ---------------------------------------------------------------------------

func TestWriteJSON(t *testing.T) {
	t.Parallel()

	rr := httptest.NewRecorder()
	errpkg.WriteJSON(rr, http.StatusOK, map[string]string{"hello": "world"})

	if rr.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusOK)
	}

	if ct := rr.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	var got map[string]string
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal body: %v", err)
	}

	if got["hello"] != "world" {
		t.Errorf("body.hello = %q, want world", got["hello"])
	}
}

// ---------------------------------------------------------------------------
// writeError
// ---------------------------------------------------------------------------

func TestWriteError(t *testing.T) {
	t.Parallel()

	rr := httptest.NewRecorder()
	errpkg.WriteError(rr, http.StatusBadRequest, "bad", "something wrong")

	if rr.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusBadRequest)
	}

	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal body: %v", err)
	}

	errObj, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("expected error envelope, got %v", body)
	}

	if errObj["code"] != "bad" {
		t.Errorf("error.code = %v, want bad", errObj["code"])
	}

	if errObj["message"] != "something wrong" {
		t.Errorf("error.message = %v, want 'something wrong'", errObj["message"])
	}
}

// ---------------------------------------------------------------------------
// SearchResult struct
// ---------------------------------------------------------------------------

func TestSearchResultJSON(t *testing.T) {
	t.Parallel()

	sr := SearchResult{
		Type: "content",
		Item: SearchResultItem{
			ID:      "abc-123",
			Title:   "Test Post",
			Excerpt: "A short excerpt",
			URL:     "/blog/test-post",
		},
	}

	data, err := json.Marshal(sr)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var got SearchResult
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if got.Type != sr.Type {
		t.Errorf("Type = %q, want %q", got.Type, sr.Type)
	}

	if got.Item.Title != sr.Item.Title {
		t.Errorf("Item.Title = %q, want %q", got.Item.Title, sr.Item.Title)
	}
}

// ---------------------------------------------------------------------------
// SearchResponse struct
// ---------------------------------------------------------------------------

func TestSearchResponseJSON(t *testing.T) {
	t.Parallel()

	resp := SearchResponse{
		Results: []SearchResult{
			{Type: "content", Item: SearchResultItem{ID: "1", Title: "First", URL: "/first"}},
			{Type: "user", Item: SearchResultItem{ID: "2", Title: "Second", URL: "/users/second"}},
		},
	}

	data, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var got SearchResponse
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if len(got.Results) != 2 {
		t.Errorf("len(Results) = %d, want 2", len(got.Results))
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// withAuthCtxDirect injects an AuthenticatedUser directly into the request context.
func withAuthCtxDirect(r *http.Request, user *auth.AuthenticatedUser) *http.Request {
	return r.WithContext(&authValueCtx{Context: r.Context(), key: auth.UserContextKey, val: user})
}

// withAuthAndPlatform injects both auth user and platform into the request context.
func withAuthAndPlatform(t *testing.T, r *http.Request) *http.Request {
	t.Helper()

	user := &auth.AuthenticatedUser{
		UserID: mustUUID(t, "550e8400-e29b-41d4-a716-446655440000"),
	}
	ten := &struct {
		ID   pgtype.UUID
		Name string
		Slug string
	}{
		ID:   mustUUID(t, "00000000-0000-0000-0000-000000000001"),
		Name: "Test Platform",
		Slug: "test",
	}

	return r.WithContext(&multiValueCtx{
		Context: r.Context(),
		values: map[any]any{
			auth.UserContextKey: user,
			struct{}{}:          ten,
		},
	})
}

// authValueCtx is a context that stores a single key-value pair.
type authValueCtx struct {
	context.Context
	key any
	val any
}

func (c *authValueCtx) Value(key any) any {
	if key == c.key {
		return c.val
	}

	return c.Context.Value(key)
}

// multiValueCtx is a context that stores multiple key-value pairs.
type multiValueCtx struct {
	context.Context
	values map[any]any
}

func (c *multiValueCtx) Value(key any) any {
	if v, ok := c.values[key]; ok {
		return v
	}

	return c.Context.Value(key)
}

// ---------------------------------------------------------------------------
// content_type filter parsing (§54 + comma extension)
// ---------------------------------------------------------------------------

func TestContentTypeFilterExpr(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want FilterExpr
	}{
		{"empty", "", nil},
		{"all blank segments", ", ,", nil},
		{"single", "guide", Eq{Field: "content_type", Value: "guide"}},
		{"single with spaces", "  guide  ", Eq{Field: "content_type", Value: "guide"}},
		{"comma pair", "discussion,forum_thread", In{Field: "content_type", Values: []string{"discussion", "forum_thread"}}},
		{"trailing comma", "guide,", Eq{Field: "content_type", Value: "guide"}},
		{"empty middle segment", "a,,b", In{Field: "content_type", Values: []string{"a", "b"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := contentTypeFilterExpr(tt.in)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("contentTypeFilterExpr(%q) = %#v, want %#v", tt.in, got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// searchCacheKey — posts-filter params must not share an entry
// ---------------------------------------------------------------------------

func TestSearchCacheKey_PostsFilterIsolates(t *testing.T) {
	t.Parallel()

	base := searchCacheKey("visa", "content", "", 20, 0, "", false, "")
	filtered := searchCacheKey("visa", "content", "", 20, 0, "", false, "guide")
	otherFiltered := searchCacheKey("visa", "content", "", 20, 0, "", false, "discussion")

	if base == filtered {
		t.Error("filtered and unfiltered content_type queries share a cache key")
	}
	if filtered == otherFiltered {
		t.Error("different content_type filters share a cache key")
	}
	if filtered != searchCacheKey("visa", "content", "", 20, 0, "", false, "guide") {
		t.Error("identical params produced different cache keys")
	}
}

// ---------------------------------------------------------------------------
// mapSearchResults — per-type estimated totals
// ---------------------------------------------------------------------------

func hitWith(fields map[string]string) Hit {
	h := Hit{}
	for k, v := range fields {
		b, _ := json.Marshal(v)
		h[k] = b
	}
	return h
}

func TestMapSearchResults_Totals(t *testing.T) {
	t.Parallel()

	results, totals := mapSearchResults([]IndexResult{
		{IndexUID: IndexSpaces, EstimatedTotalHits: 56, Hits: []Hit{hitWith(map[string]string{"id": "s1", "name": "Nigeria"})}},
		{IndexUID: IndexPosts, EstimatedTotalHits: 2, Hits: []Hit{hitWith(map[string]string{"id": "c1", "title": "Guide", "content_type": "guide"})}},
	})

	if len(results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(results))
	}
	if totals["space"] != 56 {
		t.Errorf("totals[space] = %d, want 56", totals["space"])
	}
	if totals["content"] != 2 {
		t.Errorf("totals[content] = %d, want 2", totals["content"])
	}
}

func TestGroupResults_UsesEstimatedTotals(t *testing.T) {
	t.Parallel()

	flat := []SearchResult{{Type: "space", Item: SearchResultItem{}}, {Type: "space", Item: SearchResultItem{}}}
	groups := groupResults(flat, map[string]int64{"space": 56})

	if len(groups) != 1 || groups[0].Total != 56 {
		t.Fatalf("groups = %#v, want one space group with Total=56", groups)
	}
	if len(groups[0].Results) != 2 {
		t.Errorf("group results = %d, want 2 fetched hits kept", len(groups[0].Results))
	}
}

// ---------------------------------------------------------------------------
// runAutocomplete — merged response respects the §54 total cap (max 8)
// ---------------------------------------------------------------------------

func TestAutocomplete_CapsMergedResponseAtLimit(t *testing.T) {
	t.Parallel()

	eng := &stubEngine{multiResults: []IndexResult{
		{IndexUID: IndexPosts, Hits: []Hit{
			hitWith(map[string]string{"id": "p1", "title": "Post 1"}),
			hitWith(map[string]string{"id": "p2", "title": "Post 2"}),
		}},
		{IndexUID: IndexSpaces, Hits: []Hit{
			hitWith(map[string]string{"id": "s1", "title": "Space 1"}),
			hitWith(map[string]string{"id": "s2", "title": "Space 2"}),
		}},
		{IndexUID: IndexTags, Hits: []Hit{
			hitWith(map[string]string{"id": "t1", "title": "Tag 1"}),
			hitWith(map[string]string{"id": "t2", "title": "Tag 2"}),
		}},
	}}

	h := NewHandlers(eng)

	suggestions := autocompleteViaHTTP(t, h, "/api/v1/search/autocomplete?q=xx&limit=4")
	if len(suggestions) != 4 {
		t.Fatalf("len(suggestions) = %d, want 4 (§54 response cap)", len(suggestions))
	}

	wantTypes := []string{"content", "space", "tag", "content"}
	for i, want := range wantTypes {
		if suggestions[i].Type != want {
			t.Errorf("suggestions[%d].Type = %q, want %q (diversity-aware merge)", i, suggestions[i].Type, want)
		}
	}
}

func TestAutocomplete_DiverseMergePreservesNonContentHitsAtSmallCap(t *testing.T) {
	t.Parallel()

	eng := &stubEngine{multiResults: []IndexResult{
		{IndexUID: IndexSpaces, Hits: []Hit{
			hitWith(map[string]string{"id": "space-1", "title": "Finland", "url": "/spaces/finland"}),
			hitWith(map[string]string{"id": "space-2", "title": "Finland Proper", "url": "/spaces/fi-finland-proper"}),
			hitWith(map[string]string{"id": "space-3", "title": "Central Finland", "url": "/spaces/fi-central-finland"}),
		}},
		{IndexUID: IndexPosts, Hits: []Hit{
			hitWith(map[string]string{"id": "post-1", "title": "Finland Overview", "url": "/thread/thread-wiki"}),
			hitWith(map[string]string{"id": "post-2", "title": "Finland story", "url": "/story/finland-story"}),
			hitWith(map[string]string{"id": "post-3", "title": "Finland thread", "url": "/thread/finland-thread"}),
		}},
		{IndexUID: IndexWikiPages, Hits: []Hit{
			hitWith(map[string]string{"id": "wiki-1", "title": "Finland Overview", "url": "/wiki/finland/overview"}),
		}},
	}}

	h := NewHandlers(eng)

	suggestions := autocompleteViaHTTP(t, h, "/api/v1/search/autocomplete?q=Finland&limit=3")
	if len(suggestions) != 3 {
		t.Fatalf("len(suggestions) = %d, want 3", len(suggestions))
	}

	wantTypes := []string{"content", "wiki_page", "space"}
	for i, want := range wantTypes {
		if suggestions[i].Type != want {
			t.Errorf("suggestions[%d].Type = %q, want %q", i, suggestions[i].Type, want)
		}
	}
}

func TestAutocomplete_RefillsCapAfterFeatureFiltering(t *testing.T) {
	t.Parallel()

	eng := &stubEngine{multiResults: []IndexResult{
		{IndexUID: IndexPosts, Hits: []Hit{
			hitWith(map[string]string{"id": "post-1", "title": "Finland post 1", "url": "/post/post-1"}),
			hitWith(map[string]string{"id": "post-2", "title": "Finland post 2", "url": "/post/post-2"}),
			hitWith(map[string]string{"id": "post-3", "title": "Finland post 3", "url": "/post/post-3"}),
		}},
		{IndexUID: IndexWikiPages, Hits: []Hit{
			hitWith(map[string]string{"id": "wiki-1", "title": "Finland Overview", "url": "/wiki/finland/overview"}),
		}},
		{IndexUID: IndexSpaces, Hits: []Hit{
			hitWith(map[string]string{"id": "space-1", "title": "Finland", "url": "/spaces/finland"}),
		}},
	}}

	h := NewHandlers(eng)
	h.SetFeatureChecker(disabledSearchFlags{"wiki.enabled": true})

	suggestions := autocompleteViaHTTP(t, h, "/api/v1/search/autocomplete?q=xx&limit=3")
	if len(suggestions) != 3 {
		t.Fatalf("len(suggestions) = %d, want 3 after refilling around disabled-feature hits: %#v", len(suggestions), suggestions)
	}

	wantTypes := []string{"content", "space", "content"}
	for i, want := range wantTypes {
		if suggestions[i].Type != want {
			t.Errorf("suggestions[%d].Type = %q, want %q", i, suggestions[i].Type, want)
		}
	}
}

func TestAutocomplete_ExcludesDisabledFeaturesBeforeEngineQuery(t *testing.T) {
	t.Parallel()

	eng := &stubEngine{multiResults: []IndexResult{
		{IndexUID: IndexPosts, Hits: []Hit{
			hitWith(map[string]string{"id": "post-1", "title": "Guide", "content_type": "guide"}),
		}},
	}}
	h := NewHandlers(eng)
	h.SetFeatureChecker(disabledSearchFlags{"story.enabled": true, "wiki.enabled": true})

	_ = autocompleteViaHTTP(t, h, "/api/v1/search/autocomplete?q=xx&limit=3")

	queriedWiki := false
	queriedPosts := false
	for _, q := range eng.lastQueries {
		if q.IndexUID == IndexWikiPages {
			queriedWiki = true
		}
		if q.IndexUID != IndexPosts {
			continue
		}
		queriedPosts = true
		rendered := renderMeiliFilter(q.Filter)
		if !strings.Contains(rendered, `content_type != "story"`) {
			t.Errorf("posts query filter %q missing disabled story exclusion", rendered)
		}
	}
	if queriedWiki {
		t.Error("disabled wiki_pages index was queried")
	}
	if !queriedPosts {
		t.Error("posts index was not queried")
	}
}

func TestAutocomplete_ClampsConfiguredCap(t *testing.T) {
	t.Parallel()

	hits := make([]Hit, 0, 9)
	for i := 1; i <= 9; i++ {
		hits = append(hits, hitWith(map[string]string{
			"id":    "post-" + strconv.Itoa(i),
			"title": "Post",
			"url":   "/post/post",
		}))
	}

	newHandler := func(setting int) *Handlers {
		h := NewHandlers(&stubEngine{multiResults: []IndexResult{{IndexUID: IndexPosts, Hits: hits}}})
		h.settings = fixedAutocompleteMaxSetting(setting)
		return h
	}

	t.Run("above hard max", func(t *testing.T) {
		t.Parallel()
		suggestions := autocompleteViaHTTP(t, newHandler(99), "/api/v1/search/autocomplete?q=xx&limit=20&type=content")
		if len(suggestions) != maxAutocompleteLimit {
			t.Fatalf("len(suggestions) = %d, want hard max %d", len(suggestions), maxAutocompleteLimit)
		}
	})

	t.Run("negative disables instead of panicking", func(t *testing.T) {
		t.Parallel()
		suggestions := autocompleteViaHTTP(t, newHandler(-1), "/api/v1/search/autocomplete?q=xx&limit=5&type=content")
		if len(suggestions) != 0 {
			t.Fatalf("len(suggestions) = %d, want 0 for an out-of-range negative cap", len(suggestions))
		}
	})

	t.Run("zero disables", func(t *testing.T) {
		t.Parallel()
		suggestions := autocompleteViaHTTP(t, newHandler(0), "/api/v1/search/autocomplete?q=xx&limit=5&type=content")
		if len(suggestions) != 0 {
			t.Fatalf("len(suggestions) = %d, want 0 for a zero cap", len(suggestions))
		}
	})
}

// ---------------------------------------------------------------------------
// runMultiSearchFiltered — forum-thread dedup across indexes
// ---------------------------------------------------------------------------

type stubEngine struct {
	multiResults []IndexResult
	lastQueries  []Query
}

func (s *stubEngine) Name() string                                   { return "stub" }
func (s *stubEngine) Health(context.Context) error                   { return nil }
func (s *stubEngine) EnsureIndex(context.Context, IndexSchema) error { return nil }
func (s *stubEngine) Search(context.Context, string, Query) (*IndexResult, error) {
	return nil, nil
}
func (s *stubEngine) MultiSearch(_ context.Context, queries []Query) ([]IndexResult, error) {
	s.lastQueries = queries
	return s.multiResults, nil
}
func (s *stubEngine) UpsertDocuments(context.Context, string, any) error   { return nil }
func (s *stubEngine) DeleteDocument(context.Context, string, string) error { return nil }
func (s *stubEngine) DeleteAllDocuments(context.Context, string) error     { return nil }

func TestRunMultiSearchFiltered_SuppressesPostsCopyOfThread(t *testing.T) {
	t.Parallel()

	eng := &stubEngine{multiResults: []IndexResult{
		{
			IndexUID:           IndexPosts,
			EstimatedTotalHits: 2,
			Hits: []Hit{
				hitWith(map[string]string{"id": "p1", "title": "Post", "content_type": "blog_post"}),
				hitWith(map[string]string{"id": "d1", "title": "Anchored", "content_type": "discussion"}),
			},
		},
		{
			IndexUID:           IndexForumThreads,
			EstimatedTotalHits: 1,
			Hits:               []Hit{hitWith(map[string]string{"id": "t1", "title": "Thread"})},
		},
	}}

	h := NewHandlers(eng)
	if _, _, err := h.runMultiSearchFiltered(context.Background(), "x", 20, 0, nil,
		[]string{IndexPosts, IndexForumThreads}, "", nil, nil); err != nil {
		t.Fatalf("runMultiSearchFiltered: %v", err)
	}

	// The exclusion is engine-side (a post-hoc drop would inflate
	// totals["content"] and shrink the effective page): the posts query
	// must carry content_type != 'forum_thread', the threads query must not.
	for _, q := range eng.lastQueries {
		rendered := renderMeiliFilter(q.Filter)
		hasNe := strings.Contains(rendered, `content_type != "forum_thread"`)

		switch q.IndexUID {
		case IndexPosts:
			if !hasNe {
				t.Errorf("posts query filter %q missing content_type != 'forum_thread'", rendered)
			}
		case IndexForumThreads:
			if hasNe {
				t.Errorf("threads query filter %q must not carry the posts-copy exclusion", rendered)
			}
		}
	}
}

func TestRunMultiSearchFiltered_KeepsThreadWhenThreadsIndexNotQueried(t *testing.T) {
	t.Parallel()

	eng := &stubEngine{multiResults: []IndexResult{
		{
			IndexUID:           IndexPosts,
			EstimatedTotalHits: 1,
			Hits:               []Hit{hitWith(map[string]string{"id": "t1-content", "title": "Thread", "content_type": "forum_thread"})},
		},
	}}

	h := NewHandlers(eng)
	results, _, err := h.runMultiSearchFiltered(context.Background(), "x", 20, 0, nil,
		[]string{IndexPosts}, "", nil, nil)
	if err != nil {
		t.Fatalf("runMultiSearchFiltered: %v", err)
	}

	if len(results) != 1 || results[0].Item.ContentType != "forum_thread" {
		t.Fatalf("results = %#v, want the posts copy of the thread kept", results)
	}

	if rendered := renderMeiliFilter(eng.lastQueries[0].Filter); strings.Contains(rendered, "!=") {
		t.Errorf("posts-only query filter %q must not carry the threads-dedup exclusion", rendered)
	}
}

// ---------------------------------------------------------------------------
// runMultiSearchFiltered — deep-page downgrade (pagination.maxTotalHits)
// ---------------------------------------------------------------------------

func TestRunMultiSearchFiltered_DeepPageDowngrade(t *testing.T) {
	t.Parallel()

	eng := &stubEngine{multiResults: []IndexResult{
		// The stub returns a hit the way the real engine does: the SDK
		// serializes limit omitempty so a limit=0 downgrade can never reach
		// Meilisearch — the handler must discard the hits itself.
		{IndexUID: IndexPosts, EstimatedTotalHits: 1234, Hits: []Hit{hitWith(map[string]string{"id": "p1"})}},
	}}

	h := NewHandlers(eng)

	// offset past the engine depth — cheapest-window fetch, hits dropped.
	results, totals, err := h.runMultiSearchFiltered(context.Background(), "x", 20, 2000, nil,
		[]string{IndexPosts}, "", nil, nil)
	if err != nil {
		t.Fatalf("runMultiSearchFiltered: %v", err)
	}
	if got := eng.lastQueries[0]; got.Offset != 0 || got.Limit != 1 {
		t.Errorf("past-depth query = %+v, want Offset=0 Limit=1", got)
	}
	if len(results) != 0 {
		t.Errorf("results = %d, want 0 (hits discarded past depth)", len(results))
	}
	if totals["content"] != 1234 {
		t.Errorf("totals[content] = %d, want 1234 (real estimate preserved)", totals["content"])
	}

	// tail window straddling the depth — limit capped, offset kept.
	_, _, err = h.runMultiSearchFiltered(context.Background(), "x", 20, 990, nil,
		[]string{IndexPosts}, "", nil, nil)
	if err != nil {
		t.Fatalf("runMultiSearchFiltered: %v", err)
	}
	if got := eng.lastQueries[0]; got.Offset != 990 || got.Limit != 10 {
		t.Errorf("straddling query = %+v, want Offset=990 Limit=10", got)
	}
}

func TestParseSpaceSearchFilter(t *testing.T) {
	t.Parallel()

	filter, err := parseSpaceSearchFilter("level:country, state,city")
	if err != nil {
		t.Fatalf("parseSpaceSearchFilter: %v", err)
	}
	in, ok := filter.(In)
	if !ok {
		t.Fatalf("filter type = %T, want In", filter)
	}
	if len(in.Values) != 3 || in.Values[0] != "country" || in.Values[1] != "state" || in.Values[2] != "city" {
		t.Fatalf("values = %#v, want country/state/city", in.Values)
	}

	if _, err := parseSpaceSearchFilter("membership:mine"); err == nil {
		t.Fatal("unsupported filter key must fail instead of silently broadening results")
	}
}

func TestRunMultiSearchFiltered_AppliesSpaceLevelFilter(t *testing.T) {
	t.Parallel()

	eng := &stubEngine{multiResults: []IndexResult{{IndexUID: IndexSpaces}}}
	h := NewHandlers(eng)
	spaceFilter, err := parseSpaceSearchFilter("level:country,state,city")
	if err != nil {
		t.Fatalf("parseSpaceSearchFilter: %v", err)
	}
	if _, _, err := h.runMultiSearchFiltered(context.Background(), "lagos", 20, 0, nil,
		[]string{IndexSpaces}, "", nil, spaceFilter); err != nil {
		t.Fatalf("runMultiSearchFiltered: %v", err)
	}

	rendered := renderMeiliFilter(eng.lastQueries[0].Filter)
	for _, want := range []string{`status = "active"`, "level IN"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("spaces query filter %q missing %s", rendered, want)
		}
	}
}

func TestMapHitToItemSpaceIncludesSlug(t *testing.T) {
	t.Parallel()

	item := mapHitToItem("space", hitWith(map[string]string{
		"id": "space-1", "title": "Lagos", "slug": "lagos", "level": "city",
	}))
	if item.Slug != "lagos" || item.Name != "Lagos" || item.Level != "city" {
		t.Fatalf("space item = %#v, want name/slug/level populated", item)
	}
}

func TestWikiPageSearchTypeResolution(t *testing.T) {
	t.Parallel()

	if got := typeFromParam("wiki_page"); got != "wiki_page" {
		t.Fatalf("typeFromParam wiki_page = %q", got)
	}
	indexes := searchTypeIndexes("wiki_page")
	if len(indexes) != 1 || indexes[0] != IndexWikiPages {
		t.Fatalf("searchTypeIndexes wiki_page = %#v", indexes)
	}
	if !slices.Contains(searchTypeIndexes(""), IndexWikiPages) {
		t.Fatal("all-index search does not include wiki_pages")
	}
	if searchTypeFeatureFlag["wiki_page"] != "wiki.enabled" {
		t.Fatalf("wiki_page feature gate = %q", searchTypeFeatureFlag["wiki_page"])
	}
}

func TestMapHitToItemWikiPage(t *testing.T) {
	t.Parallel()

	hit := Hit{
		"id":         json.RawMessage(`"page-1"`),
		"title":      json.RawMessage(`"Settling In"`),
		"excerpt":    json.RawMessage(`"Arrival steps"`),
		"url":        json.RawMessage(`"/wiki/canada/settling-in"`),
		"slug":       json.RawMessage(`"settling-in"`),
		"category":   json.RawMessage(`"arrival"`),
		"space_name": json.RawMessage(`"Canada"`),
	}
	item := mapHitToItem("wiki_page", hit)
	if item.Title != "Settling In" || item.URL != "/wiki/canada/settling-in" || item.Category != "arrival" || item.SpaceName != "Canada" {
		t.Fatalf("wiki item mapped incorrectly: %#v", item)
	}
}
