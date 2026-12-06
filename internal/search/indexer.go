// Package search — indexer.go owns the document sync path: fetching entity
// rows from PostgreSQL and upserting them into the search engine indexes.
// // The Indexer implements the worker.SearchIndexer interface so the Asynq
// search_index_sync task can stay thin — it parses the payload and delegates
// here. Keeping the DB fetch and document shaping in the search package means
// the index schema lives in one place next to the query code that reads it
// back.
package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/features"
	rssmodel "github.com/jedafe/japa/internal/rss/model"
)

// maxExcerptRunes caps the excerpt stored in the search document so the
// index stays small and result previews stay readable.
const maxExcerptRunes = 200

// Indexer syncs content documents into the posts index. Bulk reindex
// sweeps read from the replica (lag-tolerant), but per-entity fetches go
// to `latest` — a write-triggered index task can run before the replica
// catches up, and a stale read would reindex (or resurrect) the old row.
type Indexer struct {
	engine Engine
	read   *gen.Queries // bulk listings (ReindexAll) — replica OK
	latest *gen.Queries // per-entity fetches — primary when configured
	pool   *db.DB
	// flags evaluates feature-flag state for indexed content types (§42) —
	// globally-disabled types are subtracted from denormalized counts baked
	// into shared index documents.
	flags features.FlagEvaluator
}

// NewIndexer creates an Indexer backed by the given search engine and
// database read queries. Either may be nil: a nil engine makes IndexContent
// a logged no-op, and a nil read set is a programming error that surfaces on
// the first call. Per-entity fetches default to the same `read` set — call
// SetLatestRead with the writer pool to eliminate replica lag.
func NewIndexer(engine Engine, read *gen.Queries) *Indexer {
	return &Indexer{engine: engine, read: read, latest: read}
}

// SetLatestRead points per-entity IndexXxx fetches at the given query set —
// pass the writer pool so a just-committed status/visibility change is
// visible to the gate. Bulk ReindexAll listings stay on the replica.
func (i *Indexer) SetLatestRead(q *gen.Queries) {
	if q != nil {
		i.latest = q
	}
}

// SetPool injects the database pool for background reindex operations.
// Optional — when nil, reindex-from-pool operations are skipped.
func (i *Indexer) SetPool(d *db.DB) { i.pool = d }

// HasPool returns true when a database pool has been injected.
func (i *Indexer) HasPool() bool { return i.pool != nil }

// contentDocument is the shape stored in the posts index. Field names match
// the engine's searchable/filterable attributes.
type contentDocument struct {
	ID string `json:"id"`

	Title             string   `json:"title"`
	Slug              string   `json:"slug"`
	Excerpt           string   `json:"excerpt"`
	ContentType       string   `json:"content_type"`
	URL               string   `json:"url"`
	Status            string   `json:"status"`
	SpaceID           string   `json:"space_id"`
	TagSlugs          []string `json:"tag_slugs"`
	RelevantCountries []string `json:"relevant_countries"`
	// §79 — story origin/destination axes, populated only for
	// content_type=story rows so the axes are exposed for Meilisearch
	// faceting (empty for every other content type).
	OriginSpaceID      string `json:"origin_space_id,omitempty"`
	DestinationSpaceID string `json:"destination_space_id,omitempty"`
	AuthorID           string `json:"author_user_id"`   // §41 mutual-block filter (never serialized)
	CreatedAt          int64  `json:"created_at"`       // unix timestamp for §54 ?sort=latest
	EngagementScore    int64  `json:"engagement_score"` // weighted engagement for §54 ?sort=top
}

// IndexContent fetches the content row identified by contentID+ID and
// upserts it into the posts index. UpsertDocuments is primary-key replace —
// a document with the same id is overwritten — so this handles both create
// and update without a separate code path.
func (ix *Indexer) IndexContent(ctx context.Context, contentID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	row, err := ix.latest.GetContentByID(ctx,
		pgtype.UUID{Bytes: contentID, Valid: true},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexPosts, contentID)
		}

		return fmt.Errorf("fetching content for index: %w", err)
	}

	// Only published + public + unmoderated content is searchable. Search has
	// no per-viewer visibility filtering (results share a cache), so drafts,
	// scheduled, archived, members-only, private, and auto-hidden rows must
	// never reach the index (delete any stale doc). Mirrors the ListContents
	// visibility gate used by ReindexAll.
	if row.Status != "published" || row.Visibility != "public" || row.AutoHidden {
		return ix.DeleteDocument(ctx, IndexPosts, contentID)
	}

	// §05 space-visibility cascade, mirrored for search from
	// IsContentVisibleToUser: the parent space must be live and public —
	// content inside members/private spaces requires membership, so the
	// shared public index must never carry it. Deleted/non-active spaces
	// evict their content too (same intent gate as IndexForumThread). A
	// dangling space_id (LEFT JOIN miss in the read-path predicate)
	// resolves to visible.
	if row.SpaceID.Valid {
		sp, serr := ix.latest.GetSpaceByID(ctx, row.SpaceID)
		switch {
		case errors.Is(serr, pgx.ErrNoRows):
			// dangling space reference — treated as spaceless like the
			// read-path LEFT JOIN.
		case serr != nil:
			return fmt.Errorf("fetching content's space for index: %w", serr)
		default:
			if sp.DeletedAt.Valid || sp.Status != "active" || sp.Visibility != "public" {
				return ix.DeleteDocument(ctx, IndexPosts, contentID)
			}
		}
	}

	// Fetch tag slugs for the content so tag-scoped search works (§54
	// GET /tags/{slug}/search). Best-effort: a query error degrades to an
	// empty tag list — the document is still indexed without tag filtering.
	tagSlugs := ix.resolveContentTagSlugs(ctx, row.ID)

	spaceID := ""
	if row.SpaceID.Valid {
		spaceID = row.SpaceID.String()
	}

	doc := contentDocument{
		ID: row.ID.String(),

		Title:             row.Title,
		Slug:              row.Slug,
		Excerpt:           buildExcerpt(row.Body),
		ContentType:       row.ContentType,
		URL:               contentURL(row.ContentType, row.Slug),
		Status:            row.Status,
		SpaceID:           spaceID,
		TagSlugs:          tagSlugs,
		RelevantCountries: ix.resolveRelevantCountries(ctx, row.GeoSpaceID),
		AuthorID:          row.AuthorID.String(),
		CreatedAt:         row.CreatedAt.Time.Unix(),
		EngagementScore:   int64(row.ViewCount) + int64(row.CommentCount)*3 + int64(row.ShareCount)*5 + int64(row.ReshareCount)*2,
	}

	// §79: story rows carry their canonical origin/destination axes from
	// story_meta so filtered search can facet on them. Best-effort like the
	// tag-slug resolution — a story whose meta row is missing still indexes,
	// just without the facet attributes.
	if row.ContentType == "story" {
		origin, dest := ix.resolveStoryAxes(ctx, row.ID)
		doc.OriginSpaceID = origin
		doc.DestinationSpaceID = dest
	}

	if err := ix.engine.UpsertDocuments(ctx, IndexPosts, []contentDocument{doc}); err != nil {
		return fmt.Errorf("indexing content %s: %w", doc.ID, err)
	}

	slog.Info("search:index: content indexed", "content_id", doc.ID, "title", doc.Title)

	return nil
}

// resolveRelevantCountries walks up the space hierarchy from the content's
// geo_space_id to find the country-level space's geo_code (ISO 3166-1
// alpha-2). Returns an empty slice (globally relevant) when the content has
// no geo_space_id or the country cannot be resolved. ADR-064.
func (ix *Indexer) resolveRelevantCountries(ctx context.Context, geoSpaceID pgtype.UUID) []string {
	if !geoSpaceID.Valid {
		return []string{}
	}

	const maxDepth = 5

	currentID := geoSpaceID
	for range maxDepth {
		space, err := ix.latest.GetSpaceByID(ctx,
			currentID,
		)
		if err != nil {
			return []string{}
		}

		if space.Level == "country" && space.GeoCode != nil && *space.GeoCode != "" {
			return []string{strings.ToUpper(*space.GeoCode)}
		}

		if !space.ParentID.Valid {
			return []string{}
		}

		currentID = space.ParentID
	}

	return []string{}
}

// resolveStoryAxes reads the canonical origin/destination space axes for a
// story from story_meta (§79) through the sqlc query set — the same path as
// resolveContentTagSlugs, so it works in both event-driven indexing and the
// cmd/reindex bulk sweep (which never injects a pool). Best-effort: any error
// or missing row resolves to empty strings so indexing never fails over
// facet data.
func (ix *Indexer) resolveStoryAxes(ctx context.Context, contentID pgtype.UUID) (string, string) {
	meta, err := ix.latest.GetStoryMetaByContent(ctx, contentID)
	if err != nil {
		return "", ""
	}

	originStr, destStr := "", ""
	if meta.OriginSpaceID.Valid {
		originStr = meta.OriginSpaceID.String()
	}

	if meta.DestinationSpaceID.Valid {
		destStr = meta.DestinationSpaceID.String()
	}

	return originStr, destStr
}

// resolveContentTagSlugs returns the slugs of all tags attached to the given
// content ID. Used to populate the tag_slugs array in the posts index document
// so tag-scoped search (§54 GET /tags/{slug}/search) can filter on it.
// Best-effort: on error returns an empty slice so indexing still succeeds.
func (ix *Indexer) resolveContentTagSlugs(ctx context.Context, contentID pgtype.UUID) []string {
	if ix.read == nil {
		return []string{}
	}

	tags, err := ix.latest.ListContentTags(ctx, contentID)
	if err != nil {
		slog.Warn("search:index: listing content tags failed", "content_id", contentID.String(), "error", err)
		return []string{}
	}

	slugs := make([]string, 0, len(tags))
	for _, t := range tags {
		slugs = append(slugs, t.Slug)
	}

	return slugs
}

