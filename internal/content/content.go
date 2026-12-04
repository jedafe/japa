// Package content implements the Content Type System for JapaConnect
// (Section 14).
//
// The contents table uses a content_type discriminator with JSONB
// field_values for flexible per-type schemas. Every save creates a
// revision row; the live row always reflects the latest revision. Slug
// changes are tracked in slug_history for 301 redirects, preserving SEO
// equity. Reactions are polymorphic (entity_type/entity_id) and use an
// admin-configurable emoji set. Content scores (pgvector-driven) feed
// the Activity Feed sorting pipeline (Section 32).
//
// The Service struct wraps two sqlc-generated Queries instances: one
// reading from the reader pool and one writing to the writer pool.
package content

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/bookmarkfolders"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/literals"
	"github.com/jedafe/japa/internal/wallet"
)

// ErrOrgPostForbidden is returned when a caller tries to attribute content to
// an organization they are not an owner/admin/editor of (ADR-062).
var ErrOrgPostForbidden = errors.New("not authorized to post as this organization")

// ErrDuplicateContent is returned when an insert or update would produce a
// row with a content_hash that already exists for the same platform (Rule 12 /
// BL-006). The unique index idx_contents_platform_content_hash is the ultimate
// guard, but this explicit pre-check yields a clean 409 instead of a raw
// 23505 violation.
var ErrDuplicateContent = errors.New("duplicate content: a post with this content already exists")

// ErrDuplicateReview enforces the §14/§29 one-review-per-author-per-product
// rule. The partial unique index idx_contents_review_author_product_unique is
// the race-safe guard; service pre-checks produce the same sentinel for a
// clean 409 duplicate_review response.
var ErrDuplicateReview = errors.New("duplicate review: you already have a review for this product")

// ErrEditWindowExpired is returned when the original author tries to edit
// content after the `content.edit_window_minutes` window has elapsed
// (BL-008 / Section 49). Moderators/admins editing someone else's post
// bypass this check because the editor is not the author.
var ErrEditWindowExpired = errors.New("edit window has expired")

// ErrMissingPrimarySpace is returned when a content item is published or
// scheduled without exactly one primary space assignment (Section 14 / BUG-007).
var ErrMissingPrimarySpace = errors.New("content requires a primary space")

// ErrInvalidSpace is returned when a content space assignment references a
// space that does not exist in the content's platform (BUG-018).
var ErrInvalidSpace = errors.New("invalid space for content")

// ErrNotSpaceMember is returned when a user tries to assign a space they
// have not joined as an additional/primary space (Section 45 / BUG-018).
var ErrNotSpaceMember = errors.New("user is not a member of the requested space")

// ErrInvalidStatus is returned when a create or update input carries a
// contents.status value outside the allowed set (§14). The HTTP layer
// validates this up front; non-HTTP callers (agent tools, imports, domain
// services) previously reached the DB CHECK constraint — the store now
// rejects the value first.
var ErrInvalidStatus = errors.New("invalid content status")

// ErrInvalidVisibility is returned when a create or update input carries a
// contents.visibility value outside the allowed set (§14).
var ErrInvalidVisibility = errors.New("invalid content visibility")

// ErrMissingRequiredFields is returned when a publish/schedule transition
// finds is_required custom-field keys absent from field_values (§23/§25 /
// BUG-CE-009). The frontend gate.ts check was client-only.
var ErrMissingRequiredFields = errors.New("missing required custom fields")

// ErrBodyTooShort is returned when a publish/schedule transition finds the
// body under content.min_length (§14 / BUG-CE-011). Drafts may be stubs,
// live content may not.
var ErrBodyTooShort = errors.New("content body below minimum length")

// ErrInvalidStoryMetadata is returned when structured story metadata is
// present but outside the §79 contract (currently relocation_year). Drafts
// may be incomplete; malformed values may not be projected or published.
var ErrInvalidStoryMetadata = errors.New("invalid story metadata")

// ErrInvalidGuideCategory is returned when a create or update carries a
// guide_category that either does not exist in the admin-configured set
// (custom_field_entity_types 'guide_category:*') or is applied to a
// non-guide content_type. An unknown slug would otherwise silently bypass
// the category's required-field gate at publish time (§14).
var ErrInvalidGuideCategory = errors.New("invalid guide category")

