package seo

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jedafe/japa/internal/bots"
	"github.com/jedafe/japa/internal/clientip"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	rssmodel "github.com/jedafe/japa/internal/rss/model"
	"github.com/jedafe/japa/internal/valkey"
	"github.com/valkey-io/valkey-go/valkeycompat"
)

// sitemapCacheTTL is the Valkey cache TTL for rendered sitemap XML (1h,
// matching the HTTP Cache-Control max-age). The sitemap:generate Asynq task
// invalidates these keys after pre-generating fresh sitemaps.
// Ref: japaconnect-engineering/sections/26-seo-performance.md.
const sitemapCacheTTL = time.Hour

// sitemapChunkSize is the maximum number of URLs per sitemap file — the
// sitemaps.org protocol limit (Section 26: "Chunked sitemap-index, 50k URLs
// per file"). The content sitemap paginates at this size; every other
// sub-sitemap is capped at the same bound defensively.
const sitemapChunkSize = 50000

// maxSitemapChunks bounds chunk enumeration so a corrupt count can't produce
// an unbounded index (100 chunks = 5M URLs, far beyond platform scale).
const maxSitemapChunks = 100

// sitemapSettingsReader is the subset of config.Settings the sitemap handlers
// need to read the Section 43 quality-gate thresholds (seo.sitemap.*). Declared
// as a local interface so the seo package does not import config (avoids an
// import cycle); *config.Settings satisfies it structurally.
// Ref: japaconnect-engineering/sections/43-bot-crawler-management.md.
type sitemapSettingsReader interface {
	GetIntOr(ctx context.Context, key string, fallback int) int
}

// sitemapFeatureChecker is the minimal feature_flags reader contract;
// *features.Checker satisfies it. Local interface keeps seo decoupled from
// internal/features (same pattern as sitemapSettingsReader).
type sitemapFeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// SitemapHandler handles sitemap generation requests.
type SitemapHandler struct {
	queries    *gen.Queries
	reader     *pgxpool.Pool
	settings   sitemapSettingsReader
	vkClient   *valkey.Client
	flags      sitemapFeatureChecker
	siteURL    string // JC_SITE_URL — configured base URL (Rule 3)
	mediaURLFn func(storageBucket, storagePath string) string
}

// NewSitemapHandler creates a new sitemap handler. settings may be nil —
// handlers fall back to bots.DefaultSitemapQualityConfig() defaults. vkClient
// may be nil — handlers fall back to rendering without cache. siteURL is the
// configured public base URL (JC_SITE_URL); when empty the handler derives
// the base URL from the request host (fallback only).
func NewSitemapHandler(queries *gen.Queries, reader *pgxpool.Pool, settings sitemapSettingsReader, vkClient *valkey.Client, siteURL string) *SitemapHandler {
	return &SitemapHandler{queries: queries, reader: reader, settings: settings, vkClient: vkClient, siteURL: siteURL}
}

// SetFeatureChecker wires the feature flag resolver so gated surfaces are
// dropped from the sitemap when their flag is off — sitemap URLs must never
// advertise routes that 404. Nil-safe: a missing checker means ungated.
func (h *SitemapHandler) SetFeatureChecker(c sitemapFeatureChecker) {
	h.flags = c
}

// SetMediaURLResolver wires the media URL builder used by the image sitemap.
// Pass media.MediaURL (or an equivalent) so <image:loc> entries get the same
// signed imgproxy URL the rest of the platform emits — unsigned raw imgproxy
// paths 403 for crawlers when signing is enforced. Nil-safe: without a
// resolver, image URLs fall back to the local /api/v1/media/serve/ path
// made absolute against the site URL.
func (h *SitemapHandler) SetMediaURLResolver(fn func(storageBucket, storagePath string) string) {
	h.mediaURLFn = fn
}

// flagOn reports whether a feature flag is enabled. Fails open when no
// checker is wired so the sitemap keeps working in tests/tools that never
// set one.
func (h *SitemapHandler) flagOn(ctx context.Context, key string) bool {
	return h.flags == nil || h.flags.IsEnabled(ctx, key)
}

// sitemapCacheKey builds the platform-scoped Valkey cache key for a sitemap
// sub-file. Pattern: jc:cache:sitemap:{}:{type}
// (valkey-keys-catalog.md). type is "content", "spaces", "tags", "users",
// "images", "deals", "roadmap", "universities", "university-courses", "jobs",
// "scholarships", "services", "wiki", "calendar", "scam-alerts",
// "comparisons", "tools", or "index".
func sitemapCacheKey(sitemapType string) string {
	return "jc:cache:sitemap:" + "" + ":" + sitemapType
}

// cachedSitemapXML tries to serve a cached sitemap from Valkey. Returns true
// if a cache HIT was served (caller should return immediately). On miss or
// error, returns false so the caller renders fresh XML.
func (h *SitemapHandler) cachedSitemapXML(w http.ResponseWriter, r *http.Request, sitemapType string) bool {
	if h.vkClient == nil {
		return false
	}

	cached, err := h.vkClient.Redis().Get(r.Context(), sitemapCacheKey(sitemapType)).Bytes()
	if err != nil || len(cached) == 0 {
		return false
	}

	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("X-Cache", "HIT")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(cached)

	return true
}

// cacheSitemapXML stores rendered sitemap XML in Valkey. Best-effort — a
// cache write failure is logged but does not fail the request.
func (h *SitemapHandler) cacheSitemapXML(ctx context.Context, sitemapType string, data []byte) {
	if h.vkClient == nil {
		return
	}

	if err := h.vkClient.Redis().Set(ctx, sitemapCacheKey(sitemapType), data, sitemapCacheTTL).Err(); err != nil {
		slog.Warn("sitemap: failed to cache", "type", sitemapType, "error", err)
	}
}

// sitemapCacheInvalidator is the subset of the Valkey/Redis API that
// InvalidateSitemapCache needs. Both *valkey.Client (via .Redis()) and
// valkeycompat.Cmdable satisfy this structurally.
type sitemapCacheInvalidator interface {
	Del(ctx context.Context, keys ...string) *valkeycompat.IntCmd
}

// InvalidateSitemapCache deletes all cached sitemap XML for a platform. Called
// by the sitemap:generate Asynq task after pre-generating fresh sitemaps so
// the on-demand handlers serve the new content on next request.
// Ref: japaconnect-engineering/sections/26-seo-performance.md.
func InvalidateSitemapCache(ctx context.Context, rdb sitemapCacheInvalidator) {
	if rdb == nil {
		return
	}

	types := []string{
		"index", "content", "spaces", "tags", "users", "images", "deals", "products", "roadmap",
		"universities", "university-courses", "jobs", "scholarships", "services", "wiki", "calendar", "scam-alerts", "comparisons", "tools",
	}
	// Chunked content sub-sitemaps cache per-chunk keys — drop the bounded
	// range so regenerated sitemaps can't serve stale chunks.
	for n := 2; n <= maxSitemapChunks; n++ {
		types = append(types, "content:chunk:"+strconv.Itoa(n))
	}
	for _, t := range types {
		if err := rdb.Del(ctx, sitemapCacheKey(t)).Err(); err != nil {
			slog.Warn("sitemap: failed to invalidate cache", "type", t, "error", err)
		}
	}
}

