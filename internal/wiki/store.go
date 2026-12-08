// Package wiki implements the Destination Wiki (§80, ADR-088).
// // Collaborative, versioned knowledge-base pages attached to each destination
// country/city Space. Wiki pages are living documents continuously improved
// by reputation-gated community members. Every edit creates a pending
// revision that must be approved by a moderator+ before it becomes the
// current content.
// // Ref: japaconnect-engineering/sections/80-destination-wiki.md
// //	japaconnect-engineering/adr/ADR-088-destination-wiki.md
package wiki

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	contentpkg "github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/rag"
)

// Store is the data-access layer for wiki_pages and wiki_revisions.
// Queries live in internal/db/queries/wiki*.sql and run through the
// generated gen.Queries facade (Rule 2); the write pool is also kept so
// multi-statement methods can open a transaction and share it via WithTx.
type Store struct {
	pool  *db.DB
	read  *gen.Queries
	write *gen.Queries
	// pageLifecycleHook fires after mutations that change a page's public
	// prose/indexability state — approval of a page-bound prose revision,
	// UpdatePage when is_active/is_locked are passed, and both delete paths.
	// Registered by Service so every write path — REST handlers, super-admin
	// auto-approval, and the agent tool registry, which invokes these store
	// methods directly — keeps content embeddings and site search in step
	// (§69/ADR-069, §13/§80). Nil hook is a no-op.
	pageLifecycleHook func(ctx context.Context, pageID pgtype.UUID)
	// threadAnchorHook fires on the writes that change whether a page may
	// hold a public /thread: UpdatePage when is_active is passed, and both
	// delete paths. Same coverage rationale as pageLifecycleHook — the
	// agent tool registry calls UpdatePage/DeleteWikiPage directly, so a
	// service-level hook alone would miss its deactivations and deletes.
	threadAnchorHook func(ctx context.Context, pageID pgtype.UUID)
}

// SetPageLifecycleHook registers the post-mutation callback for
// indexability-affecting writes. Called synchronously after the write
// succeeds; the implementation decides whether to run the work inline or
// fan out (the Service's hook fans out per Rule 8).
func (s *Store) SetPageLifecycleHook(f func(ctx context.Context, pageID pgtype.UUID)) {
	s.pageLifecycleHook = f
}

// SetThreadAnchorHook registers the post-mutation callback for writes
// that change a page's /thread eligibility. Same synchronous-after-write
// contract as SetPageLifecycleHook.
func (s *Store) SetThreadAnchorHook(f func(ctx context.Context, pageID pgtype.UUID)) {
	s.threadAnchorHook = f
}

// NewStore creates a wiki store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{
		pool:  database,
		read:  gen.New(database.Reader),
		write: gen.New(database.Writer),
	}
}

// WikiPage represents a single wiki page row.
// //nolint:revive // exported: stutter naming is intentional.
type WikiPage struct {
	ID pgtype.UUID

	SpaceID          pgtype.UUID
	Slug             string
	Title            string
	Category         string
	IsActive         bool
	IsFeatured       bool
	IsLocked         bool
	CreatedBy        pgtype.UUID
	CreatedAt        pgtype.Timestamptz
	UpdatedAt        pgtype.Timestamptz
	IsJapabotIndexed bool
	DataEntityType   *string
	// §80 Hierarchical UX: PageTemplateID records the wiki_type_page_templates
	// row this page was created from (NULL for freeform pages); FieldGroupID
	// stores the resolved page-level group binding so it survives template
	// deletion (effective group = field_group_id ?? category.field_group_id);
	// Position orders sibling pages inside a category for Prev/Next.
	PageTemplateID pgtype.UUID
	FieldGroupID   pgtype.UUID
	Position       int32
}

// WikiPageWithSpace includes the space slug/name for the wiki index listing.
// //nolint:revive // exported: stutter naming is intentional.
type WikiPageWithSpace struct {
	WikiPage
	SpaceSlug string
	SpaceName string
}

// AdminWikiPageWithSpace extends WikiPageWithSpace with the latest revision
// metadata for the admin review queue (B1: contract drift fix). The latest
// revision is the most recently created row for the page, regardless of status.
type AdminWikiPageWithSpace struct {
	WikiPageWithSpace
	LatestRevisionID     *pgtype.UUID
	LatestRevisionStatus *string
	Excerpt              *string
	// LatestRevisionAI* mirror the latest revision's ADR-088 provenance so
	// the admin queue can flag AI-drafted pages without a second query.
	LatestRevisionAiGenerated bool
	LatestRevisionAiModel     *string
	// FieldGroupSlug/Name resolve the page's bound custom field group —
	// the admin view links the reviewer to the group editor.
	FieldGroupSlug string
	FieldGroupName string
	// DeletedAt is the soft-delete marker (§80) — non-nil rows can be
	// force-deleted from the admin queue.
	DeletedAt pgtype.Timestamptz
}

// WikiDestination is a wiki-bearing space with its active wiki page count.
// Region is set on country-level spaces and mirrors the spaces.region value
// (Africa, Americas, Asia, Europe, Oceania). LogoMediaID + HeaderMediaID +
// Description feed the §80 Reader UX / Hub UX card fields (logo_url and
// header_url resolved via the media service in one batch per page of rows).
// //nolint:revive // exported: stutter naming is intentional.
type WikiDestination struct {
	SpaceID       pgtype.UUID
	Slug          string
	Name          string
	GeoCode       *string
	Region        *string
	Level         string
	LogoMediaID   pgtype.UUID
	HeaderMediaID pgtype.UUID
	Description   *string
	PageCount     int64
}

// WikiRevision represents a single revision row.
// //nolint:revive // exported: stutter naming is intentional.
type WikiRevision struct {
	ID pgtype.UUID

	WikiPageID pgtype.UUID // nullable — page-less ops revisions (§80)
	Content    []byte      // TipTap JSON
	Summary    *string
	// §80 community field ops: kind is content|fields|mixed; ops carries the
	// structured field/group mutation array; target_* identifies the
	// polymorphic entity the ops apply to.
	Kind             string
	Ops              []byte
	TargetEntityType *string
	TargetEntityID   pgtype.UUID

	Status      string // pending|approved|rejected
	SubmittedBy pgtype.UUID
	ReviewedBy  pgtype.UUID
	ReviewedAt  pgtype.Timestamptz
	// ApplyError records the last ops-application failure on a pending
	// fields/mixed revision (§80) — set when approve+applyOps rolls back so
	// reviewers can see why; cleared on successful approval.
	ApplyError      *string
	AiGenerated     bool
	AiModel         *string
	AiPromptHash    *string
	HitlReviewedBy  pgtype.UUID
	HitlReviewedAt  pgtype.Timestamptz
	HitlReviewNotes *string
	CreatedAt       pgtype.Timestamptz
	// DeletedAt marks an admin-soft-deleted revision (§80) — populated only
	// by AdminListRevisions, the one query that selects the column; every
	// other reader predicates deleted_at IS NULL.
	DeletedAt       pgtype.Timestamptz
	SubmittedByName *string
	ReviewedByName  *string
	// SubmittedByAvatarURL is the submitter's user_profiles.avatar_url —
	// populated only by GetApprovedRevision (§80 Reader UX byline).
	SubmittedByAvatarURL *string
	// SubmittedByVerified/VerificationType are the submitter's §07
	// verification state — populated only by byline-carrying queries
	// (GetApprovedRevision, GetRevision) so the reader can badge the name.
	SubmittedByVerified         *bool
	SubmittedByVerificationType *string
}

// strPtrOrNil maps a COALESCE'd username column (” when the LEFT JOIN missed)
// back to the *string the public model exposes.
func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}

	return &s
}

func boolDeref(b *bool) bool { return b != nil && *b }

// mapWikiPage fills a WikiPageWithSpace from a generated page row — all page
// row shapes share the same column set, so callers pass the scalars through.
func mapWikiPage(
	id, spaceID pgtype.UUID, slug, title, category string,
	isActive, isFeatured, isLocked bool, createdBy pgtype.UUID,
	createdAt, updatedAt pgtype.Timestamptz, indexed *bool, det *string,
	ptID, fgID pgtype.UUID, position int32,
	spaceSlug, spaceName string,
) WikiPageWithSpace {
	return WikiPageWithSpace{
		WikiPage: WikiPage{
			ID:               id,
			SpaceID:          spaceID,
			Slug:             slug,
			Title:            title,
			Category:         category,
			IsActive:         isActive,
			IsFeatured:       isFeatured,
			IsLocked:         isLocked,
			CreatedBy:        createdBy,
			CreatedAt:        createdAt,
			UpdatedAt:        updatedAt,
			IsJapabotIndexed: boolDeref(indexed),
			DataEntityType:   det,
			PageTemplateID:   ptID,
			FieldGroupID:     fgID,
			Position:         position,
		},
		SpaceSlug: spaceSlug,
		SpaceName: spaceName,
	}
}

func pageFromSlugRow(r gen.GetWikiPageBySlugRow) WikiPageWithSpace {
	return mapWikiPage(r.ID, r.SpaceID, r.Slug, r.Title, r.Category,
		r.IsActive, r.IsFeatured, r.IsLocked, r.CreatedBy, r.CreatedAt,
		r.UpdatedAt, r.IsJapabotIndexed, r.DataEntityType,
		r.PageTemplateID, r.FieldGroupID, r.Position,
		r.SpaceSlug, r.SpaceName)
}

func pageFromSpaceSlugRow(r gen.ListWikiPagesBySpaceSlugRow) WikiPageWithSpace {
	return mapWikiPage(r.ID, r.SpaceID, r.Slug, r.Title, r.Category,
		r.IsActive, r.IsFeatured, r.IsLocked, r.CreatedBy, r.CreatedAt,
		r.UpdatedAt, r.IsJapabotIndexed, r.DataEntityType,
		r.PageTemplateID, r.FieldGroupID, r.Position,
		r.SpaceSlug, r.SpaceName)
}

func pageFromSpaceIDRow(r gen.ListWikiPagesBySpaceIDRow) WikiPageWithSpace {
	return mapWikiPage(r.ID, r.SpaceID, r.Slug, r.Title, r.Category,
		r.IsActive, r.IsFeatured, r.IsLocked, r.CreatedBy, r.CreatedAt,
		r.UpdatedAt, r.IsJapabotIndexed, r.DataEntityType,
		r.PageTemplateID, r.FieldGroupID, r.Position,
		r.SpaceSlug, r.SpaceName)
}