// buildExcerpt produces a plain-text preview from a content body that may be
// Tiptap/ProseMirror JSON (object or array form), HTML, or plain text. It
// collapses whitespace and truncates to a rune-counted length so multi-byte
// text never splits a code point. The ellipsis marks truncation so callers
// can tell a full body from a cut one.
func buildExcerpt(body string) string {
	plain := tiptapPlainText(body)

	cleaned := strings.Join(strings.Fields(plain), " ")
	if utf8.RuneCountInString(cleaned) <= maxExcerptRunes {
		return cleaned
	}

	runes := []rune(cleaned)

	return string(runes[:maxExcerptRunes]) + "…"
}

// tiptapPlainText extracts readable text from a content body that may be
// Tiptap/ProseMirror JSON, HTML, or plain text. It handles the two Tiptap
// shapes stored in JapaConnect:
// - A full document object: {"type":"doc","content":[...]}
// - A bare array of nodes: [{"type":"paragraph","content":[...]}]
// // HTML bodies are tag-stripped; anything else is returned as-is so a plain
// text body still works.
func tiptapPlainText(body string) string {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return ""
	}

	switch trimmed[0] {
	case '{':
		// Tiptap document object — extract text from the "content" array.
		if text, ok := extractTiptapDoc([]byte(trimmed)); ok {
			return text
		}
	case '[':
		// Bare array of Tiptap nodes (forum_threads.body shape).
		if text, ok := extractTiptapNodes([]byte(trimmed)); ok {
			return text
		}
	case '<':
		// HTML — strip tags.
		return stripHTMLTags(trimmed)
	case '"':
		// JSON-string body (e.g. doc_pages.content stored as a quoted string).
		// Unwrap it so the excerpt shows the inner text rather than raw quotes.
		var s string
		if err := json.Unmarshal([]byte(trimmed), &s); err == nil {
			return tiptapPlainText(s)
		}
	}

	return trimmed
}

// extractTiptapDoc parses a Tiptap document object and returns the
// concatenated text of all text nodes.
func extractTiptapDoc(data []byte) (string, bool) {
	var doc struct {
		Type    string        `json:"type"`
		Content []interface{} `json:"content"`
	}

	if err := json.Unmarshal(data, &doc); err != nil {
		return "", false
	}

	if doc.Type != "doc" {
		return "", false
	}

	var sb strings.Builder
	for _, node := range doc.Content {
		walkTiptapNode(node, &sb)
	}

	return strings.TrimSpace(sb.String()), true
}

// extractTiptapNodes parses a bare array of Tiptap nodes and returns the
// concatenated text of all text nodes.
func extractTiptapNodes(data []byte) (string, bool) {
	var nodes []interface{}
	if err := json.Unmarshal(data, &nodes); err != nil {
		return "", false
	}

	var sb strings.Builder
	for _, node := range nodes {
		walkTiptapNode(node, &sb)
	}

	return strings.TrimSpace(sb.String()), true
}

// walkTiptapNode recursively traverses a Tiptap node, appending text from
// "text" leaf nodes and recursing into "content" children.
func walkTiptapNode(node interface{}, sb *strings.Builder) {
	m, ok := node.(map[string]interface{})
	if !ok {
		return
	}

	if text, ok := m["text"].(string); ok {
		sb.WriteString(text)
		sb.WriteByte(' ')
	}

	if content, ok := m["content"].([]interface{}); ok {
		for _, child := range content {
			walkTiptapNode(child, sb)
		}
	}
}

// stripHTMLTags removes HTML markup from s, leaving only the visible text.
// It is a deliberately simple scanner — search excerpts do not need full
// HTML parsing, just tag removal.
func stripHTMLTags(s string) string {
	var sb strings.Builder

	inTag := false

	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			sb.WriteRune(r)
		}
	}

	return sb.String()
}

// contentURL maps a content type and slug to the frontend route a result link
// should open. Unknown types fall back to the generic content path so a new
// type never produces a broken link — it just routes to the content viewer.
func contentURL(contentType, slug string) string {
	// Page Builder pages are canonical at the root-level /{slug}; every
	// other type resolves through the shared ADR-058 route-prefix map.
	if contentType == "page" {
		return "/" + slug
	}
	return rssmodel.LinkPathFor(contentType) + slug
}

// ---------------------------------------------------------------------------
// Forum Thread Indexer
// ---------------------------------------------------------------------------

// forumThreadDocument is the shape stored in the forum_threads index.
type forumThreadDocument struct {
	ID string `json:"id"`

	Title        string `json:"title"`
	Slug         string `json:"slug"`
	BodyPreview  string `json:"excerpt"`
	SpaceID      string `json:"space_id"`
	Solved       bool   `json:"solved"`
	AuthorUserID string `json:"author_user_id"`
	URL          string `json:"url"`
	CreatedAt    int64  `json:"created_at"` // unix timestamp for §54 ?sort=latest
}

// IndexForumThread fetches a forum thread and upserts it into the
// forum_threads index.
func (ix *Indexer) IndexForumThread(ctx context.Context, threadID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	row, err := ix.latest.GetForumThreadByID(ctx,
		pgtype.UUID{Bytes: threadID, Valid: true},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexForumThreads, threadID)
		}

		return fmt.Errorf("fetching forum thread for index: %w", err)
	}

	// §05 space-visibility cascade, mirrored for search: private-space
	// threads are 404 to non-members and must never be indexed; members-
	// space threads expose only the title to non-members, so the doc keeps
	// the title but not the body preview; a deleted or non-active space
	// hides its threads entirely. A missing space row resolves to 'public'
	// (GetForumThreadSpaceAccess COALESCEs the same way).
	spaceVisibility := "public"
	if row.SpaceID.Valid {
		sp, serr := ix.latest.GetSpaceByID(ctx, row.SpaceID)
		switch {
		case errors.Is(serr, pgx.ErrNoRows):
			// dangling space reference — treated as 'public' like the
			// read-path COALESCE.
		case serr != nil:
			return fmt.Errorf("fetching thread's space for index: %w", serr)
		default:
			spaceVisibility = sp.Visibility
			if sp.DeletedAt.Valid || sp.Status != "active" || spaceVisibility == "private" {
				return ix.DeleteDocument(ctx, IndexForumThreads, threadID)
			}
		}
	}

	bodyPreview := ""
	if spaceVisibility != "members" {
		bodyPreview = buildExcerpt(string(row.Body))
	}

	// Anonymous threads must not store the author id in the index — the
	// raw document is queryable outside the API response shaping, so the
	// field is left empty to preserve §08 anonymity.
	authorID := ""
	if !row.IsAnonymous {
		authorID = row.AuthorUserID.String()
	}

	doc := forumThreadDocument{
		ID: row.ID.String(),

		Title:        row.Title,
		Slug:         row.Slug,
		BodyPreview:  bodyPreview,
		SpaceID:      row.SpaceID.String(),
		Solved:       row.Solved,
		AuthorUserID: authorID,
		URL:          "/thread/" + row.Slug,
		CreatedAt:    row.CreatedAt.Time.Unix(),
	}

	docs := []forumThreadDocument{doc}
	if err := ix.engine.UpsertDocuments(ctx, IndexForumThreads, docs); err != nil {
		return fmt.Errorf("indexing forum thread %s: %w", doc.ID, err)
	}

	slog.Info("search:index: forum thread indexed", "thread_id", doc.ID, "title", doc.Title)

	return nil
}

// ---------------------------------------------------------------------------
// Space Indexer
// ---------------------------------------------------------------------------

// spaceDocument is the shape stored in the spaces index.
type spaceDocument struct {
	ID string `json:"id"`

	Name             string `json:"title"`
	Slug             string `json:"slug"`
	Description      string `json:"excerpt"`
	Level            string `json:"level"`
	Status           string `json:"status"`
	ParentID         string `json:"parent_id"`
	MemberCount      int32  `json:"member_count"`
	Verified         bool   `json:"verified"`
	VerificationType string `json:"verification_type,omitempty"`
	URL              string `json:"url"`
	CreatedAt        int64  `json:"created_at"` // unix timestamp for §54 ?sort=latest
}

// IndexSpace fetches a space and upserts it into the spaces index.
func (ix *Indexer) IndexSpace(ctx context.Context, spaceID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	row, err := ix.latest.GetSpaceByID(ctx,
		pgtype.UUID{Bytes: spaceID, Valid: true},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexSpaces, spaceID)
		}

		return fmt.Errorf("fetching space for index: %w", err)
	}

	// BUG-045: the spaces index has no visibility filter — non-public and
	// non-active spaces must never be indexed (delete any stale doc).
	if row.Visibility != "public" || row.Status != "active" || row.DeletedAt.Valid {
		return ix.DeleteDocument(ctx, IndexSpaces, spaceID)
	}

	desc := ""
	if row.Description != nil {
		desc = *row.Description
	}

	vtype := ""
	if row.VerificationType != nil {
		vtype = *row.VerificationType
	}

	doc := spaceDocument{
		ID: row.ID.String(),

		Name:             row.Name,
		Slug:             row.Slug,
		Description:      desc,
		Level:            row.Level,
		Status:           row.Status,
		ParentID:         row.ParentID.String(),
		MemberCount:      row.MemberCount,
		Verified:         row.Verified,
		VerificationType: vtype,
		URL:              "/spaces/" + row.Slug,
		CreatedAt:        row.CreatedAt.Time.Unix(),
	}

	docs := []spaceDocument{doc}
	if err := ix.engine.UpsertDocuments(ctx, IndexSpaces, docs); err != nil {
		return fmt.Errorf("indexing space %s: %w", doc.ID, err)
	}

	slog.Info("search:index: space indexed", "space_id", doc.ID, "name", doc.Name)

	return nil
}

// ---------------------------------------------------------------------------
// User Indexer
// ---------------------------------------------------------------------------

// userDocument is the shape stored in the users index.
type userDocument struct {
	ID string `json:"id"`

	Username         string `json:"title"`
	DisplayName      string `json:"excerpt"`
	Bio              string `json:"bio"`
	AvatarURL        string `json:"avatar_url"` // §54 autocomplete type-specific field
	Status           string `json:"status"`     // effective standing (GetUserProfile CASE)
	URL              string `json:"url"`
	CreatedAt        int64  `json:"created_at"` // unix timestamp for §54 ?sort=latest
	Verified         bool   `json:"verified"`
	VerificationType string `json:"verification_type,omitempty"`
}