// baseURL returns the configured site URL, falling back to the request host
// when unset (Rule 3 — no hardcoded config; the fallback is a last resort for
// misconfigured deployments). When a trusted reverse proxy/frontend forwards
// X-Forwarded-Host (the SvelteKit sitemap proxy does), that public host is
// used instead of the API host so <loc> entries stay on the site origin.
func (h *SitemapHandler) baseURL(r *http.Request) string {
	if h.siteURL != "" {
		return strings.TrimRight(h.siteURL, "/")
	}

	return clientip.ForwardedBaseURL(r, "https://"+r.Host)
}

// sitemapQualityConfig reads the seo.sitemap.* thresholds from system_settings
// for the given platform, falling back to spec defaults when the settings reader
// is unavailable or a key is unset.
// Ref: japaconnect-engineering/sections/43-bot-crawler-management.md.
func (h *SitemapHandler) sitemapQualityConfig(ctx context.Context) bots.SitemapQualityConfig {
	return bots.LoadSitemapQualityConfig(ctx, h.settings)
}

// urlset is the root XML element for sitemaps.
type urlset struct {
	XMLName xml.Name   `xml:"urlset"`
	Xmlns   string     `xml:"xmlns,attr"`
	URLs    []urlEntry `xml:"url"`
}

// urlentry represents a single URL in the sitemap.
type urlEntry struct {
	Loc        string `xml:"loc"`
	LastMod    string `xml:"lastmod,omitempty"`
	ChangeFreq string `xml:"changefreq"`
	Priority   string `xml:"priority"`
}

// sitemapindex is the root XML element for a sitemap index (Section 26 —
// root /sitemap.xml links to sub-sitemaps, not a flat urlset).
type sitemapindex struct {
	XMLName  xml.Name       `xml:"sitemapindex"`
	Xmlns    string         `xml:"xmlns,attr"`
	Sitemaps []sitemapEntry `xml:"sitemap"`
}

// sitemapEntry represents a single sub-sitemap in a sitemap index.
type sitemapEntry struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod,omitempty"`
}

