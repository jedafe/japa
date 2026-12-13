package widgets

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/media"
	"github.com/jedafe/japa/internal/sidebars"
)

// tstzVal reproduces what the interface{} scan targets decoded — time.Time
// for a live timestamp, nil for NULL — so the marshaled widget payloads keep
// the exact JSON shape the raw-SQL renderers emitted.
func tstzVal(t pgtype.Timestamptz) any {
	if !t.Valid {
		return nil
	}

	return t.Time
}

// nullableUUIDSpace converts the optional widget space filter into the
// nullable parameter form — nil config means no constraint, exactly like the
// omitted AND clause.
func nullableUUIDSpace(spaceID *pgtype.UUID) pgtype.UUID {
	if spaceID == nil {
		return pgtype.UUID{}
	}

	return *spaceID
}

// Renderer executes the data-source query for a widget type.
// Each widget type has a dedicated renderer that reads from the appropriate
// table(s) and returns JSON-serializable data.
type Renderer struct {
	reader *pgxpool.Pool
}

// NewRenderer creates a Renderer from the reader pool.
func NewRenderer(reader *pgxpool.Pool) *Renderer {
	return &Renderer{reader: reader}
}

// coverImageURL builds a signed imgproxy URL (or local serve fallback) from
// the media storage bucket and path. Returns empty string if either is nil
// or empty. Used by content-based widget renderers to surface cover_image_url
// alongside item data so the frontend can render card thumbnails.
func coverImageURL(bucket, path *string) string {
	if bucket == nil || path == nil || *bucket == "" || *path == "" {
		return ""
	}

	return media.MediaURL(*bucket, *path, media.ImageProxyOpts{})
}

// Render dispatches to the correct per-type renderer and returns the data.
func (r *Renderer) Render(ctx context.Context, w Widget) (json.RawMessage, error) {
	switch w.WidgetType {
	// --- Original 7 (Section 16) ---
	case "latest_content":
		return r.renderLatestContent(ctx, w)
	case "trending_tags":
		return r.renderTrendingTags(ctx, w)
	case "space_members":
		return r.renderSpaceMembers(ctx, w)
	case "user_leaderboard":
		return r.renderUserLeaderboard(ctx, w)
	case "upcoming_events":
		return r.renderUpcomingEvents(ctx, w)
	case "featured_spaces":
		return r.renderFeaturedSpaces(ctx, w)
	case "custom_html":
		return r.renderCustomHTML(ctx, w)
	// --- Extended: content-curation types ---
	case "featured_content":
		return r.renderFeaturedContent(ctx, w)
	case "blog_posts":
		return r.renderBlogPosts(ctx, w)
	case "forum_threads":
		return r.renderForumThreads(ctx, w)
	case "job_listings":
		return r.renderJobListings(ctx, w)
	case "achievements":
		return r.renderAchievements(ctx, w)
	// --- Extended: domain-specific types ---
	case "academy_tracks":
		return r.renderAcademyTracks(ctx, w)
	case "community_digest":
		return r.renderCommunityDigest(ctx, w)
	case "reviews":
		return r.renderReviews(ctx, w)
	case "comparisons":
		return r.renderComparisons(ctx, w)
	case "community_organisations":
		return r.renderCommunityOrganisations(ctx, w)
	case "mentor_spotlight":
		return r.renderMentorSpotlight(ctx, w)
	// --- Extended: form/widget types ---
	case "newsletter_signup":
		return r.renderNewsletterSignup(ctx, w)
	default:
		// Sidebar widget types (Section 59): the config IS the props — echo it
		// back (HTML-bearing keys sanitized) so a sidebar configured_widget
		// renders the type's native UI client-side. configured_widget itself
		// never validates via IsValidWidgetType, so no self-nesting is possible.
		if sidebars.IsValidWidgetType(w.WidgetType) {
			return configEcho(w.Config), nil
		}

		return nil, fmt.Errorf("unsupported widget type: %s", w.WidgetType)
	}
}