// ErrInvalidMediaReference is returned when content references a media ID
// that does not exist, is soft-deleted/quarantined, or is not an image —
// e.g. a listicle item's media_id (§14 list amendment).
var ErrInvalidMediaReference = errors.New("invalid media reference")

// defaultEditWindowMinutes is the fallback for content.edit_window_minutes
// when the setting is unset or no settings reader is wired (BL-008).
// 0 disables the author edit window — members may edit their own published
// posts at any time; moderators were never gated by it.
const defaultEditWindowMinutes = 0

// isOrgPostRole reports whether an org membership role may post/edit as the org.
func isOrgPostRole(role string) bool {
	return role == "owner" || role == "admin" || role == "editor"
}

// Content status values stored in the contents.status column (§14).
// The moderation-hold state is "in_review" per the spec's CHECK constraint:
//
//	CHECK (status IN ('draft','in_review','scheduled','published','archived'))
//
// Migration 000494 renamed legacy "pending" rows to "in_review" and added
// the CHECK constraint that was missing from migration 000010.
const (
	StatusDraft     = "draft"
	StatusInReview  = "in_review"
	StatusPublished = "published"
	StatusScheduled = "scheduled"
	StatusArchived  = "archived"
)

// Built-in content types stored in the contents.content_type column.
// V1 types plus V2 types per §14 and V2 community types per §§79/88/98.
const (
	TypeBlogPost   = "blog_post"
	TypeReview     = "review"
	TypeDiscussion = "discussion"
	TypePage       = "page"
	TypeComparison = "comparison"
	TypeGuide      = "guide"
	// V2 types per §14.
	TypeEvent      = "event"
	TypeJobListing = "job_listing"
	// V2 community content types (§§79, 88, 98 — ADR-087/097/106).
	TypeStory          = "story"
	TypeAchievement    = "achievement"
	TypeServiceListing = "service_listing"
	// Video content type (§106 / ADR-117).
	TypeVideo = "video"
	// News content type — the promotion target for intel_records with
	// entity_type 'news'. News records are extracted by the intelligence
	// spine (RSS rule-based path or LLM) and promoted to contents rows under
	// this type so they surface on the source feed and /content/{slug}.
	TypeNews = "news"
	// Article content type — the promotion target for intel_records with
	// entity_type 'article' (intel-channels Phase 1: deterministic curator
	// output from blog/editorial RSS feeds and JSON-LD Article nodes).
	TypeArticle = "article"
	// Forum thread — backing contents row for every forum_threads record
	// (migration 000636; ADR-077 lists it among eligible content types).
	// Threads are authored through the forum composer, not POST /content.
	TypeForumThread = "forum_thread"
	// List (listicle) content type — BuzzFeed-style numbered/countdown/
	// unnumbered item lists with per-item embeds. §14 list amendment.
	TypeList = "list"
)

// Visibility values stored in the contents.visibility column.
const (
	VisibilityPublic  = "public"
	VisibilityMembers = "members"
	VisibilityPrivate = "private"
)

// validStatuses is the set of allowed values for contents.status (§14).
var validStatuses = map[string]bool{
	StatusDraft:     true,
	StatusInReview:  true,
	StatusPublished: true,
	StatusScheduled: true,
	StatusArchived:  true,
}

// validVisibilities is the set of allowed values for contents.visibility (§14).
var validVisibilities = map[string]bool{
	VisibilityPublic:  true,
	VisibilityMembers: true,
	VisibilityPrivate: true,
}