// IndexUser fetches a user profile and upserts it into the users index.
// Uses GetUserProfile which JOINs user_profiles for display_name and bio.
// Respects the search_indexable privacy opt-out (§13, §19): if the user has
// opted out of discoverability, their document is deleted from the index
// instead of upserted.
func (ix *Indexer) IndexUser(ctx context.Context, userID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	uID := pgtype.UUID{Bytes: userID, Valid: true}

	// §13/§19: check search_indexable opt-out before indexing. If the user
	// has opted out of discoverability, remove them from the index so they
	// don't appear in search results. Best-effort: if the privacy settings
	// row is missing, default to indexable (COALESCE true in the query).
	priv, err := ix.latest.GetUserPrivacySettings(ctx,

		uID,
	)
	if err == nil && !priv.SearchIndexable {
		slog.Info("search:index: user opted out of search_indexable, removing from index", "user_id", uID.String())
		return ix.DeleteDocument(ctx, IndexUsers, userID)
	}
	// On privacy-settings query error, proceed with indexing — the
	// COALESCE default in the DB is true, so a missing row means
	// indexable. A query error is logged but does not block indexing.

	row, err := ix.latest.GetUserProfile(ctx,

		uID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexUsers, userID)
		}

		return fmt.Errorf("fetching user profile for index: %w", err)
	}

	// GetUserProfile resolves the effective standing (users.status merged
	// with active ban/suspension rows). Accounts not in good standing —
	// banned, suspended, deleted, pending — must not be discoverable;
	// remove any stale doc. 'restricted' (partial operation ban) stays
	// searchable: the member still exists, some actions are just limited.
	if row.Status != "active" && row.Status != "restricted" {
		slog.Info("search:index: user not in good standing, removing from index",
			"user_id", uID.String(), "status", row.Status)
		return ix.DeleteDocument(ctx, IndexUsers, userID)
	}

	displayName := ""
	if row.DisplayName != nil {
		displayName = *row.DisplayName
	}

	bio := ""
	if row.Bio != nil {
		bio = *row.Bio
	}

	avatarURL := ""
	if row.AvatarUrl != nil {
		avatarURL = *row.AvatarUrl
	}

	doc := userDocument{
		ID: row.UserID.String(),

		Username:    row.Username,
		DisplayName: displayName,
		Bio:         bio,
		AvatarURL:   avatarURL,
		Status:      row.Status,
		URL:         "/u/" + row.Username,
		CreatedAt:   row.CreatedAt.Time.Unix(),
		Verified:    row.Verified,
	}
	if row.VerificationType != nil {
		doc.VerificationType = *row.VerificationType
	}

	docs := []userDocument{doc}
	if err := ix.engine.UpsertDocuments(ctx, IndexUsers, docs); err != nil {
		return fmt.Errorf("indexing user %s: %w", doc.ID, err)
	}

	slog.Info("search:index: user indexed", "user_id", doc.ID, "username", doc.Username)

	return nil
}

// ---------------------------------------------------------------------------
// Tag Indexer
// ---------------------------------------------------------------------------

// tagDocument is the shape stored in the tags index.
type tagDocument struct {
	ID string `json:"id"`

	Name         string `json:"title"`
	Slug         string `json:"slug"`
	Description  string `json:"excerpt"`
	ContentCount int32  `json:"content_count"` // §54 autocomplete type-specific field
	URL          string `json:"url"`
	CreatedAt    int64  `json:"created_at"` // unix timestamp for §54 ?sort=latest
}

// IndexTag fetches a tag and upserts it into the tags index.
// Forum tags are universal (Sections 08, 14) — they live in the shared
// `tags` table, so this indexes the same rows as IndexDirectoryTag with
// the canonical /tags/{slug} URL.
func (ix *Indexer) IndexTag(ctx context.Context, tagID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	row, err := ix.latest.GetTagByID(ctx,
		pgtype.UUID{Bytes: tagID, Valid: true},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexTags, tagID)
		}

		return fmt.Errorf("fetching tag for index: %w", err)
	}

	desc := ""
	if row.Description != nil {
		desc = *row.Description
	}

	doc := tagDocument{
		ID: row.ID.String(),

		Name:         row.Name,
		Slug:         row.Slug,
		Description:  desc,
		ContentCount: ix.gatedAdjustedCount(ctx, row.ID, row.ContentCount),
		URL:          "/tags/" + row.Slug,
		CreatedAt:    row.CreatedAt.Time.Unix(),
	}

	if err := ix.engine.UpsertDocuments(ctx, IndexTags, []tagDocument{doc}); err != nil {
		return fmt.Errorf("indexing tag %s: %w", doc.ID, err)
	}

	slog.Info("search:index: tag indexed", "tag_id", doc.ID, "name", doc.Name)

	return nil
}

// SetFeatureChecker injects the flag evaluator so indexed denormalized
// counts exclude globally-disabled content types (§42). Worker path —
// unattached ctx evaluates globally, matching the shared-document contract.
func (ix *Indexer) SetFeatureChecker(c features.FlagEvaluator) { ix.flags = c }

// gatedAdjustedCount subtracts content under globally-gated types from a
// tag's trigger-maintained content_count so indexed docs and the autocomplete
// counts never advertise totals a gated feature inflates (§42). Index docs
// are shared across callers, so only the global predicate applies — surface
// hiding stays per-request in the handlers.
func (ix *Indexer) gatedAdjustedCount(ctx context.Context, tagID pgtype.UUID, count int32) int32 {
	gated := features.GatedContentTypes(ctx, ix.flags)
	if len(gated) == 0 {
		return count
	}
	n, err := ix.latest.CountTagContentByTypes(ctx, gen.CountTagContentByTypesParams{
		TagID:        tagID,
		ContentTypes: gated,
	})
	if err != nil {
		slog.Warn("search:index: gated tag-count lookup failed, indexing raw count", "tag_id", tagID, "error", err)
		return count
	}
	if count -= n; count < 0 {
		return 0
	}
	return count
}

// IndexDirectoryTag fetches a tag (the /tags surface, backed by the shared
// tags table) and upserts it into the tags index with a /tags/{slug} URL.
// Forum tags use the same table — IndexTag is its alias for the "tag"
// entity_type enqueued by forum handlers.
// Ref: Section 54 (?type=tag), api-routes-catalog.md (GET /tags).
func (ix *Indexer) IndexDirectoryTag(ctx context.Context, tagID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	row, err := ix.latest.GetTagByID(ctx,
		pgtype.UUID{Bytes: tagID, Valid: true},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexTags, tagID)
		}

		return fmt.Errorf("fetching directory tag for index: %w", err)
	}

	desc := ""
	if row.Description != nil {
		desc = *row.Description
	}

	doc := tagDocument{
		ID: row.ID.String(),

		Name:         row.Name,
		Slug:         row.Slug,
		Description:  desc,
		ContentCount: ix.gatedAdjustedCount(ctx, row.ID, row.ContentCount),
		URL:          "/tags/" + row.Slug,
		CreatedAt:    row.CreatedAt.Time.Unix(),
	}

	if err := ix.engine.UpsertDocuments(ctx, IndexTags, []tagDocument{doc}); err != nil {
		return fmt.Errorf("indexing directory tag %s: %w", doc.ID, err)
	}

	slog.Info("search:index: directory tag indexed", "tag_id", doc.ID, "name", doc.Name)

	return nil
}

// ---------------------------------------------------------------------------
// Organization Indexer (Section 54)
// ---------------------------------------------------------------------------

// organizationDocument is the shape stored in the organizations index.
// The title/excerpt/url field names match the shared searchAttributesToRetrieve
// list so the multi-search result mapper works uniformly across indexes.
type organizationDocument struct {
	ID string `json:"id"`

	Name             string `json:"title"`
	Slug             string `json:"slug"`
	Description      string `json:"excerpt"`
	OrgType          string `json:"org_type"`
	Verified         bool   `json:"verified"`
	VerificationType string `json:"verification_type,omitempty"`
	Status           string `json:"status"`
	CountryCode      string `json:"country_code"`
	MemberCount      int32  `json:"member_count"` // §54 autocomplete type-specific field
	URL              string `json:"url"`
	CreatedAt        int64  `json:"created_at"` // unix timestamp for §54 ?sort=latest
}

// IndexOrganization fetches an organization and upserts it into the
// organizations index. Soft-deleted orgs (deleted_at IS NOT NULL) are removed
// from the index so they never surface in search.
func (ix *Indexer) IndexOrganization(ctx context.Context, orgID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	row, err := ix.latest.GetOrganizationByID(ctx,
		pgtype.UUID{Bytes: orgID, Valid: true},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexOrganizations, orgID)
		}

		return fmt.Errorf("fetching organization for index: %w", err)
	}

	// Soft-deleted orgs are removed from the index so they don't appear in
	// search results (Rule 11 — soft-delete, and GDPR erasure safety).
	if row.DeletedAt.Valid {
		return ix.DeleteDocument(ctx, IndexOrganizations, orgID)
	}

	// Only active orgs are publicly searchable — suspended and
	// pending_verification orgs must not surface (delete any stale doc).
	if row.Status != "active" {
		return ix.DeleteDocument(ctx, IndexOrganizations, orgID)
	}

	desc := ""
	if row.Description != nil {
		desc = *row.Description
	}

	country := ""
	if row.CountryCode != nil {
		country = *row.CountryCode
	}

	vtype := ""
	if row.VerificationType != nil {
		vtype = *row.VerificationType
	}

	doc := organizationDocument{
		ID: row.ID.String(),

		Name:             row.Name,
		Slug:             row.Slug,
		Description:      desc,
		OrgType:          row.OrgType,
		Verified:         row.Verified,
		Status:           row.Status,
		CountryCode:      country,
		VerificationType: vtype,
		MemberCount:      row.MemberCount,
		URL:              "/org/" + row.Slug,
		CreatedAt:        row.CreatedAt.Time.Unix(),
	}

	if err := ix.engine.UpsertDocuments(ctx, IndexOrganizations, []organizationDocument{doc}); err != nil {
		return fmt.Errorf("indexing organization %s: %w", doc.ID, err)
	}

	slog.Info("search:index: organization indexed", "org_id", doc.ID, "name", doc.Name)

	return nil
}