// configEcho returns a sidebar-typed widget's config as the render data —
// for chrome/data sidebar types the configuration IS the props object, and the
// client-side SidebarWidgetRenderer performs any data fetching. HTML-bearing
// keys are sanitized server-side, mirroring sidebars.sanitizeWidgetProps
// (defense in depth on top of the client-side sanitizeSidebarHtml).
func configEcho(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("{}")
	}

	var props map[string]any
	if err := json.Unmarshal(raw, &props); err != nil {
		return json.RawMessage("{}")
	}

	if v, ok := props["content"].(string); ok {
		props["content"] = content.SanitizeHTML(v)
	}

	if v, ok := props["html"].(string); ok {
		props["html"] = content.SanitizeHTML(v)
	}

	out, err := json.Marshal(props)
	if err != nil {
		return json.RawMessage("{}")
	}

	return out
}

// widgetConfigLimit extracts the "limit" from the widget config JSON,
// defaulting to 5.
func widgetConfigLimit(config json.RawMessage) int32 {
	var c struct {
		Limit int32 `json:"limit"`
	}

	if len(config) > 0 {
		_ = json.Unmarshal(config, &c)
	}

	if c.Limit <= 0 || c.Limit > 50 {
		return 5
	}

	return c.Limit
}

func widgetConfigSpaceID(config json.RawMessage) *pgtype.UUID {
	var c struct {
		SpaceID string `json:"space_id"`
	}

	if len(config) > 0 {
		_ = json.Unmarshal(config, &c)
	}

	if c.SpaceID == "" {
		return nil
	}

	var u pgtype.UUID
	if err := u.Scan(c.SpaceID); err != nil {
		return nil
	}

	return &u
}

// widgetConfigString extracts a string field from the widget config JSON.
// Returns empty string if the field is absent or the config is empty.
func widgetConfigString(config json.RawMessage, key string) string {
	var c map[string]json.RawMessage
	if len(config) > 0 {
		_ = json.Unmarshal(config, &c)
	}

	raw, ok := c[key]
	if !ok {
		return ""
	}

	var s string
	_ = json.Unmarshal(raw, &s)

	return s
}

// widgetConfigBool extracts a bool field from the widget config JSON.
func widgetConfigBool(config json.RawMessage, key string) bool {
	var c map[string]json.RawMessage
	if len(config) > 0 {
		_ = json.Unmarshal(config, &c)
	}

	raw, ok := c[key]
	if !ok {
		return false
	}

	var b bool
	_ = json.Unmarshal(raw, &b)

	return b
}

// renderLatestContent returns the most recent published content with flexible
// filtering. Config options:
// - content_type: filter by contents.content_type (e.g. "blog", "job_listing",
// "achievement", "discussion"). Empty = all types.
// - space_id: filter by contents.space_id. Empty = all spaces.
// - featured: if true, only return is_pinned=true contents.
// - sort: "recent" (default), "popular" (view_count DESC), "discussed"
// (comment_count DESC).
// // This single renderer covers blog_posts, job_listings, and achievements via
// the content_type filter, but those also have dedicated first-class
// renderers for domain-specific enrichment.
func (r *Renderer) renderLatestContent(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)
	spaceID := widgetConfigSpaceID(w.Config)
	contentType := widgetConfigString(w.Config, "content_type")
	featured := widgetConfigBool(w.Config, "featured")

	sortBy := widgetConfigString(w.Config, "sort")
	if sortBy == "" {
		sortBy = "recent"
	}

	// The optional space/type/featured filters encode as disarmable
	// predicates in the generated query — inert exactly when the conditional
	// clause would have been omitted. The sort key drives per-position CASE
	// arms reproducing the fragment's key sequence.
	rows, err := gen.New(r.reader).WidgetLatestContent(ctx, gen.WidgetLatestContentParams{
		SpaceID:     nullableUUIDSpace(spaceID),
		ContentType: contentType,
		Featured:    featured,
		SortKey:     sortBy,
		LimitRows:   int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("rendering latest_content: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		item := map[string]any{
			"id":            gr.ID,
			"title":         gr.Title,
			"slug":          gr.Slug,
			"author_id":     gr.AuthorID,
			"space_id":      gr.SpaceID,
			"content_type":  gr.ContentType,
			"view_count":    gr.ViewCount,
			"comment_count": gr.CommentCount,
			"created_at":    tstzVal(gr.CreatedAt),
		}
		if url := coverImageURL(gr.CoverStorageBucket, gr.CoverStoragePath); url != "" {
			item["cover_image_url"] = url
		}

		items = append(items, item)
	}

	return json.Marshal(items)
}