// ServeSitemap serves the root sitemap index (Section 26). Per the spec, the
// root /sitemap.xml is a <sitemapindex> linking to the sub-sitemaps
// (content, spaces, tags, users, images), NOT a flat <urlset>. The lastmod
// for each sub-sitemap is the most recent updated_at among the entries it
// would contain, so crawlers can skip unchanged chunks. The rendered XML is
// cached in Valkey (jc:cache:sitemap:{}:index, TTL 1h) and
// invalidated by the sitemap:generate Asynq task.
// Ref: japaconnect-engineering/sections/26-seo-performance.md.
func (h *SitemapHandler) ServeSitemap(w http.ResponseWriter, r *http.Request) {
	if h.cachedSitemapXML(w, r, "index") {
		return
	}

	base := h.baseURL(r)

	// Compute the lastmod for each sub-sitemap from the most recent row.
	contentLastMod := h.latestContentLastMod(r.Context())
	spacesLastMod := h.latestSpacesLastMod(r.Context())
	usersLastMod := h.latestUsersLastMod(r.Context())
	imagesLastMod := h.latestImagesLastMod(r.Context())

	// §42: gated surfaces drop out of the index when their flag is off —
	// the sitemap must not advertise routes that return 404.
	// Chunked index (§26): the content sitemap paginates at sitemapChunkSize;
	// each extra page is advertised as ?chunk=N. The count is pre-gate, so a
	// chunk may emit fewer URLs — never more — and every row is reachable.
	entries := []sitemapEntry{
		{Loc: base + "/sitemap-content.xml", LastMod: contentLastMod},
		{Loc: base + "/sitemap-spaces.xml", LastMod: spacesLastMod},
		{Loc: base + "/sitemap-tags.xml", LastMod: h.latestSimpleLastMod(r.Context(), `SELECT updated_at FROM tags ORDER BY updated_at DESC LIMIT 1`)},
		{Loc: base + "/sitemap-users.xml", LastMod: usersLastMod},
		{Loc: base + "/sitemap-images.xml", LastMod: imagesLastMod},
	}
	if h.flagOn(r.Context(), "service_coupons.enabled") {
		entries = append(entries, sitemapEntry{Loc: base + "/sitemap-deals.xml", LastMod: h.latestDealsLastMod(r.Context())})
	}
	if h.flagOn(r.Context(), "feature.jce") {
		entries = append(entries, sitemapEntry{Loc: base + "/sitemap-products.xml", LastMod: h.latestSimpleLastMod(r.Context(), `SELECT updated_at FROM products ORDER BY updated_at DESC LIMIT 1`)})
	}
	if h.flagOn(r.Context(), "roadmap.enabled") {
		entries = append(entries, sitemapEntry{Loc: base + "/sitemap-roadmap.xml", LastMod: h.latestRoadmapLastMod(r.Context())})
	}
	entries = append(entries, sitemapEntry{Loc: base + "/sitemap-universities.xml", LastMod: h.latestUniversitiesLastMod(r.Context())})
	// University course offerings belong to the §39 university surface — the
	// public routes are ungated, so the sub-sitemap is too (was misgated on
	// feature.academy, which only covers the /academy/* learning platform).
	entries = append(entries, sitemapEntry{Loc: base + "/sitemap-university-courses.xml", LastMod: h.latestUniversityCoursesLastMod(r.Context())})
	if h.flagOn(r.Context(), "jobs.enabled") {
		entries = append(entries, sitemapEntry{Loc: base + "/sitemap-jobs.xml", LastMod: h.latestJobsLastMod(r.Context())})
	}
	if h.flagOn(r.Context(), "scholarship_finder.enabled") {
		entries = append(entries, sitemapEntry{Loc: base + "/sitemap-scholarships.xml", LastMod: h.latestScholarshipsLastMod(r.Context())})
	}
	if h.flagOn(r.Context(), "service_directory.enabled") {
		entries = append(entries, sitemapEntry{Loc: base + "/sitemap-services.xml", LastMod: h.latestServicesLastMod(r.Context())})
	}
	if h.flagOn(r.Context(), "wiki.enabled") {
		entries = append(entries, sitemapEntry{Loc: base + "/sitemap-wiki.xml", LastMod: h.latestWikiLastMod(r.Context())})
	}
	if h.flagOn(r.Context(), "calendar.enabled") {
		entries = append(entries, sitemapEntry{Loc: base + "/sitemap-calendar.xml", LastMod: h.latestCalendarLastMod(r.Context())})
	}
	if h.flagOn(r.Context(), "scam_alert.enabled") {
		entries = append(entries, sitemapEntry{Loc: base + "/sitemap-scam-alerts.xml", LastMod: h.latestScamAlertsLastMod(r.Context())})
	}
	// /compare is gated by feature.comparison AND feature.jce on the backend
	// (stacked Gates) — drop the comparisons sitemap when either is off.
	if h.flagOn(r.Context(), "feature.comparison") && h.flagOn(r.Context(), "feature.jce") {
		entries = append(entries, sitemapEntry{Loc: base + "/sitemap-comparisons.xml", LastMod: h.latestComparisonsLastMod(r.Context())})
	}
	entries = append(entries, sitemapEntry{Loc: base + "/sitemap-tools.xml"})

	// Advertise extra content chunks when the indexable row set exceeds one
	// file's URL budget.
	if total, err := h.queries.CountPublishedSlugsForSitemap(r.Context()); err == nil {
		for n := 2; n <= maxSitemapChunks && int64((n-1)*sitemapChunkSize) < total; n++ {
			entries = append(entries, sitemapEntry{
				Loc:     base + "/sitemap-content.xml?chunk=" + strconv.Itoa(n),
				LastMod: contentLastMod,
			})
		}
	}

	var buf strings.Builder

	buf.WriteString(xml.Header)
	_ = xml.NewEncoder(&buf).Encode(sitemapindex{
		Xmlns:    "http://www.sitemaps.org/schemas/sitemap/0.9",
		Sitemaps: entries,
	})
	data := []byte(buf.String())
	h.cacheSitemapXML(r.Context(), "index", data)

	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("X-Cache", "MISS")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// latestContentLastMod returns the most recent content updated_at as RFC3339,
// or empty string when no published content exists.
func (h *SitemapHandler) latestContentLastMod(ctx context.Context) string {
	rows, err := h.queries.ListPublishedSlugsForSitemap(ctx, gen.ListPublishedSlugsForSitemapParams{ChunkLimit: sitemapChunkSize})
	if err != nil || len(rows) == 0 {
		return ""
	}

	return rows[0].UpdatedAt.Time.Format(time.RFC3339)
}

// latestSpacesLastMod returns the most recent active space updated_at, or empty.
func (h *SitemapHandler) latestSpacesLastMod(ctx context.Context) string {
	var ts time.Time

	err := h.reader.QueryRow(ctx, `SELECT updated_at FROM spaces WHERE status = 'active' AND deleted_at IS NULL ORDER BY updated_at DESC LIMIT 1`).Scan(&ts)
	if err != nil {
		return ""
	}

	return ts.Format(time.RFC3339)
}

// latestUsersLastMod returns the most recent active user updated_at, or empty.
func (h *SitemapHandler) latestUsersLastMod(ctx context.Context) string {
	var ts time.Time

	err := h.reader.QueryRow(ctx, `SELECT u.updated_at FROM users u
		 WHERE u.status = 'active'
		   AND (NOT EXISTS (SELECT 1 FROM user_group_memberships ugm WHERE ugm.user_id = u.id)
		     OR EXISTS (SELECT 1 FROM user_group_memberships ugm
		                JOIN user_groups ug ON ug.id = ugm.group_id
		                WHERE ugm.user_id = u.id AND ug.allow_search_indexing))
		 ORDER BY u.updated_at DESC LIMIT 1`).Scan(&ts)
	if err != nil {
		return ""
	}

	return ts.Format(time.RFC3339)
}

// latestImagesLastMod returns the most recent updated_at among content rows
// that have a featured image and pass the Section 43 quality gate, or empty.
// Used as the lastmod for /sitemap-images.xml in the sitemap index.
func (h *SitemapHandler) latestImagesLastMod(ctx context.Context) string {
	var ts time.Time

	err := h.reader.QueryRow(ctx, `SELECT c.updated_at FROM contents c
		 WHERE c.status = 'published'
		   AND c.visibility = 'public' AND c.seo_indexable = true
		   AND c.featured_image_id IS NOT NULL
		 ORDER BY c.updated_at DESC LIMIT 1`).Scan(&ts)
	if err != nil {
		return ""
	}

	return ts.Format(time.RFC3339)
}

// ServeContentSitemap serves content-only sitemap entries (P5.6 — Task 31),
// filtered through the Section 43 per-content-type quality gates
// (bots.IsContentIndexableByType) using the seo.sitemap.* thresholds from
// system_settings. This matches the Asynq sitemap:generate worker's gating
// so the on-demand and pre-generated sitemaps agree.
// Ref: japaconnect-engineering/sections/26-seo-performance.md, sections/43-bot-crawler-management.md.
func (h *SitemapHandler) ServeContentSitemap(w http.ResponseWriter, r *http.Request) {
	// §26 chunked sitemap-index: ?chunk=N serves the Nth 50k-URL page of the
	// indexable row set (chunk 1 = the bare /sitemap-content.xml URL). Cache
	// keys are per-chunk so each file caches independently. An invalid or
	// out-of-range chunk is a 404 — the bare URL must not be served twice
	// under different query strings (duplicate-content signal for crawlers).
	chunk := 1
	if s := r.URL.Query().Get("chunk"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxSitemapChunks {
			errpkg.WriteError(w, http.StatusNotFound, "not_found", "Sitemap chunk not found")
			return
		}

		chunk = n
	}

	if chunk > 1 {
		// 404 beyond the last chunk — an empty urlset here would be a valid
		// response but wasteful and confusing in Search Console.
		if total, err := h.queries.CountPublishedSlugsForSitemap(r.Context()); err == nil &&
			int64((chunk-1)*sitemapChunkSize) >= total {
			errpkg.WriteError(w, http.StatusNotFound, "not_found", "Sitemap chunk not found")
			return
		}
	}

	cacheType := "content"
	if chunk > 1 {
		cacheType += ":chunk:" + strconv.Itoa(chunk)
	}

	if h.cachedSitemapXML(w, r, cacheType) {
		return
	}

	rows, err := h.queries.ListPublishedSlugsForSitemap(r.Context(), gen.ListPublishedSlugsForSitemapParams{
		ChunkLimit:  sitemapChunkSize,
		ChunkOffset: int32((chunk - 1) * sitemapChunkSize),
	})
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to generate sitemap")
		return
	}

	cfg := h.sitemapQualityConfig(r.Context())
	base := h.baseURL(r)
	entries := make([]urlEntry, 0, len(rows))

	for _, c := range rows {
		// §42: a disabled feature's content type 404s — its URLs must not
		// be advertised to crawlers (shared doc → global flag state).
		if flag, ok := rssmodel.ContentTypeFeatureFlag[c.ContentType]; ok && !h.flagOn(r.Context(), flag) {
			continue
		}

		isQuestion := c.IsQuestion != nil && *c.IsQuestion
		if !bots.IsContentIndexableByType(bots.ContentIndexableInput{
			ContentType:   c.ContentType,
			Status:        "published",
			Visibility:    c.Visibility,
			WordCount:     int(c.WordCount),
			CommentCount:  int(c.CommentCount),
			ShareCount:    int(c.ShareCount),
			ReactionCount: int(c.ReactionCount),
			ReplyCount:    int(c.ReplyCount),
			IsQuestion:    isQuestion,
			SkipWordGate:  c.ContentType == "forum_thread" || c.ContentType == "discussion", Solved: c.Solved,
			SeoIndexable: c.SeoIndexable,
		}, cfg) {
			continue
		}

		// A content-anchored discussion's own slug 301s to the parent's
		// thread URL — the sitemap advertises the live URL, never a
		// redirect source.
		slug := c.Slug
		if c.ContentType == "discussion" && c.AnchorParentSlug != nil && *c.AnchorParentSlug != "" {
			slug = *c.AnchorParentSlug
		}

		entries = append(entries, urlEntry{
			// Canonical frontend URLs are per-content-type routes
			// (ADR-058 route families: /blog/, /forum/, /story/,
			// /guide/, /comparisons/, /jobs/, /services/, /video/),
			// not the generic /content/ prefix.
			Loc:        base + bots.ContentURLPath(c.ContentType, slug),
			LastMod:    c.UpdatedAt.Time.Format(time.RFC3339),
			ChangeFreq: "weekly",
			Priority:   "0.8",
		})
	}

	h.serveSitemapBytes(w, r, cacheType, renderURLSetXML(entries))
}