// validContentTypes is the set of built-in content types (§14 + v2 community
// types §§79/88/98). Admin-defined custom types are not listed here; the
// CreateContent handler accepts any type that the universal content system
// supports, but rejects clearly invalid values.
var validContentTypes = map[string]bool{
	TypeBlogPost:       true,
	TypeReview:         true,
	TypeDiscussion:     true,
	TypePage:           true,
	TypeComparison:     true,
	TypeGuide:          true,
	TypeEvent:          true,
	TypeJobListing:     true,
	TypeStory:          true,
	TypeAchievement:    true,
	TypeServiceListing: true,
	// Video content type (§106 / ADR-117).
	TypeVideo: true,
	// News post — the intel 'news' entity_type promotion target.
	TypeNews: true,
	// Article — the intel 'article' entity_type promotion target (curated
	// blog/editorial feed items).
	TypeArticle: true,
	// Forum thread — system-managed backing type (ADR-077); kept out of the
	// /create composer via the frontend CREATE_ALLOWED_TYPES whitelist.
	TypeForumThread: true,
	// List (listicle) — §14 list amendment. Creation gated by the
	// list.create RBAC node and the public list.enabled setting.
	TypeList: true,
}

// IsValidStatus reports whether s is a valid contents.status value.
func IsValidStatus(s string) bool { return validStatuses[s] }

// IsValidVisibility reports whether v is a valid contents.visibility value.
func IsValidVisibility(v string) bool { return validVisibilities[v] }

// IsValidContentType reports whether t is a recognised built-in content type.
func IsValidContentType(t string) bool { return validContentTypes[t] }

// ContentTypes returns the set of built-in content types.
//
//nolint:revive // exported: stutter naming is intentional
func ContentTypes() []string {
	out := make([]string, 0, len(validContentTypes))
	for t := range validContentTypes {
		out = append(out, t)
	}

	sort.Strings(out)

	return out
}

// ContentTypeLabels maps built-in content type slugs to human labels.
//
// Ref: japaconnect-engineering/sections/14-content-type-system.md.
var ContentTypeLabels = map[string]string{
	TypeBlogPost:       "Blog Post",
	TypeReview:         "Review",
	TypeDiscussion:     "Discussion",
	TypePage:           "Page",
	TypeComparison:     "Comparison",
	TypeGuide:          "Guide",
	TypeEvent:          "Event",
	TypeJobListing:     "Job Listing",
	TypeStory:          "Story",
	TypeAchievement:    "Achievement",
	TypeServiceListing: "Service Listing",
	// Video content type (§106 / ADR-117).
	TypeVideo: "Video",
	// News post — intel 'news' promotion target.
	TypeNews: "News",
	// Article — intel 'article' promotion target.
	TypeArticle: "Article",
	// Forum thread — backing type for forum_threads rows.
	TypeForumThread: "Forum Thread",
	// List (listicle) — §14 list amendment.
	TypeList: "List",
}

// ContentTypeHasCategory reports whether a content type uses admin-configurable
// categories. Only guide does today.
//
// Ref: japaconnect-engineering/sections/14-content-type-system.md (Guide Content Type System).
//
//nolint:revive // exported: stutter naming is intentional
func ContentTypeHasCategory(contentType string) bool {
	return contentType == TypeGuide
}

// EntityType constants for the polymorphic reactions and slug_history tables.
const (
	EntityContent = "content"
	EntitySpace   = "space"
	EntityTag     = "tag"
	EntityUser    = "user"
)

// DefaultPageSize is the default number of items returned by list queries
// when no explicit limit is provided.
const DefaultPageSize = 20

// MaxPageSize is the maximum number of items a client can request in a
// single list query. Larger values are clamped to prevent abuse.
const MaxPageSize = 100

// webhookEmitter fans a content.* event out to all subscribed webhook
// endpoints for the platform (fire-and-forget). Ref: Section 12 (webhooks).
type webhookEmitter interface {
	EmitEvent(ctx context.Context, eventType string, payload any)
}

// folderResolver resolves a default bookmark folder for an entity/content
// type pair. Implemented by bookmarkfolders.DefaultFolderResolver.
type folderResolver interface {
	Resolve(ctx context.Context, userID pgtype.UUID, entityType, contentType string) (bookmarkfolders.FolderResponse, error)
}

// Service provides content operations with reader/writer pool
// separation. Reads go through the reader pool; writes go through the
// writer pool. This follows the same pattern as the existing db.DB struct.
type Service struct {
	db             *db.DB
	read           *gen.Queries
	write          *gen.Queries
	settings       settingsReader
	webhooks       webhookEmitter
	searcher       ContentSearcher
	spaceChecker   SpacePostChecker
	folderResolver folderResolver
	catalog        *literals.Catalog
	activity       wallet.ActivityEmitter
	anchorMinter   threadAnchorMinter
	anchorDeleter  threadAnchorDeleter
	guideCatCheck  GuideCategoryChecker
	guidePubHook   GuidePublishHook
}