// renderTrendingTags returns the most-used tags for the platform.
func (r *Renderer) renderTrendingTags(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)

	rows, err := gen.New(r.reader).WidgetTrendingTags(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("rendering trending_tags: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		items = append(items, map[string]any{
			"id":          gr.ID,
			"name":        gr.Name,
			"slug":        gr.Slug,
			"usage_count": gr.UsageCount,
		})
	}

	return json.Marshal(items)
}

// renderSpaceMembers returns members of a configured space with display info.
func (r *Renderer) renderSpaceMembers(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)

	spaceID := widgetConfigSpaceID(w.Config)
	if spaceID == nil {
		return json.Marshal([]map[string]any{})
	}

	rows, err := gen.New(r.reader).WidgetSpaceMembers(ctx, gen.WidgetSpaceMembersParams{
		SpaceID:   *spaceID,
		LimitRows: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("rendering space_members: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		items = append(items, map[string]any{
			"user_id":      gr.UserID,
			"username":     gr.Username,
			"display_name": gr.DisplayName,
			"joined_at":    tstzVal(gr.JoinedAt),
		})
	}

	return json.Marshal(items)
}

// renderUserLeaderboard returns top users by a metric (default: points).
// Uses the same aggregation as GET /gamification/leaderboard — SUM of
// positive 'points' earns in wallet_ledger (lifetime-points semantics,
// Section 64). display_name/avatar come from user_profiles (they do not
// exist on users; users have no deleted_at — status='active' is the
// soft-delete gate).
func (r *Renderer) renderUserLeaderboard(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)

	rows, err := gen.New(r.reader).WidgetUserLeaderboard(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("rendering user_leaderboard: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		items = append(items, map[string]any{
			"id":           gr.ID,
			"username":     gr.Username,
			"display_name": gr.DisplayName,
			"avatar_url":   gr.AvatarUrl,
			"points":       gr.Points,
		})
	}

	return json.Marshal(items)
}

// renderUpcomingEvents returns upcoming calendar entries.
func (r *Renderer) renderUpcomingEvents(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)

	// §86/ADR-094: calendar_entries has no slug/start_time/end_time columns —
	// the temporal columns are occurs_at/ends_at and entries are keyed by id.
	// Live statuses are published|unverified (unverified renders with a
	// warning but stays public per ADR-094); 'approved' died in migration
	// 000378. Key names mirror the client-side fetch in
	// SidebarWidgetRenderer (starts_at) so SSR and CSR render the same shape.
	// The upcoming window is anchored to CURRENT_DATE, not now(): entries are
	// floating wall times (ADR-094), so a same-day entry stays "upcoming" all
	// day rather than vanishing the instant its wall time passes.
	rows, err := gen.New(r.reader).WidgetUpcomingEvents(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("rendering upcoming_events: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		items = append(items, map[string]any{
			"id":        gr.ID,
			"title":     gr.Title,
			"url":       "/calendar/" + gr.ID.String(),
			"starts_at": tstzVal(gr.OccursAt),
			"ends_at":   tstzVal(gr.EndsAt),
			"timezone":  gr.Timezone,
			// ADR-094: unverified entries stay visible but must carry the
			// warning affordance — the widget badge keys off this field.
			"status": gr.Status,
		})
	}

	return json.Marshal(items)
}

// renderFeaturedSpaces returns featured/public spaces with logo URLs.
func (r *Renderer) renderFeaturedSpaces(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)

	rows, err := gen.New(r.reader).WidgetFeaturedSpaces(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("rendering featured_spaces: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		item := map[string]any{
			"id":          gr.ID,
			"name":        gr.Name,
			"slug":        gr.Slug,
			"description": gr.Description,
		}
		if url := coverImageURL(gr.LogoStorageBucket, gr.LogoStoragePath); url != "" {
			item["logo_url"] = url
		}

		items = append(items, item)
	}

	return json.Marshal(items)
}

// renderCustomHTML returns the config's html field, sanitized server-side
// through content.SanitizeHTML to prevent stored XSS (§5.1/§14 — Renderer
// must allowlist tags, never trust client HTML).
func (r *Renderer) renderCustomHTML(ctx context.Context, w Widget) (json.RawMessage, error) {
	var c struct {
		HTML string `json:"html"`
	}

	if len(w.Config) > 0 {
		_ = json.Unmarshal(w.Config, &c)
	}

	return json.Marshal(map[string]any{"html": content.SanitizeHTML(c.HTML)})
}