// ServeSpacesSitemap serves space sitemap entries (P5.6 — Task 31), filtered
// through the Section 43 space quality gates (bots.IsSpaceIndexable) using the
// seo.sitemap.space_min_* thresholds from system_settings. A space must meet
// minimum member, post, forum-thread, and solved-question counts to be
// included. Forum and question counts are computed via subqueries against
// forum_threads joined to the space's content.
// Ref: japaconnect-engineering/sections/43-bot-crawler-management.md.
func (h *SitemapHandler) ServeSpacesSitemap(w http.ResponseWriter, r *http.Request) {
	if h.cachedSitemapXML(w, r, "spaces") {
		return
	}

	cfg := h.sitemapQualityConfig(r.Context())

	rows, err := h.reader.Query(r.Context(), `SELECT s.slug, s.updated_at, s.member_count, s.post_count,
		        COALESCE(fc.forum_count, 0), COALESCE(qc.question_count, 0)
		 FROM spaces s
		 LEFT JOIN (
		     SELECT c.space_id, count(*) AS forum_count
		     FROM contents c JOIN forum_threads ft ON ft.content_id = c.id
		     WHERE c.status = 'published' AND c.deleted_at IS NULL AND c.visibility = 'public'
		     GROUP BY c.space_id
		 ) fc ON fc.space_id = s.id
		 LEFT JOIN (
		     SELECT c.space_id, count(*) AS question_count
		     FROM contents c JOIN forum_threads ft ON ft.content_id = c.id
		     WHERE c.status = 'published' AND c.deleted_at IS NULL AND c.visibility = 'public'
		       AND ft.solved = true
		     GROUP BY c.space_id
		 ) qc ON qc.space_id = s.id
		 WHERE s.status = 'active' AND s.deleted_at IS NULL AND s.visibility = 'public'
		 ORDER BY s.updated_at DESC
		 LIMIT 50000`)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to generate sitemap")
		return
	}

	defer rows.Close()

	base := h.baseURL(r)
	entries := make([]urlEntry, 0)

	for rows.Next() {
		var slug string

		var updatedAt time.Time

		var memberCount, postCount, forumCount, questionCount int
		if err := rows.Scan(&slug, &updatedAt, &memberCount, &postCount, &forumCount, &questionCount); err != nil {
			continue
		}

		if !bots.IsSpaceIndexable(memberCount, postCount, forumCount, questionCount,
			cfg.MinMembers, cfg.MinPosts, cfg.MinForums, cfg.MinQuestions) {
			continue
		}

		entries = append(entries, urlEntry{
			Loc:        fmt.Sprintf("%s/spaces/%s", base, slug),
			LastMod:    updatedAt.Format(time.RFC3339),
			ChangeFreq: "weekly",
			Priority:   "0.7",
		})
	}

	h.serveSitemapBytes(w, r, "spaces", renderURLSetXML(entries))
}

// ServeTagsSitemap serves tag sitemap entries (P5.6 — Task 31).
func (h *SitemapHandler) ServeTagsSitemap(w http.ResponseWriter, r *http.Request) {
	if h.cachedSitemapXML(w, r, "tags") {
		return
	}

	// Only tags with real content — empty tag pages are thin URLs.
	// 0 disables the gate (list all tags); negative falls back to default.
	cfg := h.sitemapQualityConfig(r.Context())
	minContent := cfg.TagMinContent
	if minContent < 0 {
		minContent = bots.DefaultSitemapQualityConfig().TagMinContent
	}

	query := `SELECT slug FROM tags ORDER BY name LIMIT 50000`
	args := []any{}
	if minContent > 0 {
		// Live count, not the denormalized tags.content_count — that counter
		// includes draft/non-public/deleted content, so a tag could pass the
		// gate with zero indexable items.
		query = `SELECT t.slug FROM tags t
		 WHERE (SELECT count(*) FROM content_tags ct
		        JOIN contents c ON c.id = ct.content_id
		        WHERE ct.tag_id = t.id AND c.status = 'published'
		          AND c.visibility = 'public' AND c.deleted_at IS NULL
		          AND c.seo_indexable = true) >= $1
		 ORDER BY t.name LIMIT 50000`
		args = append(args, minContent)
	}

	rows, err := h.reader.Query(r.Context(), query, args...)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to generate sitemap")
		return
	}

	defer rows.Close()

	base := h.baseURL(r)
	entries := make([]urlEntry, 0)

	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			continue
		}

		entries = append(entries, urlEntry{
			Loc:        fmt.Sprintf("%s/tags/%s", base, slug),
			ChangeFreq: "monthly",
			Priority:   "0.5",
		})
	}

	h.serveSitemapBytes(w, r, "tags", renderURLSetXML(entries))
}

// latestDealsLastMod returns the most recent updated_at among live coupons,
// or empty when none exist. Used as the lastmod for /sitemap-deals.xml.
func (h *SitemapHandler) latestDealsLastMod(ctx context.Context) string {
	var ts time.Time

	err := h.reader.QueryRow(ctx, `SELECT updated_at FROM coupons
		 WHERE status = 'active' AND (expires_at IS NULL OR expires_at > now())
		 ORDER BY updated_at DESC LIMIT 1`).Scan(&ts)
	if err != nil {
		return ""
	}

	return ts.Format(time.RFC3339)
}