// GuideCategoryChecker reports whether a slug is a registered guide
// category. Implemented by an adapter over customfields.Service in
// server.go (customfields cannot import content). Nil disables
// membership validation — matching the other injected-dependency guards.
type GuideCategoryChecker interface {
	GuideCategoryExists(ctx context.Context, slug string) (bool, error)
}

// SetGuideCategoryChecker injects the category existence checker used by
// create/update validation (§14 — categories are admin-configured).
func (s *Service) SetGuideCategoryChecker(c GuideCategoryChecker) {
	s.guideCatCheck = c
}

// GuidePublishHook runs after a guide-type content row reaches
// 'published' — on direct publish, an edit that lands live, or a status
// transition (incl. scheduled publish). Implemented by attestationguide
// in server.go (attestationguide cannot import content — same injection
// pattern as GuideCategoryChecker). The hook receives the stored
// field_values so it works inside the caller's uncommitted tx.
type GuidePublishHook interface {
	OnGuidePublished(ctx context.Context, contentID pgtype.UUID, guideCategory string, fieldValues []byte) error
}

// SetGuidePublishHook injects the post-publish guide side effect
// (§97 — auto-provisioning attestation pathways from guide fields).
// Nil disables it, matching the other injected-dependency guards.
func (s *Service) SetGuidePublishHook(h GuidePublishHook) {
	s.guidePubHook = h
}

// SetActivityEmitter injects the wallet activity emitter used to record
// content.created events so §64 badge/challenge triggers (e.g. first_post)
// can fire. Optional — nil-safe.
func (s *Service) SetActivityEmitter(e wallet.ActivityEmitter) { s.activity = e }

// emitActivity records a wallet activity event and enqueues its processing.
// Fire-and-forget (Rule 8): failures are logged, never propagated — the
// content mutation is already settled by the time this runs. A duplicate
// reference hits ON CONFLICT DO NOTHING and returns ErrNoRows, which is
// treated as "already recorded" rather than an error.
func (s *Service) emitActivity(ctx context.Context, userID pgtype.UUID, key, reference string, payload map[string]interface{}) {
	if s.activity == nil || !userID.Valid {
		return
	}

	event, err := s.activity.EmitActivityEvent(ctx, userID, wallet.EmitActivityEventInput{
		ActivityKey: key,
		Reference:   reference,
		Payload:     payload,
	})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("content: emit activity event failed", "activity_key", key, "error", err)
		}

		return
	}

	if err := s.activity.EnqueueProcessActivityEvent(ctx, event.ID); err != nil {
		slog.Warn("content: enqueue activity event failed", "activity_key", key, "error", err)
	}
}

// ContentSearcher abstracts full-text search for content IDs.
// When wired (via SetSearcher), the content listing uses Meilisearch
// for ?q= queries instead of PostgreSQL ILIKE — providing typo tolerance,
// relevance ranking, and search-engine-grade matching.
// When not wired (nil), the service falls back to ILIKE filtering.
//
//nolint:revive // exported: stutter naming is intentional
type ContentSearcher interface {
	SearchContentIDs(ctx context.Context, query string, limit int) ([]pgtype.UUID, error)
}

// settingsReader is the subset of *config.Settings used by the content
// service for hot-reloadable operational limits (max tags, max pinned
// posts, etc.). Defined as an interface so tests can substitute a stub.
type settingsReader interface {
	GetIntOr(ctx context.Context, key string, fallback int) int
	GetFloatOr(ctx context.Context, key string, fallback float64) float64
	GetBoolOr(ctx context.Context, key string, fallback bool) bool
	GetStringOr(ctx context.Context, key, fallback string) string
}

// NewService creates a Service backed by the given database pool.
func NewService(database *db.DB) *Service {
	return &Service{
		db:    database,
		read:  gen.New(database.Reader),
		write: gen.New(database.Writer),
	}
}

