// Package wiki — service.go orchestrates wiki page browsing, revision
// submission, HITL review, and admin management. Feature-flagged via
// wiki.enabled system_setting (§80).
// // Ref: japaconnect-engineering/sections/80-destination-wiki.md
// //	japaconnect-engineering/adr/ADR-088-destination-wiki.md
package wiki

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"strings"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/valkey-io/valkey-go/valkeycompat"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/bots"
	"github.com/jedafe/japa/internal/config"
	contentpkg "github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/media"
	"github.com/jedafe/japa/internal/rag"
	slugpkg "github.com/jedafe/japa/internal/slug"
	"github.com/jedafe/japa/internal/valkey"
	"github.com/jedafe/japa/internal/worker"
)

// WikiPageDTO is the API response shape for a wiki page (index listing).
// //nolint:revive // exported: stutter naming is intentional.
type WikiPageDTO struct {
	ID             string  `json:"id"`
	SpaceID        string  `json:"space_id"`
	Slug           string  `json:"slug"`
	Title          string  `json:"title"`
	Category       string  `json:"category"`
	IsFeatured     bool    `json:"is_featured"`
	IsLocked       bool    `json:"is_locked"`
	IsActive       bool    `json:"is_active"`
	CreatedAt      string  `json:"created_at,omitempty"`
	UpdatedAt      string  `json:"updated_at"`
	SpaceSlug      string  `json:"space_slug,omitempty"`
	SpaceName      string  `json:"space_name,omitempty"`
	DataEntityType *string `json:"data_entity_type,omitempty"`
	// §80 Hierarchical UX: page_template_id echoes the template the page was
	// bound to at create (omitted for freeform pages); position orders
	// siblings inside the category for Prev/Next navigation.
	PageTemplateID string `json:"page_template_id,omitempty"`
	Position       int32  `json:"position"`
	// §43 — indexable mirrors the page detail contract (latest approved
	// prose revision meets the min-words floor). Set only on the public
	// space index so the frontend can nofollow links to stub/thin pages;
	// nil everywhere else (admin DTOs, sibling lists).
	Indexable *bool `json:"indexable,omitempty"`
}

// AdminWikiPageDTO extends WikiPageDTO with the latest revision metadata
// needed by the admin review queue (B1). latest_revision_id gates the
// Approve/Reject actions in the frontend; status + excerpt populate the
// table columns.
type AdminWikiPageDTO struct {
	WikiPageDTO
	LatestRevisionID     string `json:"latest_revision_id,omitempty"`
	LatestRevisionStatus string `json:"status,omitempty"`
	Excerpt              string `json:"excerpt,omitempty"`
	// AiGenerated/AiModel carry the LATEST revision's ADR-088 provenance so
	// the queue's AI column reflects what is actually pending review.
	AiGenerated bool   `json:"ai_generated"`
	AiModel     string `json:"ai_model,omitempty"`
	// FieldGroup* identify the page's bound custom field group (§80) — the
	// admin view links the reviewer to the group editor.
	FieldGroupID   string `json:"field_group_id,omitempty"`
	FieldGroupSlug string `json:"field_group_slug,omitempty"`
	FieldGroupName string `json:"field_group_name,omitempty"`
	// DeletedAt marks soft-deleted pages (§80) — the admin queue surfaces
	// them via ?deleted=only|all for force delete.
	DeletedAt string `json:"deleted_at,omitempty"`
}

// WikiPageDetailDTO is the full wiki page with current approved revision.
// Fields carries the page category's bound field group — schema + this
// space's stored values — when the wiki type binds a group to the category
// (§80 Wiki Types & Field-Group Pages).
// //nolint:revive // exported: stutter naming is intentional.
type WikiPageDetailDTO struct {
	WikiPageDTO
	SpaceSlug      string          `json:"space_slug"`
	SpaceName      string          `json:"space_name"`
	CurrentContent json.RawMessage `json:"current_content"`
	// Indexable is true when the page has an approved prose revision; stub
	// pages (seeded, awaiting first content) are false and get noindexed —
	// matches the sitemap-wiki inclusion rule.
	Indexable       bool   `json:"indexable"`
	RevisionSummary string `json:"revision_summary,omitempty"`
	SubmittedBy     string `json:"submitted_by,omitempty"`
	// §80 Reader UX — the approved submitter's avatar for the byline;
	// empty for AI/system-generated pages or users without one.
	SubmittedByAvatarURL string `json:"submitted_by_avatar_url,omitempty"`
	// §07 verification badge state for the byline identity.
	SubmittedByVerified         bool   `json:"submitted_by_verified,omitempty"`
	SubmittedByVerificationType string `json:"submitted_by_verification_type,omitempty"`
	// Fields is the bound field group's schema+values block (§80); every
	// category binds a group, so nil only when the group lookup itself
	// fails. CategoryLabel echoes the template's admin-set label so the
	// page heading isn't hardcoded. FieldGroupID carries the binding even
	// when the group has no fields — the frontend scopes the entity-fields
	// panel by it, and without it an empty bound group would leave the
	// panel unscoped (showing every class-assigned group on a prose page).
	Fields       *EntityFieldGroupDTO `json:"fields,omitempty"`
	FieldGroupID string               `json:"field_group_id,omitempty"`
	// FieldGroupSlug mirrors FieldGroupID for ops submissions — the
	// propose_field op targets groups by slug, and the bound group's slug
	// must reach the client even when the group has no fields (then
	// Fields is nil).
	FieldGroupSlug string `json:"field_group_slug,omitempty"`
	CategoryLabel  string `json:"category_label,omitempty"`
	// §80 Hierarchical UX additions: Ancestors is the resolved breadcrumb
	// chain (root-first) walked over space_parent_spaces ∪ parent_id and
	// arbitrated by the declared type edges; Siblings is the category's
	// ordered page set for Prev/Next; Rollup is the read-time descendant
	// aggregate when the category opts in (nil otherwise).
	Ancestors []WikiSpaceRefDTO `json:"ancestors,omitempty"`
	// AncestorsAlt holds the multi-parent links not picked into the
	// breadcrumb chain — undeclared junction parents and declared
	// runners-up — rendered as "also under X" (§80 amendment §6).
	AncestorsAlt []WikiSpaceRefDTO `json:"ancestors_alt,omitempty"`
	// §80 Wiki Topic Pages: Parents is the page-level ancestor chain
	// (category stub → template ancestors, root-first) — the breadcrumb's
	// in-page segments and the "Back to {parent}" link. Empty on the
	// category stub page itself and on pages in unmanaged categories.
	Parents  []WikiPageParentDTO `json:"parents,omitempty"`
	Siblings []WikiSiblingDTO    `json:"siblings,omitempty"`
	Rollup   *WikiRollupDTO      `json:"rollup,omitempty"`
	// Directory is the read-time child-space listing when the category's
	// rollup config sets mode:"directory" (§80) — nil otherwise.
	Directory *WikiDirectoryDTO `json:"directory,omitempty"`
	// PageTemplates lists the page's category's declared sibling template
	// pages (§80 lazy pages) — labels carry the space's name substituted
	// for the {name} token. The frontend links them for discovery; lazy
	// ones resolve without a wiki_pages row.
	PageTemplates []WikiPageTemplateItemDTO `json:"page_templates,omitempty"`
	// Lazy marks a page rendered straight from its page template — no
	// wiki_pages row exists yet (§80: template pages are lazy like category
	// pages, materializing on the first prose/ops submission). The frontend
	// uses it to show the "not yet created" affordance instead of revision
	// history.
	Lazy bool `json:"lazy,omitempty"`
	// SpaceCurrencyCode is the host space's resolved country currency
	// (§58 "Country → currency linkage") — the display fallback for
	// currency/price_range fields that don't declare {currency_code}.
	SpaceCurrencyCode string `json:"space_currency_code,omitempty"`
	// SpaceCurrencyFx carries the local→fx-base display rate for "(base)"
	// equivalents on money fields (§58 + §112); nil when unavailable.
	SpaceCurrencyFx *CurrencyFxDTO `json:"space_currency_fx,omitempty"`
	// Helpful is the page's aggregated "Was this page helpful?" votes plus
	// the viewer's own (§80 Reader UX). Nil on lazy pages — no wiki_pages
	// row exists to hold votes.
	Helpful *WikiHelpfulDTO `json:"helpful,omitempty"`
}

// WikiHelpfulDTO is the helpful-vote summary embedded in a page read and
// returned by POST /wiki/:space/:page/feedback (§80 Reader UX).
// //nolint:revive // exported: DTO naming follows package convention.
type WikiHelpfulDTO struct {
	Up     int64   `json:"up"`
	Down   int64   `json:"down"`
	MyVote *string `json:"my_vote"`
}

// WikiPageParentDTO is one segment of a page's ancestor chain — the
// category stub and any template ancestors, ordered root → immediate
// parent (§80 Wiki Topic Pages).
// //nolint:revive // exported: DTO naming follows package convention.
type WikiPageParentDTO struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
}

// WikiPageTemplateItemDTO is the public shape for one page template link —
// slug (the /wiki/{space}/{slug} target), label ({name} substituted), and
// template ordering position. ParentTemplateID is the nesting edge (§80
// Wiki Topic Pages) — the frontend groups children under their parent in
// "More in this section" nav.
// //nolint:revive // exported: stutter naming is intentional.
type WikiPageTemplateItemDTO struct {
	Slug             string  `json:"slug"`
	Label            string  `json:"label"`
	Position         int32   `json:"position"`
	ParentTemplateID *string `json:"parent_template_id,omitempty"`
	// TemplateID identifies the row so parent_template_id references
	// resolve without a slug join.
	TemplateID string `json:"template_id,omitempty"`
}

// pageTemplateItems maps a category's stored templates to the public
// link DTOs, substituting the {name} token with the space's name.
func pageTemplateItems(templates []WikiPageTemplate, spaceName string) []WikiPageTemplateItemDTO {
	if len(templates) == 0 {
		return nil
	}

	out := make([]WikiPageTemplateItemDTO, 0, len(templates))

	for _, tm := range templates {
		item := WikiPageTemplateItemDTO{
			Slug:       tm.Slug,
			Label:      substituteTemplateLabel(tm.Label, spaceName),
			Position:   tm.Position,
			TemplateID: tm.ID.String(),
		}

		if tm.ParentTemplateID.Valid {
			pid := tm.ParentTemplateID.String()
			item.ParentTemplateID = &pid
		}

		out = append(out, item)
	}

	return out
}

// WikiDestinationDTO is the API response shape for a destination with wikis.
// //nolint:revive // exported: stutter naming is intentional.
type WikiDestinationDTO struct {
	SpaceID   string `json:"space_id"`
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	GeoCode   string `json:"geo_code,omitempty"`
	Region    string `json:"region,omitempty"`
	Level     string `json:"level"`
	PageCount int64  `json:"page_count"`
	// §80 Reader UX — LogoURL resolves spaces.logo_media_id through the
	// media service (128px webp, same as /spaces); Description is the
	// space's free-text excerpt for card subtitles.
	LogoURL     string `json:"logo_url,omitempty"`
	Description string `json:"description,omitempty"`
	// §80 Hub UX — HeaderURL resolves spaces.header_image_id to a 640×360
	// webp crop — the photo-first card art. Both image fields resolve from
	// one ListMediaByIDs batch per page of rows (never per-row).
	HeaderURL string `json:"header_url,omitempty"`
}

// WikiRevisionDTO is the API response shape for a revision. The §80 community
// field ops columns (kind/ops/target_*) are included so the admin review
// queue can render a field-level diff and the entity revision history can
// show structured edits.
// //nolint:revive // exported: stutter naming is intentional.
type WikiRevisionDTO struct {
	ID          string          `json:"id"`
	Status      string          `json:"status"`
	Kind        string          `json:"kind"`
	Content     json.RawMessage `json:"content,omitempty"`
	Ops         json.RawMessage `json:"ops,omitempty"`
	Summary     string          `json:"summary,omitempty"`
	AiGenerated bool            `json:"ai_generated"`

	TargetEntityType string `json:"target_entity_type,omitempty"`
	TargetEntityID   string `json:"target_entity_id,omitempty"`

	SubmittedBy string `json:"submitted_by,omitempty"`
	// §07 verification badge state for the submitter identity.
	SubmittedByVerified         bool   `json:"submitted_by_verified,omitempty"`
	SubmittedByVerificationType string `json:"submitted_by_verification_type,omitempty"`
	ReviewedBy                  string `json:"reviewed_by,omitempty"`
	ReviewedAt                  string `json:"reviewed_at,omitempty"`
	// WikiPageID links a revision back to its host page — empty for
	// page-less fields/mixed ops revisions (§80).
	WikiPageID string `json:"wiki_page_id,omitempty"`
	// ADR-088 provenance: the generating model and the HITL review record
	// (who/when + notes — the rejection reason lands in HitlReviewNotes).
	AiModel         string `json:"ai_model,omitempty"`
	HitlReviewedBy  string `json:"hitl_reviewed_by,omitempty"`
	HitlReviewedAt  string `json:"hitl_reviewed_at,omitempty"`
	HitlReviewNotes string `json:"hitl_review_notes,omitempty"`
	// ApplyError is the last ops-application failure recorded on a pending
	// fields/mixed revision (§80) — surfaced in the admin queue so reviewers
	// can see why an approve attempt rolled back.
	ApplyError string `json:"apply_error,omitempty"`
	CreatedAt  string `json:"created_at"`
	// DeletedAt is set on soft-deleted rows — only populated by the admin
	// queue's ?deleted=only|all listing (§80 revision deletion).
	DeletedAt string `json:"deleted_at,omitempty"`
}

// SubmitRevisionInput is the request body for POST /wiki/:space_slug/:page_slug/revisions.
// Ops carries §80 community field ops (structured edits); when present the
// handler stores a single fields/mixed revision via SubmitFieldOps — prose
// and ops approve atomically rather than splitting into two queue entries.
type SubmitRevisionInput struct {
	Content json.RawMessage `json:"content"`
	Summary string          `json:"summary"`
	Ops     []FieldOp       `json:"ops"`
}

// UpdatePageInput is the request body for PATCH /admin/wiki/:page_id.
// DataEntityType binds the page to a child entity class (e.g. 'visa_route')
// so field ops target that entity instead of the host space (§80).
type UpdatePageInput struct {
	IsLocked       *bool   `json:"is_locked"`
	IsFeatured     *bool   `json:"is_featured"`
	IsActive       *bool   `json:"is_active"`
	DataEntityType *string `json:"data_entity_type"`
	// Position orders the page among its category siblings (§80 Prev/Next).
	Position *int32 `json:"position"`
}

// CreateWikiPageInput is the request body for POST /wiki/:space_slug.
type CreateWikiPageInput struct {
	SpaceSlug string          `json:"-"`
	Slug      string          `json:"slug"`
	Title     string          `json:"title"`
	Category  string          `json:"category"`
	Content   json.RawMessage `json:"content"`
	Summary   string          `json:"summary"`
	Position  *int32          `json:"position"`
}

// GeneratePageInput is the request body for POST /admin/wiki/generate.
type GeneratePageInput struct {
	SpaceSlug string `json:"space_slug"`
	PageSlug  string `json:"page_slug"`
	Title     string `json:"title"`
	Category  string `json:"category"`
}

// GenerateDraftRequest is the input for AI-generated wiki page drafts
// (ADR-088 — surfaced to agent callers as the wiki.generate_draft MCP
// tool, §103, and to the Content Studio's wiki_page routing). SpaceSlug
// is the agent-facing form; SpaceID is the Studio form (jobs carry
// target_space_id) — exactly one must be set.
type GenerateDraftRequest struct {
	SpaceSlug string `json:"space_slug"`
	SpaceID   string `json:"space_id"`
	PageSlug  string `json:"page_slug"`
	Title     string `json:"title"`
	Category  string `json:"category"`
	Prompt    string `json:"prompt"`
}