// ServeDealsSitemap serves deal-page sitemap entries — one URL per live
// coupon (/deal/{provider-slug}/{coupon-slug}) plus one per active provider
// that has at least one live deal (/deal/{provider-slug}). Coupons without
// a provider use the reserved 'japaconnect' segment.
// Ref: japaconnect-engineering/sections/55-coupons-external-affiliates.md (Deal Pages).
func (h *SitemapHandler) ServeDealsSitemap(w http.ResponseWriter, r *http.Request) {
	if h.cachedSitemapXML(w, r, "deals") {
		return
	}

	base := h.baseURL(r)
	entries := make([]urlEntry, 0)

	// Deals index page (/products/deals) — canonical listing of all live deals.
	entries = append(entries, urlEntry{
		Loc:        base + "/products/deals",
		LastMod:    h.latestDealsLastMod(r.Context()),
		ChangeFreq: "daily",
		Priority:   "0.6",
	})

	rows, err := h.reader.Query(r.Context(), `SELECT c.slug, COALESCE(ap.slug, 'japaconnect'), c.updated_at
		 FROM coupons c
		 LEFT JOIN affiliate_providers ap ON ap.id = c.provider_id
		 WHERE c.status = 'active' AND (c.expires_at IS NULL OR c.expires_at > now())
		   AND (ap.id IS NULL OR ap.is_active)
		 ORDER BY c.updated_at DESC
		 LIMIT 50000`)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to generate sitemap")
		return
	}

	for rows.Next() {
		var slug, providerSlug string

		var updatedAt time.Time
		if err := rows.Scan(&slug, &providerSlug, &updatedAt); err != nil {
			continue
		}

		entries = append(entries, urlEntry{
			Loc:        fmt.Sprintf("%s/deal/%s/%s", base, providerSlug, slug),
			LastMod:    updatedAt.Format(time.RFC3339),
			ChangeFreq: "weekly",
			Priority:   "0.5",
		})
	}

	rows.Close()

	// Partner landing pages for active providers with at least one live deal.
	prows, err := h.reader.Query(r.Context(), `SELECT ap.slug, MAX(c.updated_at)
		 FROM affiliate_providers ap
		 JOIN coupons c ON c.provider_id = ap.id
		  AND c.status = 'active' AND (c.expires_at IS NULL OR c.expires_at > now())
		 WHERE ap.is_active
		 GROUP BY ap.slug`)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to generate sitemap")
		return
	}

	defer prows.Close()

	for prows.Next() {
		var slug string

		var updatedAt time.Time
		if err := prows.Scan(&slug, &updatedAt); err != nil {
			continue
		}

		entries = append(entries, urlEntry{
			Loc:        fmt.Sprintf("%s/deal/%s", base, slug),
			LastMod:    updatedAt.Format(time.RFC3339),
			ChangeFreq: "weekly",
			Priority:   "0.5",
		})
	}

	h.serveSitemapBytes(w, r, "deals", renderURLSetXML(entries))
}

// ServeProductsSitemap serves /sitemap-products.xml — the /products index
// plus every live /product/{slug} detail page (§80 Product Domain, the
// de-wikied surface). Gated by feature.jce like the frontend routes.
func (h *SitemapHandler) ServeProductsSitemap(w http.ResponseWriter, r *http.Request) {
	if h.cachedSitemapXML(w, r, "products") {
		return
	}

	base := h.baseURL(r)
	entries := []urlEntry{{
		Loc:        base + "/products",
		LastMod:    h.latestSimpleLastMod(r.Context(), `SELECT updated_at FROM products ORDER BY updated_at DESC LIMIT 1`),
		ChangeFreq: "daily",
		Priority:   "0.6",
	}}

	rows, err := h.reader.Query(r.Context(), `SELECT slug, updated_at
		 FROM products
		 WHERE deleted_at IS NULL AND slug <> ''
		 ORDER BY updated_at DESC
		 LIMIT 50000`)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to generate sitemap")
		return
	}
	defer rows.Close()

	for rows.Next() {
		var slug string
		var updatedAt time.Time
		if err := rows.Scan(&slug, &updatedAt); err != nil {
			continue
		}
		entries = append(entries, urlEntry{
			Loc:        fmt.Sprintf("%s/product/%s", base, slug),
			LastMod:    updatedAt.Format(time.RFC3339),
			ChangeFreq: "weekly",
			Priority:   "0.5",
		})
	}

	h.serveSitemapBytes(w, r, "products", renderURLSetXML(entries))
}

// latestRoadmapLastMod returns the most recent updated_at among public-status
// roadmap items, or empty when none exist. Used as the lastmod for
// /sitemap-roadmap.xml and the /roadmap board entry.
// Ref: japaconnect-engineering/sections/113-public-product-roadmap.md.
func (h *SitemapHandler) latestRoadmapLastMod(ctx context.Context) string {
	rows, err := h.queries.ListRoadmapSitemapItems(ctx)
	if err != nil || len(rows) == 0 {
		return ""
	}

	return rows[0].UpdatedAt.Time.Format(time.RFC3339)
}

// ServeRoadmapSitemap serves roadmap sitemap entries — the static /roadmap
// board and /roadmap/changelog pages plus one URL per public-status item
// (/roadmap/{slug}). ListRoadmapSitemapItems already restricts to the
// public lifecycle statuses (under_review/planned/in_progress/testing/shipped) and
// excludes soft-deleted rows, so pending/declined/archived items and user
// submissions never reach the sitemap. /roadmap/submit is intentionally
// excluded — it is an auth-required form, not indexable content.
// Ref: japaconnect-engineering/sections/113-public-product-roadmap.md.
func (h *SitemapHandler) ServeRoadmapSitemap(w http.ResponseWriter, r *http.Request) {
	if h.cachedSitemapXML(w, r, "roadmap") {
		return
	}

	rows, err := h.queries.ListRoadmapSitemapItems(r.Context())
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to generate sitemap")
		return
	}

	base := h.baseURL(r)

	// Rows come back ordered by updated_at DESC — the first row's timestamp
	// is the freshest lastmod for the static entries.
	lastMod := ""
	if len(rows) > 0 {
		lastMod = rows[0].UpdatedAt.Time.Format(time.RFC3339)
	}

	entries := []urlEntry{
		{
			Loc:        base + "/roadmap",
			LastMod:    lastMod,
			ChangeFreq: "daily",
			Priority:   "0.6",
		},
		{
			Loc:        base + "/roadmap/changelog",
			LastMod:    lastMod,
			ChangeFreq: "weekly",
			Priority:   "0.5",
		},
	}

	for _, item := range rows {
		entries = append(entries, urlEntry{
			Loc:        base + "/roadmap/" + item.Slug,
			LastMod:    item.UpdatedAt.Time.Format(time.RFC3339),
			ChangeFreq: "weekly",
			Priority:   "0.5",
		})
	}

	// ADR-135: the releases index + one URL per published release.
	// Unreleased entries and yanked releases are excluded — the
	// {slug} detail route 404s for them anyway.
	releaseRows, relErr := h.queries.ListRoadmapReleaseSlugs(r.Context())
	if relErr == nil {
		entries = append(entries, urlEntry{
			Loc:        base + "/roadmap/releases",
			LastMod:    lastMod,
			ChangeFreq: "weekly",
			Priority:   "0.5",
		})
		for _, rel := range releaseRows {
			entries = append(entries, urlEntry{
				Loc:        base + "/roadmap/releases/" + rel.Slug,
				LastMod:    rel.UpdatedAt.Time.Format(time.RFC3339),
				ChangeFreq: "weekly",
				Priority:   "0.5",
			})
		}
	}

	h.serveSitemapBytes(w, r, "roadmap", renderURLSetXML(entries))
}