// ─── Extended: content-curation types ───────────────────────────────────

// renderFeaturedContent returns admin-pinned content from content_featured,
// joined with the full content row. Ref: §14 content_featured table.
// // Config options (same filtering surface as latest_content):
// - content_type: filter by contents.content_type (e.g. "blog", "job_listing",
// "achievement", "discussion"). Empty = all types.
// - space_id: filter by contents.space_id. Empty = all spaces.
// - sort: "featured" (default, uses featured_order ASC), "recent"
// (published_at DESC), "popular" (view_count DESC), "discussed"
// (comment_count DESC).
func (r *Renderer) renderFeaturedContent(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)
	spaceID := widgetConfigSpaceID(w.Config)
	contentType := widgetConfigString(w.Config, "content_type")

	sortBy := widgetConfigString(w.Config, "sort")
	if sortBy == "" {
		sortBy = "featured"
	}

	// The CASE-arm sort reproduces each whitelisted fragment's key sequence:
	// 'recent'/'popular'/'discussed' order their metric first with
	// featured_order as the tiebreak, every other key falls through to the
	// featured_order-first default — arms that do not match are constant
	// NULL and never participate in ordering.
	rows, err := gen.New(r.reader).WidgetFeaturedContent(ctx, gen.WidgetFeaturedContentParams{
		SpaceID:     nullableUUIDSpace(spaceID),
		ContentType: contentType,
		SortKey:     sortBy,
		LimitRows:   limit,
	})
	if err != nil {
		return nil, fmt.Errorf("rendering featured_content: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		item := map[string]any{
			"id":             gr.ID,
			"title":          gr.Title,
			"slug":           gr.Slug,
			"author_id":      gr.AuthorID,
			"space_id":       gr.SpaceID,
			"content_type":   gr.ContentType,
			"view_count":     gr.ViewCount,
			"comment_count":  gr.CommentCount,
			"published_at":   tstzVal(gr.PublishedAt),
			"featured_order": gr.FeaturedOrder,
			"featured_until": tstzVal(gr.FeaturedUntil),
		}
		if url := coverImageURL(gr.CoverStorageBucket, gr.CoverStoragePath); url != "" {
			item["cover_image_url"] = url
		}

		items = append(items, item)
	}

	return json.Marshal(items)
}

// renderBlogPosts returns recent blog posts (content_type='blog_post') with
// blog-specific fields. Ref: §24 Blog Extension.
func (r *Renderer) renderBlogPosts(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)
	spaceID := widgetConfigSpaceID(w.Config)

	sortBy := widgetConfigString(w.Config, "sort")
	if sortBy == "" {
		sortBy = "recent"
	}

	rows, err := gen.New(r.reader).WidgetBlogPosts(ctx, gen.WidgetBlogPostsParams{
		SpaceID:   nullableUUIDSpace(spaceID),
		SortKey:   sortBy,
		LimitRows: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("rendering blog_posts: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		if gr.AuthorUsername == nil {
			// The raw scan targeted a non-pointer string — a missing author
			// join errored the scan rather than emitting a null username.
			return nil, fmt.Errorf("scanning blog_posts: cannot scan NULL into author_username")
		}

		item := map[string]any{
			"id":              gr.ID,
			"title":           gr.Title,
			"slug":            gr.Slug,
			"author_id":       gr.AuthorID,
			"author_username": *gr.AuthorUsername,
			"space_id":        gr.SpaceID,
			"view_count":      gr.ViewCount,
			"comment_count":   gr.CommentCount,
			"published_at":    tstzVal(gr.PublishedAt),
		}
		if url := coverImageURL(gr.FeaturedStorageBucket, gr.FeaturedStoragePath); url != "" {
			item["featured_image_url"] = url
		}

		items = append(items, item)
	}

	return json.Marshal(items)
}