// ---------------------------------------------------------------------------
// Language Test Requirement Indexer (§99, ADR-107, ADR-088 JapaBot Indexability)
// ---------------------------------------------------------------------------

// languageTestRequirementDocument is the shape stored in the
// language_test_requirements index. Only rows with is_japabot_indexed = true
// (status=published AND is_active AND hitl_reviewed_by IS NOT NULL) are
// indexed so JapaBot RAG retrieval never surfaces unreviewed content.
type languageTestRequirementDocument struct {
	ID string `json:"id"`

	TestSlug           string `json:"test_slug"`
	TestName           string `json:"title"`
	MinimumScore       string `json:"excerpt"`
	DestinationSpaceID string `json:"destination_space_id"`
	VisaCategory       string `json:"visa_category"`
	IsJapabotIndexed   bool   `json:"is_japabot_indexed"`
	Status             string `json:"status"`
	URL                string `json:"url"`
}

// IndexLanguageTestRequirement fetches a language_test_requirements row
// and upserts it into the language_test_requirements index. Rows that are
// not JapaBot-indexable (is_japabot_indexed = false) are deleted from the
// index so stale drafts/rejected rows do not surface in RAG retrieval.
// Ref: japaconnect-engineering/sections/99-language-test-hub.md
// //	japaconnect-engineering/adr/ADR-107-language-test-hub.md.
func (ix *Indexer) IndexLanguageTestRequirement(ctx context.Context, reqID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	if ix.pool == nil {
		return errors.New("search:index: no database pool for language_test_requirements fetch")
	}

	row, err := ix.fetchLanguageTestRequirement(ctx, reqID)
	if err != nil {
		return fmt.Errorf("fetching language_test_requirement for index: %w", err)
	}

	if row == nil {
		// Row not found or soft-deleted — remove from index.
		return ix.DeleteDocument(ctx, IndexLanguageTestReqs, reqID)
	}

	if !row.isJapabotIndexed {
		// Not indexable (draft/rejected/inactive/unreviewed) — remove.
		return ix.DeleteDocument(ctx, IndexLanguageTestReqs, reqID)
	}

	doc := languageTestRequirementDocument{
		ID: row.id,

		TestSlug:           row.testSlug,
		TestName:           row.testName,
		MinimumScore:       row.minimumScore,
		DestinationSpaceID: row.destinationSpaceID,
		VisaCategory:       row.visaCategory,
		IsJapabotIndexed:   true,
		Status:             row.status,
		URL:                "/language-tests/" + row.testSlug,
	}

	if err := ix.engine.UpsertDocuments(ctx, IndexLanguageTestReqs, []languageTestRequirementDocument{doc}); err != nil {
		return fmt.Errorf("indexing language_test_requirement %s: %w", doc.ID, err)
	}

	slog.Info("search:index: language_test_requirement indexed", "id", doc.ID, "test", doc.TestSlug)

	return nil
}

// languageTestReqRow is the scanned shape for the direct pgx query.
type languageTestReqRow struct {
	id                 string
	testSlug           string
	testName           string
	minimumScore       string
	destinationSpaceID string
	visaCategory       string
	status             string
	isJapabotIndexed   bool
}

// fetchLanguageTestRequirement reads a single requirement row joined with
// its language_tests parent. Uses the pool directly because the
// languagetesthub feature has no sqlc-generated queries.
func (ix *Indexer) fetchLanguageTestRequirement(ctx context.Context, reqID [16]byte) (*languageTestReqRow, error) {
	conn, err := ix.pool.Reader.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquiring connection: %w", err)
	}
	defer conn.Release()

	var r languageTestReqRow

	var visaCategory *string

	err = conn.QueryRow(ctx, `
		SELECT r.id, lt.slug, lt.name,
		       r.minimum_score, r.destination_space_id,
		       r.visa_category, r.status, r.is_japabot_indexed
		FROM language_test_requirements r
		JOIN language_tests lt ON lt.id = r.test_id
		WHERE r.id = $1
	`, reqID).Scan(
		&r.id, &r.testSlug, &r.testName,
		&r.minimumScore, &r.destinationSpaceID,
		&visaCategory, &r.status, &r.isJapabotIndexed,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}

		return nil, err
	}

	if visaCategory != nil {
		r.visaCategory = *visaCategory
	}

	return &r, nil
}

// ---------------------------------------------------------------------------
// DeleteDocument
// ---------------------------------------------------------------------------

// DeleteDocument removes a document from the given search index.
// Useful when an entity is soft-deleted or unpublished.
func (ix *Indexer) DeleteDocument(ctx context.Context, indexName string, id [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:delete: no search engine, skipping")
		return nil
	}

	docID := pgtype.UUID{Bytes: id, Valid: true}.String()
	if err := ix.engine.DeleteDocument(ctx, indexName, docID); err != nil {
		return fmt.Errorf("deleting document %s from index %s: %w", docID, indexName, err)
	}

	slog.Info("search:delete: document removed", "index", indexName, "id", docID)

	return nil
}


// ---------------------------------------------------------------------------
// Scholarships (§73, ADR-112) — finder text search documents.
// ---------------------------------------------------------------------------

// scholarshipDocument is the shape stored in the scholarships index. The
// projection row is canonical — indexed regardless of whether an editorial
// contents wrapper exists, mirroring the finder's LEFT JOIN semantics.
type scholarshipDocument struct {
	ID string `json:"id"`

	Title             string   `json:"title"`
	Slug              string   `json:"slug"`
	University        string   `json:"university"`
	Description       string   `json:"description"`
	Country           string   `json:"country"`
	DegreeLevel       string   `json:"degree_level"`
	EligibleCountries []string `json:"eligible_countries"`
	URL               string   `json:"url"`
	CreatedAt         int64    `json:"created_at"` // unix timestamp for §54 ?sort=latest
}

// IndexScholarship fetches the scholarship projection and upserts it into
// the scholarships index. Missing rows are deleted from the index so
// removals propagate. Every projection row is indexed — verification status
// is a finder display concern, not an indexing gate.
func (ix *Indexer) IndexScholarship(ctx context.Context, scholarshipID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	row, err := ix.latest.GetScholarshipIndexRow(ctx, pgtype.UUID{Bytes: scholarshipID, Valid: true})
	if err != nil {
		// Row gone (hard delete / never existed) — drop any stale document.
		if delErr := ix.engine.DeleteDocument(ctx, IndexScholarships, pgtype.UUID{Bytes: scholarshipID, Valid: true}.String()); delErr != nil {
			slog.Warn("search:index: scholarship delete-after-miss failed", "id", scholarshipID, "error", delErr)
		}
		return nil
	}

	doc := scholarshipDocument{
		ID:                row.ID.String(),
		Title:             row.Title,
		Slug:              row.Slug,
		Country:           row.Country,
		EligibleCountries: row.EligibleCountries,
		CreatedAt:         row.CreatedAt.Time.Unix(),
	}

	if row.University != nil {
		doc.University = *row.University
	}

	if row.Description != nil {
		doc.Description = *row.Description
	}

	if row.DegreeLevel != nil {
		doc.DegreeLevel = *row.DegreeLevel
	}

	doc.URL = "/scholarship/" + row.Slug

	if err := ix.engine.UpsertDocuments(ctx, IndexScholarships, []scholarshipDocument{doc}); err != nil {
		return fmt.Errorf("indexing scholarship %s: %w", row.ID.String(), err)
	}

	return nil
}

// DeleteScholarship removes a scholarship document from the index.
func (ix *Indexer) DeleteScholarship(ctx context.Context, scholarshipID [16]byte) error {
	return ix.DeleteDocument(ctx, IndexScholarships, scholarshipID)
}

// ---------------------------------------------------------------------------
// Learning tracks (Japa Academy marketplace — ADR-063)
// ---------------------------------------------------------------------------

// academyTrackDocument is the shape stored in the academy_tracks index.
// relevant_countries is a string array of ISO 3166-1 alpha-2 codes used for
// geo-aware filtering (ADR-064): a visitor in "NG" can filter to courses
// relevant to Nigeria.
type academyTrackDocument struct {
	ID string `json:"id"`

	Title             string   `json:"title"`
	Slug              string   `json:"slug"`
	Description       string   `json:"description"`
	Difficulty        string   `json:"difficulty"`
	Category          string   `json:"category"`
	Language          string   `json:"language"`
	InstructorName    string   `json:"instructor_name"`
	PriceKobo         *int64   `json:"price_kobo"`
	Currency          string   `json:"currency"`
	IsFree            bool     `json:"is_free"`
	TotalEnrolled     int32    `json:"total_enrolled"`
	AvgRating         float64  `json:"avg_rating"`
	ReviewCount       int32    `json:"review_count"`
	RelevantCountries []string `json:"relevant_countries"`
	URL               string   `json:"url"`
	CreatedAt         int64    `json:"created_at"` // unix timestamp for §54 ?sort=latest
}