// ServeUsersSitemap serves user profile sitemap entries (P5.6 — Task 31),
// filtered by the UserGroup-level allow_search_indexing gate (Section 26:
// "admin sets allow_search_indexing per UserGroup. New/unverified members'
// posts excluded from sitemap"). Users whose UserGroup has
// allow_search_indexing = false are excluded.
// Ref: japaconnect-engineering/sections/26-seo-performance.md.
func (h *SitemapHandler) ServeUsersSitemap(w http.ResponseWriter, r *http.Request) {
	if h.cachedSitemapXML(w, r, "users") {
		return
	}

	// Users map to groups through user_group_memberships (not a users.user_group_id
	// column). A user is indexable when they have no group or belong to at least
	// one group with allow_search_indexing = true — matching the Section 26 gate
	// while tolerating multi-group users. The seo.sitemap.user_min_posts gate
	// additionally requires published content — profiles with nothing on them
	// are thin pages that burn crawl budget.
	cfg := h.sitemapQualityConfig(r.Context())
	minPosts := cfg.UserMinPosts
	if minPosts < 0 {
		minPosts = bots.DefaultSitemapQualityConfig().UserMinPosts
	}

	// minPosts == 0 disables the gate (list all indexable users).
	postsGate := ``
	args := []any{}
	if minPosts > 0 {
		postsGate = ` AND (SELECT count(*) FROM contents c
		        WHERE c.author_id = u.id AND c.status = 'published'
		          AND c.visibility = 'public' AND c.deleted_at IS NULL) >= $1`
		args = append(args, minPosts)
	}

	// profile_visibility is enforced on the public endpoint (§19/§50) —
	// 'members'/'followers' profiles 403 for anonymous crawlers, so they
	// must not be advertised in the sitemap.
	rows, err := h.reader.Query(r.Context(), `SELECT u.username, u.updated_at FROM users u
		 LEFT JOIN user_privacy_settings ups ON ups.user_id = u.id
		 WHERE u.status = 'active'
		   AND COALESCE(ups.profile_visibility, 'public') = 'public'
		   AND (NOT EXISTS (SELECT 1 FROM user_group_memberships ugm WHERE ugm.user_id = u.id)
		     OR EXISTS (SELECT 1 FROM user_group_memberships ugm
		                JOIN user_groups ug ON ug.id = ugm.group_id
		                WHERE ugm.user_id = u.id AND ug.allow_search_indexing))`+
		postsGate+`
		 ORDER BY u.updated_at DESC
		 LIMIT 50000`, args...)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to generate sitemap")
		return
	}

	defer rows.Close()

	base := h.baseURL(r)
	entries := make([]urlEntry, 0)

	for rows.Next() {
		var username string

		var updatedAt time.Time
		if err := rows.Scan(&username, &updatedAt); err != nil {
			continue
		}

		entries = append(entries, urlEntry{
			Loc:        fmt.Sprintf("%s/u/%s", base, username),
			LastMod:    updatedAt.Format(time.RFC3339),
			ChangeFreq: "monthly",
			Priority:   "0.6",
		})
	}

	h.serveSitemapBytes(w, r, "users", renderURLSetXML(entries))
}

// imageURLSet is a urlset with the image namespace, for image sitemaps.
// Ref: japaconnect-engineering/sections/26-seo-performance.md (image sitemaps).
type imageURLSet struct {
	XMLName    xml.Name        `xml:"urlset"`
	Xmlns      string          `xml:"xmlns,attr"`
	XmlnsImage string          `xml:"xmlns:image,attr"`
	URLs       []imageURLEntry `xml:"url"`
}

// imageURLEntry is a url entry with optional image sub-elements.
type imageURLEntry struct {
	Loc     string      `xml:"loc"`
	LastMod string      `xml:"lastmod,omitempty"`
	Images  []imageItem `xml:"image,omitempty"`
}

// imageItem is a single <image:image> entry inside a url.
type imageItem struct {
	Loc     string `xml:"image:loc"`
	Title   string `xml:"image:title,omitempty"`
	Caption string `xml:"image:caption,omitempty"`
}

// ServeImagesSitemap serves an image sitemap (Section 26: "Image sitemaps
// included for content with featured images. Regenerated alongside main
// sitemap."). For each published, public, indexable content row that has a
// featured_image_id, emits a <url> with the content's canonical URL and an
// <image:image> sub-element pointing to the featured image's media URL.
// The media URL is resolved via the imgproxy/local-serve fallback
// (media.MediaURL) using the media row's storage_bucket/storage_path.
// The <loc> uses the canonical per-content-type frontend route
// (bots.ContentURLPath — ADR-058 route families), matching
// ServeContentSitemap.
// Ref: japaconnect-engineering/sections/26-seo-performance.md.
func (h *SitemapHandler) ServeImagesSitemap(w http.ResponseWriter, r *http.Request) {
	if h.cachedSitemapXML(w, r, "images") {
		return
	}

	base := h.baseURL(r)

	rows, err := h.reader.Query(r.Context(), `SELECT c.slug, c.content_type, c.updated_at, c.title,
		        m.storage_bucket, m.storage_path, COALESCE(m.alt_text, c.title)
		 FROM contents c
		 JOIN media m ON c.featured_image_id = m.id
		 WHERE c.status = 'published'
		   AND c.deleted_at IS NULL
		   AND c.visibility = 'public' AND c.seo_indexable = true
		   AND c.featured_image_id IS NOT NULL
		   AND m.deleted_at IS NULL AND m.confirmed = true
		 ORDER BY c.updated_at DESC
		 LIMIT 50000`)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to generate image sitemap")
		return
	}

	defer rows.Close()

	entries := make([]imageURLEntry, 0)

	for rows.Next() {
		var slug, contentType, title, storageBucket, storagePath, altText string

		var updatedAt time.Time
		if err := rows.Scan(&slug, &contentType, &updatedAt, &title, &storageBucket, &storagePath, &altText); err != nil {
			continue
		}

		// §42: a disabled feature's content type 404s — its image URLs must
		// not be advertised to crawlers (shared doc → global flag state).
		if flag, ok := rssmodel.ContentTypeFeatureFlag[contentType]; ok && !h.flagOn(r.Context(), flag) {
			continue
		}

		imgURL := h.resolveMediaURL(base, storageBucket, storagePath)
		entries = append(entries, imageURLEntry{
			Loc:     base + bots.ContentURLPath(contentType, slug),
			LastMod: updatedAt.Format(time.RFC3339),
			Images: []imageItem{
				{Loc: imgURL, Title: title, Caption: altText},
			},
		})
	}

	var buf strings.Builder

	buf.WriteString(xml.Header)
	_ = xml.NewEncoder(&buf).Encode(imageURLSet{
		Xmlns:      "http://www.sitemaps.org/schemas/sitemap/0.9",
		XmlnsImage: "http://www.google.com/schemas/sitemap-image/1.1",
		URLs:       entries,
	})

	h.serveSitemapBytes(w, r, "images", []byte(buf.String()))
}