// renderForumThreads returns hot/recent forum threads. Ref: §08 Forum Q&A.
// Config: sort="hot" (vote_score DESC, default) or "recent" or "unanswered".
func (r *Renderer) renderForumThreads(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)
	spaceID := widgetConfigSpaceID(w.Config)

	sortBy := widgetConfigString(w.Config, "sort")
	if sortBy == "" {
		sortBy = "hot"
	}

	// 'recent' and 'unanswered' order by recency alone; every other key —
	// including unrecognized ones — falls through to the vote-first hot
	// ordering exactly like the initial orderClause value did. The
	// unanswered filter keys off the same sort value the concatenation used.
	rows, err := gen.New(r.reader).WidgetForumThreads(ctx, gen.WidgetForumThreadsParams{
		SortKey:   sortBy,
		SpaceID:   nullableUUIDSpace(spaceID),
		LimitRows: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("rendering forum_threads: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		items = append(items, map[string]any{
			"id":          gr.ID,
			"title":       gr.Title,
			"slug":        gr.Slug,
			"author_id":   gr.AuthorUserID,
			"space_id":    gr.SpaceID,
			"solved":      gr.Solved,
			"vote_score":  gr.VoteScore,
			"reply_count": gr.ReplyCount,
			"view_count":  gr.ViewCount,
			"created_at":  tstzVal(gr.CreatedAt),
		})
	}

	return json.Marshal(items)
}

// renderJobListings returns recent job listings (content_type='job_listing').
// Ref: §63 Jobs Board. Job-specific fields are in field_values JSONB.
func (r *Renderer) renderJobListings(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)
	spaceID := widgetConfigSpaceID(w.Config)

	rows, err := gen.New(r.reader).WidgetJobListings(ctx, gen.WidgetJobListingsParams{
		SpaceID:   nullableUUIDSpace(spaceID),
		LimitRows: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("rendering job_listings: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		var fv map[string]any
		if len(gr.FieldValues) > 0 {
			_ = json.Unmarshal(gr.FieldValues, &fv)
		}

		item := map[string]any{
			"id":           gr.ID,
			"title":        gr.Title,
			"slug":         gr.Slug,
			"author_id":    gr.AuthorID,
			"space_id":     gr.SpaceID,
			"field_values": fv,
			"published_at": tstzVal(gr.PublishedAt),
		}
		if url := coverImageURL(gr.CoverStorageBucket, gr.CoverStoragePath); url != "" {
			item["cover_image_url"] = url
		}

		items = append(items, item)
	}

	return json.Marshal(items)
}

// renderAchievements returns recent achievement posts (content_type=
// 'achievement') joined with achievement_meta for milestone info.
// Ref: §89 Community Achievement Feed.
func (r *Renderer) renderAchievements(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)
	milestoneType := widgetConfigString(w.Config, "milestone_type")

	rows, err := gen.New(r.reader).WidgetAchievements(ctx, gen.WidgetAchievementsParams{
		MilestoneType: milestoneType,
		LimitRows:     limit,
	})
	if err != nil {
		return nil, fmt.Errorf("rendering achievements: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		item := map[string]any{
			"id":                   gr.ID,
			"title":                gr.Title,
			"slug":                 gr.Slug,
			"author_id":            gr.AuthorID,
			"published_at":         tstzVal(gr.PublishedAt),
			"milestone_type":       gr.MilestoneType,
			"destination_space_id": gr.DestinationSpaceID,
			"is_anonymous":         gr.IsAnonymous,
		}
		if url := coverImageURL(gr.CoverStorageBucket, gr.CoverStoragePath); url != "" {
			item["cover_image_url"] = url
		}

		items = append(items, item)
	}

	return json.Marshal(items)
}

// ─── Extended: domain-specific types ────────────────────────────────────

// renderAcademyTracks returns published academy tracks.
// Ref: §36 Academy Platform.
func (r *Renderer) renderAcademyTracks(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)
	difficulty := widgetConfigString(w.Config, "difficulty")

	rows, err := gen.New(r.reader).WidgetAcademyTracks(ctx, gen.WidgetAcademyTracksParams{
		Difficulty: difficulty,
		LimitRows:  limit,
	})
	if err != nil {
		return nil, fmt.Errorf("rendering academy_tracks: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		item := map[string]any{
			"id":             gr.ID,
			"title":          gr.Title,
			"slug":           gr.Slug,
			"description":    gr.Description,
			"difficulty":     gr.Difficulty,
			"cover_media_id": gr.CoverMediaID,
			"sort_order":     gr.SortOrder,
		}
		if url := coverImageURL(gr.CoverStorageBucket, gr.CoverStoragePath); url != "" {
			item["cover_image_url"] = url
		}

		items = append(items, item)
	}

	return json.Marshal(items)
}