// IndexAcademyTrack fetches a published marketplace track and upserts it
// into the academy_tracks index. Only tracks with is_published_to_academy
// = true are indexed; unpublished tracks are deleted from the index.
func (ix *Indexer) IndexAcademyTrack(ctx context.Context, trackID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	trID := pgtype.UUID{Bytes: trackID, Valid: true}

	row, err := ix.latest.GetInstructorTrackByID(ctx,
		trID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexAcademyTracks, trackID)
		}

		return fmt.Errorf("fetching learning track for index: %w", err)
	}

	// If the track is not published to the marketplace, remove it from
	// the index so it doesn't appear in search results.
	if !row.IsPublishedToAcademy {
		return ix.DeleteDocument(ctx, IndexAcademyTracks, trackID)
	}

	desc := ""
	if row.Description != nil {
		desc = *row.Description
	}

	category := ""
	if row.Category != nil {
		category = *row.Category
	}

	doc := academyTrackDocument{
		ID: row.ID.String(),

		Title:         row.Title,
		Slug:          row.Slug,
		Description:   desc,
		Difficulty:    row.Difficulty,
		Category:      category,
		Language:      row.Language,
		TotalEnrolled: row.TotalEnrolled,
		IsFree:        row.PriceKobo == nil || *row.PriceKobo == 0,
		PriceKobo:     row.PriceKobo,
		Currency:      row.Currency,
		URL:           "/academy/catalog/" + row.Slug,
		// relevant_countries is resolved from the track's geo_space_id by
		// walking the space hierarchy to the country level (ADR-064).
		RelevantCountries: ix.resolveRelevantCountries(ctx, row.GeoSpaceID),
		CreatedAt:         row.CreatedAt.Time.Unix(),
	}

	if err := ix.engine.UpsertDocuments(ctx, IndexAcademyTracks, []academyTrackDocument{doc}); err != nil {
		return fmt.Errorf("upserting learning track document: %w", err)
	}

	slog.Info("search:index: learning track upserted", "track_id", row.ID.String())

	return nil
}

// ---------------------------------------------------------------------------
// Doc Page Indexer (SEARCH-001)
// ---------------------------------------------------------------------------

// docPageDocument is the shape stored in the doc_pages index.
type docPageDocument struct {
	ID string `json:"id"`

	Title        string `json:"title"`
	Slug         string `json:"slug"`
	Audience     string `json:"audience"`
	BodyPreview  string `json:"excerpt"`
	ReviewStatus string `json:"review_status"`
	URL          string `json:"url"`
	CreatedAt    int64  `json:"created_at"` // unix timestamp for §54 ?sort=latest
}

// IndexDocPage fetches a doc page and upserts it into the doc_pages index
// (SEARCH-001). UpsertDocuments is primary-key replace so this handles both
// create and update.
func (ix *Indexer) IndexDocPage(ctx context.Context, pageID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	row, err := ix.latest.GetDocPageByID(ctx,
		pgtype.UUID{Bytes: pageID, Valid: true},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexDocPages, pageID)
		}

		return fmt.Errorf("fetching doc page for index: %w", err)
	}

	// Only published pages are searchable. /docs/search filters on
	// review_status, but the omnibox autocomplete (DOC-016) queries this
	// index unfiltered — drafts/in_review/rejected pages must never reach
	// the index (delete any stale doc). Soft-deleted pages keep their
	// review_status while trashed, so deleted_at must gate too (Rule 11).
	if row.ReviewStatus != "published" || row.DeletedAt.Valid {
		return ix.DeleteDocument(ctx, IndexDocPages, pageID)
	}

	doc := docPageDocument{
		ID: row.ID.String(),

		Title:        row.Title,
		Slug:         row.Slug,
		Audience:     row.Audience,
		BodyPreview:  buildExcerpt(string(row.Content)),
		ReviewStatus: row.ReviewStatus,
		URL:          fmt.Sprintf("/docs/%s/%s", row.Audience, row.Slug),
		CreatedAt:    row.CreatedAt.Time.Unix(),
	}

	if err := ix.engine.UpsertDocuments(ctx, IndexDocPages, []docPageDocument{doc}); err != nil {
		return fmt.Errorf("indexing doc page %s: %w", doc.ID, err)
	}

	slog.Info("search:index: doc page indexed", "page_id", doc.ID, "title", doc.Title)

	return nil
}

// ---------------------------------------------------------------------------
// Wiki Page Indexer (§80, §13)
// ---------------------------------------------------------------------------

// wikiPageDocument is the shape stored in the wiki_pages index. Field names
// deliberately mirror the shared search mapper contract (title/excerpt/url)
// while carrying wiki-specific category/space labels for filtering and display.
type wikiPageDocument struct {
	ID                string   `json:"id"`
	Title             string   `json:"title"`
	Slug              string   `json:"slug"`
	Excerpt           string   `json:"excerpt"`
	URL               string   `json:"url"`
	Status            string   `json:"status"`
	Category          string   `json:"category"`
	SpaceID           string   `json:"space_id"`
	SpaceSlug         string   `json:"space_slug"`
	SpaceName         string   `json:"space_name"`
	EntityType        string   `json:"entity_type,omitempty"`
	EntitySlug        string   `json:"entity_slug,omitempty"`
	RelevantCountries []string `json:"relevant_countries"`
	CreatedAt         int64    `json:"created_at"`
}

// IndexWikiPage fetches one wiki page plus its latest approved prose and
// upserts it into the wiki_pages index. Public readability is enforced here
// rather than in the listing query so every lifecycle path converges on the
// same delete-on-ineligible behavior. Unlike RAG, is_locked is not a
// visibility gate: locked pages are still readable, just not community-editable.
func (ix *Indexer) IndexWikiPage(ctx context.Context, pageID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	id := pgtype.UUID{Bytes: pageID, Valid: true}
	row, err := ix.latest.GetWikiPageSearchDocument(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexWikiPages, pageID)
		}
		return fmt.Errorf("fetching wiki page for index: %w", err)
	}

	deleteStale := func() error { return ix.DeleteDocument(ctx, IndexWikiPages, pageID) }

	// §13/§80: only materialized pages with approved prose are searchable.
	// Empty shells and fields-only revisions remain useful wiki pages, but
	// must not flood universal search with contentless hits.
	if !row.IsActive || row.DeletedAt.Valid || strings.TrimSpace(row.ApprovedContent) == "" {
		return deleteStale()
	}

	excerpt := buildExcerpt(row.ApprovedContent)
	if excerpt == "" {
		return deleteStale()
	}

	doc := wikiPageDocument{
		ID:        row.ID.String(),
		Title:     row.Title,
		Slug:      row.Slug,
		Excerpt:   excerpt,
		Status:    "active",
		Category:  row.Category,
		CreatedAt: row.CreatedAt.Time.Unix(),
	}

	// Space-bound pages are the common destination-wiki form. Entity-bound
	// pages canonicalize through /wiki/e/{type}/{entity}/{page}.
	if row.SpaceID.Valid {
		if row.SpaceSlug == "" || row.SpaceStatus != "active" || row.SpaceVisibility != "public" || wikiSpaceDeleted(row.SpaceDeleted) {
			return deleteStale()
		}
		doc.URL = "/wiki/" + row.SpaceSlug + "/" + row.Slug
		doc.SpaceID = row.SpaceID.String()
		doc.SpaceSlug = row.SpaceSlug
		doc.SpaceName = row.SpaceName
		doc.RelevantCountries = ix.resolveRelevantCountries(ctx, row.SpaceID)
	} else if row.EntityType != nil && row.EntityID.Valid {
		url, entitySlug, parentSpaceID, ok := ix.resolveWikiEntityURL(ctx, *row.EntityType, row.EntityID, row.Slug)
		if !ok {
			return deleteStale()
		}
		doc.URL = url
		doc.EntityType = *row.EntityType
		doc.EntitySlug = entitySlug
		doc.RelevantCountries = ix.resolveRelevantCountries(ctx, parentSpaceID)
	} else {
		return deleteStale()
	}

	if err := ix.engine.UpsertDocuments(ctx, IndexWikiPages, []wikiPageDocument{doc}); err != nil {
		return fmt.Errorf("indexing wiki page %s: %w", doc.ID, err)
	}

	slog.Info("search:index: wiki page indexed", "wiki_page_id", doc.ID, "title", doc.Title)
	return nil
}

// resolveWikiEntityURL resolves the canonical public URL for an entity-bound
// wiki page. The backing entity must still be live; the type key follows the
// same discriminator-aware canonicalization as the wiki/sitemap resolver.
func (ix *Indexer) resolveWikiEntityURL(ctx context.Context, kind string, entityID pgtype.UUID, pageSlug string) (url, entitySlug string, parentSpaceID pgtype.UUID, ok bool) {
	ref, err := ix.latest.ResolveWikiEntityRefByID(ctx, gen.ResolveWikiEntityRefByIDParams{
		EntityKind: kind,
		EntityID:   entityID,
	})
	if err != nil {
		return "", "", pgtype.UUID{}, false
	}

	entitySlug = searchInterfaceString(ref.EntitySlug)
	if entitySlug == "" {
		return "", "", pgtype.UUID{}, false
	}

	types, err := ix.latest.ListEntityWikiTypesByKind(ctx, &kind)
	if err != nil || len(types) == 0 {
		return "", "", pgtype.UUID{}, false
	}

	typeSlug := canonicalWikiTypeSlug(searchInterfaceString(ref.Discriminator), types)
	if typeSlug == "" {
		return "", "", pgtype.UUID{}, false
	}

	return "/wiki/e/" + typeSlug + "/" + entitySlug + "/" + pageSlug, entitySlug, ref.ParentSpaceID, true
}

// canonicalWikiTypeSlug picks the discriminator-specific wiki type when it
// matches, then the generic undiscriminated type, then the first seeded type.
func canonicalWikiTypeSlug(entityDiscriminator string, types []gen.ListEntityWikiTypesByKindRow) string {
	generic := ""
	for _, typ := range types {
		disc := wikiDiscriminatorValue(typ.EntityDiscriminator)
		if disc == "" {
			if generic == "" {
				generic = typ.Slug
			}
			continue
		}
		if entityDiscriminator != "" && disc == entityDiscriminator {
			return typ.Slug
		}
	}
	if generic != "" {
		return generic
	}
	if len(types) > 0 {
		return types[0].Slug
	}
	return ""
}

func wikiDiscriminatorValue(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	for _, v := range m {
		return v
	}
	return ""
}

func searchInterfaceString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []byte:
		return string(t)
	default:
		return ""
	}
}