// GenerateDraftResponse is the response from Content Agent draft generation.
type GenerateDraftResponse struct {
	Status      string `json:"status"`
	Message     string `json:"message"`
	PageID      string `json:"page_id"`
	PageSlug    string `json:"page_slug"`
	RevisionID  string `json:"revision_id"`
	PageCreated bool   `json:"page_created"`
}

// FeatureChecker checks whether a feature flag is enabled for a platform.
// Satisfied by *features.Checker via structural typing — defined locally to
// avoid importing the features package (keeps the dependency graph clean).
type FeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// AIDispatcher is the subset of the AI Gateway the wiki service needs to
// generate draft pages (content_generation category).
type AIDispatcher interface {
	Dispatch(ctx context.Context, category string, req ai.Request) (ai.Response, error)
}

// Service holds the business logic for the Destination Wiki.
type Service struct {
	store      *Store
	settings   *config.Settings
	vk         valkeycompat.Cmdable
	checker    FeatureChecker
	dispatcher AIDispatcher
	composer   DraftComposer

	// §80 community field ops collaborators (see service_fields.go):
	fields           fieldReadStore        // submit-time custom-field reads
	fieldProvisioner fieldGroupProvisioner // category group auto-provisioning
	entityResolver   entityResolver        // JCE item_ref resolver registry
	jceBuster        jceCacheBuster        // JCE comparison cache invalidation
	enqueuer         TaskEnqueuer          // Asynq enqueue for wiki:fields_propagate
	perms            permissionChecker     // per-op RBAC node checks
	media            mediaURLResolver      // destination logo_url resolution (§80 Reader UX)
	rag              ragIndexer            // lifecycle-driven embedding sync (§69/ADR-069)
	fxRates          FxRateProvider        // §112 display base rates for "(base)" equivalents
	guideResolver    GuideCategoryResolver // §80 Topics amendment — boost-category resolver (nil-safe)

	// Unified-discussion spec: every wiki page gets a backing thread
	// (contents row via thread_anchors) once it goes live — minted on
	// first approval so pending pages never leak a public thread, and
	// again on any approval when the anchor is missing (self-healing).
	// Injected as callbacks so wiki never imports comments.
	threadAnchorMinter  ThreadAnchorMinter
	threadAnchorDeleter ThreadAnchorDeleter
}

// ThreadAnchorMinter mints the /thread page backing an entity — wired to
// comments.Service.CreateAnchor in server.go. Best-effort semantics.
type ThreadAnchorMinter func(ctx context.Context, userID pgtype.UUID, entityType, entityKey string) error

// ThreadAnchorDeleter drops an entity's backing thread — wired to
// comments.Service.DeleteAnchor in server.go. Best-effort semantics.
type ThreadAnchorDeleter func(ctx context.Context, entityType, entityKey string) error

// SetThreadAnchorMinter injects the anchor minter (unified-discussion
// spec). Nil disables minting.
func (s *Service) SetThreadAnchorMinter(m ThreadAnchorMinter) { s.threadAnchorMinter = m }

// SetThreadAnchorDeleter injects the anchor deleter — fires when a wiki
// page is deleted so its /thread page drops with it.
func (s *Service) SetThreadAnchorDeleter(d ThreadAnchorDeleter) {
	s.threadAnchorDeleter = d
	// Store-level hook — the agent tool registry calls Store.UpdatePage /
	// DeleteWikiPage / HardDeleteWikiPage directly, so a service-level
	// hook alone would miss its is_active flips and deletes (the same
	// bypass SetPageLifecycleHook covers for embeddings).
	s.store.SetThreadAnchorHook(s.reconcileThreadAnchor)
}

// reconcileThreadAnchor keeps a page's /thread lifecycle in step with its
// live flag from every write path (REST handlers AND agent-tool store
// calls): deactivation or delete drops the public thread, while
// reactivation get-or-creates it (restore-over-remint revives the row,
// its comments and its canonical slug). The hook signature carries no
// direction, so the flag is re-read — a dropped thread on a failed probe
// is the safe direction since mint can always re-run later.
func (s *Service) reconcileThreadAnchor(ctx context.Context, pageID pgtype.UUID) {
	if s.threadAnchorMinter == nil && s.threadAnchorDeleter == nil {
		return
	}
	active, err := s.store.PageActiveState(ctx, pageID)
	if err == nil && active {
		s.mintAnchorForApprovedPage(ctx, pgtype.UUID{}, pageID)
		return
	}
	if err != nil {
		slog.WarnContext(ctx, "wiki: page active-state probe failed, dropping thread anchor",
			"page_id", pageID.String(), "error", err)
	}
	s.deleteThreadAnchor(ctx, pageID)
}

// mintThreadAnchor best-effort mints the /thread anchor for a wiki page.
// Never fails the caller on a mint error.
func (s *Service) mintThreadAnchor(ctx context.Context, userID, pageID pgtype.UUID) {
	if s.threadAnchorMinter == nil || !pageID.Valid {
		return
	}
	if err := s.threadAnchorMinter(ctx, userID, "wiki_page", pageID.String()); err != nil {
		slog.WarnContext(ctx, "wiki: thread anchor mint failed", "page_id", pageID.String(), "error", err)
	}
}

// mintAnchorForApprovedPage mints the anchor on approval — authored by
// the page creator when known (created_by), falling back to the actor.
func (s *Service) mintAnchorForApprovedPage(ctx context.Context, actorID, pageID pgtype.UUID) {
	if !pageID.Valid {
		return
	}
	author := actorID
	if creator, err := s.store.GetPageCreator(ctx, pageID); err == nil && creator.Valid {
		author = creator
	}
	s.mintThreadAnchor(ctx, author, pageID)
}

// deleteThreadAnchor best-effort drops the page's backing thread — called
// after a page delete so /thread/{slug} disappears with the page.
func (s *Service) deleteThreadAnchor(ctx context.Context, pageID pgtype.UUID) {
	if s.threadAnchorDeleter == nil || !pageID.Valid {
		return
	}
	if err := s.threadAnchorDeleter(ctx, "wiki_page", pageID.String()); err != nil {
		slog.WarnContext(ctx, "wiki: thread anchor delete failed", "page_id", pageID.String(), "error", err)
	}
}

// FxRateProvider is the narrow slice of *fx.Service the wiki read path
// needs — injected via SetFxRateProvider so a missing FX subsystem
// degrades to local-currency-only display.
type FxRateProvider interface {
	BaseRate(ctx context.Context, quote string) (rate float64, base string, fetchedAt time.Time, stale bool, err error)
}

// SetFxRateProvider injects the FX rate source for currency equivalent
// display. Nil disables equivalents — fields render local-only.
func (s *Service) SetFxRateProvider(p FxRateProvider) { s.fxRates = p }

// CurrencyFxDTO carries the host space's local→base display rate so
// money fields can render "(base)" equivalents. Nil when FX is disabled,
// the currency didn't resolve, or the matrix lacks coverage.
type CurrencyFxDTO struct {
	Base      string  `json:"base"`       // fx.default_base_currency (e.g. "USD")
	Rate      float64 `json:"rate"`       // local units per 1 base unit
	FetchedAt string  `json:"fetched_at"` // RFC3339
	Stale     bool    `json:"stale"`
}

// currencyFx builds the page/entity FX context for a resolved local code.
// Nil on any failure — display degrades to local-only, never errors.
func (s *Service) currencyFx(ctx context.Context, localCode string) *CurrencyFxDTO {
	if s.fxRates == nil || localCode == "" {
		return nil
	}

	rate, base, fetchedAt, stale, err := s.fxRates.BaseRate(ctx, localCode)
	if err != nil {
		return nil
	}

	return &CurrencyFxDTO{
		Base:      base,
		Rate:      rate,
		FetchedAt: fetchedAt.UTC().Format(time.RFC3339),
		Stale:     stale,
	}
}

// mediaURLResolver is the subset of media.Service used to resolve a space's
// logo_media_id to an imgproxy-signed URL — same shape the spaces package
// consumes; nil leaves logo_url empty (§80 Reader UX).
type mediaURLResolver interface {
	GetMedia(ctx context.Context, mediaID pgtype.UUID) (gen.Medium, error)
	GetMediaURL(m *gen.Medium, opts media.ImageProxyOpts) string
}

// NewService creates a wiki service.
func NewService(store *Store, settings *config.Settings) *Service {
	s := &Service{store: store, settings: settings}
	// Site search must stay in step even when the optional RAG indexer is
	// disabled, so the store lifecycle hook is registered unconditionally.
	// SetRAGIndexer only controls the embedding half of onPageLifecycle.
	if store != nil {
		store.SetPageLifecycleHook(s.onPageLifecycle)
	}
	return s
}

// SetFeatureChecker injects the feature flag checker so Enabled can read the
// feature_flags table (the single source of truth for feature reachability)
// instead of system_settings. Falls back to system_settings when nil.
func (s *Service) SetFeatureChecker(c FeatureChecker) { s.checker = c }

// SetValkey injects the Valkey client used for the jc:wiki_edit_lock lock
// (B6: soft edit lock preventing concurrent wiki edits, §80 / valkey-keys-catalog).
func (s *Service) SetValkey(vk valkeycompat.Cmdable) { s.vk = vk }

// SetDispatcher injects the AI Gateway dispatcher for draft generation.
func (s *Service) SetDispatcher(d AIDispatcher) { s.dispatcher = d }

// DraftComposer is the high-quality composition surface for wiki generation
// (spec 2026-12-23-unified-composition-architecture.md). Wired in server.go
// over the promoter composition engine; nil preserves the legacy raw-dispatch
// path so tests and stripped deployments stay constructible.
type DraftComposer interface {
	ComposeWikiPage(ctx context.Context, in ComposeInput) (ComposeResult, error)
}

// ComposeInput carries everything composition needs for one wiki page:
// the title, the destination-space context that shapes geo-aware research,
// and the caller's editorial direction.
type ComposeInput struct {
	Title     string
	SpaceName string
	Category  string
	Direction string
	UserID    pgtype.UUID
}

// ComposeResult is the composed article: markdown body (with §45
// embedded blocks) plus provenance for the revision summary.
type ComposeResult struct {
	BodyMarkdown string
	Model        string
	Passages     int
}

// SetDraftComposer injects the composition engine. When set, GenerateDraft
// composes with grounded research, an article-specific outline, validated
// links, and the FAQ/imagery contract instead of the legacy one-shot prompt.
func (s *Service) SetDraftComposer(c DraftComposer) { s.composer = c }

// SetCustomFields injects the custom-fields read store used for submit-time
// ops validation (field existence, can_edit) and the entity fields schema
// read (§80 Community Field Ops). Implemented by *customfields.Service.
// When the collaborator also satisfies fieldGroupProvisioner (the real
// service does) it is retained for category group auto-provisioning.
func (s *Service) SetCustomFields(cfs fieldReadStore) {
	s.fields = cfs
	s.fieldProvisioner, _ = cfs.(fieldGroupProvisioner)
}

// SetEntityResolver injects the JCE item_ref resolver registry used by
// SuggestFields to verify the target entity exists and to find its host wiki
// page via the resolved item's geo_space_id metadata. Satisfied by
// *resolver.Registry (wired in server.go).
func (s *Service) SetEntityResolver(r entityResolver) { s.entityResolver = r }

// SetJCECacheBuster injects the comparison cache buster invoked after an ops
// revision is approved — either directly (when no Asynq enqueuer is wired) or
// from the wiki:fields_propagate task via PropagateFields. Implemented by
// *comparison.Service.
func (s *Service) SetJCECacheBuster(b jceCacheBuster) { s.jceBuster = b }

// SetEnqueuer injects the Asynq task enqueuer used to fire-and-forget
// wiki:fields_propagate after an ops revision is approved (Rule 8).
func (s *Service) SetEnqueuer(e TaskEnqueuer) { s.enqueuer = e }

// SetPermissionChecker injects the RBAC resolver used for the per-op grant
// map in SubmitFieldOps (wiki.fields.edit/propose/manage, §10). Shares the
// permissionChecker shape the wiki Handlers already use.
func (s *Service) SetPermissionChecker(pc permissionChecker) { s.perms = pc }

// SetMediaResolver injects the media service used to resolve destination
// logo_media_id values into imgproxy URLs (§80 Reader UX). Optional —
// logo_url stays empty when unwired.
func (s *Service) SetMediaResolver(m mediaURLResolver) { s.media = m }

// destinationMediaIDs collects the distinct valid media ids (logo + header)
// across a page of destination rows — the input to one ListMediaByIDs batch.
// Pure function so the dedupe/skip-invalid contract is unit-testable (§80
// Hub UX).
func destinationMediaIDs(dests []WikiDestination) []pgtype.UUID {
	seen := make(map[pgtype.UUID]struct{}, len(dests)*2)
	ids := make([]pgtype.UUID, 0, len(dests)*2)

	for _, d := range dests {
		for _, mid := range []pgtype.UUID{d.LogoMediaID, d.HeaderMediaID} {
			if !mid.Valid {
				continue
			}

			if _, dup := seen[mid]; dup {
				continue
			}

			seen[mid] = struct{}{}
			ids = append(ids, mid)
		}
	}

	return ids
}

// destinationMediaBatch fetches every media row a page of destinations
// references in ONE query — the directoryChildImages pattern; nil map on any
// failure (card art is best-effort, never a request error).
func (s *Service) destinationMediaBatch(ctx context.Context, dests []WikiDestination) map[pgtype.UUID]*gen.Medium {
	if s.media == nil {
		return nil
	}

	ids := destinationMediaIDs(dests)
	if len(ids) == 0 {
		return nil
	}

	rows, err := s.store.ListMediaByIDs(ctx, ids)
	if err != nil {
		slog.Warn("wiki: destinations media batch failed", "error", err)
		return nil
	}

	byID := make(map[pgtype.UUID]*gen.Medium, len(rows))
	for i := range rows {
		byID[rows[i].ID] = &rows[i]
	}

	return byID
}

// Enabled checks whether the wiki feature is enabled for the given platform.
// Delegates to the features.Checker (feature_flags table) when available,
// falling back to system_settings for backward compatibility.
func (s *Service) Enabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "wiki.enabled")
	}

	if s.settings == nil {
		return false
	}

	return s.settings.GetBoolOr(ctx, "wiki.enabled", false)
}

// CommunityEditsAllowed checks if community edits are allowed (vs mod-only).
// BUG-003: fail closed when settings is nil — community edits disabled by
// default to avoid a fail-open bypass if settings injection fails.
func (s *Service) CommunityEditsAllowed(ctx context.Context) bool {
	if s.settings == nil {
		slog.Warn("wiki: settings service is nil, community_edits defaulting to false (fail-closed)")
		return false
	}

	return s.settings.GetBoolOr(ctx, "wiki.community_edits", true)
}

// MinReputationToEdit returns the reputation threshold for wiki edits.
func (s *Service) MinReputationToEdit(ctx context.Context) int {
	if s.settings == nil {
		return 100
	}

	return s.settings.GetIntOr(ctx, "wiki.min_reputation_to_edit", 100)
}

// GetDestinationRegions returns the public continent-style region filters
// available for the destination directory. The stored Americas macro-region
// is split by subregion into North/South America; the Global source-dataset
// artifact is never exposed.
func (s *Service) GetDestinationRegions(ctx context.Context) ([]string, error) {
	facets, err := s.store.ListWikiDestinationRegionFacets(ctx)
	if err != nil {
		return nil, fmt.Errorf("wiki: destination regions: %w", err)
	}

	return destinationRegionOptions(facets), nil
}