// renderCommunityDigest returns the latest published digest editions.
// Ref: §84 Community Digest Widget.
func (r *Renderer) renderCommunityDigest(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)
	spaceID := widgetConfigSpaceID(w.Config)

	rows, err := gen.New(r.reader).WidgetCommunityDigest(ctx, gen.WidgetCommunityDigestParams{
		SpaceID:   nullableUUIDSpace(spaceID),
		LimitRows: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("rendering community_digest: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		publishedAt := tstzVal(gr.PublishedAt)

		// The sidebar item renderer reads item.title for the row label
		// (item.title ?? item.name ?? item.tag ?? item.username) — a digest
		// edition has none, so rows rendered blank labels (audit BUG-010).
		// The compact sidebar widget only needs id + title + url: the full
		// content payload, mail state, and scheduling metadata stay server-
		// side (audit BUG-016 — slim widget payload).
		label := "Weekly Community Digest"
		if gr.Cadence == "monthly" {
			label = "Monthly Community Digest"
		}
		if ts, ok := publishedAt.(time.Time); ok && !ts.IsZero() {
			label += " — " + ts.Format("2 Jan 2006")
		}

		items = append(items, map[string]any{
			"id":           gr.ID,
			"title":        label,
			"space_id":     gr.SpaceID,
			"published_at": publishedAt,
			"url":          "/digest/" + gr.ID.String(),
		})
	}

	return json.Marshal(items)
}

// renderReviews returns recent published reviews with aggregate ratings.
// Ref: §29 Universal Ratings & Reviews.
func (r *Renderer) renderReviews(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)
	entityType := widgetConfigString(w.Config, "entity_type")

	rows, err := gen.New(r.reader).WidgetReviews(ctx, gen.WidgetReviewsParams{
		EntityType: entityType,
		LimitRows:  limit,
	})
	if err != nil {
		return nil, fmt.Errorf("rendering reviews: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		if gr.ReviewerUsername == nil {
			// The raw scan targeted a non-pointer string — a missing reviewer
			// join errored the scan rather than emitting a null username.
			return nil, fmt.Errorf("scanning reviews: cannot scan NULL into reviewer_username")
		}

		items = append(items, map[string]any{
			"id":                gr.ID,
			"entity_type":       gr.EntityType,
			"entity_id":         gr.EntityID,
			"reviewer_id":       gr.ReviewerUserID,
			"reviewer_username": *gr.ReviewerUsername,
			"rating":            gr.Rating,
			"title":             gr.Title,
			"body":              gr.Body,
			"created_at":        tstzVal(gr.CreatedAt),
		})
	}

	return json.Marshal(items)
}

// renderComparisons returns recent published public comparison articles.
// Comparison items (the entities inside a matrix) have no standalone public
// route, so the widget lists the comparisons themselves — each row carries
// content_type/depth/slug so renderers deep-link quick workspaces to
// /compare/{slug} and detailed articles to /comparisons/{slug}. Quick
// comparisons never appear: they are private drafts by construction (§30).
// Ref: §30 Generic Comparison System.
func (r *Renderer) renderComparisons(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)

	rows, err := gen.New(r.reader).WidgetComparisons(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("rendering comparisons: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		item := map[string]any{
			"id":           gr.ID,
			"title":        gr.Title,
			"slug":         gr.Slug,
			"content_type": "comparison",
			"depth":        gr.Depth,
			"published_at": tstzVal(gr.PublishedAt),
		}
		if gr.AuthorUsername != nil && *gr.AuthorUsername != "" {
			item["author_username"] = *gr.AuthorUsername
		}
		if url := coverImageURL(gr.CoverStorageBucket, gr.CoverStoragePath); url != "" {
			item["cover_image_url"] = url
		}

		items = append(items, item)
	}

	return json.Marshal(items)
}