// wikiSpaceDeleted interprets the text projection of spaces.deleted_at in
// GetWikiPageSearchDocument. sqlc cannot infer the COALESCE text type through
// the LEFT JOIN, so the row reaches us as any; any non-empty timestamp means
// the parent space is tombstoned.
func wikiSpaceDeleted(v any) bool {
	return searchInterfaceString(v) != ""
}

// ---------------------------------------------------------------------------
// Bulk Reindex
// ---------------------------------------------------------------------------

// reindexBatchSize is the page size used when iterating platform-wide entity
// lists during a bulk reindex. Chosen large enough that a typical dev/staging
// platform completes in a handful of round-trips, small enough to keep each
// query result set bounded.
const reindexBatchSize = 500

// ReindexSummary records the outcome of a bulk reindex run per entity type.
type ReindexSummary struct {
	Content      int `json:"content"`
	ForumThread  int `json:"forum_thread"`
	Space        int `json:"space"`
	User         int `json:"user"`
	Tag          int `json:"tag"`
	DirectoryTag int `json:"directory_tag"`
	AcademyTrack int `json:"academy_track"`
	DocPage      int `json:"doc_page"`
	Organization int `json:"organization"`
	WikiPage     int `json:"wiki_page"`
	Scholarship  int `json:"scholarship"`
	Errors       int `json:"errors"`
}

// reindexManagedIndexes is the set of indexes ReindexAll repopulates — and
// therefore the set PurgeAll may safely clear. Indexes repopulated elsewhere
// (knowledge_articles, the JapaBot RAG indexes) are deliberately absent:
// purging them would leave them empty until their own reindex runs.
var reindexManagedIndexes = []string{
	IndexPosts,
	IndexForumThreads,
	IndexSpaces,
	IndexUsers,
	IndexTags,
	IndexAcademyTracks,
	IndexDocPages,
	IndexOrganizations,
	IndexWikiPages,
	IndexScholarships,
}

// ReindexAll iterates every entity for the given platform and upserts it into
// the corresponding search index. This is the bootstrap/backfill path
// for indexes that were provisioned after data already existed — the
// per-entity IndexXxx methods only fire on create/update events, so rows
// that predate the indexer wiring are never indexed without this sweep.
// // Each entity type is fetched in offset/cursor batches and delegated to the
// existing per-entity IndexXxx method, which reuses the document-shaping
// logic (excerpt, URL, relevant_countries, etc.).
// // The return is `any` (always *ReindexSummary on success) so the worker
// package's SearchIndexer seam can consume it without importing this
// package's types — callers marshal it directly to JSON.
func (ix *Indexer) ReindexAll(ctx context.Context) (any, error) {
	if ix.engine == nil {
		return nil, errors.New("search:reindex: no search engine")
	}

	if ix.read == nil {
		return nil, errors.New("search:reindex: no database queries")
	}

	summary := &ReindexSummary{}

	// Contents — composite (created_at, id) cursor-paginated; rows sharing a
	// batch-boundary timestamp would otherwise be skipped from the index.
	contentCursor := pgtype.Timestamptz{}
	contentCursorID := pgtype.UUID{}

	for {
		rows, err := ix.read.ListContents(ctx, gen.ListContentsParams{
			Q:               "",
			CursorCreatedAt: contentCursor,
			CursorID:        contentCursorID,
			PageLimit:       reindexBatchSize,
		})
		if err != nil {
			slog.Warn("search:reindex: listing contents failed", "error", err)

			summary.Errors++

			break
		}

		for _, row := range rows {
			if err := ix.IndexContent(ctx, row.ID.Bytes); err != nil {
				slog.Warn("search:reindex: content failed", "id", row.ID, "error", err)

				summary.Errors++
			} else {
				summary.Content++
			}
		}

		if len(rows) < reindexBatchSize {
			break
		}
		// Advance the composite cursor — the last row's (created_at, id)
		// drives the next page. ListContents orders by created_at DESC, id DESC.
		last := rows[len(rows)-1]
		contentCursor = last.CreatedAt
		contentCursorID = last.ID
	}

	// Forum threads — composite (created_at, id) cursor, same as contents.
	threadCursor := pgtype.Timestamptz{}
	threadCursorID := pgtype.UUID{}

	for {
		rows, err := ix.read.ListForumThreads(ctx, gen.ListForumThreadsParams{
			CursorCreatedAt: threadCursor,
			CursorID:        threadCursorID,
			PageLimit:       reindexBatchSize,
		})
		if err != nil {
			slog.Warn("search:reindex: listing forum threads failed", "error", err)

			summary.Errors++

			break
		}

		for _, row := range rows {
			if err := ix.IndexForumThread(ctx, row.ID.Bytes); err != nil {
				slog.Warn("search:reindex: forum thread failed", "id", row.ID, "error", err)

				summary.Errors++
			} else {
				summary.ForumThread++
			}
		}

		if len(rows) < reindexBatchSize {
			break
		}

		last := rows[len(rows)-1]
		threadCursor = last.CreatedAt
		threadCursorID = last.ID
	}

	// Tags (/tags surface) — offset-paginated. Forum tags share the same
	// universal `tags` table, so this single pass covers both entity types.
	for offset := int32(0); ; offset += reindexBatchSize {
		rows, err := ix.read.ListTagsPaginated(ctx, gen.ListTagsPaginatedParams{
			Q:          "",
			Sort:       "newest",
			PageOffset: offset,
			PageLimit:  reindexBatchSize,
		})
		if err != nil {
			slog.Warn("search:reindex: listing directory tags failed", "error", err)

			summary.Errors++

			break
		}

		for _, row := range rows {
			if err := ix.IndexDirectoryTag(ctx, row.ID.Bytes); err != nil {
				slog.Warn("search:reindex: directory tag failed", "id", row.ID, "error", err)

				summary.Errors++
			} else {
				summary.DirectoryTag++
			}
		}

		if len(rows) < reindexBatchSize {
			break
		}
	}

	// Spaces — offset-paginated via the admin list query. SpaceTypeID must be a
	// valid zero UUID — the query's "no filter" sentinel compares
	// @space_type_id::uuid = '00000000-...', and an invalid (NULL) pgtype.UUID
	// makes that comparison NULL, silently filtering out every space.
	for offset := int32(0); ; offset += reindexBatchSize {
		rows, err := ix.read.AdminListSpaces(ctx, gen.AdminListSpacesParams{
			Search:      "",
			Status:      "",
			Visibility:  "",
			SpaceTypeID: pgtype.UUID{Valid: true},
			OffsetVal:   offset,
			LimitVal:    reindexBatchSize,
		})
		if err != nil {
			slog.Warn("search:reindex: listing spaces failed", "error", err)

			summary.Errors++

			break
		}

		for _, row := range rows {
			if err := ix.IndexSpace(ctx, row.ID.Bytes); err != nil {
				slog.Warn("search:reindex: space failed", "id", row.ID, "error", err)

				summary.Errors++
			} else {
				summary.Space++
			}
		}

		if len(rows) < reindexBatchSize {
			break
		}
	}

	// Users — offset-paginated with empty filters (all users).
	for offset := int32(0); ; offset += reindexBatchSize {
		rows, err := ix.read.ListUsers(ctx, gen.ListUsersParams{
			Search:     "",
			Status:     "",
			GroupSlug:  "",
			PageOffset: offset,
			PageLimit:  reindexBatchSize,
		})
		if err != nil {
			slog.Warn("search:reindex: listing users failed", "error", err)

			summary.Errors++

			break
		}

		for _, row := range rows {
			if err := ix.IndexUser(ctx, row.ID.Bytes); err != nil {
				slog.Warn("search:reindex: user failed", "id", row.ID, "error", err)

				summary.Errors++
			} else {
				summary.User++
			}
		}

		if len(rows) < reindexBatchSize {
			break
		}
	}

	// Learning tracks — offset-paginated via ListAcademyCatalog with
	// empty filters (all published tracks). IndexAcademyTrack re-fetches
	// the full row via GetInstructorTrackByID.
	for offset := int32(0); ; offset += reindexBatchSize {
		rows, err := ix.read.ListAcademyCatalog(ctx, gen.ListAcademyCatalogParams{
			Category:   "",
			Language:   "",
			IsFree:     false,
			PageOffset: offset,
			PageLimit:  reindexBatchSize,
		})
		if err != nil {
			slog.Warn("search:reindex: listing learning tracks failed", "error", err)

			summary.Errors++

			break
		}

		for _, row := range rows {
			if err := ix.IndexAcademyTrack(ctx, row.ID.Bytes); err != nil {
				slog.Warn("search:reindex: learning track failed", "id", row.ID, "error", err)

				summary.Errors++
			} else {
				summary.AcademyTrack++
			}
		}

		if len(rows) < reindexBatchSize {
			break
		}
	}

	// Doc pages — single query returns all for the platform.
	docRows, err := ix.read.ListAllDocPages(ctx, gen.ListAllDocPagesParams{ResultLimit: 0, ResultOffset: 0})
	if err != nil {
		slog.Warn("search:reindex: listing doc pages failed", "error", err)

		summary.Errors++
	} else {
		for _, row := range docRows {
			if err := ix.IndexDocPage(ctx, row.ID.Bytes); err != nil {
				slog.Warn("search:reindex: doc page failed", "id", row.ID, "error", err)

				summary.Errors++
			} else {
				summary.DocPage++
			}
		}
	}

	// Wiki pages — composite (created_at, id) cursor, unfiltered because
	// IndexWikiPage owns the public readability/delete-on-ineligible gate.
	wikiCursor := pgtype.Timestamptz{}
	wikiCursorID := pgtype.UUID{}

	for {
		rows, err := ix.read.ListWikiPageSearchIDs(ctx, gen.ListWikiPageSearchIDsParams{
			CursorCreatedAt: wikiCursor,
			CursorID:        wikiCursorID,
			PageLimit:       reindexBatchSize,
		})
		if err != nil {
			slog.Warn("search:reindex: listing wiki pages failed", "error", err)

			summary.Errors++

			break
		}

		for _, row := range rows {
			if err := ix.IndexWikiPage(ctx, row.ID.Bytes); err != nil {
				slog.Warn("search:reindex: wiki page failed", "id", row.ID, "error", err)

				summary.Errors++
			} else {
				summary.WikiPage++
			}
		}

		if len(rows) < reindexBatchSize {
			break
		}

		last := rows[len(rows)-1]
		wikiCursor = last.CreatedAt
		wikiCursorID = last.ID
	}

	// Organizations — offset-paginated via ListOrganizations with empty filters.
	// keepOrgs feeds the stale-doc sweep below: ReindexAll upserts live rows
	// but cannot see hard-deleted or relocated ones (e.g. the 001045 bank
	// split), so index docs for them would linger forever without a diff.
	keepOrgs := make(map[string]struct{})
	for offset := int32(0); ; offset += reindexBatchSize {
		rows, err := ix.read.ListOrganizations(ctx, gen.ListOrganizationsParams{
			Column1: "", Column2: // org_type filter (empty = all)
			"", Column3:// country_code filter (empty = all)
			"", Column4:// name search (empty = all)
			"", Column7:// verified filter (empty = all)
			"", // deleted filter (empty = live rows only)
			Limit:  reindexBatchSize,
			Offset: offset,
		})
		if err != nil {
			slog.Warn("search:reindex: listing organizations failed", "error", err)

			summary.Errors++

			break
		}

		for _, row := range rows {
			keepOrgs[row.ID.String()] = struct{}{}
			if err := ix.IndexOrganization(ctx, row.ID.Bytes); err != nil {
				slog.Warn("search:reindex: organization failed", "id", row.ID, "error", err)

				summary.Errors++
			} else {
				summary.Organization++
			}
		}

		if len(rows) < reindexBatchSize {
			break
		}
	}
	purgeStaleIndexDocs(ctx, ix.engine, IndexOrganizations, keepOrgs)

	// Scholarships (§73) — offset-paginated id sweep; the projection table is
	// small enough that per-row indexing dominates runtime anyway.
	for offset := int32(0); ; offset += reindexBatchSize {
		ids, err := ix.read.ListScholarshipIDs(ctx, gen.ListScholarshipIDsParams{
			PageLimit:  reindexBatchSize,
			PageOffset: offset,
		})
		if err != nil {
			slog.Warn("search:reindex: listing scholarships failed", "error", err)

			summary.Errors++

			break
		}

		for _, id := range ids {
			if err := ix.IndexScholarship(ctx, id.Bytes); err != nil {
				slog.Warn("search:reindex: scholarship failed", "id", id, "error", err)

				summary.Errors++
			} else {
				summary.Scholarship++
			}
		}

		if len(ids) < reindexBatchSize {
			break
		}
	}

	return summary, nil
}