// GetWikiDestinations returns active destination spaces (country/state/city)
// with their active wiki page count. A non-empty level filters to that level; a
// non-empty parentSlug filters to direct children of that space; a non-empty
// region filters country-level spaces by spaces.region; the public
// North/South America aliases compile to Americas plus subregion predicates.
// hasWiki, when true, only returns spaces with at least one active wiki page.
// §80 Reader UX adds: sort ('name'|'page_count'), pagination when paginate
// is true (limit 0 → the wiki.destinations_page_limit setting; capped at
// 100), the pre-pagination total, and logo/description card fields (logo
// resolved via the media service).
func (s *Service) GetWikiDestinations(ctx context.Context, level, parentSlug, region, search, within string, hasWiki, hasContent bool, sort string, page, limit int32, paginate bool) ([]WikiDestinationDTO, int64, int32, error) {
	switch sort {
	case "", "name":
		sort = "name"
	case "page_count":
	default:
		return nil, 0, 0, fmt.Errorf("%w: unknown destinations sort %q", ErrInvalidInput, sort)
	}

	if paginate && limit == 0 {
		// The caller asked for a page but not a size — use the configured
		// page size (§80 Reader UX; wiki.destinations_page_limit).
		if s.settings != nil {
			limit = clampInt32Setting(s.settings.GetIntOr(ctx, "wiki.destinations_page_limit", 24), 1, 100)
		} else {
			limit = 24
		}
	}

	if limit < 0 {
		limit = 0
	}

	if limit > 100 {
		limit = 100
	}

	if page < 1 {
		page = 1
	}

	var offset int32
	if limit > 0 {
		offset = (page - 1) * limit
	}

	storageRegion, subregions := destinationRegionPredicate(region)

	dests, err := s.store.ListWikiDestinations(ctx, level, parentSlug, storageRegion, subregions, search, within, hasWiki, hasContent, sort, limit, offset)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("wiki: get destinations: %w", err)
	}

	total, err := s.store.CountWikiDestinations(ctx, level, parentSlug, storageRegion, subregions, search, within, hasWiki, hasContent)
	if err != nil {
		return nil, 0, 0, err
	}

	dtos := make([]WikiDestinationDTO, 0, len(dests))

	// Card art resolves only on paginated responses (the landing/directory
	// grids) — unpaginated callers (sidebar "popular places", autocomplete)
	// don't render it. One batch query serves the whole page; the URL
	// signing itself is in-memory.
	var mediaByID map[pgtype.UUID]*gen.Medium
	if paginate {
		mediaByID = s.destinationMediaBatch(ctx, dests)
	}

	signArt := func(id pgtype.UUID, opts media.ImageProxyOpts) string {
		m := mediaByID[id]
		if m == nil || s.media == nil {
			return ""
		}

		return s.media.GetMediaURL(m, opts)
	}

	for _, d := range dests {
		dto := WikiDestinationDTO{
			SpaceID:   d.SpaceID.String(),
			Slug:      d.Slug,
			Name:      d.Name,
			Level:     d.Level,
			PageCount: d.PageCount,
		}

		if paginate {
			dto.LogoURL = signArt(d.LogoMediaID, media.ImageProxyOpts{Width: 128, Height: 128, Format: "webp"})
			dto.HeaderURL = signArt(d.HeaderMediaID, media.ImageProxyOpts{Width: 640, Height: 360, Format: "webp"})
		}

		if d.GeoCode != nil {
			dto.GeoCode = *d.GeoCode
		}

		if d.Region != nil {
			dto.Region = *d.Region
		}

		if d.Description != nil {
			dto.Description = *d.Description
		}

		dtos = append(dtos, dto)
	}

	return dtos, total, limit, nil
}

// parseFeaturedSlugs decodes the wiki.featured_destination_slugs setting —
// a json array of space slugs in curated display order. Lenient in the
// wiki.guide_category_map class: whitespace trims, non-string entries drop
// individually, wholly malformed input yields no curation (never an error).
func parseFeaturedSlugs(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}

	var entries []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		slog.Warn("wiki.featured_destination_slugs is not valid JSON — ignoring curation", "error", err)
		return nil
	}

	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		var slug string
		if err := json.Unmarshal(entry, &slug); err != nil {
			continue
		}

		if slug = strings.ToLower(strings.TrimSpace(slug)); slug != "" {
			out = append(out, slug)
		}
	}

	return out
}

// mergeFeaturedOrder applies the carousel ordering contract: curated slugs
// first in setting order (missing/renamed spaces skip silently), then fill
// from the prose-bearing remainder of the candidate pool, capped exactly
// at limit. When rng is
// non-nil the fill is a random sample of the remainder (§80 featured
// randomization amendment — the carousel varies across loads); nil keeps
// the pool's page_count ordering, which only the tests exercise. Curated
// pinning is never shuffled.
func mergeFeaturedOrder(curated []string, pool []WikiDestination, limit int, rng *rand.Rand) []WikiDestination {
	bySlug := make(map[string]WikiDestination, len(pool))
	for _, d := range pool {
		bySlug[d.Slug] = d
	}

	out := make([]WikiDestination, 0, min(limit, len(pool)))
	picked := make(map[string]bool, len(curated))

	for _, slug := range curated {
		if len(out) >= limit {
			return out
		}

		d, ok := bySlug[slug]
		if !ok || picked[slug] {
			continue
		}

		picked[slug] = true
		out = append(out, d)
	}

	remainder := make([]WikiDestination, 0, len(pool))
	for _, d := range pool {
		// The fill never samples prose-empty destinations — a randomized
		// carousel slot that opens on zero guides is a dead card. Curated
		// pins are exempt: they are explicit admin intent (and the guest
		// has_content filter already hides prose-empty pins upstream).
		if !picked[d.Slug] && d.PageCount > 0 {
			remainder = append(remainder, d)
		}
	}

	if rng != nil {
		rng.Shuffle(len(remainder), func(i, j int) {
			remainder[i], remainder[j] = remainder[j], remainder[i]
		})
	}

	for _, d := range remainder {
		if len(out) >= limit {
			return out
		}

		out = append(out, d)
	}

	return out
}

// GetFeaturedDestinations returns the curated carousel payload for the §80
// Hub UX directory: wiki.featured_destination_slugs order first, then a
// randomized fill sampled from the top wiki.featured_pool_size destinations
// by page count, up to limit (default 6, cap 12). Card media batch-resolves
// exactly like the paginated directory — one query per response. hasContent
// applies the guest prose filter.
func (s *Service) GetFeaturedDestinations(ctx context.Context, hasContent bool, limit int32) ([]WikiDestinationDTO, error) {
	if limit <= 0 {
		limit = 6
	}

	if limit > 12 {
		limit = 12
	}

	var curated []string
	if s.settings != nil {
		curated = parseFeaturedSlugs(s.settings.GetStringOr(ctx, "wiki.featured_destination_slugs", ""))
	}

	// Cap the curation input — a paste of hundreds of slugs must not blow
	// the pool fetch width; 24 curated slots is generous for a carousel.
	if len(curated) > 24 {
		curated = curated[:24]
	}

	// The pool must cover the curated ids even when they rank low on
	// page_count, so fetch past the display limit; the randomization
	// amendment widens it further to wiki.featured_pool_size so the fill
	// samples the top end of the catalog rather than a fixed ordering.
	poolSize := limit + int32(len(curated)) // #nosec G115 — both bounded above
	if s.settings != nil {
		if width := clampInt32Setting(s.settings.GetIntOr(ctx, "wiki.featured_pool_size", 24), 1, 500); width > poolSize {
			poolSize = width
		}
	}

	pool, err := s.store.ListFeaturedDestinationCandidates(ctx, hasContent, poolSize)
	if err != nil {
		return nil, fmt.Errorf("wiki: featured destinations: %w", err)
	}

	// Union the curated pins the pool cutoff starved: the pool is top-N by
	// page_count, so a pin ranking below it never enters the merge input
	// and the curation silently drops — pinning must be guaranteed.
	if len(curated) > 0 {
		inPool := make(map[string]bool, len(pool))
		for _, d := range pool {
			inPool[d.Slug] = true
		}

		missing := make([]string, 0, len(curated))
		for _, slug := range curated {
			if !inPool[slug] {
				missing = append(missing, slug)
			}
		}

		if len(missing) > 0 {
			extra, err := s.store.ListFeaturedDestinationsBySlugs(ctx, hasContent, missing)
			if err != nil {
				return nil, fmt.Errorf("wiki: featured destinations backfill: %w", err)
			}

			pool = append(pool, extra...)
		}
	}

	merged := mergeFeaturedOrder(curated, pool, int(limit), rand.New(rand.NewSource(time.Now().UnixNano())))

	mediaByID := s.destinationMediaBatch(ctx, merged)
	signArt := func(id pgtype.UUID, opts media.ImageProxyOpts) string {
		m := mediaByID[id]
		if m == nil || s.media == nil {
			return ""
		}

		return s.media.GetMediaURL(m, opts)
	}

	dtos := make([]WikiDestinationDTO, 0, len(merged))
	for _, d := range merged {
		dto := WikiDestinationDTO{
			SpaceID:   d.SpaceID.String(),
			Slug:      d.Slug,
			Name:      d.Name,
			Level:     d.Level,
			PageCount: d.PageCount,
			LogoURL:   signArt(d.LogoMediaID, media.ImageProxyOpts{Width: 128, Height: 128, Format: "webp"}),
			HeaderURL: signArt(d.HeaderMediaID, media.ImageProxyOpts{Width: 640, Height: 360, Format: "webp"}),
		}

		if d.GeoCode != nil {
			dto.GeoCode = *d.GeoCode
		}

		if d.Region != nil {
			dto.Region = *d.Region
		}

		if d.Description != nil {
			dto.Description = *d.Description
		}

		dtos = append(dtos, dto)
	}

	return dtos, nil
}

// SubmitPageFeedback records the member's helpful-vote on a wiki page —
// creating, switching, or retracting (vote "") the vote. Guests get a
// friendly prompt instead of an error so the frontend can hint login
// (§80 Reader UX). Resolves the page by space+page slug — pgx.ErrNoRows
// for a missing page (lazy pages carry no row), ErrSpaceNotFound for a
// bad space. Returns the post-write aggregate counts.
func (s *Service) SubmitPageFeedback(ctx context.Context, userID pgtype.UUID, spaceSlug, pageSlug, vote string) (*WikiHelpfulDTO, error) {
	if !userID.Valid {
		return nil, fmt.Errorf("%w: sign in to rate this page", ErrInvalidInput)
	}

	if _, _, err := s.store.GetSpaceBySlug(ctx, spaceSlug); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrSpaceNotFound
		}

		return nil, fmt.Errorf("wiki: feedback: resolve space: %w", err)
	}

	page, err := s.store.GetWikiPageBySlug(ctx, spaceSlug, pageSlug)
	if err != nil {
		return nil, err
	}

	pageID := page.ID

	// Re-posting the current vote retracts it (same toggle as docs
	// feedback); a different vote switches in place; "" clears.
	current, _ := s.store.GetPageViewerVote(ctx, pageID, userID)

	switch {
	case vote == "" || (vote == current && vote != ""):
		if err := s.store.DeletePageFeedback(ctx, pageID, userID); err != nil {
			return nil, err
		}
	case vote == "up" || vote == "down":
		if err := s.store.UpsertPageFeedback(ctx, pageID, userID, vote); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("%w: vote must be 'up' or 'down'", ErrInvalidInput)
	}

	counts, err := s.store.GetPageFeedbackCounts(ctx, pageID, userID)
	if err != nil {
		return nil, err
	}

	dto := &WikiHelpfulDTO{Up: counts.Up, Down: counts.Down}
	if counts.MyVote != "" {
		dto.MyVote = &counts.MyVote
	}

	return dto, nil
}

// pageFeedbackDTO aggregates a page's helpful votes for one viewer — a
// best-effort read (nil on error or for lazy pages) so page GETs never fail
// on the feedback table (§80 Reader UX).
func (s *Service) pageFeedbackDTO(ctx context.Context, pageID, viewerID pgtype.UUID) *WikiHelpfulDTO {
	counts, err := s.store.GetPageFeedbackCounts(ctx, pageID, viewerID)
	if err != nil {
		return nil
	}

	dto := &WikiHelpfulDTO{Up: counts.Up, Down: counts.Down}
	if counts.MyVote != "" {
		dto.MyVote = &counts.MyVote
	}

	return dto
}

// IsUniversitySpace reports whether the slug resolves to a university space
// (spaces.level = 'university' — education-typed row, §05 amendment). Unknown
// slugs return false.
func (s *Service) IsUniversitySpace(ctx context.Context, spaceSlug string) (bool, error) {
	return s.store.IsUniversitySpaceBySlug(ctx, spaceSlug)
}

// GetWikiIndex returns all active wiki pages for a destination space (by space slug).
// WikiIndexDTO is the space-level index payload — the page list plus the
// space's ancestor chain (§80 Hierarchical UX: the index page renders the
// same breadcrumb as its pages).
type WikiIndexDTO struct {
	Pages        []WikiPageDTO     `json:"pages"`
	Ancestors    []WikiSpaceRefDTO `json:"ancestors,omitempty"`
	AncestorsAlt []WikiSpaceRefDTO `json:"ancestors_alt,omitempty"`
	// Indexable is false when the space has no wiki page with approved
	// prose — an all-stub index is thin content and should be noindexed
	// (matches the sitemap-wiki inclusion rule).
	Indexable bool `json:"indexable"`
	// §80 attractions — the space's `kind` select value (e.g. "waterfall")
	// for the index hero chip; empty for spaces without the field.
	Kind string `json:"kind,omitempty"`
	// Entity-bound wiki children grouped by type slug (JCE ↔ wiki mapping):
	// a country's visa routes/banks/embassies, a university's courses.
	EntityChildren map[string][]EntityChild `json:"entity_children,omitempty"`
}

// RefreshablePage is the per-page enumeration row the space-refresh batch
// path (spec 2026-12-23 amendment 2) enqueues work for.
type RefreshablePage struct {
	Slug     string
	Category string
	IsLocked bool
}

// ListRefreshablePages enumerates active pages in a space for the batch
// refresh path. Active-only by query construction; locked pages are
// reported so the caller can count and skip them honestly. Returns
// ErrSpaceNotFound for unknown slugs.
func (s *Service) ListRefreshablePages(ctx context.Context, spaceSlug string) ([]RefreshablePage, error) {
	if _, _, err := s.store.GetSpaceBySlug(ctx, spaceSlug); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrSpaceNotFound
		}

		return nil, fmt.Errorf("wiki: list refreshable: resolve space: %w", err)
	}

	pages, err := s.store.ListWikiPagesBySpace(ctx, spaceSlug)
	if err != nil {
		return nil, fmt.Errorf("wiki: list refreshable: %w", err)
	}

	out := make([]RefreshablePage, 0, len(pages))
	for _, p := range pages {
		out = append(out, RefreshablePage{Slug: p.Slug, Category: p.Category, IsLocked: p.IsLocked})
	}

	return out, nil
}