// mapRevision fills a WikiRevision from a generated revision row — the
// generated queries COALESCE the join usernames to ” so they map back to
// nil via strPtrOrNil.
func mapRevision(
	id, pageID pgtype.UUID, content []byte, summary *string,
	kind string, ops []byte, tet *string, teid pgtype.UUID,
	status string, subBy, revBy pgtype.UUID, revAt pgtype.Timestamptz,
	applyErr *string, aiGen bool, aiModel, aiHash *string,
	hitlBy pgtype.UUID, hitlAt pgtype.Timestamptz, hitlNotes *string,
	createdAt pgtype.Timestamptz, subName, revName string,
) WikiRevision {
	return WikiRevision{
		ID:               id,
		WikiPageID:       pageID,
		Content:          content,
		Summary:          summary,
		Kind:             kind,
		Ops:              ops,
		TargetEntityType: tet,
		TargetEntityID:   teid,
		Status:           status,
		SubmittedBy:      subBy,
		ReviewedBy:       revBy,
		ReviewedAt:       revAt,
		ApplyError:       applyErr,
		AiGenerated:      aiGen,
		AiModel:          aiModel,
		AiPromptHash:     aiHash,
		HitlReviewedBy:   hitlBy,
		HitlReviewedAt:   hitlAt,
		HitlReviewNotes:  hitlNotes,
		CreatedAt:        createdAt,
		SubmittedByName:  strPtrOrNil(subName),
		ReviewedByName:   strPtrOrNil(revName),
	}
}

func revisionFromApprovedRow(r gen.GetApprovedWikiRevisionRow) WikiRevision {
	rev := mapRevision(r.ID, r.WikiPageID, r.Content, r.Summary, r.Kind, r.Ops,
		r.TargetEntityType, r.TargetEntityID, r.Status, r.SubmittedBy,
		r.ReviewedBy, r.ReviewedAt, r.ApplyError, r.AiGenerated, r.AiModel,
		r.AiPromptHash, r.HitlReviewedBy, r.HitlReviewedAt, r.HitlReviewNotes,
		r.CreatedAt, r.SubmittedByName, "")
	rev.SubmittedByAvatarURL = r.SubmittedByAvatarUrl
	rev.SubmittedByVerified = r.SubmittedByVerified
	rev.SubmittedByVerificationType = r.SubmittedByVerificationType

	return rev
}

func revisionFromListRow(r gen.ListWikiRevisionsRow) WikiRevision {
	rev := mapRevision(r.ID, r.WikiPageID, r.Content, r.Summary, r.Kind, r.Ops,
		r.TargetEntityType, r.TargetEntityID, r.Status, r.SubmittedBy,
		r.ReviewedBy, r.ReviewedAt, r.ApplyError, r.AiGenerated, r.AiModel,
		r.AiPromptHash, r.HitlReviewedBy, r.HitlReviewedAt, r.HitlReviewNotes,
		r.CreatedAt, r.SubmittedByName, r.ReviewedByName)
	rev.SubmittedByVerified = r.SubmittedByVerified
	rev.SubmittedByVerificationType = r.SubmittedByVerificationType

	return rev
}

func revisionFromGetRow(r gen.GetWikiRevisionRow) WikiRevision {
	rev := mapRevision(r.ID, r.WikiPageID, r.Content, r.Summary, r.Kind, r.Ops,
		r.TargetEntityType, r.TargetEntityID, r.Status, r.SubmittedBy,
		r.ReviewedBy, r.ReviewedAt, r.ApplyError, r.AiGenerated, r.AiModel,
		r.AiPromptHash, r.HitlReviewedBy, r.HitlReviewedAt, r.HitlReviewNotes,
		r.CreatedAt, r.SubmittedByName, r.ReviewedByName)
	rev.SubmittedByVerified = r.SubmittedByVerified
	rev.SubmittedByVerificationType = r.SubmittedByVerificationType

	return rev
}

func revisionFromByTargetRow(r gen.ListWikiRevisionsByTargetRow) WikiRevision {
	rev := mapRevision(r.ID, r.WikiPageID, r.Content, r.Summary, r.Kind, r.Ops,
		r.TargetEntityType, r.TargetEntityID, r.Status, r.SubmittedBy,
		r.ReviewedBy, r.ReviewedAt, r.ApplyError, r.AiGenerated, r.AiModel,
		r.AiPromptHash, r.HitlReviewedBy, r.HitlReviewedAt, r.HitlReviewNotes,
		r.CreatedAt, r.SubmittedByName, r.ReviewedByName)
	rev.SubmittedByVerified = r.SubmittedByVerified
	rev.SubmittedByVerificationType = r.SubmittedByVerificationType

	return rev
}

func revisionFromAdminRow(r gen.AdminListWikiRevisionsRow) WikiRevision {
	rev := mapRevision(r.ID, r.WikiPageID, r.Content, r.Summary, r.Kind, r.Ops,
		r.TargetEntityType, r.TargetEntityID, r.Status, r.SubmittedBy,
		r.ReviewedBy, r.ReviewedAt, r.ApplyError, r.AiGenerated, r.AiModel,
		r.AiPromptHash, r.HitlReviewedBy, r.HitlReviewedAt, r.HitlReviewNotes,
		r.CreatedAt, r.SubmittedByName, r.ReviewedByName)
	rev.DeletedAt = r.DeletedAt

	return rev
}

func revisionFromApproveRow(r gen.ApproveWikiRevisionByIDRow) WikiRevision {
	return mapRevision(r.ID, r.WikiPageID, r.Content, r.Summary, r.Kind, r.Ops,
		r.TargetEntityType, r.TargetEntityID, r.Status, r.SubmittedBy,
		r.ReviewedBy, r.ReviewedAt, r.ApplyError, r.AiGenerated, r.AiModel,
		r.AiPromptHash, r.HitlReviewedBy, r.HitlReviewedAt, r.HitlReviewNotes,
		r.CreatedAt, "", "")
}

// GetWikiPageBySlug returns a wiki page by space slug + page slug.
func (s *Store) GetWikiPageBySlug(ctx context.Context, spaceSlug, pageSlug string) (WikiPageWithSpace, error) {
	r, err := s.read.GetWikiPageBySlug(ctx, gen.GetWikiPageBySlugParams{
		SpaceSlug: spaceSlug,
		PageSlug:  pageSlug,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return WikiPageWithSpace{}, pgx.ErrNoRows
		}

		return WikiPageWithSpace{}, fmt.Errorf("wiki: get page by slug: %w", err)
	}

	return pageFromSlugRow(r), nil
}

// WikiPageRowExists reports whether a wiki_pages row exists for
// (space_slug, page_slug) regardless of is_active/deleted_at — the lazy
// template path uses it to keep tombstoned/deactivated pages dead instead
// of resurrecting them as lazy renders.
func (s *Store) WikiPageRowExists(ctx context.Context, spaceSlug, pageSlug string) (bool, error) {
	exists, err := s.read.WikiPageRowExistsBySlug(ctx, gen.WikiPageRowExistsBySlugParams{
		SpaceSlug: spaceSlug,
		PageSlug:  pageSlug,
	})
	if err != nil {
		return false, fmt.Errorf("wiki: page row exists: %w", err)
	}

	return exists, nil
}

// PageIndexState returns whether the page's embeddings are retrievable —
// mirrors the generated is_japabot_indexed flag (is_active AND NOT
// is_locked), with soft-deleted rows reporting false. Used by the admin
// lifecycle handlers to decide between RAG purge and re-index.
func (s *Store) PageIndexState(ctx context.Context, pageID pgtype.UUID) (indexable bool, err error) {
	r, err := s.read.GetWikiPageIndexState(ctx, pageID)
	if err != nil {
		return false, fmt.Errorf("wiki: get page index state: %w", err)
	}
	// sqlc emits interface{} for the boolean expression and *bool for the
	// generated column — assert both.
	deleted, _ := r.IsDeleted.(bool)
	indexed := r.IsJapabotIndexed != nil && *r.IsJapabotIndexed

	return indexed && !deleted, nil
}

// PageActiveState reports the page's raw public-live flag (is_active and
// not soft-deleted) — the /thread anchor gate, which is narrower than
// is_japabot_indexed: a locked page still serves its thread.
func (s *Store) PageActiveState(ctx context.Context, pageID pgtype.UUID) (bool, error) {
	r, err := s.read.GetWikiPageIndexState(ctx, pageID)
	if err != nil {
		return false, fmt.Errorf("wiki: get page active state: %w", err)
	}
	deleted, _ := r.IsDeleted.(bool)

	return r.IsActive && !deleted, nil
}

// ListWikiPagesBySpace returns all active wiki pages for a space, with the
// associated space slug and name (Rule 16 — avoid a second API round-trip).
func (s *Store) ListWikiPagesBySpace(ctx context.Context, spaceSlug string) ([]WikiPageWithSpace, error) {
	rows, err := s.read.ListWikiPagesBySpaceSlug(ctx, spaceSlug)
	if err != nil {
		return nil, fmt.Errorf("wiki: list pages by space: %w", err)
	}

	out := make([]WikiPageWithSpace, 0, len(rows))
	for _, r := range rows {
		out = append(out, pageFromSpaceSlugRow(r))
	}

	return out, nil
}

// ListWikiPagesBySpaceID returns all active wiki pages for a space by its ID.
// Used by the ?dest= geo-aware query parameter (ADR-086 geo-aware pattern).
func (s *Store) ListWikiPagesBySpaceID(ctx context.Context, spaceID pgtype.UUID) ([]WikiPageWithSpace, error) {
	rows, err := s.read.ListWikiPagesBySpaceID(ctx, spaceID)
	if err != nil {
		return nil, fmt.Errorf("wiki: list pages by space ID: %w", err)
	}

	out := make([]WikiPageWithSpace, 0, len(rows))
	for _, r := range rows {
		out = append(out, pageFromSpaceIDRow(r))
	}

	return out, nil
}