// resolveMediaURL builds a public, absolute media URL from
// storage_bucket/storage_path. When a media URL resolver is wired
// (SetMediaURLResolver → media.MediaURL), the returned signed imgproxy URL
// is used as-is; a relative resolver result (local serve path, when imgproxy
// is unconfigured) is made absolute against the sitemap base URL. Without a
// resolver the local /api/v1/media/serve/ path is prefixed with the site
// base so the emitted <image:loc> is always absolute (sitemaps.org protocol
// requires absolute URLs — relative URLs are rejected by Google Search
// Console).
// Ref: japaconnect-engineering/sections/26-seo-performance.md.
func (h *SitemapHandler) resolveMediaURL(siteBaseURL, storageBucket, storagePath string) string {
	if h.mediaURLFn != nil {
		if u := h.mediaURLFn(storageBucket, storagePath); u != "" {
			if strings.HasPrefix(u, "/") {
				return strings.TrimRight(siteBaseURL, "/") + u
			}

			return u
		}
	}

	return strings.TrimRight(siteBaseURL, "/") + "/api/v1/media/serve/" + storageBucket + "/" + storagePath
}

// renderURLSetXML renders a urlset to XML bytes (with the XML header) for
// caching and serving. Used by all sub-sitemap handlers.
func renderURLSetXML(entries []urlEntry) []byte {
	var buf strings.Builder

	buf.WriteString(xml.Header)
	_ = xml.NewEncoder(&buf).Encode(urlset{
		Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9",
		URLs:  entries,
	})

	return []byte(buf.String())
}