func (s *Service) GetWikiIndex(ctx context.Context, spaceSlug string) (*WikiIndexDTO, error) {
	spaceID, _, err := s.store.GetSpaceBySlug(ctx, spaceSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrSpaceNotFound
		}

		return nil, fmt.Errorf("wiki: index: resolve space: %w", err)
	}

	pages, err := s.store.ListWikiPagesBySpace(ctx, spaceSlug)
	if err != nil {
		return nil, fmt.Errorf("wiki: index: %w", err)
	}

	// §80 Wiki Types: a space with an empty index and a seed_stubs wiki type
	// hasn't been seeded yet (e.g. created after wiki.enabled activation) —
	// enqueue the idempotent seed task rather than leaving the index empty.
	if len(pages) == 0 {
		if seed, serr := s.store.SpaceSeedStubs(ctx, spaceID); serr == nil && seed {
			s.enqueueStubSeed(ctx, spaceID)
		}
	}

	minWords := s.wikiMinWords(ctx)
	states, serr := s.store.PageIndexStates(ctx, spaceID, minWords)
	indexable := serr == nil && anyIndexable(states)
	if serr != nil {
		// States query failed — per-item flags stay unset (frontend
		// follows those links) and the index flag falls back to the
		// single aggregate check so a transient error can't noindex a
		// healthy index.
		slog.Warn("wiki: index page states failed", "space_id", spaceID.String(), "error", serr)
		indexable = s.store.HasApprovedPage(ctx, spaceID, minWords)
	}

	dtos := make([]WikiPageDTO, 0, len(pages))
	for _, p := range pages {
		d := pageToDTO(p)
		if serr == nil {
			v := states[d.Slug]
			d.Indexable = &v
		}
		dtos = append(dtos, d)
	}

	out := &WikiIndexDTO{Pages: dtos, Indexable: indexable}
	if spaceTypeID, _, _, terr := s.store.GetSpaceTypeRef(ctx, spaceID); terr == nil {
		out.Ancestors, out.AncestorsAlt = s.getAncestors(ctx, spaceID, spaceTypeID)
		out.EntityChildren = s.entityChildren(ctx, spaceID, spaceTypeID)
	}

	out.Kind = s.spaceKindValue(ctx, spaceID)

	return out, nil
}

// anyIndexable reports whether at least one page's indexable flag is true —
// the space-level indexable contract derived from PageIndexStates.
func anyIndexable(states map[string]bool) bool {
	for _, v := range states {
		if v {
			return true
		}
	}
	return false
}

// spaceKindValue reads the `kind` select field for one space — the hero
// chip on attraction wiki indexes (§80). Best-effort: "" when the field
// reader is unwired, errors, or no kind is set.
func (s *Service) spaceKindValue(ctx context.Context, spaceID pgtype.UUID) string {
	if s.fields == nil {
		return ""
	}

	vals, err := s.fields.ListFieldValuesWithDefsForEntities(ctx, "space", []pgtype.UUID{spaceID})
	if err != nil {
		return ""
	}

	for _, v := range vals {
		if v.FieldKey == "kind" {
			return selectValueJSON(v.ValueJson)
		}
	}

	return ""
}

// enqueueStubSeed fire-and-forget enqueues wiki:seed_stub_pages for one
// space (Rule 8). The task is idempotent, and asynq.Unique dedupes by
// type+payload for an hour so repeated anonymous views of an unseeded
// country index can't flood the queue.
func (s *Service) enqueueStubSeed(ctx context.Context, spaceID pgtype.UUID) {
	if s.enqueuer == nil || !spaceID.Valid {
		return
	}

	payload, err := json.Marshal(map[string]string{"space_id": spaceID.String()})
	if err != nil {
		return
	}

	if err := s.enqueuer.Enqueue(TaskSeedStubPages, payload, asynq.Unique(time.Hour)); err != nil &&
		!errors.Is(err, asynq.ErrDuplicateTask) {
		slog.Warn("wiki: lazy seed_stub_pages enqueue failed", "space_id", spaceID.String(), "error", err)
	}
}

// GetWikiIndexByDestSpaceID returns all active wiki pages for a destination space by its ID.
// Used by the ?dest= geo-aware query parameter.
func (s *Service) GetWikiIndexByDestSpaceID(ctx context.Context, spaceID pgtype.UUID) (*WikiIndexDTO, error) {
	if _, _, err := s.store.GetSpaceByID(ctx, spaceID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrSpaceNotFound
		}

		return nil, fmt.Errorf("wiki: index by dest: resolve space: %w", err)
	}

	pages, err := s.store.ListWikiPagesBySpaceID(ctx, spaceID)
	if err != nil {
		return nil, fmt.Errorf("wiki: index by dest: %w", err)
	}

	minWords := s.wikiMinWords(ctx)
	states, serr := s.store.PageIndexStates(ctx, spaceID, minWords)
	indexable := serr == nil && anyIndexable(states)
	if serr != nil {
		slog.Warn("wiki: index page states failed", "space_id", spaceID.String(), "error", serr)
		indexable = s.store.HasApprovedPage(ctx, spaceID, minWords)
	}

	dtos := make([]WikiPageDTO, 0, len(pages))
	for _, p := range pages {
		d := pageToDTO(p)
		if serr == nil {
			v := states[d.Slug]
			d.Indexable = &v
		}
		dtos = append(dtos, d)
	}

	out := &WikiIndexDTO{Pages: dtos, Indexable: indexable}
	if spaceTypeID, _, _, terr := s.store.GetSpaceTypeRef(ctx, spaceID); terr == nil {
		out.Ancestors, out.AncestorsAlt = s.getAncestors(ctx, spaceID, spaceTypeID)
		out.EntityChildren = s.entityChildren(ctx, spaceID, spaceTypeID)
	}

	out.Kind = s.spaceKindValue(ctx, spaceID)

	return out, nil
}

// GetWikiPage returns a single wiki page with its current approved
// revision. When the space's wiki type binds a field group to the page's
// category (§80 Wiki Types & Field-Group Pages), the response carries the
// group's schema + this space's stored values in fields — the shared
// structured block every entity of the type renders at the same slug.
// userID drives field-level can_view/can_edit (invalid UUID = anonymous,
// fail-closed per §06).
func (s *Service) GetWikiPage(ctx context.Context, userID pgtype.UUID, spaceSlug, pageSlug string) (WikiPageDetailDTO, error) {
	spaceID, spaceName, err := s.store.GetSpaceBySlug(ctx, spaceSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return WikiPageDetailDTO{}, ErrSpaceNotFound
		}

		return WikiPageDetailDTO{}, fmt.Errorf("wiki: get page: resolve space: %w", err)
	}

	// §58 — host space's country currency, resolved once for every page
	// variant (materialized, lazy template, lazy category). Failures are
	// best-effort: a missing country leaves currency fields code-less.
	spaceCurrency, cerr := s.store.ResolveSpaceCurrencyCode(ctx, spaceID)
	if cerr != nil {
		slog.Warn("wiki: space currency resolve failed", "space_id", spaceID.String(), "error", cerr)
	}

	page, err := s.store.GetWikiPageBySlug(ctx, spaceSlug, pageSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// §80 lazy template pages: a slug matching the space type's
			// (category-scoped) page templates renders without a
			// wiki_pages row — the page materializes on the first
			// prose/ops submission. A row that exists but is inactive or
			// soft-deleted means the page was removed (410) — existence
			// check first so the lazy path can't resurrect a
			// deactivated/vandalized page.
			exists, xerr := s.store.WikiPageRowExists(ctx, spaceSlug, pageSlug)
			if xerr != nil {
				return WikiPageDetailDTO{}, fmt.Errorf("wiki: get page: existence check: %w", xerr)
			}

			if exists {
				return WikiPageDetailDTO{}, ErrPageDeleted
			}

			lazy, lerr := s.getLazyPage(ctx, userID, spaceID, spaceSlug, spaceName, pageSlug)
			if lerr == nil {
				lazy.SpaceCurrencyCode = spaceCurrency
				lazy.SpaceCurrencyFx = s.currencyFx(ctx, spaceCurrency)
			}

			return lazy, lerr
		}

		return WikiPageDetailDTO{}, fmt.Errorf("wiki: get page: %w", err)
	}

	dto := WikiPageDetailDTO{
		WikiPageDTO:       pageToDTO(page),
		SpaceSlug:         page.SpaceSlug,
		SpaceName:         page.SpaceName,
		SpaceCurrencyCode: spaceCurrency,
		SpaceCurrencyFx:   s.currencyFx(ctx, spaceCurrency),
	}

	// Fetch the current approved revision.
	rev, err := s.store.GetApprovedRevision(ctx, page.ID)
	if err == nil {
		dto.CurrentContent = json.RawMessage(rev.Content)
		// §43 word floor — approved prose must still meet min-words so
		// near-empty approved pages don't index.
		dto.Indexable = len(strings.Fields(wikiText(rev.Content))) >= s.wikiMinWords(ctx)
		if rev.Summary != nil {
			dto.RevisionSummary = *rev.Summary
		}

		if rev.SubmittedByName != nil {
			dto.SubmittedBy = *rev.SubmittedByName
		}

		if rev.SubmittedByAvatarURL != nil {
			dto.SubmittedByAvatarURL = *rev.SubmittedByAvatarURL
		}

		if rev.SubmittedByVerified != nil {
			dto.SubmittedByVerified = *rev.SubmittedByVerified
		}

		if rev.SubmittedByVerificationType != nil {
			dto.SubmittedByVerificationType = *rev.SubmittedByVerificationType
		}
	}
	// If no approved revision exists, current_content is nil — the page
	// is a stub waiting for its first approved content.

	// §80 Reader UX — helpful-vote counts ride on every materialized page
	// read; lazy pages have no row to vote on so Helpful stays nil.
	dto.Helpful = s.pageFeedbackDTO(ctx, page.ID, userID)

	// §80 Wiki Types: resolve the page's category template and attach the
	// bound field group's schema+values. Failures degrade to a prose-only
	// page — a missing template or group never blocks the page itself. The
	// category resolves by the page's stored category token (page templates
	// give sibling pages their own slugs under one category), falling back
	// to the slug for pages whose token predates the template columns.
	cat, cerr := s.store.GetCategoryForSpace(ctx, spaceID, page.Category)
	if cerr != nil && page.Category != pageSlug {
		cat, cerr = s.store.GetCategoryForSpace(ctx, spaceID, pageSlug)
	}

	var catPtr *WikiCategory

	var templates []WikiPageTemplate

	var pageTmpl *WikiPageTemplate

	if cerr == nil {
		catPtr = &cat
		dto.CategoryLabel = bareNameTokenLabel(cat.Label)

		// {name} tokens: a stub page stores the raw or bare label as its
		// title — display the host-scoped expansion, matching lazy pages.
		expanded := substituteTemplateLabel(cat.Label, spaceName)
		bare := strings.TrimSpace(strings.ReplaceAll(cat.Label, "{name}", ""))
		if dto.Title == cat.Label || dto.Title == bare {
			dto.Title = expanded
		} else {
			dto.Title = substituteTemplateLabel(dto.Title, spaceName)
		}

		// §80 lazy template pages: the category's declared template pages —
		// the discovery links for pages that render without a wiki_pages row.
		if tmpls, terr := s.store.ListPageTemplates(ctx, cat.ID); terr == nil {
			templates = tmpls
			dto.PageTemplates = pageTemplateItems(tmpls, page.SpaceName)
		}

		// §80 Wiki Topic Pages: resolve the page's bound template once —
		// its parent drives sibling scope and the ancestor chain. A
		// template deleted since binding leaves PageTemplateID dangling or
		// NULL'd; either way the page keeps the category stub alone.
		if page.PageTemplateID.Valid && page.Slug != cat.Slug {
			for i := range templates {
				if templates[i].ID == page.PageTemplateID {
					pageTmpl = &templates[i]
					break
				}
			}

			if pageTmpl == nil {
				if t, terr := s.store.GetPageTemplate(ctx, page.PageTemplateID); terr == nil {
					pageTmpl = &t
				}
			}
		}

		// Effective group: the page-level binding wins over the category's
		// (§80 — template-bound pages carry their own group).
		groupID := cat.FieldGroupID
		if page.FieldGroupID.Valid {
			groupID = page.FieldGroupID
		}

		if groupID.Valid {
			dto.FieldGroupID = groupID.String()

			if s.fields != nil {
				if g, gerr := s.fields.GetFieldGroup(ctx, groupID); gerr == nil {
					dto.FieldGroupSlug = g.Slug
				}
			}

			if grp, ferr := s.GetPageFields(ctx, userID, spaceID, groupID); ferr == nil && grp != nil {
				dto.Fields = grp
			} else if ferr != nil {
				slog.Warn("wiki: page fields load failed",
					"space_id", spaceID.String(), "group_id", groupID.String(), "error", ferr)
			}
		}

		// Rollup/directory: only on the category's own page (sibling
		// template pages render their bound group's items, not the
		// aggregate or child list). mode "pages" aggregates the
		// category's sub-pages in this space — no descendant lookup.
		if rcfg := parseRollupConfig(cat.Rollup); rcfg != nil && page.Slug == cat.Slug {
			if rcfg.Mode == rollupModePages {
				dto.Rollup = s.computePageRollup(ctx, userID, spaceID, page.SpaceSlug, page.SpaceName, rcfg, cat, templates)
			} else if spaceTypeID, _, _, terr := s.store.GetSpaceTypeRef(ctx, spaceID); terr == nil {
				if rcfg.Mode == rollupModeDirectory {
					dto.Directory = s.computeDirectory(ctx, spaceID, spaceTypeID, rcfg)
				} else {
					dto.Rollup = s.computeRollup(ctx, userID, spaceID, spaceTypeID, rcfg, cat.Category)
				}
			}
		}

		// §80 Wiki Topic Pages: a template page with children renders one
		// composite preview section per child — rows live in the child
		// group's cfv values, never duplicated on the parent. The
		// category stub page composes previews of the TOP-LEVEL
		// templates — the flattened topic tree's item tables surface
		// directly on the category page (§80 page rollup amendment).
		if pageTmpl != nil {
			s.attachCompositeSections(ctx, userID, spaceID, page.SpaceName, groupID, &dto, childTemplates(templates, pageTmpl.ID))
		} else if page.Slug == cat.Slug {
			s.attachCompositeSections(ctx, userID, spaceID, page.SpaceName, groupID, &dto, topLevelTemplates(templates))
		}
	}

	// §80 Wiki Topic Pages: the page-level ancestor chain (category stub →
	// template parents) — empty on the category stub page itself, where
	// the stub IS the current segment.
	if catPtr != nil && page.Slug != cat.Slug {
		dto.Parents = s.pageParents(ctx, catPtr, pageTmpl, page.SpaceName)
	}

	// §80 Hierarchical UX: ancestors (breadcrumb chain) + siblings
	// (Prev/Next) accompany every page read — both degrade to empty on
	// lookup failure rather than failing the page.
	if spaceTypeID, _, _, terr := s.store.GetSpaceTypeRef(ctx, spaceID); terr == nil {
		dto.Ancestors, dto.AncestorsAlt = s.getAncestors(ctx, spaceID, spaceTypeID)
	}

	var parentTemplateID pgtype.UUID
	if pageTmpl != nil {
		parentTemplateID = pageTmpl.ParentTemplateID
	}

	dto.Siblings = s.getSiblings(ctx, spaceID, page.SpaceName, catPtr, page.Category, page.Slug, parentTemplateID, templates)

	// The page's display label is "{Space Name} {Page Title}" by default
	// ("Argentina Cost of Living") — titles already carrying the space
	// name keep it. {name} expansion runs unconditionally here too so a
	// page whose category failed to resolve can't leak the raw token.
	dto.Title = pageDisplayTitle(spaceName, substituteTemplateLabel(dto.Title, spaceName))

	return dto, nil
}

// substituteTemplateLabel expands the `{name}` token in a page-template
// label ("Prices in {name}") with the space's display name. Labels
// without the token pass through unchanged.
func substituteTemplateLabel(label, spaceName string) string {
	return strings.ReplaceAll(label, "{name}", spaceName)
}

// pageDisplayTitle is the page's display label — "{Space Name} {Page
// Title}" by default. A title already carrying the space name at a word
// boundary ("United Kingdom Visa Routes" from a {name} expansion, or an
// editor's own naming) isn't doubled.
func pageDisplayTitle(spaceName, title string) string {
	t := strings.TrimSpace(title)
	if spaceName == "" || t == "" {
		return t
	}
	if strings.Contains(
		" "+strings.ToLower(t)+" ",
		" "+strings.ToLower(spaceName)+" ",
	) {
		return t
	}
	return spaceName + " " + t
}