// ListWikiDestinationRegionFacets returns the raw region/subregion pairs
// present on active wiki-enabled country spaces. The wiki service projects
// them into the public continent-style destination filter taxonomy.
func (s *Store) ListWikiDestinationRegionFacets(ctx context.Context) ([]WikiDestinationRegionFacet, error) {
	rows, err := s.read.ListWikiDestinationRegionFacets(ctx)
	if err != nil {
		return nil, fmt.Errorf("wiki: list destination region facets: %w", err)
	}

	out := make([]WikiDestinationRegionFacet, 0, len(rows))
	for _, row := range rows {
		facet := WikiDestinationRegionFacet{}
		if row.Region != nil {
			facet.Region = *row.Region
		}
		if row.Subregion != nil {
			facet.Subregion = *row.Subregion
		}
		out = append(out, facet)
	}

	return out, nil
}

// ListWikiDestinations returns active wiki-bearing spaces with their active
// wiki page count. The base set is spaces whose space_type has an enabled
// wiki_type_configs row (§80 Wiki Types amendment — replaces the hardcoded
// geo+university level list). Optional level, parent, region, search and
// within filters narrow the result; subregions additionally constrains
// region-filtered rows (the compiled North/South America aliases). Level
// matches sp.level or the space_type slug. Within is a primary-space slug
// matched against the space_parent_spaces junction and parent_id, including descendants of the
// target (e.g. a state matches its cities' universities). When hasWiki is
// true, only spaces with at least one active wiki page are returned.
// §80 Reader UX: sort is the validated sort key ('name'|'page_count');
// pageLimit 0 renders the full (unpaginated) list — the LIMIT NULLIF treats
// 0 as ALL — while pageOffset only applies when pageLimit > 0.
func (s *Store) ListWikiDestinations(ctx context.Context, level, parentSlug, region string, subregions []string, search, within string, hasWiki, hasContent bool, sort string, pageLimit, pageOffset int32) ([]WikiDestination, error) {
	rows, err := s.read.ListWikiDestinations(ctx, gen.ListWikiDestinationsParams{
		Level:      level,
		Region:     region,
		Subregions: subregions,
		Search:     search,
		Parent:     parentSlug,
		Within:     within,
		HasWiki:    hasWiki,
		HasContent: hasContent,
		Sort:       sort,
		PageOffset: pageOffset,
		PageLimit:  pageLimit,
	})
	if err != nil {
		return nil, fmt.Errorf("wiki: list destinations: %w", err)
	}

	out := make([]WikiDestination, 0, len(rows))
	for _, r := range rows {
		out = append(out, WikiDestination{
			SpaceID:       r.ID,
			Slug:          r.Slug,
			Name:          r.Name,
			GeoCode:       r.GeoCode,
			Region:        r.Region,
			Level:         r.Level,
			LogoMediaID:   r.LogoMediaID,
			HeaderMediaID: r.HeaderImageID,
			Description:   r.Description,
			PageCount:     r.PageCount,
		})
	}

	return out, nil
}

// CountWikiDestinations returns the total matching the destinations filters
// (pre-pagination) for the §80 Reader UX `total` envelope field.
func (s *Store) CountWikiDestinations(ctx context.Context, level, parentSlug, region string, subregions []string, search, within string, hasWiki, hasContent bool) (int64, error) {
	total, err := s.read.CountWikiDestinations(ctx, gen.CountWikiDestinationsParams{
		Level:      level,
		Region:     region,
		Subregions: subregions,
		Search:     search,
		Parent:     parentSlug,
		Within:     within,
		HasWiki:    hasWiki,
		HasContent: hasContent,
	})
	if err != nil {
		return 0, fmt.Errorf("wiki: count destinations: %w", err)
	}

	return total, nil
}

// ListWikiTopicPages returns one page of the cross-space category listing
// plus the total row count under the same filter lattice (§80 Topics
// amendment). sort is pre-validated by the service: recent|popular|az.
// minWords is the §43 indexability floor — only pages whose latest
// approved revision meets it list (the guest-readable set).
func (s *Store) ListWikiTopicPages(ctx context.Context, category, level, region, search, sort string, page, limit, minWords int32) ([]topicPageRow, int64, error) {
	offset := (page - 1) * limit
	if offset < 0 {
		offset = 0
	}

	params := gen.ListWikiTopicPagesParams{
		Category:   category,
		MinWords:   minWords,
		Level:      level,
		Region:     region,
		Search:     search,
		Sort:       sort,
		PageOffset: offset,
		PageLimit:  limit,
	}

	rows, err := s.read.ListWikiTopicPages(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("wiki: topic pages: %w", err)
	}

	total, err := s.read.CountWikiTopicPages(ctx, gen.CountWikiTopicPagesParams{
		Category: category,
		MinWords: minWords,
		Level:    level,
		Region:   region,
		Search:   search,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("wiki: topic pages count: %w", err)
	}

	out := make([]topicPageRow, 0, len(rows))
	for _, r := range rows {
		row := topicPageRow{
			ID:         r.ID,
			Slug:       r.Slug,
			Title:      r.Title,
			IsFeatured: r.IsFeatured,
			UpdatedAt:  r.UpdatedAt,
			SpaceSlug:  r.SpaceSlug,
			SpaceName:  r.SpaceName,
			SpaceLevel: r.SpaceLevel,
			HelpfulUp:  r.HelpfulUp,
		}
		if r.GeoCode != nil {
			row.GeoCode = *r.GeoCode
		}

		out = append(out, row)
	}

	return out, total, nil
}

// LatestApprovedRevisionContents batch-fetches the newest approved
// non-fields revision body per page — one query per listing, never per row.
func (s *Store) LatestApprovedRevisionContents(ctx context.Context, pageIDs []pgtype.UUID) (map[pgtype.UUID]json.RawMessage, error) {
	if len(pageIDs) == 0 {
		return nil, nil
	}

	rows, err := s.read.GetLatestApprovedRevisionContents(ctx, pageIDs)
	if err != nil {
		return nil, fmt.Errorf("wiki: revision contents: %w", err)
	}

	out := make(map[pgtype.UUID]json.RawMessage, len(rows))
	for _, r := range rows {
		out[r.WikiPageID] = r.Content
	}

	return out, nil
}

// ListWikiTopicCounts aggregates wiki pages per category token across every
// enabled wiki type (§80 Topics amendment). Space-bound pages only — the join
// naturally excludes entity-bound pages, which are a /wiki/e surface.
// minWords is the §43 indexability floor the listing applies — counts and
// listings must agree or tiles advertise rows the topic page omits.
func (s *Store) ListWikiTopicCounts(ctx context.Context, minWords int32) ([]topicCountRow, error) {
	rows, err := s.read.ListWikiTopicCounts(ctx, minWords)
	if err != nil {
		return nil, fmt.Errorf("wiki: topic counts: %w", err)
	}

	out := make([]topicCountRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, topicCountRow{Category: r.Category, PageCount: r.PageCount, SpaceCount: r.SpaceCount})
	}

	return out, nil
}

// ListWikiTopicPresentation returns the label/icon presentation row per
// category token — the declaring row of the earliest-positioned enabled
// wiki type (§80 Topics amendment).
func (s *Store) ListWikiTopicPresentation(ctx context.Context) (map[string]topicPresentationRow, error) {
	rows, err := s.read.ListWikiTopicPresentation(ctx)
	if err != nil {
		return nil, fmt.Errorf("wiki: topic presentation: %w", err)
	}

	out := make(map[string]topicPresentationRow, len(rows))
	for _, r := range rows {
		row := topicPresentationRow{Label: r.Label}
		if r.Icon != nil {
			row.Icon = *r.Icon
		}

		out[r.Category] = row
	}

	return out, nil
}

// ListFeaturedDestinationCandidates returns the candidate pool for the §80
// Hub UX featured-destination carousel: every enabled destination ordered
// most prose-bearing-pages first (name tiebreak), capped at lim rows when
// lim > 0. hasContent applies the same guest prose filter as the directory.
// Curation ordering is the service layer's job — this is the raw pool.
func (s *Store) ListFeaturedDestinationCandidates(ctx context.Context, hasContent bool, lim int32) ([]WikiDestination, error) {
	rows, err := s.read.ListWikiFeaturedDestinationCandidates(ctx, gen.ListWikiFeaturedDestinationCandidatesParams{
		HasContent: hasContent,
		Lim:        lim,
	})
	if err != nil {
		return nil, fmt.Errorf("wiki: featured destination candidates: %w", err)
	}

	out := make([]WikiDestination, 0, len(rows))
	for _, r := range rows {
		out = append(out, WikiDestination{
			SpaceID:       r.ID,
			Slug:          r.Slug,
			Name:          r.Name,
			GeoCode:       r.GeoCode,
			Region:        r.Region,
			Level:         r.Level,
			LogoMediaID:   r.LogoMediaID,
			HeaderMediaID: r.HeaderImageID,
			Description:   r.Description,
			PageCount:     r.PageCount,
		})
	}

	return out, nil
}

// ListFeaturedDestinationsBySlugs backfills curated carousel pins that
// rank below the pool cutoff — without it a low-page-count curation drops
// silently. Same active/enabled/education-guard lattice as the pool query;
// hasContent keeps the guest prose filter honest for pins too.
func (s *Store) ListFeaturedDestinationsBySlugs(ctx context.Context, hasContent bool, slugs []string) ([]WikiDestination, error) {
	if len(slugs) == 0 {
		return nil, nil
	}

	rows, err := s.read.ListWikiFeaturedDestinationsBySlugs(ctx, gen.ListWikiFeaturedDestinationsBySlugsParams{
		Slugs:      slugs,
		HasContent: hasContent,
	})
	if err != nil {
		return nil, fmt.Errorf("wiki: featured destinations by slugs: %w", err)
	}

	out := make([]WikiDestination, 0, len(rows))
	for _, r := range rows {
		out = append(out, WikiDestination{
			SpaceID:       r.ID,
			Slug:          r.Slug,
			Name:          r.Name,
			GeoCode:       r.GeoCode,
			Region:        r.Region,
			Level:         r.Level,
			LogoMediaID:   r.LogoMediaID,
			HeaderMediaID: r.HeaderImageID,
			Description:   r.Description,
			PageCount:     r.PageCount,
		})
	}

	return out, nil
}