// serveSitemapBytes writes pre-rendered sitemap XML bytes to the response,
// sets standard headers, and caches the bytes in Valkey under the given type.
func (h *SitemapHandler) serveSitemapBytes(w http.ResponseWriter, r *http.Request, sitemapType string, data []byte) {
	h.cacheSitemapXML(r.Context(), sitemapType, data)
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("X-Cache", "MISS")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// ValidateSEO handles GET /admin/seo/validate/:id — validates SEO metadata for
// a content item (Section 26: "validate JSON-LD output for a content item").
// // Ref: japaconnect-engineering/sections/26-seo-performance.md
// // The route validates a CONTENT item, not a pagebuilder page: the canonical
// SEO metadata (meta_title, meta_description, og_image_url, canonical_url,
// seo_indexable) lives on the `contents` table (migration 000165), and the
// JSON-LD template is keyed by content_type via content_type_jsonld_templates.
// The previous implementation queried the `pages` table and returned only
// {id, valid, issues}, which did not match the admin SPA contract
// (SeoValidationResult: type, title, slug, all meta fields, issues, score).
// // Render-time resolution follows Section 26's ResolveMetadata:
// - meta_title -> coalesce(meta_title, title)
// - og_title -> coalesce(meta_title, title) (no og_title column; falls back to title)
// - meta_description / og_description -> meta_description (or body excerpt)
// - og_image_url -> og_image_url (caller may resolve featured_image fallback)
// - canonical_url -> canonical_url (self-referencing fallback handled by caller)
// - robots_meta -> "noindex,nofollow" for private visibility,
// "noindex,follow" when seo_indexable = false,
// "index,follow" otherwise
// - json_ld_type -> @type extracted from the active content_type_jsonld_templates row
// // Score: 100 minus 12 points per issue (floor 0). The admin SPA renders the
// score as a circular progress indicator and lists each issue.
func (h *SitemapHandler) ValidateSEO(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	// Query the contents row with render-time resolution (Section 26).
	// Uses raw pgxpool (the handler's existing pattern) until the
	// sidebar_widgets sqlc blocker is resolved; the equivalent sqlc query
	// is documented in internal/db/queries/seo.sql (GetContentSEOByID).
	const q = `
		SELECT c.id, c.title, c.slug, c.content_type, c.body, c.visibility, c.seo_indexable,
		       c.status, c.comment_count, c.share_count,
		       (SELECT COUNT(*)::int FROM reactions WHERE entity_type = 'content' AND entity_id = c.id) AS reaction_count,
		       COALESCE(c.meta_title, '') AS meta_title,
		       COALESCE(c.meta_description, '') AS meta_description,
		       COALESCE(c.og_image_url, '') AS og_image_url,
		       COALESCE(c.canonical_url, '') AS canonical_url,
		       COALESCE(c.meta_title, c.title) AS og_title,
		       COALESCE(c.meta_description, '') AS og_description,
		       COALESCE(jt.template, '{}'::jsonb) AS jsonld_template
		FROM contents c
		LEFT JOIN content_type_jsonld_templates jt
		       ON jt.content_type = c.content_type
		      AND jt.is_active = true
		WHERE c.id = $1`

	var (
		contentID      string
		title          string
		slug           string
		contentType    string
		body           string
		visibility     string
		seoIndexable   bool
		status         string
		commentCount   int
		shareCount     int
		reactionCount  int
		metaTitle      string
		metaDesc       string
		ogImageURL     string
		canonicalURL   string
		ogTitle        string
		ogDescription  string
		jsonldTemplate []byte
	)

	err := h.reader.QueryRow(r.Context(), q, id).Scan(
		&contentID, &title, &slug, &contentType, &body, &visibility, &seoIndexable,
		&status, &commentCount, &shareCount, &reactionCount,
		&metaTitle, &metaDesc, &ogImageURL, &canonicalURL, &ogTitle, &ogDescription, &jsonldTemplate,
	)
	if err != nil {
		errpkg.WriteError(w, http.StatusNotFound, "not_found", "Content not found")
		return
	}

	// Resolve metadata per Section 26 ResolveMetadata.
	resolvedMetaTitle := metaTitle
	if resolvedMetaTitle == "" {
		resolvedMetaTitle = title
	}

	resolvedMetaDesc := metaDesc
	if resolvedMetaDesc == "" {
		resolvedMetaDesc = excerpt(body, 160)
	}

	resolvedOGTitle := ogTitle
	if resolvedOGTitle == "" {
		resolvedOGTitle = title
	}

	resolvedOGDesc := ogDescription
	if resolvedOGDesc == "" {
		resolvedOGDesc = resolvedMetaDesc
	}

	// robots_meta per Section 26: private -> noindex,nofollow;
	// anything the §43 sitemap quality gate rejects -> noindex,follow
	// (the gate itself denies when seo_indexable=false, unpublished,
	// non-public, or below the per-type word/engagement floor). This mirrors
	// the derived `indexable` flag the public detail pages already honor, so
	// the preview no longer disagrees with the live robots meta.
	indexable := bots.IsContentIndexableByType(bots.ContentIndexableInput{
		ContentType:   contentType,
		Status:        status,
		Visibility:    visibility,
		WordCount:     len(strings.Fields(body)),
		CommentCount:  commentCount,
		ShareCount:    shareCount,
		ReactionCount: reactionCount,
		// ReplyCount/IsQuestion/Solved use comment_count as the forum proxy —
		// the preview doesn't query the forum tables; close enough for a
		// diagnostics view.
		ReplyCount:   commentCount,
		SeoIndexable: seoIndexable,
	}, h.sitemapQualityConfig(r.Context()))

	var robotsMeta string

	switch {
	case visibility == "private":
		robotsMeta = "noindex,nofollow"
	case !indexable:
		robotsMeta = "noindex,follow"
	default:
		robotsMeta = "index,follow"
	}

	// json_ld_type: extract @type from the active template's top-level @type
	// field. Templates are admin-defined per content type (Section 14).
	jsonLDType := ""

	if len(jsonldTemplate) > 0 {
		var tpl struct {
			Type string `json:"@type"`
		}

		if json.Unmarshal(jsonldTemplate, &tpl) == nil {
			jsonLDType = tpl.Type
		}
	}
	// Fallback to the Section 26 schema mapping when no admin template is set.
	if jsonLDType == "" {
		switch contentType {
		case "blog_post":
			jsonLDType = "BlogPosting"
		case "discussion", "question":
			jsonLDType = "QAPage"
		default:
			jsonLDType = "Article"
		}
	}

	// Build the issues list. Each missing/empty SEO field is one issue,
	// and each present-but-too-short or too-long field is a separate issue.
	// Per Section 26 ResolveMetadata, canonical_url and og_image_url have
	// platform-level fallbacks (self-referencing URL and default banner),
	// so an empty value is NOT a "missing" issue — the platform auto-resolves
	// them. Only fields without fallbacks are flagged as missing.
	// Minimum/maximum lengths mirror the client-side computeSeoScore utility
	// (apps/main/src/lib/utils/seo-score.ts) per common SEO best practices.
	issues := []string{}
	if title == "" {
		issues = append(issues, "missing_title")
	}

	if slug == "" {
		issues = append(issues, "missing_slug")
	}

	if resolvedMetaTitle == "" {
		issues = append(issues, "missing_meta_title")
	}

	if resolvedMetaDesc == "" {
		issues = append(issues, "missing_meta_description")
	}

	if resolvedOGTitle == "" {
		issues = append(issues, "missing_og_title")
	}

	if resolvedOGDesc == "" {
		issues = append(issues, "missing_og_description")
	}

	if jsonLDType == "" {
		issues = append(issues, "missing_json_ld_type")
	}

	if robotsMeta == "noindex,nofollow" || robotsMeta == "noindex,follow" {
		issues = append(issues, "not_indexable")
	}

	// Minimum length checks (only for present, non-empty fields).
	if title != "" && len(title) < 10 {
		issues = append(issues, "short_title")
	}

	if slug != "" && len(slug) < 3 {
		issues = append(issues, "short_slug")
	}

	if resolvedMetaTitle != "" && len(resolvedMetaTitle) < 30 {
		issues = append(issues, "short_meta_title")
	}

	if resolvedMetaDesc != "" && len(resolvedMetaDesc) < 70 {
		issues = append(issues, "short_meta_description")
	}

	if resolvedOGTitle != "" && len(resolvedOGTitle) < 30 {
		issues = append(issues, "short_og_title")
	}

	if resolvedOGDesc != "" && len(resolvedOGDesc) < 70 {
		issues = append(issues, "short_og_description")
	}

	// Maximum length checks (over-limit fields).
	if resolvedMetaTitle != "" && len(resolvedMetaTitle) > 60 {
		issues = append(issues, "long_meta_title")
	}

	if resolvedMetaDesc != "" && len(resolvedMetaDesc) > 160 {
		issues = append(issues, "long_meta_description")
	}

	// Score: 100 - 12 per issue, floored at 0.
	score := 100 - len(issues)*12
	if score < 0 {
		score = 0
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(errpkg.NormalizeJSON(map[string]any{
		"data": map[string]any{
			"id":               contentID,
			"type":             contentType,
			"title":            title,
			"slug":             slug,
			"meta_title":       resolvedMetaTitle,
			"meta_description": resolvedMetaDesc,
			"og_title":         resolvedOGTitle,
			"og_description":   resolvedOGDesc,
			"og_image_url":     ogImageURL,
			"canonical_url":    canonicalURL,
			"json_ld_type":     jsonLDType,
			"robots_meta":      robotsMeta,
			"issues":           issues,
			"score":            score,
		},
	}))
}

// excerpt returns the first n characters of body with HTML/markdown noise
// stripped, for meta_description fallback per Section 26 ResolveMetadata.
// Truncation is rune-safe (not byte-safe) so multi-byte UTF-8 characters
// (French accents, Nigerian names) are never split mid-codepoint.
func excerpt(body string, n int) string {
	if body == "" {
		return ""
	}
	// Strip common markdown markers and collapse whitespace. A full
	// strip_markdown lives in internal/content (SanitizeText /
	// ComputeContentHash); this is a lightweight fallback for the
	// validator only.
	s := body
	for _, m := range []string{"#", "*", "_", "`", ">", "- "} {
		s = strings.ReplaceAll(s, m, "")
	}

	s = strings.Join(strings.Fields(s), " ")
	// Rune-safe truncation: slice by character count, not byte count,
	// to avoid producing invalid UTF-8 (Section 7 i18n bug class).
	if r := []rune(s); len(r) > n {
		s = string(r[:n])
	}

	return s
}

// writeError is defined in ogimage.go and shared across the seo package.