// bareNameTokenLabel strips a "{name}" token out of a label — how a
// tokened category reads when it displays as a label rather than a title
// (chip, tab strip): "{name} Visa Routes" → "Visa Routes".
func bareNameTokenLabel(label string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(label, "{name}", "")), " ")
}

// getLazyTemplatePage renders a wiki page straight from the space type's
// page template when no wiki_pages row exists (§80: template pages are
// lazy — they materialize on the first prose/ops submission). The
// synthesized page carries the template's category token, bound field
// group, and ancestors/siblings like a materialized page; prose is empty
// and Lazy=true marks the unmaterialized state. Returns pgx.ErrNoRows
// when no template declares the slug (→ 404).
func (s *Service) getLazyTemplatePage(ctx context.Context, userID, spaceID pgtype.UUID, spaceSlug, spaceName, pageSlug string) (WikiPageDetailDTO, error) {
	tmpl, err := s.store.GetPageTemplateBySlug(ctx, spaceID, pageSlug)
	if err != nil {
		if errors.Is(err, ErrWikiPageTemplateNotFound) {
			return WikiPageDetailDTO{}, pgx.ErrNoRows // no template → real 404
		}

		return WikiPageDetailDTO{}, err
	}

	dto := WikiPageDetailDTO{
		WikiPageDTO: WikiPageDTO{
			SpaceID:   spaceID.String(),
			Slug:      pageSlug,
			Title:     pageDisplayTitle(spaceName, substituteTemplateLabel(tmpl.Label, spaceName)),
			Category:  tmpl.CategoryToken,
			IsActive:  true,
			SpaceSlug: spaceSlug,
			SpaceName: spaceName,
			Position:  tmpl.Position,
		},
		SpaceSlug: spaceSlug,
		SpaceName: spaceName,
		Lazy:      true,
	}
	dto.PageTemplateID = tmpl.ID.String()

	if tmpl.FieldGroupID.Valid {
		dto.FieldGroupID = tmpl.FieldGroupID.String()
	}

	if tmpl.FieldGroupSlug != nil {
		dto.FieldGroupSlug = *tmpl.FieldGroupSlug
	}

	// CategoryLabel mirrors the materialized path — the owning category's
	// admin-set label, best-effort.
	var catPtr *WikiCategory

	if cat, cerr := s.store.GetWikiTypeCategory(ctx, tmpl.CategoryID); cerr == nil {
		cat := cat
		catPtr = &cat
		dto.CategoryLabel = bareNameTokenLabel(cat.Label)
	}

	// The category's sibling template pages — discovery links, same as a
	// materialized page's.
	var templates []WikiPageTemplate
	if tmpls, terr := s.store.ListPageTemplates(ctx, tmpl.CategoryID); terr == nil {
		templates = tmpls
		dto.PageTemplates = pageTemplateItems(tmpls, spaceName)
	}

	// The bound template group's schema + this space's stored values —
	// the same block a materialized template page renders.
	if tmpl.FieldGroupID.Valid && s.fields != nil {
		if grp, ferr := s.GetPageFields(ctx, userID, spaceID, tmpl.FieldGroupID); ferr == nil && grp != nil {
			dto.Fields = grp
		} else if ferr != nil {
			slog.Warn("wiki: lazy page fields load failed",
				"space_id", spaceID.String(), "group_id", tmpl.FieldGroupID.String(), "error", ferr)
		}
	}

	// §80 Wiki Topic Pages: a parent template's page composes one preview
	// section per child template; the topic page itself gains the
	// category-stub→parent chain for breadcrumbs.
	s.attachCompositeSections(ctx, userID, spaceID, spaceName, tmpl.FieldGroupID, &dto, childTemplates(templates, tmpl.ID))

	if catPtr != nil {
		wt := tmpl.WikiPageTemplate
		dto.Parents = s.pageParents(ctx, catPtr, &wt, spaceName)
	}

	if spaceTypeID, _, _, terr := s.store.GetSpaceTypeRef(ctx, spaceID); terr == nil {
		dto.Ancestors, dto.AncestorsAlt = s.getAncestors(ctx, spaceID, spaceTypeID)
	}

	dto.Siblings = s.getSiblings(ctx, spaceID, spaceName, catPtr, tmpl.CategoryToken, pageSlug, tmpl.ParentTemplateID, templates)

	return dto, nil
}

// getLazyPage resolves a slug with no wiki_pages row: first the space
// type's page templates (existing rule — a template slug colliding with a
// category stub shadows it), then the type's category stubs (§80 —
// category pages are lazy like template pages; directory-mode categories
// need no materialized row). pgx.ErrNoRows → real 404.
func (s *Service) getLazyPage(ctx context.Context, userID, spaceID pgtype.UUID, spaceSlug, spaceName, pageSlug string) (WikiPageDetailDTO, error) {
	dto, err := s.getLazyTemplatePage(ctx, userID, spaceID, spaceSlug, spaceName, pageSlug)
	if !errors.Is(err, pgx.ErrNoRows) {
		return dto, err // rendered, or a real lookup error
	}

	cat, cerr := s.store.GetCategoryForSpace(ctx, spaceID, pageSlug)
	if cerr != nil {
		if errors.Is(cerr, ErrWikiCategoryNotFound) {
			return WikiPageDetailDTO{}, pgx.ErrNoRows
		}

		return WikiPageDetailDTO{}, fmt.Errorf("wiki: lazy page: resolve category: %w", cerr)
	}

	// Token-form URL (e.g. cost_of_living vs the canonical page slug
	// cost-of-living): materialized prose lives at the canonical slug —
	// re-enter the normal page flow so a submitted page renders here
	// instead of an empty token-URL stub shadowing it.
	if cat.Slug != pageSlug {
		return s.GetWikiPage(ctx, userID, spaceSlug, cat.Slug)
	}

	return s.lazyCategoryPage(ctx, userID, spaceID, spaceSlug, spaceName, cat)
}

// lazyCategoryPage renders a category's stub page with no wiki_pages row —
// the directory-mode list page needs no materialization to work. Carries
// the category's label, bound group, template links, ancestors/siblings,
// and rollup/directory payload like the materialized path.
func (s *Service) lazyCategoryPage(ctx context.Context, userID, spaceID pgtype.UUID, spaceSlug, spaceName string, cat WikiCategory) (WikiPageDetailDTO, error) {
	dto := WikiPageDetailDTO{
		WikiPageDTO: WikiPageDTO{
			SpaceID:   spaceID.String(),
			Slug:      cat.Slug,
			Title:     pageDisplayTitle(spaceName, substituteTemplateLabel(cat.Label, spaceName)),
			Category:  cat.Category,
			IsActive:  true,
			SpaceSlug: spaceSlug,
			SpaceName: spaceName,
			Position:  cat.Position,
		},
		SpaceSlug: spaceSlug,
		SpaceName: spaceName,
		Lazy:      true,
	}
	dto.CategoryLabel = bareNameTokenLabel(cat.Label)

	if cat.FieldGroupID.Valid {
		dto.FieldGroupID = cat.FieldGroupID.String()
		if cat.FieldGroupSlug != nil {
			dto.FieldGroupSlug = *cat.FieldGroupSlug
		}

		if s.fields != nil {
			if grp, ferr := s.GetPageFields(ctx, userID, spaceID, cat.FieldGroupID); ferr == nil && grp != nil {
				dto.Fields = grp
			} else if ferr != nil {
				slog.Warn("wiki: lazy category fields load failed",
					"space_id", spaceID.String(), "group_id", cat.FieldGroupID.String(), "error", ferr)
			}
		}
	}

	var templates []WikiPageTemplate
	if tmpls, terr := s.store.ListPageTemplates(ctx, cat.ID); terr == nil {
		templates = tmpls
		dto.PageTemplates = pageTemplateItems(tmpls, spaceName)
	}

	// mode "pages" needs no space-type ref — the row axis is this
	// space's own page templates, not descendants.
	if rcfg := parseRollupConfig(cat.Rollup); rcfg != nil && rcfg.Mode == rollupModePages {
		dto.Rollup = s.computePageRollup(ctx, userID, spaceID, spaceSlug, spaceName, rcfg, cat, templates)
	}

	if spaceTypeID, _, _, terr := s.store.GetSpaceTypeRef(ctx, spaceID); terr == nil {
		dto.Ancestors, dto.AncestorsAlt = s.getAncestors(ctx, spaceID, spaceTypeID)

		if rcfg := parseRollupConfig(cat.Rollup); rcfg != nil && rcfg.Mode != rollupModePages {
			if rcfg.Mode == rollupModeDirectory {
				dto.Directory = s.computeDirectory(ctx, spaceID, spaceTypeID, rcfg)
			} else {
				dto.Rollup = s.computeRollup(ctx, userID, spaceID, spaceTypeID, rcfg, cat.Category)
			}
		}
	}
	// Category stub composes one preview section per top-level template —
	// same as the materialized path.
	s.attachCompositeSections(ctx, userID, spaceID, spaceName, cat.FieldGroupID, &dto, topLevelTemplates(templates))

	// The category stub page IS the top-level scope — no page parents, and
	// siblings are the stub + top-level templates + ad-hoc pages union.
	dto.Siblings = s.getSiblings(ctx, spaceID, spaceName, &cat, cat.Category, cat.Slug, pgtype.UUID{}, templates)

	return dto, nil
}

// GetRevisionHistory returns the revision history for a wiki page. Pending
// revisions are still listed for transparency, but their bodies (content,
// ops, summary — all unmoderated user text) are redacted unless the viewer
// is the submitter or holds wiki.review/wiki.manage (canReview).
func (s *Service) GetRevisionHistory(ctx context.Context, viewerID pgtype.UUID, canReview bool, spaceSlug, pageSlug string, page, limit int32) ([]WikiRevisionDTO, int64, error) {
	if _, _, err := s.store.GetSpaceBySlug(ctx, spaceSlug); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, 0, ErrSpaceNotFound
		}

		return nil, 0, fmt.Errorf("wiki: history: resolve space: %w", err)
	}

	wikiPage, err := s.store.GetWikiPageBySlug(ctx, spaceSlug, pageSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Removed pages surface as 410 (page_removed), like the
			// GetWikiPage path — a tombstoned/inactive row is not a
			// never-existed slug.
			exists, xerr := s.store.WikiPageRowExists(ctx, spaceSlug, pageSlug)
			if xerr != nil {
				return nil, 0, fmt.Errorf("wiki: history: existence check: %w", xerr)
			}

			if exists {
				return nil, 0, ErrPageDeleted
			}

			return nil, 0, pgx.ErrNoRows
		}

		return nil, 0, fmt.Errorf("wiki: history: get page: %w", err)
	}

	if limit <= 0 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := (page - 1) * limit

	revs, total, err := s.store.ListRevisions(ctx, wikiPage.ID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("wiki: history: list: %w", err)
	}

	dtos := make([]WikiRevisionDTO, 0, len(revs))

	for _, r := range revs {
		dto := revisionToDTO(r)
		// Redact unmoderated bodies on pending revisions for viewers who
		// are neither the submitter nor a reviewer (BUG: public history
		// previously exposed pending content to anonymous readers).
		if r.Status == "pending" && !canReview && (!viewerID.Valid || r.SubmittedBy != viewerID) {
			dto.Content = nil
			dto.Ops = nil
			dto.Summary = ""
		}

		dtos = append(dtos, dto)
	}

	return dtos, total, nil
}

// SubmitRevision creates a new pending revision for a wiki page. The
// caller must have the wiki.edit permission and meet the reputation
// threshold (checked by the handler before calling this method).
// §80 Super-Admin Direct Publish: super_admin submissions bypass
// is_locked and the revision is approved in-line — the approved row stays
// as the audit record, and the returned pageID lets the handler fire the
// same post-approval indexing the review path does.
// // B6: acquires the jc:wiki_edit_lock:{page_id}:{user_id} Valkey lock before
// inserting to prevent the same user from double-submitting concurrently.
// The lock is released on success or failure; a 5-minute TTL auto-expires
// if the process crashes mid-request.
func (s *Service) SubmitRevision(ctx context.Context, userID pgtype.UUID, spaceSlug, pageSlug string, input SubmitRevisionInput) (string, pgtype.UUID, bool, error) {
	// URL slugs are lookup inputs as well as the value persisted when a lazy
	// page is materialized. Canonicalize before either use so a mixed-case URL
	// cannot create a noncanonical row.
	pageSlug = slugpkg.Normalize(pageSlug)
	if pageSlug == "" {
		return "", pgtype.UUID{}, false, fmt.Errorf("%w: invalid page slug", ErrInvalidInput)
	}

	spaceID, spaceName, err := s.store.GetSpaceBySlug(ctx, spaceSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", pgtype.UUID{}, false, ErrSpaceNotFound
		}

		return "", pgtype.UUID{}, false, fmt.Errorf("wiki: submit: resolve space: %w", err)
	}

	if len(input.Content) == 0 {
		return "", pgtype.UUID{}, false, errors.New("content is required")
	}

	// BUG-020: sanitize/normalize content before storage. If the content is a
	// JSON string (raw HTML from a plain-text editor), sanitize the HTML and
	// wrap it in a TipTap doc structure so the frontend never renders
	// unsanitized HTML via {@html}. If it's already a TipTap JSON object,
	// validate it parses as JSON. Ref: §5.1 XSS, §14 Tiptap sanitize.
	normalizedContent, err := normalizeWikiContent(input.Content)
	if err != nil {
		return "", pgtype.UUID{}, false, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}

	input.Content = normalizedContent

	var binding *lazyPageBinding

	page, err := s.store.GetWikiPageBySlug(ctx, spaceSlug, pageSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// §80 lazy pages: the first prose submission materializes
			// the row. Only the binding resolves here — materialization
			// itself moves inside the revision transaction so a failed
			// submit never leaves an empty committed page row behind.
			binding, err = s.resolveLazyPageBinding(ctx, spaceID, spaceName, pageSlug)
		}

		if err != nil {
			return "", pgtype.UUID{}, false, err
		}
	}

	superAdmin := s.isSuperAdmin(ctx, userID)

	if page.IsLocked && !superAdmin {
		return "", pgtype.UUID{}, false, ErrPageLocked
	}

	// B6: acquire the per-user-per-page edit lock. SET NX EX 5m.
	// Platform-scoped per Rule 4 (VALKEY-004): jc:wiki_edit_lock:{page_id}:{user_id}
	lockPageKey := page.ID.String()
	if binding != nil {
		// Lazy page — no row id exists yet; key the lock on the slug pair
		// so concurrent first submissions still serialize per user.
		lockPageKey = spaceSlug + "/" + pageSlug
	}

	lockKey := valkey.MustKey("wiki_edit_lock:%s:%s", lockPageKey, userID.String())
	if s.vk != nil {
		acquired, lerr := s.vk.SetNX(ctx, lockKey, "1", 5*time.Minute).Result()
		if lerr != nil {
			slog.Warn("wiki: edit lock acquire failed, proceeding", "error", lerr)
			// Fail open — degrade gracefully if Valkey is unreachable.
		} else if !acquired {
			return "", pgtype.UUID{}, false, ErrEditInProgress
		}

		defer func() {
			if err := s.vk.Del(ctx, lockKey).Err(); err != nil {
				slog.Warn("wiki: edit lock release failed", "error", err)
			}
		}()
	}

	// Content-only path — structured field ops submitted alongside prose are
	// routed through SubmitFieldOps (§80 community field ops).
	//
	// Materialization, revision insert, and the super-admin approval commit
	// in one writer transaction: a failure after any of them as separate
	// commits would error the result with partial state committed (an empty
	// materialized page, or a pending revision the caller believes failed),
	// and a retry would double-submit.
	var materialize materializePageFunc
	if binding != nil {
		materialize = func(ctx context.Context, q *gen.Queries) (pgtype.UUID, error) {
			return s.materializePageTx(ctx, q, spaceID, userID, spaceSlug, binding)
		}
	}

	revID, pageID, err := s.submitRevisionAtomic(ctx, page.ID, materialize, userID, input.Content, input.Summary, superAdmin)
	if err != nil {
		if errors.Is(err, ErrDuplicateContent) {
			return "", pgtype.UUID{}, false, ErrDuplicateContent
		}

		return "", pgtype.UUID{}, false, fmt.Errorf("wiki: submit: %w", err)
	}

	if superAdmin {
		// Approval is what makes prose public — fire the same post-commit
		// lifecycle hook the store-boundary approval path fires.
		s.onPageLifecycle(ctx, pageID)
	}

	return revID.String(), pageID, superAdmin, nil
}