// WikiPageFeedbackCounts is the aggregated helpful-vote read for one page.
// MyVote is the viewer's current vote ("up"|"down"|"" — empty for guests
// and members who haven't voted).
type WikiPageFeedbackCounts struct {
	Up     int64
	Down   int64
	MyVote string
}

// UpsertPageFeedback records or switches the member's vote on a page.
func (s *Store) UpsertPageFeedback(ctx context.Context, pageID, userID pgtype.UUID, vote string) error {
	if _, err := s.write.UpsertWikiPageFeedback(ctx, gen.UpsertWikiPageFeedbackParams{
		WikiPageID: pageID,
		UserID:     userID,
		Vote:       vote,
	}); err != nil {
		return fmt.Errorf("wiki: upsert page feedback: %w", err)
	}

	return nil
}

// DeletePageFeedback retracts the member's vote (no-op when none exists).
func (s *Store) DeletePageFeedback(ctx context.Context, pageID, userID pgtype.UUID) error {
	if err := s.write.DeleteWikiPageFeedback(ctx, gen.DeleteWikiPageFeedbackParams{
		WikiPageID: pageID,
		UserID:     userID,
	}); err != nil {
		return fmt.Errorf("wiki: delete page feedback: %w", err)
	}

	return nil
}

// GetPageViewerVote returns the member's current vote; pgx.ErrNoRows when
// they haven't voted.
func (s *Store) GetPageViewerVote(ctx context.Context, pageID, userID pgtype.UUID) (string, error) {
	vote, err := s.read.GetWikiPageViewerVote(ctx, gen.GetWikiPageViewerVoteParams{
		WikiPageID: pageID,
		UserID:     userID,
	})
	if err != nil {
		return "", err
	}

	return vote, nil
}

// GetPageFeedbackCounts aggregates up/down votes plus the viewer's own
// (viewerID invalid → MyVote empty).
func (s *Store) GetPageFeedbackCounts(ctx context.Context, pageID, viewerID pgtype.UUID) (WikiPageFeedbackCounts, error) {
	row, err := s.read.GetWikiPageFeedbackCounts(ctx, pageID)
	if err != nil {
		return WikiPageFeedbackCounts{}, fmt.Errorf("wiki: page feedback counts: %w", err)
	}

	out := WikiPageFeedbackCounts{Up: row.UpCount, Down: row.DownCount}

	if viewerID.Valid {
		if vote, verr := s.GetPageViewerVote(ctx, pageID, viewerID); verr == nil {
			out.MyVote = vote
		} else if !errors.Is(verr, pgx.ErrNoRows) {
			return WikiPageFeedbackCounts{}, fmt.Errorf("wiki: page viewer vote: %w", verr)
		}
	}

	return out, nil
}

// GetApprovedRevision returns the latest approved revision for a wiki page.
// kind='fields' revisions are excluded: they carry no prose (content='{}') and
// approving one must never replace the page's body (§80 community field ops).
func (s *Store) GetApprovedRevision(ctx context.Context, pageID pgtype.UUID) (WikiRevision, error) {
	r, err := s.read.GetApprovedWikiRevision(ctx, pageID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return WikiRevision{}, pgx.ErrNoRows
		}

		return WikiRevision{}, fmt.Errorf("wiki: get approved revision: %w", err)
	}

	return revisionFromApprovedRow(r), nil
}

// GetApprovedRevisionForLifecycle reads the latest approved prose revision
// through the writer pool. Approval lifecycle hooks run immediately after
// commit; reading the replica there can lose the just-approved revision to
// replication lag and skip the search/RAG refresh permanently.
func (s *Store) GetApprovedRevisionForLifecycle(ctx context.Context, pageID pgtype.UUID) (WikiRevision, error) {
	r, err := s.write.GetApprovedWikiRevision(ctx, pageID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return WikiRevision{}, pgx.ErrNoRows
		}

		return WikiRevision{}, fmt.Errorf("wiki: get approved revision for lifecycle: %w", err)
	}

	return revisionFromApprovedRow(r), nil
}