// SetSettings wires the hot-reloadable settings reader. Optional — when
// not called, the service falls back to hardcoded defaults for any
// setting-governed limit.
func (s *Service) SetSettings(sr settingsReader) {
	s.settings = sr
}

// SetCatalog wires the shared literal catalog for resolving template literals
// in content titles and bodies.
func (s *Service) SetCatalog(c *literals.Catalog) {
	s.catalog = c
}

// SetFolderResolver injects the default bookmark folder resolver. Optional
// — when not set, bookmarks fall back to the "default" free-text folder.
func (s *Service) SetFolderResolver(r folderResolver) { s.folderResolver = r }

// SetWebhookEmitter injects the content.* event fan-out (Section 12).
func (s *Service) SetWebhookEmitter(w webhookEmitter) { s.webhooks = w }

// SetSpaceChecker injects the space post-permission checker used to
// validate primary and additional space assignments (Section 45 / BUG-018).
// When nil, membership/permission checks are skipped.
func (s *Service) SetSpaceChecker(sc SpacePostChecker) { s.spaceChecker = sc }

// SetSearcher injects a Meilisearch-backed content searcher. When set,
// ListContents uses Meilisearch for ?q= queries instead of ILIKE.
// Pass nil to disable and fall back to ILIKE.
func (s *Service) SetSearcher(searcher ContentSearcher) { s.searcher = searcher }

// HasSearcher returns true when a Meilisearch content searcher is wired.
// Used by handlers to decide whether to use SearchContents or ListContents.

// GetSpacePrimaryGeoParents returns the country/state/city spaces linked to the
// given space via space_parent_spaces. Used when auto-assigning content to
// also inherit the geo parents of the space it is posted in.
func (s *Service) GetSpacePrimaryGeoParents(ctx context.Context, spaceID pgtype.UUID) ([]pgtype.UUID, error) {
	ids, err := s.read.GetSpacePrimaryGeoParents(ctx,
		spaceID,
	)
	if err != nil {
		return nil, fmt.Errorf("getting space primary geo parents: %w", err)
	}

	return ids, nil
}

// HasSearcher is an exported method.
func (s *Service) HasSearcher() bool { return s.searcher != nil }

// emitWebhook fires a content.* event fire-and-forget (Rule 8). Errors are
// logged but never returned to the caller — webhook delivery is async.
func (s *Service) emitWebhook(ctx context.Context, eventType string, payload any) {
	if s.webhooks == nil {
		return
	}

	s.webhooks.EmitEvent(ctx, eventType, payload)
}

// ListComparisonContentsBySourceID returns published comparison contents
// linked to a canonical intel_sources row, plus the total count.
// Ref: v2 source directory item feed for comparison sources.
func (s *Service) ListComparisonContentsBySourceID(ctx context.Context, sourceID pgtype.UUID, sortMode string, limit, offset int32) ([]gen.ListComparisonContentsBySourceIDRow, int64, error) {
	rows, err := s.read.ListComparisonContentsBySourceID(ctx, gen.ListComparisonContentsBySourceIDParams{
		IntelSourceID: sourceID,
		SortMode:      sortMode,
		PageLimit:     limit,
		PageOffset:    offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("listing comparison contents by source: %w", err)
	}

	total, err := s.read.CountComparisonContentsBySourceID(ctx,

		sourceID,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("counting comparison contents by source: %w", err)
	}

	return rows, int64(total), nil
}

// IsBlocked reports whether either user has blocked the other (§41).
func (s *Service) IsBlocked(ctx context.Context, a, b pgtype.UUID) (bool, error) {
	return s.read.IsBlocked(ctx, gen.IsBlockedParams{BlockerID: a, BlockedID: b})
}

// IsContentAuthorBlocked reports whether the viewer and the content's
// author share a user_blocks row either direction (§41).
func (s *Service) IsContentAuthorBlocked(ctx context.Context, viewerID, contentID pgtype.UUID) (bool, error) {
	authorID, err := s.read.GetContentAuthorID(ctx, contentID)
	if err != nil || !authorID.Valid || authorID == viewerID {
		return false, err
	}
	return s.read.IsBlocked(ctx, gen.IsBlockedParams{BlockerID: viewerID, BlockedID: authorID})
}