// submitRevisionAtomic inserts the pending revision and — for super-admins
// — the in-line approval inside a single writer transaction (§80
// Super-Admin Direct Publish: the same status flip the reviewer path runs,
// so the row stays as the audit record). Approving through
// Service.ApproveRevisionByID would read the just-inserted row back from
// the replica and race replication lag.
func (s *Service) submitRevisionAtomic(ctx context.Context, pageID pgtype.UUID, materialize materializePageFunc, userID pgtype.UUID, content []byte, summary string, approve bool) (pgtype.UUID, pgtype.UUID, error) {
	tx, err := s.store.BeginTx(ctx)
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	q := s.store.write.WithTx(tx)

	if materialize != nil {
		// §80 lazy pages: materialize inside the revision transaction —
		// a failed submit rolls the empty page row back with it.
		pageID, err = materialize(ctx, q)
		if err != nil {
			return pgtype.UUID{}, pgtype.UUID{}, err
		}
	}

	revID, err := s.store.insertRevision(ctx, q, pageID, userID, "content", content, nil, summary, nil, pgtype.UUID{}, false, "", "")
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, err
	}

	if approve {
		if _, err := s.store.ApproveRevisionTx(ctx, tx, revID, userID, "auto-approved (super_admin)"); err != nil {
			return pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("auto-approve: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("commit: %w", err)
	}

	return revID, pageID, nil
}

// lazyPageBinding carries the resolved template/category binding for a
// lazy page (§80) — everything materialization needs, resolved by reads
// before the write transaction opens so the tx itself holds only writes.
type lazyPageBinding struct {
	slug     string
	title    string
	category string
	tmplID   pgtype.UUID
	groupID  pgtype.UUID
	position int32
}

// resolveLazyPageBinding resolves the template or category stub a lazy
// page slug binds to — the read half of materializeLazyPage, split out so
// submit paths can compose materialization with the revision insert in
// one writer transaction. Templates win on a slug collision (same
// precedence as getLazyPage). Returns pgx.ErrNoRows when the slug matches
// neither.
func (s *Service) resolveLazyPageBinding(ctx context.Context, spaceID pgtype.UUID, spaceName, pageSlug string) (*lazyPageBinding, error) {
	tmpl, err := s.store.GetPageTemplateBySlug(ctx, spaceID, pageSlug)
	if err == nil {
		return &lazyPageBinding{
			slug:     pageSlug,
			title:    substituteTemplateLabel(tmpl.Label, spaceName),
			category: tmpl.CategoryToken,
			tmplID:   tmpl.ID,
			groupID:  tmpl.FieldGroupID,
			position: tmpl.Position,
		}, nil
	}

	if !errors.Is(err, ErrWikiPageTemplateNotFound) {
		return nil, fmt.Errorf("wiki: materialize page: resolve template: %w", err)
	}

	// Category stub: binds the category token/group, no page_template_id.
	cat, cerr := s.store.GetCategoryForSpace(ctx, spaceID, pageSlug)
	if cerr != nil {
		if errors.Is(cerr, ErrWikiCategoryNotFound) {
			return nil, pgx.ErrNoRows
		}

		return nil, fmt.Errorf("wiki: materialize page: resolve category: %w", cerr)
	}

	return &lazyPageBinding{
		slug:     cat.Slug,
		title:    substituteTemplateLabel(cat.Label, spaceName),
		category: cat.Category,
		groupID:  cat.FieldGroupID,
		position: cat.Position,
	}, nil
}

// materializePageTx creates the lazy page's wiki_pages row inside the
// caller's transaction. A concurrent first submission that wins the
// create race is re-resolved inside the same transaction — the write pool
// sees the winner's committed row without crossing a replication lag
// boundary, so the composition never aborts on a benign race.
func (s *Service) materializePageTx(ctx context.Context, q *gen.Queries, spaceID, createdBy pgtype.UUID, spaceSlug string, binding *lazyPageBinding) (pgtype.UUID, error) {
	pageID, err := s.store.createPageBound(ctx, q, spaceID, createdBy, binding.slug, binding.title, binding.category, binding.tmplID, binding.groupID, binding.position)
	if err == nil {
		return pageID, nil
	}

	if !errors.Is(err, ErrPageExists) {
		return pgtype.UUID{}, fmt.Errorf("wiki: materialize page: %w", err)
	}

	// Lost the create race — re-resolve the winner's row inside this tx.
	r, rerr := q.GetWikiPageBySlug(ctx, gen.GetWikiPageBySlugParams{
		SpaceSlug: spaceSlug,
		PageSlug:  binding.slug,
	})
	if rerr != nil {
		return pgtype.UUID{}, fmt.Errorf("wiki: materialize page: re-resolve after race: %w", rerr)
	}

	return r.ID, nil
}

// canonicalizePageInput trims and validates the create payload: slug must
// match the canonical hyphenated form (lowercased here); the category token
// normalizes dash→underscore so 'Cost-of-Living'/'cost-of-living' resolve
// identically downstream.
func canonicalizePageInput(input CreateWikiPageInput) (slug, category, title string, err error) {
	slug = strings.TrimSpace(input.Slug)
	if slug != "" {
		slug = slugpkg.Normalize(slug)
	}
	category = strings.ReplaceAll(strings.TrimSpace(strings.ToLower(input.Category)), "-", "_")
	title = strings.TrimSpace(input.Title)

	if title == "" || slug == "" || category == "" {
		return "", "", "", fmt.Errorf("%w: title, slug, and category are required", ErrInvalidInput)
	}

	if !wikiSlugPattern.MatchString(slug) || isReservedWikiSpaceSlug(slug) {
		return "", "", "", fmt.Errorf("%w: invalid page slug", ErrInvalidInput)
	}

	if !wikiCategoryPattern.MatchString(category) {
		return "", "", "", fmt.Errorf("%w: invalid category", ErrInvalidInput)
	}

	return slug, category, title, nil
}

// canonicalCategory resolves a normalized category token to the space type's
// managed category row — §80 materialization writes the canonical
// tmpl.CategoryToken, so community creates must store the same token or
// sibling bucketing fragments on 'Cost-of-Living'/'cost-of-living'
// spellings. Not-found falls through to the normalized form (freeform
// category); real DB errors propagate — writing the wrong bucket is worse
// than failing.
func (s *Service) canonicalCategory(ctx context.Context, spaceID pgtype.UUID, category string) (string, error) {
	spaceTypeID, _, _, err := s.store.GetSpaceTypeRef(ctx, spaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return category, nil
		}

		return "", fmt.Errorf("wiki: create page: resolve space type: %w", err)
	}

	cat, cerr := s.store.ResolveCategoryToken(ctx, spaceTypeID, category)
	if cerr != nil {
		if errors.Is(cerr, ErrWikiCategoryNotFound) {
			return category, nil
		}

		return "", fmt.Errorf("wiki: create page: resolve category: %w", cerr)
	}

	return cat.Category, nil
}

// CreatePageWithRevision creates a new wiki page for the given space slug and
// immediately submits an initial pending revision. The caller (handler) is
// responsible for permission and reputation checks.
// §80 Super-Admin Direct Publish: super_admin creators get an approved
// initial revision in-line — the page goes live immediately instead of
// waiting in the review queue.
func (s *Service) CreatePageWithRevision(ctx context.Context, userID pgtype.UUID, input CreateWikiPageInput) (string, string, string, bool, error) {
	slug, category, title, err := canonicalizePageInput(input)
	if err != nil {
		return "", "", "", false, err
	}

	if len(input.Content) == 0 {
		return "", "", "", false, fmt.Errorf("%w: content is required", ErrInvalidInput)
	}

	normalizedContent, err := normalizeWikiContent(input.Content)
	if err != nil {
		return "", "", "", false, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}

	spaceID, _, err := s.store.GetSpaceBySlug(ctx, input.SpaceSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", "", false, ErrSpaceNotFound
		}

		return "", "", "", false, fmt.Errorf("wiki: create page: resolve space: %w", err)
	}

	category, err = s.canonicalCategory(ctx, spaceID, category)
	if err != nil {
		return "", "", "", false, err
	}

	// §80 Hierarchical UX: when a page template declares this (category,
	// slug) pair on the space's type, the page row stores the resolved
	// binding — the group survives a later template deletion (effective
	// group falls back to the category's when absent).
	var (
		tmplID, tmplGroupID pgtype.UUID
		tmplPosition        int32
	)

	if t, terr := s.store.GetPageTemplateForSpace(ctx, spaceID, category, slug); terr == nil {
		tmplID = t.ID
		tmplGroupID = t.FieldGroupID
		tmplPosition = t.Position
	}

	position := tmplPosition
	if input.Position != nil {
		position = *input.Position
	}

	superAdmin := s.isSuperAdmin(ctx, userID)

	if !superAdmin {
		pageID, revID, err := s.store.CreatePageWithRevision(ctx, spaceID, userID, slug, title, category, normalizedContent, input.Summary, tmplID, tmplGroupID, position)
		if err != nil {
			if errors.Is(err, ErrPageExists) {
				return "", "", "", false, ErrPageExists
			}

			return "", "", "", false, fmt.Errorf("wiki: create page: %w", err)
		}

		// Pending pages mint no thread — the anchor lands on first
		// approval (ApproveRevisionByID) once the page is public.
		return pageID.String(), revID.String(), slug, false, nil
	}

	// §80 Super-Admin Direct Publish: create + approve commit in one
	// transaction — a post-commit approval failure would otherwise error
	// the result with the page and revision already committed, and a
	// retry would hit ErrPageExists against its own half-finished write.
	tx, err := s.store.BeginTx(ctx)
	if err != nil {
		return "", "", "", false, fmt.Errorf("wiki: create page: begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	pageID, revID, err := s.store.createPageWithRevisionTx(ctx, s.store.write.WithTx(tx), spaceID, userID, slug, title, category, normalizedContent, input.Summary, tmplID, tmplGroupID, position)
	if err != nil {
		if errors.Is(err, ErrPageExists) {
			return "", "", "", false, ErrPageExists
		}

		return "", "", "", false, fmt.Errorf("wiki: create page: %w", err)
	}

	if _, err := s.store.ApproveRevisionTx(ctx, tx, revID, userID, "auto-approved (super_admin)"); err != nil {
		return "", "", "", false, fmt.Errorf("wiki: create page: auto-approve: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return "", "", "", false, fmt.Errorf("wiki: create page: commit: %w", err)
	}

	// Approval is what makes prose public — fire the same post-commit
	// lifecycle hook the store-boundary approval path fires.
	s.onPageLifecycle(ctx, pageID)
	s.mintThreadAnchor(ctx, userID, pageID)

	return pageID.String(), revID.String(), slug, true, nil
}

// ApproveRevision approves a pending revision (moderator+). Returns the
// approved revision's content (TipTap JSON bytes) so the handler can
// fire-and-forget RAG indexing (B8, §69/ADR-069); fields-only revisions
// return nil content — they carry no prose worth indexing.
//
// §80 community field ops: every kind routes through ApproveRevisionByID so
// fields/mixed revisions apply their ops array transactionally (approve +
// apply share one commit) and trigger wiki:fields_propagate. Content
// revisions take the plain status-flip path inside ApproveRevisionByID.
func (s *Service) ApproveRevision(ctx context.Context, revID, pageID, reviewerID pgtype.UUID, notes string) ([]byte, error) {
	rev, err := s.store.GetRevision(ctx, revID)
	if err != nil {
		return nil, fmt.Errorf("wiki: approve: %w", err)
	}

	// The page-scoped route only approves revisions bound to that page;
	// page-less ops revisions go through the revision-keyed route (§80).
	if !rev.WikiPageID.Valid || rev.WikiPageID != pageID {
		return nil, pgx.ErrNoRows
	}

	if err := s.ApproveRevisionByID(ctx, revID, reviewerID, notes); err != nil {
		return nil, fmt.Errorf("wiki: approve: %w", err)
	}

	if rev.Kind == "fields" {
		return nil, nil
	}

	return rev.Content, nil
}

// RejectRevision rejects a pending revision (moderator+) via the
// page-scoped route. Mirrors ApproveRevision: the revision must be bound to
// pageID — a mismatch returns pgx.ErrNoRows ("not found for this page").
// Page-less ops revisions go through the revision-keyed route (§80).
func (s *Service) RejectRevision(ctx context.Context, revID, pageID, reviewerID pgtype.UUID, notes string) error {
	rev, err := s.store.GetRevision(ctx, revID)
	if err != nil {
		return fmt.Errorf("wiki: reject: %w", err)
	}

	if !rev.WikiPageID.Valid || rev.WikiPageID != pageID {
		return pgx.ErrNoRows
	}

	if err := s.RejectRevisionByID(ctx, revID, reviewerID, notes); err != nil {
		return fmt.Errorf("wiki: reject: %w", err)
	}

	return nil
}

// UpdatePage updates admin-managed wiki page fields (lock, feature, active,
// data entity binding).
func (s *Service) UpdatePage(ctx context.Context, pageID pgtype.UUID, input UpdatePageInput) error {
	if err := s.store.UpdatePage(ctx, pageID, input.IsLocked, input.IsFeatured, input.IsActive, input.DataEntityType, input.Position); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("wiki: update page: %w", err)
	}

	return nil
}

// PageIndexState reports whether the page's RAG embeddings may be
// retrieved — the generated is_japabot_indexed flag (is_active AND NOT
// is_locked), false for soft-deleted rows. The admin handlers call this
// after is_active/is_locked mutations and on delete to keep
// content_embeddings in step with the page lifecycle (§69/ADR-069).
func (s *Service) PageIndexState(ctx context.Context, pageID pgtype.UUID) (bool, error) {
	return s.store.PageIndexState(ctx, pageID)
}

// ApprovedPageContent returns the latest approved revision's body — the
// payload for a re-index after a page returns to an indexable state
// (unlock/reactivate). pgx.ErrNoRows means the page has no approved
// prose; callers treat that as "nothing to index".
func (s *Service) ApprovedPageContent(ctx context.Context, pageID pgtype.UUID) ([]byte, error) {
	rev, err := s.store.GetApprovedRevisionForLifecycle(ctx, pageID)
	if err != nil {
		return nil, err
	}

	return rev.Content, nil
}

// SetRAGIndexer injects the RAG indexer for lifecycle-driven embedding
// sync (§69/ADR-069). The store's page lifecycle hook itself is registered
// by NewService unconditionally because Meilisearch sync must run even when
// embeddings are disabled.
func (s *Service) SetRAGIndexer(ri ragIndexer) {
	s.rag = ri
}

// onPageLifecycle re-aligns a page's content_embeddings with its
// is_japabot_indexed state after a flag mutation or delete, regardless
// of which layer performed the write. Not-indexable → purge chunks so
// JapaBot stops citing the page; indexable → re-index the latest approved
// prose so chunks purged by an earlier lock/deactivate come back.
// Fire-and-forget (Rule 8) — errors are logged, never propagated. The
// is_japabot_indexed arm of SearchContentEmbeddings is the defense-in-
// depth counterpart: even a failed sync can never serve a withdrawn page.
func (s *Service) onPageLifecycle(ctx context.Context, pageID pgtype.UUID) {
	// Meilisearch site search follows every lifecycle transition independently
	// of the RAG indexer being configured. The indexer upserts when the page is
	// publicly readable and deletes the stale document when it is not.
	if pageID.Valid {
		worker.EnqueueSearchIndexSync(ctx, "wiki_page", pageID)
	}

	if s.rag == nil || !pageID.Valid {
		return
	}

	go func() { // #nosec G118 -- fire-and-forget (Rule 8)
		ctx := context.Background()

		indexable, err := s.PageIndexState(ctx, pageID)
		if err != nil {
			// A deleted row reports ErrNoRows — purge unconditionally since
			// either way the page must not stay retrievable.
			if !errors.Is(err, pgx.ErrNoRows) {
				slog.Warn("wiki: page index state check failed, purging embeddings",
					"page_id", pageID.String(), "error", err)
			}

			if pErr := s.rag.PurgeEntity(ctx, "wiki_page", pageID); pErr != nil {
				slog.Warn("wiki: RAG purge failed", "page_id", pageID.String(), "error", pErr)
			}

			return
		}

		if !indexable {
			if err := s.rag.PurgeEntity(ctx, "wiki_page", pageID); err != nil {
				slog.Warn("wiki: RAG purge failed", "page_id", pageID.String(), "error", err)
			}

			return
		}

		content, err := s.ApprovedPageContent(ctx, pageID)
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				slog.Warn("wiki: approved content fetch for re-index failed",
					"page_id", pageID.String(), "error", err)
			}

			return
		}

		if len(content) == 0 {
			return
		}

		language := "en"
		if s.settings != nil {
			language = s.settings.GetStringOr(ctx, "i18n.default_language", "en")
		}

		err = rag.IndexWithRetry(ctx, "wiki_page", pageID.String(), "index", func(ctx context.Context) error {
			return s.rag.IndexEntity(ctx, "wiki_page", pageID, "public", pgtype.UUID{}, pgtype.UUID{}, string(content), language)
		})
		if err != nil {
			slog.Warn("wiki: RAG re-index failed after lifecycle change",
				"page_id", pageID.String(), "error", err)

			if recErr := s.rag.RecordIndexFailure(ctx, "wiki_page", pageID, "index", err); recErr != nil {
				slog.Warn("wiki: RAG index failure record failed",
					"page_id", pageID.String(), "error", recErr)
			}
		}
	}()
}