// ListRevisions returns the revision history for a wiki page (all statuses).
func (s *Store) ListRevisions(ctx context.Context, pageID pgtype.UUID, limit, offset int32) ([]WikiRevision, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if limit > 100 {
		limit = 100
	}

	rows, err := s.read.ListWikiRevisions(ctx, gen.ListWikiRevisionsParams{
		PageID:    pageID,
		OffsetVal: offset,
		LimitVal:  limit,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("wiki: list revisions: %w", err)
	}

	out := make([]WikiRevision, 0, len(rows))
	for _, r := range rows {
		out = append(out, revisionFromListRow(r))
	}

	total, err := s.read.CountWikiRevisionsByPage(ctx, pageID)
	if err != nil {
		return nil, 0, fmt.Errorf("wiki: count revisions: %w", err)
	}

	return out, total, nil
}

// ErrDuplicateContent is returned when a submitted revision has the same
// normalized content_hash as an existing revision for the same page (Rule 12).
// Callers should map this to a 409 duplicate_content API error.
var ErrDuplicateContent = errors.New("wiki: duplicate content")

// ErrRevisionNotPending is returned when an approve/reject targets a
// revision that does not exist or is no longer pending. Handlers map it to
// a 409 conflict (the revision was already reviewed) or 404 when the ID is
// unknown — the store cannot distinguish the two, so handlers surface 409.
var ErrRevisionNotPending = errors.New("wiki: revision not found or not pending")

// ErrPageExists is returned when a wiki page with the same slug already
// exists in the same space.
var ErrPageExists = errors.New("wiki page already exists")

// revisionContentHash computes the dedupe hash for a revision (Rule 12):
// plain text extracted from the TipTap body plus a NUL-separated ops payload.
// Appending the ops bytes keeps idx_wiki_revisions_page_hash deduping
// identical submissions while preventing fields-only revisions (empty prose)
// from all colliding on the hash of an empty document.
// Ref: japaconnect-engineering/AGENTS.md Rule 12.
func revisionContentHash(body, ops []byte) string {
	// Normalize here (not just in insertRevision) so every caller hashes the
	// same input whether ops arrives as nil or []byte("[]").
	if len(ops) == 0 {
		ops = []byte("[]")
	}

	plainText := rag.ExtractPlainText(string(body))

	return contentpkg.ComputeContentHash(plainText + "\x00" + string(ops))
}

// isDupContentErr maps a unique-violation on idx_wiki_revisions_page_hash.
func isDupContentErr(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" &&
		strings.Contains(pgErr.ConstraintName, "wiki_revisions_page_hash")
}

// SubmitRevision inserts a new pending revision. pageID may be an invalid
// pgtype.UUID for page-less ops revisions (§80 community field ops); kind is
// content|fields|mixed; body may be empty for fields-only revisions (stored
// as '{}'::jsonb); ops is the marshaled FieldOp array ('[]' when nil).
// BUG-002: computes content_hash (Rule 12) and rejects duplicate no-op edits
// with ErrDuplicateContent when the unique index idx_wiki_revisions_page_hash
// conflicts.
func (s *Store) SubmitRevision(ctx context.Context, pageID, userID pgtype.UUID, kind string, body, ops []byte, summary string, targetType *string, targetID pgtype.UUID) (pgtype.UUID, error) {
	return s.insertRevision(ctx, s.write, pageID, userID, kind, body, ops, summary, targetType, targetID, false, "", "")
}

// SubmitAIRevision inserts a pending revision flagged as AI-generated
// (ai_generated, ai_model, ai_prompt_hash) — used by GenerateDraft
// (ADR-088 HITL pipeline). Ops revisions never carry AI provenance, so this
// always records kind='content' with an empty ops array.
func (s *Store) SubmitAIRevision(ctx context.Context, pageID, userID pgtype.UUID, body []byte, summary, aiModel, aiPromptHash string) (pgtype.UUID, error) {
	return s.insertRevision(ctx, s.write, pageID, userID, "content", body, nil, summary, nil, pgtype.UUID{}, true, aiModel, aiPromptHash)
}

// insertRevision is the shared INSERT for SubmitRevision/SubmitAIRevision.
// It takes the Queries facade so callers inside a transaction can pass
// s.write.WithTx(tx).
func (s *Store) insertRevision(ctx context.Context, q *gen.Queries, pageID, userID pgtype.UUID, kind string, body, ops []byte, summary string, targetType *string, targetID pgtype.UUID, aiGenerated bool, aiModel, aiPromptHash string) (pgtype.UUID, error) {
	var summaryPtr *string
	if summary != "" {
		summaryPtr = &summary
	}

	var aiModelPtr, aiPromptHashPtr *string
	if aiModel != "" {
		aiModelPtr = &aiModel
	}

	if aiPromptHash != "" {
		aiPromptHashPtr = &aiPromptHash
	}

	if kind == "" {
		kind = "content"
	}

	// content is NOT NULL — fields-only revisions store an empty doc so
	// ::text excerpt rendering keeps working.
	if len(body) == 0 {
		body = []byte("{}")
	}

	// ops is NOT NULL DEFAULT '[]' — normalize nil to an empty array so the
	// content_hash input is stable whether callers pass nil or []byte("[]").
	if len(ops) == 0 {
		ops = []byte("[]")
	}

	// BUG-002: compute content_hash per Rule 12 (see revisionContentHash).
	contentHash := revisionContentHash(body, ops)

	revID, err := q.InsertWikiRevision(ctx, gen.InsertWikiRevisionParams{
		WikiPageID:       pageID,
		Kind:             kind,
		Content:          body,
		Ops:              ops,
		Summary:          summaryPtr,
		TargetEntityType: targetType,
		TargetEntityID:   targetID,
		SubmittedBy:      userID,
		AiGenerated:      aiGenerated,
		AiModel:          aiModelPtr,
		AiPromptHash:     aiPromptHashPtr,
		ContentHash:      &contentHash,
	})
	if err != nil {
		if isDupContentErr(err) {
			return pgtype.UUID{}, ErrDuplicateContent
		}

		return pgtype.UUID{}, fmt.Errorf("wiki: submit revision: %w", err)
	}

	return revID, nil
}

// ApproveRevision marks a revision as approved and stamps the reviewer.
// Also updates the wiki_page's updated_at. Returns the approved revision's
// content (TipTap JSON) so the caller can enqueue RAG indexing (B8).
func (s *Store) ApproveRevision(ctx context.Context, revID, pageID, reviewerID pgtype.UUID, reviewNotes string) ([]byte, error) {
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("wiki: approve: begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	q := s.write.WithTx(tx)

	var notesPtr *string
	if reviewNotes != "" {
		notesPtr = &reviewNotes
	}

	content, err := q.ApproveWikiRevision(ctx, gen.ApproveWikiRevisionParams{
		ReviewedBy:      reviewerID,
		HitlReviewNotes: notesPtr,
		ID:              revID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrRevisionNotPending
		}

		return nil, fmt.Errorf("wiki: approve: update revision: %w", err)
	}

	if err := q.UpdateWikiPageTouched(ctx, pageID); err != nil {
		return nil, fmt.Errorf("wiki: approve: update page: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("wiki: approve: commit: %w", err)
	}

	return content, nil
}

// RejectRevision marks a revision as rejected and stamps the reviewer.
// Returns ErrRevisionNotPending when the revision is missing or already
// reviewed — the UPDATE's status='pending' guard matches zero rows.
func (s *Store) RejectRevision(ctx context.Context, revID, reviewerID pgtype.UUID, reviewNotes string) error {
	var notesPtr *string
	if reviewNotes != "" {
		notesPtr = &reviewNotes
	}

	n, err := s.write.RejectWikiRevision(ctx, gen.RejectWikiRevisionParams{
		ReviewedBy:      reviewerID,
		HitlReviewNotes: notesPtr,
		ID:              revID,
	})
	if err != nil {
		return fmt.Errorf("wiki: reject revision: %w", err)
	}

	if n == 0 {
		return ErrRevisionNotPending
	}

	return nil
}

// GetRevision returns a single revision row by ID (any kind/status), with
// submitter/reviewer usernames resolved like ListRevisions.
func (s *Store) GetRevision(ctx context.Context, revID pgtype.UUID) (WikiRevision, error) {
	r, err := s.read.GetWikiRevision(ctx, revID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return WikiRevision{}, pgx.ErrNoRows
		}

		return WikiRevision{}, fmt.Errorf("wiki: get revision: %w", err)
	}

	return revisionFromGetRow(r), nil
}

// BeginTx opens a writer-pool transaction for multi-statement wiki writes —
// used by the service's ops-approval path where the revision status flip and
// the field-ops application must commit or roll back atomically (§80).
func (s *Store) BeginTx(ctx context.Context) (pgx.Tx, error) {
	return s.pool.Writer.Begin(ctx)
}

// ApproveRevisionByID marks a revision as approved by revision ID alone —
// used by the revision-keyed review routes where the caller may not know the
// host page (page-less ops revisions have NULL wiki_page_id, §80). Returns
// the full approved row (kind + ops + content) so the caller can apply ops
// and enqueue propagation. The host page's updated_at is bumped when the
// revision is page-bound.
func (s *Store) ApproveRevisionByID(ctx context.Context, revID, reviewerID pgtype.UUID, reviewNotes string) (WikiRevision, error) {
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return WikiRevision{}, fmt.Errorf("wiki: approve: begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	r, err := s.ApproveRevisionTx(ctx, tx, revID, reviewerID, reviewNotes)
	if err != nil {
		return WikiRevision{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return WikiRevision{}, fmt.Errorf("wiki: approve: commit: %w", err)
	}

	// Approval is what makes prose public. The hook must live at the store
	// boundary too because super-admin submission paths auto-approve through
	// Store.ApproveRevisionByID directly, bypassing Service.ReviewRevision.
	// Fields-only approvals do not alter the searchable prose document.
	if s.pageLifecycleHook != nil && r.WikiPageID.Valid && r.Kind != "fields" {
		s.pageLifecycleHook(ctx, r.WikiPageID)
	}

	return r, nil
}

// ApproveRevisionTx is the transaction-scoped core of ApproveRevisionByID.
// Callers supplying their own transaction (e.g. the service's
// approve+applyOps path in service_fields.go) share one atomic commit between
// the status flip and the field mutations. Marks the revision approved (it
// must be pending), stamps the reviewer, bumps the host page's updated_at
// when the revision is page-bound, and returns the updated row.
func (s *Store) ApproveRevisionTx(ctx context.Context, tx pgx.Tx, revID, reviewerID pgtype.UUID, reviewNotes string) (WikiRevision, error) {
	var notesPtr *string
	if reviewNotes != "" {
		notesPtr = &reviewNotes
	}

	q := s.write.WithTx(tx)

	r, err := q.ApproveWikiRevisionByID(ctx, gen.ApproveWikiRevisionByIDParams{
		ReviewedBy:      reviewerID,
		HitlReviewNotes: notesPtr,
		ID:              revID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return WikiRevision{}, ErrRevisionNotPending
		}

		return WikiRevision{}, fmt.Errorf("wiki: approve: update revision: %w", err)
	}

	rev := revisionFromApproveRow(r)

	if rev.WikiPageID.Valid {
		if err := q.UpdateWikiPageTouched(ctx, rev.WikiPageID); err != nil {
			return WikiRevision{}, fmt.Errorf("wiki: approve: update page: %w", err)
		}

		// History retention: keep the 5 newest approved revisions (current
		// edition + last 4 — same window as §44 amendment 5 for doc pages).
		// Pending submissions are never pruned; soft-delete per Rule 11.
		if err := q.PruneWikiRevisions(ctx, rev.WikiPageID); err != nil {
			return WikiRevision{}, fmt.Errorf("wiki: approve: prune revisions: %w", err)
		}
	}

	return rev, nil
}

// RejectRevisionByID marks a revision as rejected by revision ID alone —
// the revision-keyed counterpart used by the admin review queue (§80).
// RejectRevision already keys on revision ID, so this delegates to it.
func (s *Store) RejectRevisionByID(ctx context.Context, revID, reviewerID pgtype.UUID, reviewNotes string) error {
	return s.RejectRevision(ctx, revID, reviewerID, reviewNotes)
}

// ClearRevisions soft-deletes a page's resolved revision history and
// returns how many rows were cleared (wiki.manage; §44 amendment 5 parity
// with doc pages). Pending submissions are never touched — they resolve
// through review, not history clearing. pgx.ErrNoRows = page missing.
func (s *Store) ClearRevisions(ctx context.Context, pageID pgtype.UUID) (int64, error) {
	exists, err := s.read.WikiPageExists(ctx, pageID)
	if err != nil {
		return 0, fmt.Errorf("wiki: clear revisions: exists probe: %w", err)
	}

	if !exists {
		return 0, pgx.ErrNoRows
	}

	n, err := s.write.ClearWikiRevisions(ctx, pageID)
	if err != nil {
		return 0, fmt.Errorf("wiki: clear revisions: %w", err)
	}

	return n, nil
}

// SetApplyError records an ops-application failure on a revision (§80). It
// runs outside the failed approve transaction — the status flip and ops
// mutations roll back, but the failure reason persists so the admin queue
// can show why the revision cannot be approved. Errors are swallowed by
// callers (best-effort observability, never blocks the real error return).
func (s *Store) SetApplyError(ctx context.Context, revID pgtype.UUID, applyErr string) error {
	if err := s.write.SetWikiRevisionApplyError(ctx, gen.SetWikiRevisionApplyErrorParams{
		ApplyError: &applyErr,
		ID:         revID,
	}); err != nil {
		return fmt.Errorf("wiki: set apply error: %w", err)
	}

	return nil
}

// ListRevisionsByTarget returns revisions (all statuses, newest first)
// targeting a specific entity via target_entity_type + target_entity_id.
func (s *Store) ListRevisionsByTarget(ctx context.Context, entityType string, entityID pgtype.UUID, limit, offset int32) ([]WikiRevision, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if limit > 100 {
		limit = 100
	}

	rows, err := s.read.ListWikiRevisionsByTarget(ctx, gen.ListWikiRevisionsByTargetParams{
		TargetEntityType: &entityType,
		TargetEntityID:   entityID,
		OffsetVal:        offset,
		LimitVal:         limit,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("wiki: list revisions by target: %w", err)
	}

	out := make([]WikiRevision, 0, len(rows))
	for _, r := range rows {
		out = append(out, revisionFromByTargetRow(r))
	}

	total, err := s.read.CountWikiRevisionsByTarget(ctx, gen.CountWikiRevisionsByTargetParams{
		TargetEntityType: &entityType,
		TargetEntityID:   entityID,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("wiki: count revisions by target: %w", err)
	}

	return out, total, nil
}

// AdminListRevisions returns revisions for the admin review queue. kind,
// status, and q are optional filters — an empty string means no filter.
// sort is a whitelisted "key:dir" token ("created_at:asc|desc"); anything
// else falls through to the created_at DESC default (§80 community field
// ops review).
func (s *Store) AdminListRevisions(ctx context.Context, kind, status, q, sort, deleted string, limit, offset int32) ([]WikiRevision, int64, error) {
	if limit <= 0 {
		limit = 20
	}

	if limit > 200 {
		limit = 200
	}

	if offset < 0 {
		offset = 0
	}

	rows, err := s.read.AdminListWikiRevisions(ctx, gen.AdminListWikiRevisionsParams{
		Kind:      kind,
		Status:    status,
		Q:         q,
		Sort:      sort,
		Deleted:   deleted,
		OffsetVal: offset,
		LimitVal:  limit,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("wiki: admin list revisions: %w", err)
	}

	out := make([]WikiRevision, 0, len(rows))
	for _, r := range rows {
		out = append(out, revisionFromAdminRow(r))
	}

	total, err := s.read.AdminCountWikiRevisions(ctx, gen.AdminCountWikiRevisionsParams{
		Kind:    kind,
		Status:  status,
		Q:       q,
		Deleted: deleted,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("wiki: admin count revisions: %w", err)
	}

	return out, total, nil
}

// CountPendingByTarget returns the number of pending revisions targeting an
// entity — used to surface "N pending" badges on the entity fields panel.
func (s *Store) CountPendingByTarget(ctx context.Context, entityType string, entityID pgtype.UUID) (int64, error) {
	n, err := s.read.CountPendingRevisionsByTarget(ctx, gen.CountPendingRevisionsByTargetParams{
		TargetEntityType: &entityType,
		TargetEntityID:   entityID,
	})
	if err != nil {
		return 0, fmt.Errorf("wiki: count pending by target: %w", err)
	}

	return n, nil
}

// FindHostPageID returns the first active wiki page for a space+category —
// the "host page" an entity-bound ops revision attaches to when the entity
// is space-backed (§80). Returns pgx.ErrNoRows when no page matches.
func (s *Store) FindHostPageID(ctx context.Context, spaceID pgtype.UUID, category string) (pgtype.UUID, error) {
	id, err := s.read.FindWikiHostPage(ctx, gen.FindWikiHostPageParams{
		SpaceID:  spaceID,
		Category: category,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, pgx.ErrNoRows
		}

		return pgtype.UUID{}, fmt.Errorf("wiki: find host page: %w", err)
	}

	return id, nil
}

// GetSpaceTypeRef returns the space_type id and slug for a space — needed to
// resolve entity_class tokens for space-backed field group assignments
// (§06/§80): seeded assignments use space_type:{slug} and the class-wide
// space_type token, while ops-created rows may use space_type:{id}.
func (s *Store) GetSpaceTypeRef(ctx context.Context, spaceID pgtype.UUID) (pgtype.UUID, string, string, error) {
	r, err := s.read.GetSpaceTypeRef(ctx, spaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, "", "", pgx.ErrNoRows
		}

		return pgtype.UUID{}, "", "", fmt.Errorf("wiki: get space type ref: %w", err)
	}

	return r.SpaceTypeID, r.SpaceTypeSlug, r.Level, nil
}

// UpdatePage updates wiki page admin-managed fields (lock, feature, active,
// data entity binding). dataEntityType binds the page to a child entity
// class (§80 community field ops); an empty string clears it to NULL.
func (s *Store) UpdatePage(ctx context.Context, pageID pgtype.UUID, isLocked, isFeatured, isActive *bool, dataEntityType *string, position *int32) error {
	var detVal any
	if dataEntityType != nil {
		detVal = *dataEntityType
	}

	affected, err := s.write.UpdateWikiPage(ctx, gen.UpdateWikiPageParams{
		IsLocked:             isLocked,
		IsFeatured:           isFeatured,
		IsActive:             isActive,
		Position:             position,
		UpdateDataEntityType: dataEntityType != nil,
		DataEntityType:       detVal,
		ID:                   pageID,
	})
	if err != nil {
		return fmt.Errorf("wiki: update page: %w", err)
	}

	if affected == 0 {
		return pgx.ErrNoRows
	}

	// Only is_active/is_locked flip is_japabot_indexed — is_featured,
	// data_entity_type and position leave the flag alone.
	if s.pageLifecycleHook != nil && (isActive != nil || isLocked != nil) {
		s.pageLifecycleHook(ctx, pageID)
	}

	// is_active alone gates the public thread — is_locked leaves the page
	// readable, so its anchor stays.
	if s.threadAnchorHook != nil && isActive != nil {
		s.threadAnchorHook(ctx, pageID)
	}

	return nil
}

// ErrPageNotDeleted is returned by HardDeleteWikiPage when the page exists
// but is not soft-deleted — permanent removal requires a prior soft delete
// (§80).
var ErrPageNotDeleted = errors.New("wiki page is not soft-deleted")

// DeleteWikiPage soft-deletes a wiki page: deleted_at is stamped and
// is_active flips false so every public reader excludes it. Returns
// pgx.ErrNoRows when the page is missing or already deleted.
// GetPageCreator returns wiki_pages.created_by (NULL on seeded rows) —
// used to author the page's thread anchor on first approval.
func (s *Store) GetPageCreator(ctx context.Context, pageID pgtype.UUID) (pgtype.UUID, error) {
	id, err := s.read.GetWikiPageCreatorID(ctx, pageID)
	if err != nil {
		return pgtype.UUID{}, err
	}
	return id, nil
}

func (s *Store) DeleteWikiPage(ctx context.Context, pageID pgtype.UUID) error {
	affected, err := s.write.SoftDeleteWikiPage(ctx, pageID)
	if err != nil {
		return fmt.Errorf("wiki: soft delete page: %w", err)
	}

	if affected == 0 {
		return pgx.ErrNoRows
	}

	if s.pageLifecycleHook != nil {
		s.pageLifecycleHook(ctx, pageID)
	}
	if s.threadAnchorHook != nil {
		s.threadAnchorHook(ctx, pageID)
	}

	return nil
}

// HardDeleteWikiPage permanently removes a soft-deleted page; revisions
// cascade via ON DELETE CASCADE. Returns pgx.ErrNoRows when the page does
// not exist and ErrPageNotDeleted when it exists but is still live.
func (s *Store) HardDeleteWikiPage(ctx context.Context, pageID pgtype.UUID) error {
	affected, err := s.write.HardDeleteWikiPage(ctx, pageID)
	if err != nil {
		return fmt.Errorf("wiki: hard delete page: %w", err)
	}

	if affected == 0 {
		exists, err := s.read.WikiPageExists(ctx, pageID)
		if err != nil {
			return fmt.Errorf("wiki: check page exists: %w", err)
		}

		if !exists {
			return pgx.ErrNoRows
		}

		return ErrPageNotDeleted
	}

	if s.pageLifecycleHook != nil {
		s.pageLifecycleHook(ctx, pageID)
	}
	if s.threadAnchorHook != nil {
		s.threadAnchorHook(ctx, pageID)
	}

	return nil
}

// ErrRevisionNotDeleted is returned by HardDeleteWikiRevision when the
// revision exists but is still live — force delete only applies to
// already-soft-deleted rows (Rule 11).
var ErrRevisionNotDeleted = errors.New("wiki revision is not soft-deleted")

// DeleteWikiRevision marks a revision deleted_at. Rows-affected zero means
// the row is missing or already deleted — the caller maps pgx.ErrNoRows to
// 404; a double-delete is treated as not found like SoftDeleteWikiPage.
func (s *Store) DeleteWikiRevision(ctx context.Context, revID pgtype.UUID) error {
	affected, err := s.write.SoftDeleteWikiRevision(ctx, revID)
	if err != nil {
		return fmt.Errorf("wiki: soft delete revision: %w", err)
	}

	if affected == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// HardDeleteWikiRevision permanently removes a soft-deleted revision. It
// returns pgx.ErrNoRows when the revision does not exist and
// ErrRevisionNotDeleted when it exists but is still live.
func (s *Store) HardDeleteWikiRevision(ctx context.Context, revID pgtype.UUID) error {
	affected, err := s.write.HardDeleteWikiRevision(ctx, revID)
	if err != nil {
		return fmt.Errorf("wiki: hard delete revision: %w", err)
	}

	if affected == 0 {
		exists, err := s.read.WikiRevisionExists(ctx, revID)
		if err != nil {
			return fmt.Errorf("wiki: check revision exists: %w", err)
		}

		if !exists {
			return pgx.ErrNoRows
		}

		return ErrRevisionNotDeleted
	}

	return nil
}

// GetSpaceBySlug resolves a wiki-bearing space slug to its ID and display
// name — the space's type must have an enabled wiki_type_configs row
// (§80 Wiki Types amendment). The name feeds the {name} token in lazy
// template/category labels. Returns pgx.ErrNoRows if the space does not
// exist or its type has no wiki.
func (s *Store) GetSpaceBySlug(ctx context.Context, spaceSlug string) (pgtype.UUID, string, error) {
	r, err := s.read.GetWikiSpaceBySlug(ctx, spaceSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, "", pgx.ErrNoRows
		}

		return pgtype.UUID{}, "", fmt.Errorf("wiki: get space by slug: %w", err)
	}

	return r.ID, r.Name, nil
}

// ResolveSpaceCurrencyCode returns the ISO 4217 currency code of the
// space's country context (§58 "Country → currency linkage"): the
// country-level ancestor's currency_code for geo-chained spaces, or — for
// spaces outside the geo chain whose geo_code is a country ISO (e.g.
// university spaces carry 'CA') — that country's currency_code. Display
// context only: inactive currencies resolve fine since name/symbol are
// read-side data. Empty string when no country resolves.
func (s *Store) ResolveSpaceCurrencyCode(ctx context.Context, spaceID pgtype.UUID) (string, error) {
	code, err := s.read.GetSpaceCountryCurrencyCode(ctx, spaceID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("wiki: space currency: ancestor walk: %w", err)
	}

	if code != nil && *code != "" {
		return *code, nil
	}

	// Fallback: non-geo spaces (e.g. universities) carry the country ISO in
	// geo_code — resolve it to the country space's currency_code.
	space, err := s.read.GetSpaceByID(ctx, spaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}

		return "", fmt.Errorf("wiki: space currency: get space: %w", err)
	}

	if space.GeoCode == nil || *space.GeoCode == "" {
		return "", nil
	}

	country, err := s.read.GetSpaceByGeoCode(ctx, space.GeoCode)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}

		return "", fmt.Errorf("wiki: space currency: geo lookup: %w", err)
	}

	if country.CurrencyCode == nil {
		return "", nil
	}

	return *country.CurrencyCode, nil
}

// CurrencyDisplayName returns the currencies.name for a code — the
// display value for default_source:"space_currency" text fields.
// Empty string when the code is unknown.
func (s *Store) CurrencyDisplayName(ctx context.Context, code string) string {
	c, err := s.read.GetCurrencyByCode(ctx, code)
	if err != nil || c.Name == "" {
		return ""
	}

	return c.Name
}

// ListSeedSpaceIDs returns the IDs of all active spaces whose wiki type
// opts into stub seeding (wiki_type_configs.seed_stubs) — the seed set for
// the wiki:seed_stub_pages fan-out (§80 Wiki Types amendment; replaces the
// country-only list).
func (s *Store) ListSeedSpaceIDs(ctx context.Context) ([]pgtype.UUID, error) {
	ids, err := s.read.ListWikiSeedSpaceIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("wiki: list seed spaces: %w", err)
	}

	return ids, nil
}

// IsUniversitySpaceBySlug reports whether the slug resolves to an active
// university space — level = 'university' on an education-typed row
// (§05 amendment). Unknown slugs return false.
func (s *Store) IsUniversitySpaceBySlug(ctx context.Context, spaceSlug string) (bool, error) {
	isUni, err := s.read.IsUniversitySpaceBySlug(ctx, spaceSlug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}

		return false, fmt.Errorf("wiki: is university space: %w", err)
	}

	return isUni, nil
}

// GetSpaceByID resolves a wiki-bearing space ID to its slug and level —
// the space's type must have an enabled wiki_type_configs row. Returns
// pgx.ErrNoRows if the space does not exist or its type has no wiki.
func (s *Store) GetSpaceByID(ctx context.Context, spaceID pgtype.UUID) (slug, level string, err error) {
	r, err := s.read.GetWikiSpaceByID(ctx, spaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", pgx.ErrNoRows
		}

		return "", "", fmt.Errorf("wiki: get space by id: %w", err)
	}

	return r.Slug, r.Level, nil
}

// CreatePage creates a new wiki page. Used by the admin generate endpoint
// and the space activation seed job.
func (s *Store) CreatePage(ctx context.Context, spaceID, createdBy pgtype.UUID, slug, title, category string) (pgtype.UUID, error) {
	return s.createPageBound(ctx, s.write, spaceID, createdBy, slug, title, category, pgtype.UUID{}, pgtype.UUID{}, 0)
}

// createPageBound is createPage with the page-template binding + sibling
// position (§80 Hierarchical UX). pageTemplateID/fieldGroupID are the
// resolved template binding — an invalid UUID stores NULL (freeform page).
func (s *Store) createPageBound(ctx context.Context, q *gen.Queries, spaceID, createdBy pgtype.UUID, slug, title, category string, pageTemplateID, fieldGroupID pgtype.UUID, position int32) (pgtype.UUID, error) {
	pageID, err := q.CreateWikiPage(ctx, gen.CreateWikiPageParams{
		SpaceID:        spaceID,
		Slug:           slug,
		Title:          title,
		Category:       category,
		CreatedBy:      createdBy,
		PageTemplateID: pageTemplateID,
		FieldGroupID:   fieldGroupID,
		Position:       position,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, ErrPageExists
		}

		return pgtype.UUID{}, fmt.Errorf("wiki: create page: %w", err)
	}

	return pageID, nil
}

// CreatePageWithRevision creates a new wiki page and its initial pending
// revision inside a single transaction.
func (s *Store) CreatePageWithRevision(ctx context.Context, spaceID, userID pgtype.UUID, slug, title, category string, content []byte, summary string, pageTemplateID, fieldGroupID pgtype.UUID, position int32) (pageID, revID pgtype.UUID, err error) {
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("wiki: create page tx: %w", err)
	}
	defer tx.Rollback(ctx)

	q := s.write.WithTx(tx)

	// Insert the page, ignoring duplicate (space_id, slug).
	pageIDResult, err := s.createPageBound(ctx, q, spaceID, userID, slug, title, category, pageTemplateID, fieldGroupID, position)
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, err
	}

	// Compute content_hash per Rule 12 — same pipeline as insertRevision
	// (plain text + NUL + ops) so a later identical SubmitRevision still
	// dedupes against this initial revision.
	contentHash := revisionContentHash(content, nil)

	var summaryPtr *string
	if summary != "" {
		summaryPtr = &summary
	}

	// Insert the initial pending revision.
	revIDResult, err := q.InsertInitialWikiRevision(ctx, gen.InsertInitialWikiRevisionParams{
		WikiPageID:  pageIDResult,
		Content:     content,
		Summary:     summaryPtr,
		SubmittedBy: userID,
		ContentHash: &contentHash,
	})
	if err != nil {
		if isDupContentErr(err) {
			return pgtype.UUID{}, pgtype.UUID{}, ErrDuplicateContent
		}

		return pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("wiki: create page revision: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("wiki: create page commit: %w", err)
	}

	return pageIDResult, revIDResult, nil
}