// PurgeAll deletes every document from the ReindexAll-managed indexes while
// keeping each index and its schema settings. Upsert-only reindexing cannot
// reach stale docs for rows that no longer appear in the listing queries
// (drafts, private content, soft-deleted threads/orgs); purging first is the
// only way to physically drop them. Run ReindexAll immediately after —
// search results are empty in between.
func (ix *Indexer) PurgeAll(ctx context.Context) error {
	if ix.engine == nil {
		return errors.New("search:purge: no search engine")
	}

	for _, uid := range reindexManagedIndexes {
		if err := ix.engine.DeleteAllDocuments(ctx, uid); err != nil {
			return fmt.Errorf("purging index %q: %w", uid, err)
		}
		slog.Info("search:purge: index cleared", "index", uid)
	}

	return nil
}

// purgeStaleIndexDocs removes index documents whose primary key is absent
// from keepIDs — the delete-side counterpart to ReindexAll's upsert sweep,
// for rows that were hard-deleted or moved to another table since the last
// run. Pages the index via Search requesting only the "id" field. Orgs
// indexes stay small enough for this; larger indexes would need a cheaper
// diff strategy (e.g. updated_at cursors).
func purgeStaleIndexDocs(ctx context.Context, engine Engine, index string, keepIDs map[string]struct{}) {
	const pageSize = 500
	for offset := 0; ; offset += pageSize {
		res, err := engine.Search(ctx, index, Query{
			IndexUID:             index,
			Text:                 "",
			Limit:                pageSize,
			Offset:               offset,
			AttributesToRetrieve: []string{"id"},
		})
		if err != nil {
			slog.Warn("search:reindex: stale-doc sweep failed", "index", index, "error", err)
			return
		}
		for _, hit := range res.Hits {
			var doc struct {
				ID string `json:"id"`
			}
			if err := hit.DecodeInto(&doc); err != nil || doc.ID == "" {
				continue
			}
			if _, keep := keepIDs[doc.ID]; keep {
				continue
			}
			if err := engine.DeleteDocument(ctx, index, doc.ID); err != nil {
				slog.Warn("search:reindex: stale doc delete failed", "index", index, "id", doc.ID, "error", err)
			}
		}
		if len(res.Hits) < pageSize {
			return
		}
	}
}

// ---------------------------------------------------------------------------
// §§107–110 SEO growth tools (ADR-118..121) — JapaBot RAG documents
// ---------------------------------------------------------------------------

// pofRequirementDocument is the document shape stored in the
// pof_requirements index.
type pofRequirementDocument struct {
	ID                 string `json:"id"`
	DestinationSpaceID string `json:"destination_space_id"`
	DestinationName    string `json:"destination_name"`
	VisaType           string `json:"visa_type"`
	ProgramLabel       string `json:"program_label"`
	Currency           string `json:"currency"`
	Notes              string `json:"notes,omitempty"`
	Status             string `json:"status"`
	IsJapabotIndexed   bool   `json:"is_japabot_indexed"`
	URL                string `json:"url"`
}

// IndexPofRequirement fetches a pof_requirements row and upserts it into
// the pof_requirements index. Only published + is_japabot_indexed rows
// are indexed; anything else removes the document.
func (ix *Indexer) IndexPofRequirement(ctx context.Context, reqID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	if ix.pool == nil {
		return errors.New("search:index: no database pool for pof_requirements fetch")
	}

	var (
		id        string
		destID    string
		destName  *string
		visaType  string
		label     string
		currency  string
		notes     *string
		status    string
		indexable bool
	)

	err := ix.pool.Reader.QueryRow(ctx, `
		SELECT p.id, p.destination_space_id, s.name, p.visa_type,
		       p.program_label, p.currency, p.notes, p.status,
		       (p.is_japabot_indexed AND p.status = 'published' AND p.is_active)
		FROM pof_requirements p
		LEFT JOIN spaces s ON s.id = p.destination_space_id
		WHERE p.id = $1`, reqID).Scan(
		&id, &destID, &destName, &visaType, &label, &currency, &notes, &status, &indexable)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexPofRequirements, reqID)
		}

		return fmt.Errorf("fetching pof_requirement for index: %w", err)
	}

	if !indexable {
		return ix.DeleteDocument(ctx, IndexPofRequirements, reqID)
	}

	doc := pofRequirementDocument{
		ID:                 id,
		DestinationSpaceID: destID,
		VisaType:           visaType,
		ProgramLabel:       label,
		Currency:           currency,
		Status:             status,
		IsJapabotIndexed:   true,
		URL:                "/pof-calculator",
	}
	if destName != nil {
		doc.DestinationName = *destName
	}

	if notes != nil {
		doc.Notes = *notes
	}

	if err := ix.engine.UpsertDocuments(ctx, IndexPofRequirements, []pofRequirementDocument{doc}); err != nil {
		return fmt.Errorf("indexing pof_requirement %s: %w", doc.ID, err)
	}

	slog.Info("search:index: pof_requirement indexed", "id", doc.ID)

	return nil
}

// ecaGuideDocument is the document shape stored in the eca_guides index.
type ecaGuideDocument struct {
	ID                 string `json:"id"`
	DestinationSpaceID string `json:"destination_space_id"`
	DestinationName    string `json:"destination_name"`
	ProviderSlug       string `json:"provider_slug"`
	ProviderName       string `json:"provider_name"`
	Purpose            string `json:"purpose"`
	TimelineEstimate   string `json:"timeline_estimate,omitempty"`
	FeeEstimate        string `json:"fee_estimate,omitempty"`
	Status             string `json:"status"`
	IsJapabotIndexed   bool   `json:"is_japabot_indexed"`
	URL                string `json:"url"`
}

// IndexEcaGuide fetches an eca_guides row and upserts it into the
// eca_guides index. Only published + is_japabot_indexed rows are indexed.
func (ix *Indexer) IndexEcaGuide(ctx context.Context, guideID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	if ix.pool == nil {
		return errors.New("search:index: no database pool for eca_guides fetch")
	}

	var (
		id, destID         string
		destName, provSlug *string
		provName           *string
		purpose            string
		timeline, fee      *string
		status             string
		indexable          bool
	)

	err := ix.pool.Reader.QueryRow(ctx, `
		SELECT g.id, g.destination_space_id, s.name, p.slug, p.name,
		       g.purpose, g.timeline_estimate, g.fee_estimate, g.status,
		       (g.is_japabot_indexed AND g.status = 'published' AND g.is_active)
		FROM eca_guides g
		LEFT JOIN spaces s ON s.id = g.destination_space_id
		LEFT JOIN eca_providers p ON p.id = g.provider_id
		WHERE g.id = $1`, guideID).Scan(
		&id, &destID, &destName, &provSlug, &provName, &purpose, &timeline, &fee, &status, &indexable)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexEcaGuides, guideID)
		}

		return fmt.Errorf("fetching eca_guide for index: %w", err)
	}

	if !indexable {
		return ix.DeleteDocument(ctx, IndexEcaGuides, guideID)
	}

	doc := ecaGuideDocument{
		ID:                 id,
		DestinationSpaceID: destID,
		Purpose:            purpose,
		Status:             status,
		IsJapabotIndexed:   true,
		URL:                "/tools/eca-guide",
	}
	if destName != nil {
		doc.DestinationName = *destName
	}

	if provSlug != nil {
		doc.ProviderSlug = *provSlug
	}

	if provName != nil {
		doc.ProviderName = *provName
	}

	if timeline != nil {
		doc.TimelineEstimate = *timeline
	}

	if fee != nil {
		doc.FeeEstimate = *fee
	}

	if err := ix.engine.UpsertDocuments(ctx, IndexEcaGuides, []ecaGuideDocument{doc}); err != nil {
		return fmt.Errorf("indexing eca_guide %s: %w", doc.ID, err)
	}

	slog.Info("search:index: eca_guide indexed", "id", doc.ID)

	return nil
}