// AdminListPages returns all wiki pages for admin management (paginated).
// Each row includes the latest revision metadata for the review queue (B1).
func (s *Service) AdminListPages(ctx context.Context, spaceID pgtype.UUID, destSlug, category, q, sort, status string, isLocked, isFeatured, isActive *bool, deleted string, page, limit int32) ([]AdminWikiPageDTO, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := (page - 1) * limit

	pages, total, err := s.store.AdminListPages(ctx, AdminListPagesFilter{
		SpaceID:    spaceID,
		DestSlug:   destSlug,
		Category:   category,
		IsLocked:   isLocked,
		IsFeatured: isFeatured,
		IsActive:   isActive,
		Status:     status,
		Q:          q,
		Sort:       sort,
		Deleted:    deleted,
		Limit:      limit,
		Offset:     offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("wiki: admin list: %w", err)
	}

	dtos := make([]AdminWikiPageDTO, 0, len(pages))

	for _, p := range pages {
		dto := AdminWikiPageDTO{
			WikiPageDTO: pageToDTO(p.WikiPageWithSpace),
		}
		if p.LatestRevisionID != nil {
			dto.LatestRevisionID = p.LatestRevisionID.String()
		}

		if p.LatestRevisionStatus != nil {
			dto.LatestRevisionStatus = *p.LatestRevisionStatus
		}

		if p.Excerpt != nil {
			dto.Excerpt = *p.Excerpt
		}

		dto.AiGenerated = p.LatestRevisionAiGenerated
		if p.LatestRevisionAiModel != nil {
			dto.AiModel = *p.LatestRevisionAiModel
		}

		if p.FieldGroupID.Valid {
			dto.FieldGroupID = p.FieldGroupID.String()
		}

		dto.FieldGroupSlug = p.FieldGroupSlug
		dto.FieldGroupName = p.FieldGroupName

		if p.DeletedAt.Valid {
			dto.DeletedAt = formatTs(p.DeletedAt)
		}

		dtos = append(dtos, dto)
	}

	return dtos, total, nil
}

// DeletePage soft-deletes a wiki page, or permanently removes it when
// force=true — force requires a prior soft delete (ErrPageNotDeleted → 409).
// Soft delete also flips is_active=false so every public reader drops the
// page (§80).
func (s *Service) DeletePage(ctx context.Context, pageID pgtype.UUID, force bool) error {
	var err error
	if force {
		err = s.store.HardDeleteWikiPage(ctx, pageID)
	} else {
		err = s.store.DeleteWikiPage(ctx, pageID)
	}

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, ErrPageNotDeleted) {
			return err
		}

		return fmt.Errorf("wiki: delete page: %w", err)
	}

	// The page's thread goes down with it — the store's threadAnchorHook
	// (reconcileThreadAnchor) already dropped it, covering this path plus
	// the agent-tool store calls that bypass Service entirely.
	return nil
}

// DeleteRevision soft-deletes a revision row; force=true permanently removes
// an already-soft-deleted one (§80 revision deletion, Rule 11). Errors are
// pgx.ErrNoRows (missing/already-deleted) and ErrRevisionNotDeleted (force
// on a live row) — the handler maps them to 404/409.
func (s *Service) DeleteRevision(ctx context.Context, revID pgtype.UUID, force bool) error {
	// Load before deleting so the host page can be resynced afterwards —
	// removing the latest approved prose can make the page ineligible for
	// search, or can expose an earlier approved revision as the new excerpt.
	rev, err := s.store.GetRevision(ctx, revID)
	if err != nil {
		return err
	}

	if force {
		err = s.store.HardDeleteWikiRevision(ctx, revID)
	} else {
		err = s.store.DeleteWikiRevision(ctx, revID)
	}

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, ErrRevisionNotDeleted) {
			return err
		}

		return fmt.Errorf("wiki: delete revision: %w", err)
	}

	if rev.WikiPageID.Valid && rev.Status == "approved" && rev.Kind != "fields" {
		s.onPageLifecycle(ctx, rev.WikiPageID)
	}

	return nil
}

// ErrPageLocked is returned when a wiki page is locked and cannot accept
// community edits.
var ErrPageLocked = errors.New("wiki page is locked to mod-only edits")

// ErrEditInProgress is returned when the same user already has a concurrent
// wiki edit submission in-flight for the same page (B6: jc:wiki_edit_lock).
var ErrEditInProgress = errors.New("a wiki edit is already in progress for this page by this user")

// ErrPageDeleted is returned when a wiki_pages row exists for the slug but
// is soft-deleted or deactivated — the page was removed, not never-created.
// Handlers map it to 410 Gone (page_removed); genuinely-missing slugs keep
// pgx.ErrNoRows (404) so the lazy-template path still renders.
var ErrPageDeleted = errors.New("wiki page has been removed")

// ErrSpaceNotFound is returned when the destination space slug does not exist.
var ErrSpaceNotFound = errors.New("destination space not found")

// GeneratePage creates a stub wiki page for a space/category combination,
// resolving the space_slug to a space_id. If the page already exists (same
// slug within the space), it returns the existing page id (idempotent). The
// actual AI draft content is added later as a pending ai_generated revision
// via the Content Agent — this method only ensures the page shell exists
// (B3: replaces the former stub handler).
func (s *Service) GeneratePage(ctx context.Context, userID pgtype.UUID, input GeneratePageInput) (string, error) {
	input.PageSlug = slugpkg.Normalize(input.PageSlug)
	if input.PageSlug == "" || isReservedWikiSpaceSlug(input.PageSlug) {
		return "", fmt.Errorf("%w: invalid page slug", ErrInvalidInput)
	}

	spaceID, _, err := s.store.GetSpaceBySlug(ctx, input.SpaceSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrSpaceNotFound
		}

		return "", fmt.Errorf("wiki: generate: resolve space: %w", err)
	}

	category := input.Category
	if category == "" {
		category = "other"
	}

	// §80: template-bound slugs are reserved per type — a generated page at
	// a declared (category, slug) lands on the template's binding like a
	// hand-created one.
	var tmplID, tmplGroupID pgtype.UUID
	if t, terr := s.store.GetPageTemplateForSpace(ctx, spaceID, category, input.PageSlug); terr == nil {
		tmplID = t.ID
		tmplGroupID = t.FieldGroupID
	}

	pageID, err := s.store.createPageBound(ctx, s.store.write, spaceID, userID, input.PageSlug, input.Title, category, tmplID, tmplGroupID, 0)
	if err != nil {
		if errors.Is(err, ErrPageExists) {
			// Page already exists — return a sentinel so the handler can 200
			// instead of 201. The caller can still enqueue an AI draft for it.
			return "", ErrPageExists
		}

		return "", fmt.Errorf("wiki: generate: create page: %w", err)
	}

	return pageID.String(), nil
}

// pageToDTO converts a WikiPage (with its space context) to a WikiPageDTO.
func pageToDTO(p WikiPageWithSpace) WikiPageDTO {
	dto := WikiPageDTO{
		ID:      p.ID.String(),
		SpaceID: p.SpaceID.String(),
		Slug:    p.Slug,
		// Seeded stubs store the category label verbatim — expand {name}
		// so index/sidebar titles never leak the raw token.
		Title:          substituteTemplateLabel(p.Title, p.SpaceName),
		Category:       p.Category,
		IsFeatured:     p.IsFeatured,
		IsLocked:       p.IsLocked,
		IsActive:       p.IsActive,
		CreatedAt:      formatTs(p.CreatedAt),
		UpdatedAt:      formatTs(p.UpdatedAt),
		SpaceSlug:      p.SpaceSlug,
		SpaceName:      p.SpaceName,
		DataEntityType: p.DataEntityType,
		Position:       p.Position,
	}
	if p.PageTemplateID.Valid {
		dto.PageTemplateID = p.PageTemplateID.String()
	}

	return dto
}

// revisionToDTO converts a WikiRevision to a WikiRevisionDTO.
func revisionToDTO(r WikiRevision) WikiRevisionDTO {
	dto := WikiRevisionDTO{
		ID:          r.ID.String(),
		Status:      r.Status,
		Kind:        r.Kind,
		AiGenerated: r.AiGenerated,
		CreatedAt:   formatTs(r.CreatedAt),
	}
	if len(r.Content) > 0 {
		dto.Content = json.RawMessage(r.Content)
	}

	if len(r.Ops) > 0 {
		dto.Ops = json.RawMessage(r.Ops)
	}

	if r.TargetEntityType != nil {
		dto.TargetEntityType = *r.TargetEntityType
	}

	if r.TargetEntityID.Valid {
		dto.TargetEntityID = r.TargetEntityID.String()
	}

	if r.Summary != nil {
		dto.Summary = *r.Summary
	}

	if r.SubmittedByName != nil {
		dto.SubmittedBy = *r.SubmittedByName
	}

	if r.SubmittedByVerified != nil {
		dto.SubmittedByVerified = *r.SubmittedByVerified
	}

	if r.SubmittedByVerificationType != nil {
		dto.SubmittedByVerificationType = *r.SubmittedByVerificationType
	}

	if r.ReviewedByName != nil && *r.ReviewedByName != "" {
		dto.ReviewedBy = *r.ReviewedByName
	} else if r.ReviewedBy.Valid {
		dto.ReviewedBy = r.ReviewedBy.String()
	}

	dto.ReviewedAt = formatTs(r.ReviewedAt)

	if r.WikiPageID.Valid {
		dto.WikiPageID = r.WikiPageID.String()
	}

	if r.AiModel != nil {
		dto.AiModel = *r.AiModel
	}

	if r.HitlReviewedBy.Valid {
		dto.HitlReviewedBy = r.HitlReviewedBy.String()
	}

	dto.HitlReviewedAt = formatTs(r.HitlReviewedAt)
	if r.HitlReviewNotes != nil {
		dto.HitlReviewNotes = *r.HitlReviewNotes
	}

	if r.ApplyError != nil {
		dto.ApplyError = *r.ApplyError
	}

	dto.DeletedAt = formatTs(r.DeletedAt)

	return dto
}

// formatTs renders a pgtype.Timestamptz as RFC 3339 UTC, or "" if NULL.
func formatTs(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}

	return t.Time.UTC().Format(time.RFC3339)
}

// slugify produces the canonical public slug form from a free-form title.
func slugify(s string) string {
	return slugpkg.Slugify(s)
}