// AdminListPagesFilter holds filter parameters for the admin page list.
type AdminListPagesFilter struct {
	SpaceID    pgtype.UUID
	DestSlug   string // destination filter by space slug (admin UI sends ?dest=)
	Category   string
	IsLocked   *bool
	IsFeatured *bool
	IsActive   *bool
	// Status filters the LATEST revision's status (pending|approved|
	// rejected) — the review queue's "pages with pending work" filter.
	Status string
	Q      string
	Sort   string // "<key>:<dir>" — whitelisted CASE keys in the query
	// Deleted selects the soft-delete scope (§80): '' excludes deleted rows,
	// 'only' returns just them, 'all' includes both.
	Deleted string
	Limit   int32
	Offset  int32
}

// AdminListPages returns all wiki pages for admin management (paginated).
// Each row includes the latest revision's id, status, and an excerpt so the
// admin review queue can gate Approve/Reject actions (B1).
func (s *Store) AdminListPages(ctx context.Context, f AdminListPagesFilter) ([]AdminWikiPageWithSpace, int64, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}

	if limit > 200 {
		limit = 200
	}

	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	var spaceID pgtype.UUID
	if f.SpaceID.Valid {
		spaceID = f.SpaceID
	}

	rows, err := s.read.AdminListWikiPages(ctx, gen.AdminListWikiPagesParams{
		SpaceID:    spaceID,
		DestSlug:   f.DestSlug,
		Category:   f.Category,
		IsLocked:   f.IsLocked,
		IsFeatured: f.IsFeatured,
		IsActive:   f.IsActive,
		Status:     f.Status,
		Q:          f.Q,
		Sort:       f.Sort,
		Deleted:    f.Deleted,
		OffsetVal:  offset,
		LimitVal:   limit,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("wiki: admin list pages: %w", err)
	}

	out := make([]AdminWikiPageWithSpace, 0, len(rows))

	for _, r := range rows {
		p := AdminWikiPageWithSpace{
			WikiPageWithSpace: mapWikiPage(
				r.ID, r.SpaceID, r.Slug, r.Title, r.Category,
				r.IsActive, r.IsFeatured, r.IsLocked, r.CreatedBy,
				r.CreatedAt, r.UpdatedAt, r.IsJapabotIndexed,
				r.DataEntityType, r.PageTemplateID, r.FieldGroupID,
				r.Position, r.SpaceSlug, r.SpaceName,
			),
		}
		if r.LatestRevisionID.Valid {
			p.LatestRevisionID = &r.LatestRevisionID
		}

		p.LatestRevisionStatus = strPtrOrNil(r.LatestRevisionStatus)
		p.Excerpt = strPtrOrNil(r.Excerpt)
		p.LatestRevisionAiGenerated = r.LatestRevisionAiGenerated
		p.LatestRevisionAiModel = r.LatestRevisionAiModel
		p.FieldGroupSlug = r.FieldGroupSlug
		p.FieldGroupName = r.FieldGroupName
		p.DeletedAt = r.DeletedAt

		out = append(out, p)
	}

	total, err := s.read.AdminCountWikiPages(ctx, gen.AdminCountWikiPagesParams{
		SpaceID:    spaceID,
		DestSlug:   f.DestSlug,
		Category:   f.Category,
		IsLocked:   f.IsLocked,
		IsFeatured: f.IsFeatured,
		IsActive:   f.IsActive,
		Status:     f.Status,
		Q:          f.Q,
		Deleted:    f.Deleted,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("wiki: admin count pages: %w", err)
	}

	return out, total, nil
}

// ---------------------------------------------------------------------------
// Hierarchy reads (§80 Hierarchical UX & Itemized Pricing amendment)
// ---------------------------------------------------------------------------

// WikiSibling is one sibling page in a category's Prev/Next ordering.
type WikiSibling struct {
	ID        pgtype.UUID
	Slug      string
	Title     string
	Position  int32
	CreatedAt pgtype.Timestamptz
}

// ListPageSiblings returns a space's pages inside one category in display
// order — the Prev/Next navigation set.
func (s *Store) ListPageSiblings(ctx context.Context, spaceID pgtype.UUID, category string) ([]WikiSibling, error) {
	rows, err := s.read.ListWikiPageSiblings(ctx, gen.ListWikiPageSiblingsParams{
		SpaceID:  spaceID,
		Category: category,
	})
	if err != nil {
		return nil, fmt.Errorf("wiki: list siblings: %w", err)
	}

	out := make([]WikiSibling, 0, len(rows))
	for _, r := range rows {
		out = append(out, WikiSibling{ID: r.ID, Slug: r.Slug, Title: r.Title, Position: r.Position, CreatedAt: r.CreatedAt})
	}

	return out, nil
}

// WikiParentLink is one space one hop up the actual hierarchy — parents via
// space_parent_spaces ∪ spaces.parent_id. IsPrimary marks the parent_id
// link so the service can prefer it when arbitrating breadcrumb chains.
type WikiParentLink struct {
	ID            pgtype.UUID
	Slug          string
	Name          string
	Level         string
	SpaceTypeID   pgtype.UUID
	SpaceTypeSlug string
	// SpaceTypeLabel is the display label of the parent's type — the
	// wiki_type_configs label with the raw space_type name as fallback —
	// so ancestor crumbs can render "Country"/"City" without a second
	// lookup.
	SpaceTypeLabel string
	IsPrimary      bool
}

// ListSpaceParentLinks returns the space's direct parents.
func (s *Store) ListSpaceParentLinks(ctx context.Context, spaceID pgtype.UUID) ([]WikiParentLink, error) {
	rows, err := s.read.ListWikiSpaceParentLinks(ctx, spaceID)
	if err != nil {
		return nil, fmt.Errorf("wiki: list parent links: %w", err)
	}

	out := make([]WikiParentLink, 0, len(rows))
	for _, r := range rows {
		out = append(out, WikiParentLink{
			ID: r.ID, Slug: r.Slug, Name: r.Name, Level: r.Level,
			SpaceTypeID: r.SpaceTypeID, SpaceTypeSlug: r.SpaceTypeSlug,
			SpaceTypeLabel: r.SpaceTypeLabel,
			IsPrimary:      r.IsPrimary,
		})
	}

	return out, nil
}

// WikiDescendant is one descendant space row for rollup reads.
type WikiDescendant struct {
	ID            pgtype.UUID
	Slug          string
	Name          string
	Level         string
	SpaceTypeID   pgtype.UUID
	SpaceTypeSlug string
	Depth         int32
}

// ListDescendantSpaces returns the space's transitive descendants (depth
// ≤3) restricted to the given space types — an empty typeIDs list returns
// every descendant.
func (s *Store) ListDescendantSpaces(ctx context.Context, spaceID pgtype.UUID, typeIDs []pgtype.UUID) ([]WikiDescendant, error) {
	if typeIDs == nil {
		typeIDs = []pgtype.UUID{}
	}

	rows, err := s.read.ListWikiDescendantSpaces(ctx, gen.ListWikiDescendantSpacesParams{
		SpaceID: spaceID,
		TypeIds: typeIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("wiki: list descendants: %w", err)
	}

	out := make([]WikiDescendant, 0, len(rows))
	for _, r := range rows {
		out = append(out, WikiDescendant{
			ID: r.ID, Slug: r.Slug, Name: r.Name, Level: r.Level,
			SpaceTypeID: r.SpaceTypeID, SpaceTypeSlug: r.SpaceTypeSlug,
			Depth: r.Depth,
		})
	}

	return out, nil
}

// WikiDirectoryChild is one descendant space row for a directory-mode
// category page — the rollup descendant set plus geo_code and the space's
// active wiki page count. Children with zero pages still list (unlike
// rollup rows, no field-value requirement).
type WikiDirectoryChild struct {
	ID            pgtype.UUID
	Slug          string
	Name          string
	Level         string
	SpaceTypeID   pgtype.UUID
	SpaceTypeSlug string
	Depth         int32
	GeoCode       *string
	HeaderImageID pgtype.UUID
	LogoMediaID   pgtype.UUID
	Blurb         string
	PageCount     int64
}

// ListDirectoryChildren returns the space's transitive descendants (depth
// ≤3) restricted to the given wiki-enabled space types — the directory-mode
// listing set. Rows are ordered by depth, then name.
func (s *Store) ListDirectoryChildren(ctx context.Context, spaceID pgtype.UUID, typeIDs []pgtype.UUID) ([]WikiDirectoryChild, error) {
	if typeIDs == nil {
		typeIDs = []pgtype.UUID{}
	}

	rows, err := s.read.ListWikiDirectoryChildren(ctx, gen.ListWikiDirectoryChildrenParams{
		SpaceID: spaceID,
		TypeIds: typeIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("wiki: list directory children: %w", err)
	}

	out := make([]WikiDirectoryChild, 0, len(rows))
	for _, r := range rows {
		out = append(out, WikiDirectoryChild{
			ID: r.ID, Slug: r.Slug, Name: r.Name, Level: r.Level,
			SpaceTypeID: r.SpaceTypeID, SpaceTypeSlug: r.SpaceTypeSlug,
			Depth: r.Depth, GeoCode: r.GeoCode,
			HeaderImageID: r.HeaderImageID, LogoMediaID: r.LogoMediaID,
			Blurb: r.Blurb, PageCount: r.PageCount,
		})
	}

	return out, nil
}

// ListWikiEntityTypesForIDs returns the entity-bound wiki types among a
// resolved descendant-type set (slug + entity_kind + discriminator) —
// computeDirectory splits space vs entity children by entity_kind.
func (s *Store) ListWikiEntityTypesForIDs(ctx context.Context, typeIDs []pgtype.UUID) ([]gen.ListWikiEntityTypesForIDsRow, error) {
	return s.read.ListWikiEntityTypesForIDs(ctx, typeIDs)
}

// ListMediaByIDs batch-fetches media rows for directory-card image
// resolution (§80) — one query for a capped page of children rather than a
// per-card lookup through the media service.
func (s *Store) ListMediaByIDs(ctx context.Context, ids []pgtype.UUID) ([]gen.Medium, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	rows, err := s.read.GetMediaByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("wiki: list media by ids: %w", err)
	}

	return rows, nil
}

// HasDirectoryChildren reports whether the space has at least one active,
// wiki-typed descendant matching typeIDs — the existence check behind the
// `empty` flag on space-scoped category reads (§80 directories).
func (s *Store) HasDirectoryChildren(ctx context.Context, spaceID pgtype.UUID, typeIDs []pgtype.UUID) (bool, error) {
	if typeIDs == nil {
		typeIDs = []pgtype.UUID{}
	}

	has, err := s.read.WikiSpaceHasDirectoryChildren(ctx, gen.WikiSpaceHasDirectoryChildrenParams{
		SpaceID: spaceID,
		TypeIds: typeIDs,
	})
	if err != nil {
		return false, fmt.Errorf("wiki: has directory children: %w", err)
	}

	return has, nil
}

// ListTypeChildIDs returns the space types that declare the given type as
// a parent (wiki_type_parents reverse edges) — the declared child types
// driving rollup scope and the landing drill-down.
func (s *Store) ListTypeChildIDs(ctx context.Context, spaceTypeID pgtype.UUID) ([]pgtype.UUID, error) {
	ids, err := s.read.ListWikiTypeChildIDs(ctx, spaceTypeID)
	if err != nil {
		return nil, fmt.Errorf("wiki: list type children: %w", err)
	}

	return ids, nil
}

// ListTypeParentIDs returns the type's declared parent types — the
// arbitration input for multi-parent breadcrumb chains.
func (s *Store) ListTypeParentIDs(ctx context.Context, spaceTypeID pgtype.UUID) ([]pgtype.UUID, error) {
	ids, err := s.read.ListWikiTypeParentIDs(ctx, spaceTypeID)
	if err != nil {
		return nil, fmt.Errorf("wiki: list type parents: %w", err)
	}

	return ids, nil
}

// wikiRevisionWordsSQL counts a revision's words for the §43 min-words
// floor. Migration 001297's immutable wiki_revision_word_count mirrors the
// Go reference (bots.TipTapText + strings.Fields) — the pre-fix expression
// double-counted TipTap text nodes through the jsonpath ** accessor, so
// batch gates disagreed with the detail endpoint on borderline pages.
const wikiRevisionWordsSQL = `wiki_revision_word_count(wr.content)`

// HasApprovedPage reports whether the space has at least one active page whose
// LATEST approved non-fields revision meets the §43 min-words threshold — the
// same contract as PageIndexStates and the reader's dto.Indexable. The pre-fix
// ANY-revision EXISTS form read true when a superseded fat revision hid behind
// a thin latest one, diverging from the floor contract on exactly the pages
// the guest redirect uses.
func (s *Store) HasApprovedPage(ctx context.Context, spaceID pgtype.UUID, minWords int) bool {
	var ok bool
	err := s.pool.Reader.QueryRow(ctx,
		`SELECT EXISTS (
		     SELECT 1 FROM wiki_pages wp
		     WHERE wp.space_id = $1 AND wp.is_active = true AND wp.deleted_at IS NULL
		       AND (SELECT `+wikiRevisionWordsSQL+`
		            FROM wiki_revisions wr
		            WHERE wr.wiki_page_id = wp.id AND wr.status = 'approved'
		              AND wr.kind <> 'fields' AND wr.deleted_at IS NULL
		            ORDER BY wr.created_at DESC, wr.id DESC LIMIT 1) >= $2
		 )`, spaceID, minWords).Scan(&ok)
	if err != nil {
		slog.Warn("wiki: approved-page check failed", "space_id", spaceID.String(), "error", err)
	}

	return ok
}

// PageIndexStates reports the §43 indexable flag for every active page in a
// space, keyed by page slug — true when the page's latest approved non-fields
// revision meets the min-words floor. This is the same contract as
// GetWikiPage's dto.Indexable and the sitemap-wiki inclusion rule; the index
// payload uses it so the frontend can nofollow links to stub/thin pages.
func (s *Store) PageIndexStates(ctx context.Context, spaceID pgtype.UUID, minWords int) (map[string]bool, error) {
	out := map[string]bool{}
	rows, err := s.pool.Reader.Query(ctx,
		`SELECT wp.slug, COALESCE((
		     SELECT `+wikiRevisionWordsSQL+` >= $2
		     FROM wiki_revisions wr
		     WHERE wr.wiki_page_id = wp.id AND wr.status = 'approved'
		       AND wr.kind <> 'fields' AND wr.deleted_at IS NULL
		     ORDER BY wr.created_at DESC, wr.id DESC LIMIT 1
		 ), false)
		 FROM wiki_pages wp
		 WHERE wp.space_id = $1 AND wp.is_active = true AND wp.deleted_at IS NULL`,
		spaceID, minWords)
	if err != nil {
		return nil, fmt.Errorf("wiki: page index states: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var slug string
		var ok bool
		if err := rows.Scan(&slug, &ok); err != nil {
			return nil, fmt.Errorf("wiki: page index states scan: %w", err)
		}
		out[slug] = ok
	}

	return out, nil
}

// EntityPageIndexStates reports which entities have an indexable wiki page at
// pageSlug (the /wiki/e/{type}/{entity}/{page} link target), keyed by entity
// ID — same latest-approved-revision word-floor contract as PageIndexStates,
// scoped to entity-bound wiki_pages rows.
func (s *Store) EntityPageIndexStates(ctx context.Context, entityType string, entityIDs []string, pageSlug string, minWords int) (map[string]bool, error) {
	out := map[string]bool{}
	if len(entityIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Reader.Query(ctx,
		`SELECT wp.entity_id, COALESCE((
		     SELECT `+wikiRevisionWordsSQL+` >= $3
		     FROM wiki_revisions wr
		     WHERE wr.wiki_page_id = wp.id AND wr.status = 'approved'
		       AND wr.kind <> 'fields' AND wr.deleted_at IS NULL
		     ORDER BY wr.created_at DESC, wr.id DESC LIMIT 1
		 ), false)
		 FROM wiki_pages wp
		 WHERE wp.entity_type = $1 AND wp.entity_id = ANY($2::uuid[]) AND wp.slug = $4
		   AND wp.is_active = true AND wp.deleted_at IS NULL`,
		entityType, entityIDs, minWords, pageSlug)
	if err != nil {
		return nil, fmt.Errorf("wiki: entity page index states: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id pgtype.UUID
		var ok bool
		if err := rows.Scan(&id, &ok); err != nil {
			return nil, fmt.Errorf("wiki: entity page index states scan: %w", err)
		}
		out[id.String()] = ok
	}

	return out, nil
}