// renderCommunityOrganisations returns active community organisations.
// Ref: §101 Diaspora Community Locator.
func (r *Renderer) renderCommunityOrganisations(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)
	orgType := widgetConfigString(w.Config, "org_type")
	originCommunity := widgetConfigString(w.Config, "origin_community")

	rows, err := gen.New(r.reader).WidgetCommunityOrganisations(ctx, gen.WidgetCommunityOrganisationsParams{
		OrgType:         orgType,
		OriginCommunity: originCommunity,
		LimitRows:       limit,
	})
	if err != nil {
		return nil, fmt.Errorf("rendering community_organisations: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		if gr.OriginCommunity == nil {
			// The raw scan targeted a non-pointer string — a NULL
			// origin_community errored the scan rather than emitting null.
			return nil, fmt.Errorf("scanning community_organisations: cannot scan NULL into origin_community")
		}

		items = append(items, map[string]any{
			"id":                   gr.ID,
			"name":                 gr.Name,
			"slug":                 gr.Slug,
			"org_type":             gr.OrgType,
			"origin_community":     *gr.OriginCommunity,
			"destination_space_id": gr.DestinationSpaceID,
			"city_space_id":        gr.CitySpaceID,
			"address":              gr.Address,
			"website_url":          gr.WebsiteUrl,
			"is_verified":          gr.IsVerified,
			"is_active":            gr.IsActive,
		})
	}

	return json.Marshal(items)
}

// renderMentorSpotlight returns available mentors with top ratings.
// Ref: §102 Mentorship Matching.
func (r *Renderer) renderMentorSpotlight(ctx context.Context, w Widget) (json.RawMessage, error) {
	limit := widgetConfigLimit(w.Config)

	rows, err := gen.New(r.reader).WidgetMentorSpotlight(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("rendering mentor_spotlight: %w", err)
	}

	items := make([]map[string]any, 0)

	for _, gr := range rows {
		var skillsArr, goalsArr []any
		if len(gr.Skills) > 0 {
			_ = json.Unmarshal(gr.Skills, &skillsArr)
		}

		if len(gr.Goals) > 0 {
			_ = json.Unmarshal(gr.Goals, &goalsArr)
		}

		// The raw scan decoded the numeric into a non-pointer float64 — a
		// NULL rating_avg errored the scan and failed the widget rather than
		// emitting 0, so the same NULL guard applies here. Valid numerics
		// reproduce the float JSON number shape rather than pgtype.Numeric's
		// object form.
		if !gr.RatingAvg.Valid {
			return nil, fmt.Errorf("scanning mentor_spotlight: cannot scan NULL into rating_avg")
		}

		ratingAvg, _ := gr.RatingAvg.Float64Value()

		items = append(items, map[string]any{
			"id":            gr.ID,
			"user_id":       gr.UserID,
			"username":      gr.Username,
			"display_name":  gr.DisplayName,
			"bio":           gr.Bio,
			"skills":        skillsArr,
			"goals":         goalsArr,
			"rating_avg":    ratingAvg.Float64,
			"session_count": gr.SessionCount,
		})
	}

	return json.Marshal(items)
}

// ─── Extended: form/widget types ────────────────────────────────────────

// renderNewsletterSignup returns the widget config for an email capture form.
// This is a form widget — it doesn't query the DB but returns the config so
// the frontend can render the signup form with the correct list_id and labels.
// Submissions go to POST /api/v1/newsletter/subscribe.
// Ref: §62 Newsletter.
func (r *Renderer) renderNewsletterSignup(ctx context.Context, w Widget) (json.RawMessage, error) {
	var c struct {
		ListID      string `json:"list_id"`
		Heading     string `json:"heading"`
		Subtext     string `json:"subtext"`
		ButtonText  string `json:"button_text"`
		Placeholder string `json:"placeholder"`
	}

	if len(w.Config) > 0 {
		_ = json.Unmarshal(w.Config, &c)
	}
	// Apply defaults.
	if c.Heading == "" {
		c.Heading = "Subscribe to our newsletter"
	}

	if c.ButtonText == "" {
		c.ButtonText = "Subscribe"
	}

	if c.Placeholder == "" {
		c.Placeholder = "Enter your email"
	}

	return json.Marshal(map[string]any{
		"list_id":     c.ListID,
		"heading":     c.Heading,
		"subtext":     c.Subtext,
		"button_text": c.ButtonText,
		"placeholder": c.Placeholder,
		"endpoint":    "/api/v1/newsletter/subscribe",
	})
}