// GenerateDraft creates or updates a wiki page with an AI-drafted body via
// the Content Agent (ADR-088 — exposed to agent callers as the
// wiki.generate_draft MCP tool, §103). Two target modes:
//
//   - existing (space, slug) page — the generated prose is submitted as a
//     pending ai_generated revision on that page. This is the stub-filling
//     workflow: seeded or template-materialized stubs acquire reviewed
//     bodies without any page provisioning.
//   - missing page — the page is created with its (category, slug)
//     template binding (§80) and the draft lands as its initial pending
//     revision.
//
// Either way the revision requires moderator approval (ApproveRevision)
// before publication — generation never publishes. The revision is
// submitted with ai_generated=true, ai_model='content_agent_v1', and
// ai_prompt_hash=SHA256(prompt); the calling user is recorded as the
// submitter so the audit trail shows who triggered generation.
//
// When an AI dispatcher is wired (SetDispatcher), the method calls the AI
// Gateway via the "content_generation" category. If the dispatcher is nil,
// the draft is still created with the prompt as content so a reviewer can
// fill it manually (graceful degradation).
func (s *Service) GenerateDraft(ctx context.Context, userID pgtype.UUID, input GenerateDraftRequest) (GenerateDraftResponse, error) {
	// Resolve the space — slug form for agent callers, ID form for Content
	// Studio jobs (which carry target_space_id). The ID path re-resolves
	// through GetSpaceBySlug so both forms share one lookup shape.
	spaceSlug := strings.TrimSpace(input.SpaceSlug)

	if spaceSlug == "" {
		if strings.TrimSpace(input.SpaceID) == "" {
			return GenerateDraftResponse{}, errors.New("space_slug or space_id is required")
		}

		var sid pgtype.UUID
		if err := sid.Scan(input.SpaceID); err != nil {
			return GenerateDraftResponse{}, fmt.Errorf("wiki: generate draft: invalid space_id: %w", err)
		}

		slug, _, err := s.store.GetSpaceByID(ctx, sid)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return GenerateDraftResponse{}, ErrSpaceNotFound
			}

			return GenerateDraftResponse{}, fmt.Errorf("wiki: generate draft: resolve space: %w", err)
		}

		spaceSlug = slug
	}

	spaceID, spaceName, err := s.store.GetSpaceBySlug(ctx, spaceSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return GenerateDraftResponse{}, ErrSpaceNotFound
		}

		return GenerateDraftResponse{}, fmt.Errorf("wiki: generate draft: resolve space: %w", err)
	}

	slug := ""
	if strings.TrimSpace(input.PageSlug) != "" {
		slug = slugpkg.Normalize(input.PageSlug)
		if slug == "" {
			return GenerateDraftResponse{}, fmt.Errorf("%w: invalid page slug", ErrInvalidInput)
		}
	} else if strings.TrimSpace(input.Title) != "" {
		slug = slugify(input.Title)
	}

	if slug == "" || isReservedWikiSpaceSlug(slug) {
		return GenerateDraftResponse{}, errors.New("page_slug or title is required")
	}

	category := input.Category
	if category == "" {
		category = "other"
	}

	// Resolve the target page. GetWikiPageBySlug filters inactive and
	// soft-deleted rows, so a miss can mean either "never existed" or
	// "tombstoned" — WikiPageRowExists distinguishes them (§80 lazy pages:
	// a tombstoned row must stay dead, not be resurrected by generation).
	existing, pageErr := s.store.GetWikiPageBySlug(ctx, spaceSlug, slug)
	pageExists := pageErr == nil

	if pageErr != nil && !errors.Is(pageErr, pgx.ErrNoRows) {
		return GenerateDraftResponse{}, fmt.Errorf("wiki: generate draft: resolve page: %w", pageErr)
	}

	title := strings.TrimSpace(input.Title)

	if pageExists {
		if existing.IsLocked {
			return GenerateDraftResponse{}, ErrPageLocked
		}

		if title == "" {
			title = existing.Title
		}

		if input.Category == "" && existing.Category != "" {
			category = existing.Category
		}
	} else {
		if exists, exErr := s.store.WikiPageRowExists(ctx, spaceSlug, slug); exErr == nil && exists {
			return GenerateDraftResponse{}, ErrPageDeleted
		}

		if title == "" {
			return GenerateDraftResponse{}, errors.New("title is required when the page does not exist")
		}
	}

	// Build the prompt sent to the Content Agent. The default is geo-aware
	// (ADR-088): the destination space shapes the draft, and the optional
	// caller prompt carries editorial direction (angle, emphasis, sources).
	prompt := fmt.Sprintf(
		"Write a wiki page titled %q for the %s destination wiki (category: %s). "+
			"Audience: people researching %s for relocation. Be factual, specific, and neutral.",
		title, spaceName, category, spaceName,
	)

	if strings.TrimSpace(input.Prompt) != "" {
		prompt = prompt + "\n\nEditorial direction: " + strings.TrimSpace(input.Prompt)
	}

	// ai_prompt_hash = SHA256(prompt) for audit traceability.
	sum := sha256.Sum256([]byte(prompt))
	promptHash := hex.EncodeToString(sum[:])

	// Composition path (spec 2026-12-23): when the composition engine is
	// wired, the page is researched (external search discovery + platform-side
	// fetch), planned through an article-specific outline, and written under
	// the full quality contract — validated links, FAQ, imagery, substance
	// floor. Composition failure fails the generation honestly: a
	// training-memory fallback is exactly the defect the contract eliminates.
	// The legacy raw-dispatch path persists only when no composer is wired
	// (unit tests, stripped deployments).
	generatedMarkdown, tiptapJSON, aiModel, passageCount, composed, genErr := s.generateWikiDraftBody(ctx, userID, input, title, spaceName, category, spaceSlug, slug, prompt, promptHash)
	if genErr != nil {
		return GenerateDraftResponse{}, genErr
	}

	pageID := existing.ID
	pageCreated := false

	if !pageExists {
		// §80: an AI draft at a template-bound slug stores the resolved
		// (category, slug) binding, same as member/admin-created pages.
		var tmplID, tmplGroupID pgtype.UUID
		if t, terr := s.store.GetPageTemplateForSpace(ctx, spaceID, category, slug); terr == nil {
			tmplID = t.ID
			tmplGroupID = t.FieldGroupID
		}

		newPageID, err := s.store.createPageBound(ctx, s.store.write, spaceID, userID, slug, title, category, tmplID, tmplGroupID, 0)
		if err != nil {
			if errors.Is(err, ErrPageExists) {
				// Concurrent creation race — attach the draft to the winner,
				// mirroring the lazy-materialization re-resolve path.
				winner, rerr := s.store.GetWikiPageBySlug(ctx, spaceSlug, slug)
				if rerr != nil {
					return GenerateDraftResponse{}, fmt.Errorf("wiki: generate draft: re-resolve page after create race: %w", rerr)
				}

				pageID = winner.ID
			} else {
				return GenerateDraftResponse{}, fmt.Errorf("wiki: generate draft: create page: %w", err)
			}
		} else {
			pageID = newPageID
			pageCreated = true
		}
	}

	// Create a pending revision with the AI-generated content as TipTap
	// JSON. Composed bodies convert through the markdown converter so
	// headings, lists, links, and the FAQ accordion survive as structure;
	// the legacy path keeps the plain paragraph-per-block rendering.
	if !composed {
		tiptapJSON = proseToTipTapDoc(generatedMarkdown)
	}

	// Revision summaries are visible in page history — public copy, so they
	// carry no machine-authorship attribution (editorial truthfulness rules).
	// Provenance is not lost: the model stamps the revision's own ai_model
	// field, where platform metadata belongs.
	summary := "Draft revision"
	if composed {
		summary = fmt.Sprintf("Draft revision (%d source passages)", passageCount)
	}

	revID, err := s.store.SubmitAIRevision(ctx, pageID, userID, tiptapJSON, summary, aiModel, promptHash)
	if err != nil {
		return GenerateDraftResponse{}, fmt.Errorf("wiki: generate draft: submit revision: %w", err)
	}

	return GenerateDraftResponse{
		Status:      "accepted",
		Message:     "Content Agent draft created with pending revision. Review and approve to publish.",
		PageID:      pageID.String(),
		PageSlug:    slug,
		RevisionID:  revID.String(),
		PageCreated: pageCreated,
	}, nil
}

// generateWikiDraftBody produces the draft body through the composition
// engine when wired, or the legacy one-shot dispatch otherwise. Returns the
// markdown text, the TipTap rendering (nil for the legacy path — the caller
// converts with proseToTipTapDoc), model and passage provenance, and whether
// the composition path produced the body.
func (s *Service) generateWikiDraftBody(ctx context.Context, userID pgtype.UUID, input GenerateDraftRequest, title, spaceName, category, spaceSlug, slug, prompt, promptHash string) (string, []byte, string, int, bool, error) {
	if s.composer == nil {
		return s.legacyWikiDraftBody(ctx, spaceSlug, slug, prompt, promptHash)
	}

	result, compErr := s.composer.ComposeWikiPage(ctx, ComposeInput{
		Title:     title,
		SpaceName: spaceName,
		Category:  category,
		Direction: strings.TrimSpace(input.Prompt),
		UserID:    userID,
	})
	if compErr != nil {
		return "", nil, "", 0, false, fmt.Errorf("wiki: composition failed: %w", compErr)
	}

	if strings.TrimSpace(result.BodyMarkdown) == "" {
		return "", nil, "", 0, false, errors.New("wiki: composition returned an empty body")
	}

	aiModel := result.Model
	if aiModel == "" {
		aiModel = "content_agent_v1"
	}

	slog.Info("wiki: composed draft", "space_slug", spaceSlug, "page_slug", slug, "prompt_hash", promptHash, "passages", result.Passages, "model", aiModel)

	return result.BodyMarkdown, MarkdownToTipTapDoc(result.BodyMarkdown), aiModel, result.Passages, true, nil
}

// legacyWikiDraftBody is the pre-composition one-shot dispatch path, retained
// for constructions without a composer (unit tests, stripped deployments).
func (s *Service) legacyWikiDraftBody(ctx context.Context, spaceSlug, slug, prompt, promptHash string) (string, []byte, string, int, bool, error) {
	generatedText := prompt

	if s.dispatcher != nil {
		resp, aiErr := s.dispatcher.Dispatch(ctx, "content_generation", ai.Request{
			Category: "content_generation",
			Payload: map[string]any{
				"prompt": prompt,

				"guide_type": "wiki_page",
			},
		})
		if aiErr != nil {
			return "", nil, "", 0, false, fmt.Errorf("wiki: AI generation failed: %w", aiErr)
		}

		// Extract through the shared canonical-key helper — agent providers
		// write generated_text/reply, and scanning only text/content/output
		// reads their successful generations as empty. Worse, the fallback
		// here would silently ship the prompt itself as the article body.
		if text := strings.TrimSpace(ai.ExtractText(resp)); text != "" {
			generatedText = text
		}

		slog.Info("wiki: AI Gateway generated draft", "space_slug", spaceSlug, "page_slug", slug, "prompt_hash", promptHash)
	}

	return generatedText, nil, "content_agent_v1", 0, false, nil
}

// proseToTipTapDoc renders plain generated prose as a TipTap document —
// blank-line-separated blocks become individual paragraphs. json.Marshal
// (not fmt %q interpolation) keeps escaping correct for arbitrary model
// output.
func proseToTipTapDoc(text string) []byte {
	paragraphs := make([]map[string]any, 0, 8)

	for _, block := range strings.Split(text, "\n\n") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}

		paragraphs = append(paragraphs, map[string]any{
			"type":    "paragraph",
			"content": []map[string]any{{"type": "text", "text": block}},
		})
	}

	if len(paragraphs) == 0 {
		paragraphs = append(paragraphs, map[string]any{"type": "paragraph"})
	}

	doc, err := json.Marshal(map[string]any{"type": "doc", "content": paragraphs})
	if err != nil {
		return []byte(`{"type":"doc","content":[{"type":"paragraph"}]}`)
	}

	return doc
}

// SeedStubPages materializes the wiki type's category template as wiki
// pages for a space (§80 Wiki Types amendment). The template — slug, title,
// category token — comes from wiki_type_categories for the space's type,
// replacing the former hardcoded 7-page country set. Idempotent: pages that
// already exist (matched by space_id + slug) are skipped via the store's
// ON CONFLICT DO NOTHING. Used by the wiki:seed_stub_pages Asynq task
// handler.
// // Ref: japaconnect-engineering/sections/80-destination-wiki.md
// //	japaconnect-engineering/adr/ADR-088-destination-wiki.md.
func (s *Service) SeedStubPages(ctx context.Context, spaceID pgtype.UUID) error {
	if !spaceID.Valid {
		return errors.New("wiki: seed stub pages: space_id is required")
	}

	spaceTypeID, _, _, err := s.store.GetSpaceTypeRef(ctx, spaceID)
	if err != nil {
		return fmt.Errorf("wiki: seed stub pages: resolve space type: %w", err)
	}

	specs, err := s.store.ListSeedCategories(ctx, spaceTypeID)
	if err != nil {
		return err
	}

	var createdBy pgtype.UUID // system-created stub pages have no human author
	for _, spec := range specs {
		if _, err := s.store.CreatePage(ctx, spaceID, createdBy, spec.Slug, spec.Label, spec.Category); err != nil {
			if errors.Is(err, ErrPageExists) {
				continue // idempotent — page already seeded
			}

			return fmt.Errorf("wiki: seed stub page %q: %w", spec.Slug, err)
		}
	}

	return nil
}

// EnqueueStubSeedFanOut enqueues one wiki:seed_stub_pages task per active
// space whose wiki type opts into stub seeding — the §80 activation-time
// background job wired to the wiki.enabled flag transition
// (features.SetOnFlagEnabled in server.go). Each task is idempotent, so
// re-activation is harmless. Failures on individual spaces are logged and
// skipped — one bad space must not abort the rest of the fan-out.
func (s *Service) EnqueueStubSeedFanOut(ctx context.Context) {
	if s.enqueuer == nil {
		slog.Warn("wiki: seed stub fan-out skipped — no Asynq enqueuer wired")
		return
	}

	ids, err := s.store.ListSeedSpaceIDs(ctx)
	if err != nil {
		slog.Error("wiki: seed stub fan-out: list country spaces failed", "error", err)
		return
	}

	for _, id := range ids {
		payload, err := json.Marshal(map[string]string{"space_id": id.String()})
		if err != nil {
			continue
		}
		// Unique dedupes a rapid off→on→off→on flag toggle — same payload
		// per space collapses to one pending task.
		if err := s.enqueuer.Enqueue(TaskSeedStubPages, payload, asynq.Unique(time.Hour)); err != nil &&
			!errors.Is(err, asynq.ErrDuplicateTask) {
			slog.Warn("wiki: seed_stub_pages enqueue failed", "space_id", id.String(), "error", err)
		}
	}

	slog.Info("wiki: seed_stub_pages fan-out enqueued", "spaces", len(ids))
}

// normalizeWikiContent ensures wiki revision content is always stored as a
// valid TipTap JSON document, never as raw HTML. This prevents stored XSS
// when the frontend renders content with {@html}.
// // If the content is a JSON string (e.g. "some text"), it is treated as plain
// text, sanitized, and wrapped in a TipTap doc. If it is a JSON object, it
// is validated as a TipTap doc and the text nodes are sanitized.
// // Ref: japaconnect-engineering/sections/14-content-type-system.md
// //	japaconnect-engineering/sections/05-authentication-sessions.md (XSS).
func normalizeWikiContent(raw json.RawMessage) (json.RawMessage, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}

	switch val := v.(type) {
	case string:
		// A JSON-encoded TipTap doc can arrive as a string when callers
		// double-encode (e.g. the MCP agent boundary). Re-dispatch through
		// the object path rather than storing the JSON as literal text.
		var inner any
		if err := json.Unmarshal([]byte(val), &inner); err == nil {
			if _, isObj := inner.(map[string]any); isObj {
				return normalizeWikiContent(json.RawMessage(val))
			}
		}
		// Raw string content — sanitize as HTML and wrap in a TipTap doc.
		sanitized := contentpkg.SanitizeHTML(val)
		doc := map[string]any{
			"type": "doc",
			"content": []any{
				map[string]any{
					"type": "paragraph",
					"content": []any{
						map[string]any{"type": "text", "text": sanitized},
					},
				},
			},
		}

		return json.Marshal(doc)
	case map[string]any:
		// Already a TipTap JSON object — validate it has a type field.
		if _, ok := val["type"]; !ok {
			return nil, errors.New("invalid TipTap document: missing type field")
		}
		// Recursively sanitize text nodes to strip any embedded HTML.
		sanitizeTipTapNodes(val)

		return json.Marshal(val)
	default:
		return nil, errors.New("content must be a string or TipTap JSON object")
	}
}

// sanitizeTipTapNodes walks a TipTap node tree and sanitizes text node
// values to strip any embedded HTML tags.
func sanitizeTipTapNodes(node map[string]any) {
	if text, ok := node["text"].(string); ok {
		node["text"] = contentpkg.SanitizeText(text)
	}

	if content, ok := node["content"].([]any); ok {
		for _, child := range content {
			if childMap, ok := child.(map[string]any); ok {
				sanitizeTipTapNodes(childMap)
			}
		}
	}
}

// wikiMinWords resolves the §43 wiki word floor from system_settings
// (seo.sitemap.wiki_min_words), default 250.
func (s *Service) wikiMinWords(ctx context.Context) int {
	if s.settings == nil {
		return 250
	}
	v := s.settings.GetIntOr(ctx, "seo.sitemap.wiki_min_words", 250)
	return clampWikiMinWords(v)
}

// clampWikiMinWords bounds the configured floor into [0, 1M]: a negative
// floor is meaningless (0 already disables it), and every consumer narrows
// the result to int32 — an unclamped setting past 2^31 would wrap negative
// and silently disable the floor platform-wide. At 1M words no real page
// indexes regardless, so saturation loses nothing.
func clampWikiMinWords(v int) int {
	if v < 0 {
		return 0
	}
	if v > 1_000_000 {
		return 1_000_000
	}
	return v
}

// clampInt32Setting bounds a settings int into [lo, hi] BEFORE the int32
// narrowing at the sqlc boundary — an out-of-range admin value saturates at
// the nearest bound instead of wrapping negative through the conversion.
func clampInt32Setting(v, lo, hi int) int32 {
	if v < lo {
		return int32(lo)
	}
	if v > hi {
		return int32(hi)
	}
	return int32(v) // #nosec G115 — bounded by the clamps above
}

// wikiText extracts plain text from a TipTap JSON doc for word counting —
// walks the content tree and joins every text node. A bare JSON string
// (plain-text fallback, see normalizeWikiContent) is used as-is.
// wikiText delegates to the shared indexability text extractor so the wiki
// noindex contract and the sitemap word floor count words identically.
func wikiText(raw []byte) string {
	return bots.TipTapText(raw)
}