// sopSampleDocument is the document shape stored in the sop_samples index.
type sopSampleDocument struct {
	ID                 string `json:"id"`
	DestinationSpaceID string `json:"destination_space_id"`
	DestinationName    string `json:"destination_name"`
	ProgramLevel       string `json:"program_level"`
	FieldOfStudy       string `json:"field_of_study"`
	Title              string `json:"title"`
	Body               string `json:"body"`
	Status             string `json:"status"`
	IsJapabotIndexed   bool   `json:"is_japabot_indexed"`
	URL                string `json:"url"`
}

// IndexSopSample fetches a sop_samples row and upserts it into the
// sop_samples index. Only published + is_japabot_indexed rows are
// indexed — user drafts are never indexed (private).
func (ix *Indexer) IndexSopSample(ctx context.Context, sampleID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	if ix.pool == nil {
		return errors.New("search:index: no database pool for sop_samples fetch")
	}

	var (
		id, destID      string
		destName, field *string
		level, title    string
		body, status    string
		indexable       bool
	)

	err := ix.pool.Reader.QueryRow(ctx, `
		SELECT p.id, p.destination_space_id, s.name, p.program_level,
		       p.field_of_study, p.title, p.body, p.status,
		       (p.is_japabot_indexed AND p.status = 'published')
		FROM sop_samples p
		LEFT JOIN spaces s ON s.id = p.destination_space_id
		WHERE p.id = $1`, sampleID).Scan(
		&id, &destID, &destName, &level, &field, &title, &body, &status, &indexable)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexSopSamples, sampleID)
		}

		return fmt.Errorf("fetching sop_sample for index: %w", err)
	}

	if !indexable {
		return ix.DeleteDocument(ctx, IndexSopSamples, sampleID)
	}

	doc := sopSampleDocument{
		ID:                 id,
		DestinationSpaceID: destID,
		ProgramLevel:       level,
		Title:              title,
		Body:               body,
		Status:             status,
		IsJapabotIndexed:   true,
		URL:                "/sop-generator",
	}
	if destName != nil {
		doc.DestinationName = *destName
	}

	if field != nil {
		doc.FieldOfStudy = *field
	}

	if err := ix.engine.UpsertDocuments(ctx, IndexSopSamples, []sopSampleDocument{doc}); err != nil {
		return fmt.Errorf("indexing sop_sample %s: %w", doc.ID, err)
	}

	slog.Info("search:index: sop_sample indexed", "id", doc.ID)

	return nil
}

// credentialPathwayDocument is the document shape stored in the
// credential_pathways index.
type credentialPathwayDocument struct {
	ID                   string `json:"id"`
	ProfessionID         string `json:"profession_id"`
	ProfessionSlug       string `json:"profession_slug"`
	ProfessionName       string `json:"profession_name"`
	IssuingSpaceID       string `json:"issuing_space_id"`
	IssuingSpaceName     string `json:"issuing_space_name,omitempty"`
	DestinationSpaceID   string `json:"destination_space_id"`
	DestinationSpaceName string `json:"destination_space_name"`
	RegulatoryBody       string `json:"regulatory_body"`
	PathwayType          string `json:"pathway_type"`
	TimelineEstimate     string `json:"timeline_estimate,omitempty"`
	Status               string `json:"status"`
	IsJapabotIndexed     bool   `json:"is_japabot_indexed"`
	URL                  string `json:"url"`
}

// IndexCredentialPathway fetches a credential_pathways row and upserts it
// into the credential_pathways index. Only published + is_active rows are
// indexed; anything else removes the document (§94 JapaBot RAG).
func (ix *Indexer) IndexCredentialPathway(ctx context.Context, pathwayID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	if ix.pool == nil {
		return errors.New("search:index: no database pool for credential_pathways fetch")
	}

	var (
		id, profID, destID string
		issID              *string
		profSlug, profName string
		issName, destName  *string
		regBody, pathType  string
		timeline           *string
		status             string
		indexable          bool
	)

	err := ix.pool.Reader.QueryRow(ctx, `
		SELECT p.id, p.profession_id, pr.slug, pr.name,
		       p.issuing_space_id, iss.name,
		       p.destination_space_id, dst.name,
		       p.regulatory_body, p.pathway_type, p.timeline_estimate,
		       p.status,
		       (p.is_japabot_indexed AND p.status = 'published' AND p.is_active)
		FROM credential_pathways p
		JOIN credential_professions pr ON pr.id = p.profession_id
		LEFT JOIN spaces iss ON iss.id = p.issuing_space_id
		LEFT JOIN spaces dst ON dst.id = p.destination_space_id
		WHERE p.id = $1`, pathwayID).Scan(
		&id, &profID, &profSlug, &profName,
		&issID, &issName,
		&destID, &destName,
		&regBody, &pathType, &timeline,
		&status, &indexable)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexCredentialPathways, pathwayID)
		}

		return fmt.Errorf("fetching credential_pathway for index: %w", err)
	}

	if !indexable {
		return ix.DeleteDocument(ctx, IndexCredentialPathways, pathwayID)
	}

	doc := credentialPathwayDocument{
		ID:                 id,
		ProfessionID:       profID,
		ProfessionSlug:     profSlug,
		ProfessionName:     profName,
		DestinationSpaceID: destID,
		RegulatoryBody:     regBody,
		PathwayType:        pathType,
		Status:             status,
		IsJapabotIndexed:   true,
		URL:                "/tools/credential-checker",
	}
	if issID != nil {
		doc.IssuingSpaceID = *issID
	}
	if issName != nil {
		doc.IssuingSpaceName = *issName
	}

	if destName != nil {
		doc.DestinationSpaceName = *destName
	}

	if timeline != nil {
		doc.TimelineEstimate = *timeline
	}

	if err := ix.engine.UpsertDocuments(ctx, IndexCredentialPathways, []credentialPathwayDocument{doc}); err != nil {
		return fmt.Errorf("indexing credential_pathway %s: %w", doc.ID, err)
	}

	slog.Info("search:index: credential_pathway indexed", "id", doc.ID)

	return nil
}

// housingGuideDocument is the document shape stored in the
// housing_guides index. tips and scam_categories carry the retrieval
// text JapaBot answers from; the id/name fields drive filtering and
// citation.
type housingGuideDocument struct {
	ID                 string   `json:"id"`
	DestinationSpaceID string   `json:"destination_space_id"`
	DestinationName    string   `json:"destination_name"`
	CitySpaceID        string   `json:"city_space_id,omitempty"`
	CityName           string   `json:"city_name,omitempty"`
	AccommodationType  string   `json:"accommodation_type,omitempty"`
	ScamCategories     []string `json:"scam_categories,omitempty"`
	Tips               string   `json:"tips,omitempty"`
	Status             string   `json:"status"`
	IsJapabotIndexed   bool     `json:"is_japabot_indexed"`
	URL                string   `json:"url"`
}

// IndexHousingGuide fetches a housing_guides row and upserts it into the
// housing_guides index. Only published + is_active rows are indexed —
// the generated is_japabot_indexed column already encodes that — and
// anything else removes the document so stale drafts/rejected rows never
// surface in JapaBot RAG retrieval (§96, ADR-088).
func (ix *Indexer) IndexHousingGuide(ctx context.Context, guideID [16]byte) error {
	if ix.engine == nil {
		slog.Warn("search:index: no search engine, skipping")
		return nil
	}

	if ix.pool == nil {
		return errors.New("search:index: no database pool for housing_guides fetch")
	}

	var (
		id, destID       string
		destName         *string
		cityID, cityName *string
		accomType, tips  *string
		scamCategories   []string
		status           string
		indexable        bool
	)

	err := ix.pool.Reader.QueryRow(ctx, `
		SELECT g.id, g.destination_space_id, dst.name,
		       g.city_space_id, cs.name,
		       g.accommodation_type, g.scam_categories, g.tips,
		       g.status,
		       (g.is_japabot_indexed AND g.status = 'published' AND g.is_active)
		FROM housing_guides g
		LEFT JOIN spaces dst ON dst.id = g.destination_space_id
		LEFT JOIN spaces cs ON cs.id = g.city_space_id
		WHERE g.id = $1`, guideID).Scan(
		&id, &destID, &destName,
		&cityID, &cityName,
		&accomType, &scamCategories, &tips,
		&status, &indexable)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ix.DeleteDocument(ctx, IndexHousingGuides, guideID)
		}

		return fmt.Errorf("fetching housing_guide for index: %w", err)
	}

	if !indexable {
		return ix.DeleteDocument(ctx, IndexHousingGuides, guideID)
	}

	doc := housingGuideDocument{
		ID:                 id,
		DestinationSpaceID: destID,
		ScamCategories:     scamCategories,
		Status:             status,
		IsJapabotIndexed:   true,
		URL:                "/tools/housing-guide/" + id,
	}
	if destName != nil {
		doc.DestinationName = *destName
	}

	if cityID != nil {
		doc.CitySpaceID = *cityID
	}

	if cityName != nil {
		doc.CityName = *cityName
	}

	if accomType != nil {
		doc.AccommodationType = *accomType
	}

	if tips != nil {
		doc.Tips = *tips
	}

	if err := ix.engine.UpsertDocuments(ctx, IndexHousingGuides, []housingGuideDocument{doc}); err != nil {
		return fmt.Errorf("indexing housing_guide %s: %w", doc.ID, err)
	}

	slog.Info("search:index: housing_guide indexed", "id", doc.ID)

	return nil
}
