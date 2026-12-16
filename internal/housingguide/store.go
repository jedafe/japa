// Package housingguide implements the Housing & Accommodation Finder
// Guide (§96, ADR-104).
//
// Housing guides are standalone records in the housing_guides table
// keyed by (destination_space_id, city_space_id,
// accommodation_type). A NULL city_space_id denotes a country-level
// guide. The package provides public filtered listing, single-guide
// retrieval, admin CRUD, Content Agent draft generation, and HITL
// approval. Platform scoping uses spaces(id); destination/city geo entities use
// spaces(id) per ADR-053.
//
// Ref: japaconnect-engineering/sections/96-housing-guide.md
//
//	japaconnect-engineering/adr/ADR-104-housing-guide.md
package housingguide

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/customfields"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Accommodation types (§96).
const (
	AccommodationPrivateRental    = "private_rental"
	AccommodationFlatshare        = "flatshare"
	AccommodationStudent          = "student"
	AccommodationEmployerProvided = "employer_provided"
	AccommodationAll              = "all"
)

// Guide statuses (§96).
const (
	StatusDraft     = "draft"
	StatusAIDraft   = "ai_draft"
	StatusPending   = "pending"
	StatusPublished = "published"
	StatusRejected  = "rejected"
)

// Store is the data-access layer for the housing_guides table. It uses
// direct pgx queries because housing_guides is a new table without
// sqlc-generated queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a housing guide store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// GetSpaceName returns the name of a space scoped by platform. It is used by
// the service to build human-readable, location-specific web research queries.
// If the space is missing, not valid, or soft-deleted, it returns an empty
// string with no error.
// guideRowFromFields copies one joined housing-guide row — sqlc emits
// distinct row types per query; list/detail/admin share this shape.
func isJapabotIndexed(v *bool) bool {
	return v != nil && *v
}

func guideRowFromFields(
	id, destinationSpaceID, citySpaceID pgtype.UUID,
	accommodationType *string, searchPlatforms []byte, landlordRequirements *string,
	rentRanges []byte, scamCategories []string, tips *string, status string, isActive bool,
	aiGenerated bool, aiModel, aiPromptHash *string,
	hitlReviewedBy pgtype.UUID, hitlReviewedAt pgtype.Timestamptz, hitlReviewNotes *string,
	lastVerifiedAt pgtype.Date, isJapabotIndexed bool,
	createdAt, updatedAt pgtype.Timestamptz,
	destSpaceName, destSpaceCode, citySpaceName, citySpaceCode, reviewerName *string,
) GuideRow {
	return GuideRow{
		ID: id, DestinationSpaceID: destinationSpaceID, CitySpaceID: citySpaceID,
		AccommodationType: accommodationType, SearchPlatforms: searchPlatforms, LandlordRequirements: landlordRequirements,
		RentRanges: rentRanges, ScamCategories: scamCategories, Tips: tips, Status: status, IsActive: isActive,
		AIGenerated: aiGenerated, AIModel: aiModel, AIPromptHash: aiPromptHash,
		HITLReviewedBy: hitlReviewedBy, HITLReviewedAt: hitlReviewedAt, HITLReviewNotes: hitlReviewNotes,
		LastVerifiedAt: lastVerifiedAt, IsJapabotIndexed: isJapabotIndexed,
		CreatedAt: createdAt, UpdatedAt: updatedAt,
		DestSpaceName: destSpaceName, DestSpaceCode: destSpaceCode,
		CitySpaceName: citySpaceName, CitySpaceCode: citySpaceCode,
		ReviewerName: reviewerName,
	}
}

func (s *Store) GetSpaceName(ctx context.Context, spaceID pgtype.UUID) (string, error) {
	if !spaceID.Valid {
		return "", nil
	}

	name, err := gen.New(s.pool.Reader).HousingSpaceName(ctx, spaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}

		return "", fmt.Errorf("housingguide: get space name: %w", err)
	}

	return name, nil
}

// ListFieldValuesByGuideIDs returns community field values keyed by guide ID
// (entity_type='housing_guide') in one batched custom_field_values read — the
// canonical source for the §80 Tool Surface Hydration merge, matching the
// housing_guide JCE resolver's (entity_type, entity_id) addressing.
func (s *Store) ListFieldValuesByGuideIDs(ctx context.Context, ids []pgtype.UUID) map[pgtype.UUID]map[string]any {
	return customfields.EntityFieldValuesForEntities(ctx, gen.New(s.pool.Reader), "housing_guide", ids)
}

// GuideRow is the row shape returned by list and get-by-id queries,
// joining housing_guides with spaces (destination + city) and users
// (HITL reviewer).
type GuideRow struct {
	ID                   pgtype.UUID
	DestinationSpaceID   pgtype.UUID
	CitySpaceID          pgtype.UUID
	AccommodationType    *string
	SearchPlatforms      []byte // jsonb
	LandlordRequirements *string
	RentRanges           []byte // jsonb
	ScamCategories       []string
	Tips                 *string
	Status               string
	IsActive             bool
	AIGenerated          bool
	AIModel              *string
	AIPromptHash         *string
	HITLReviewedBy       pgtype.UUID
	HITLReviewedAt       pgtype.Timestamptz
	HITLReviewNotes      *string
	LastVerifiedAt       pgtype.Date
	IsJapabotIndexed     bool
	CreatedAt            pgtype.Timestamptz
	UpdatedAt            pgtype.Timestamptz
	DestSpaceName        *string
	DestSpaceCode        *string
	CitySpaceName        *string
	CitySpaceCode        *string
	ReviewerName         *string
}

// CreateGuideInput holds the fields for inserting a new housing guide.
type CreateGuideInput struct {
	DestinationSpaceID   pgtype.UUID
	CitySpaceID          pgtype.UUID
	AccommodationType    *string
	SearchPlatforms      []byte
	LandlordRequirements *string
	RentRanges           []byte
	ScamCategories       []string
	Tips                 *string
	Status               string
	IsActive             bool
	AIGenerated          bool
	AIModel              *string
	AIPromptHash         *string
	LastVerifiedAt       pgtype.Date
	GuideID              pgtype.UUID // editorial guide cross-link (§96)
	HITLReviewNotes      *string     // auto-provision provenance
}

// UpdateGuideInput holds the mutable fields for updating a housing guide.
// Only non-nil/zero-value-applicable fields are applied by the caller.
type UpdateGuideInput struct {
	DestinationSpaceID pgtype.UUID
	CitySpaceID        pgtype.UUID
	// ClearCitySpaceID sets city_space_id = NULL (demote to a
	// country-level row) — a NULL-able column can't express "clear"
	// through CitySpaceID alone.
	ClearCitySpaceID     bool
	AccommodationType    *string
	SearchPlatforms      []byte
	LandlordRequirements *string
	RentRanges           []byte
	ScamCategories       []string
	Tips                 *string
	Status               *string
	IsActive             *bool
	AIModel              *string
	AIPromptHash         *string
	LastVerifiedAt       pgtype.Date
	// ClearLastVerified sets last_verified_at = NULL — needed because a
	// NULL-able date can't express "clear" through LastVerifiedAt alone.
	ClearLastVerified bool
	// is_japabot_indexed is GENERATED (status × is_active) — not writable.
}

// ListGuidesFilter holds the filter parameters for listing published
// housing guides.
type ListGuidesFilter struct {
	DestSpaceID       pgtype.UUID // optional
	CitySpaceID       pgtype.UUID // optional
	AccommodationType string      // optional
	Status            string      // default: published
	IsActive          *bool       // default: true
	Limit             int32
	Offset            int32
}

// ListGuides returns a paginated, filtered list of housing guides. The
// query joins housing_guides with spaces (destination + city) and users
// (HITL reviewer name).
func (s *Store) ListGuides(ctx context.Context, f ListGuidesFilter) ([]GuideRow, int64, error) {
	// active defaults true; an explicit IsActive substitutes the value —
	// the filter always applies, so it binds as a plain parameter.
	active := true
	if f.IsActive != nil {
		active = *f.IsActive
	}

	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}

	if limit > 100 {
		limit = 100
	}

	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	params := gen.ListHousingGuidesParams{
		Status:            f.Status,
		Active:            active,
		DestSpace:         f.DestSpaceID,
		CitySpace:         f.CitySpaceID,
		AccommodationType: f.AccommodationType,
		LimitRows:         limit,
		OffsetRows:        offset,
	}

	rows, err := gen.New(s.pool.Reader).ListHousingGuides(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("housingguide: list guides: %w", err)
	}

	out := make([]GuideRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, guideRowFromFields(
			row.ID, row.DestinationSpaceID, row.CitySpaceID,
			row.AccommodationType, row.SearchPlatforms, row.LandlordRequirements,
			row.RentRanges, row.ScamCategories, row.Tips, row.Status, row.IsActive,
			row.AiGenerated, row.AiModel, row.AiPromptHash,
			row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes,
			row.LastVerifiedAt, isJapabotIndexed(row.IsJapabotIndexed),
			row.CreatedAt, row.UpdatedAt,
			row.DestSpaceName, row.DestSpaceCode, row.CitySpaceName, row.CitySpaceCode, row.ReviewerName,
		))
	}

	total, err := gen.New(s.pool.Reader).CountHousingGuides(ctx, gen.CountHousingGuidesParams{
		Status:            params.Status,
		Active:            params.Active,
		DestSpace:         params.DestSpace,
		CitySpace:         params.CitySpace,
		AccommodationType: params.AccommodationType,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("housingguide: count guides: %w", err)
	}

	return out, total, nil
}

// GetGuideByID returns a single housing guide by its id — any status
// (used by admin flows and the editorial claim lookup). Public handlers
// must use GetPublishedGuideByID so drafts/ai_drafts stay invisible
// (§97 precedent, geo-aware pattern "AI drafts must not be visible").
func (s *Store) GetGuideByID(ctx context.Context, id pgtype.UUID) (GuideRow, error) {
	return getGuideRowQ(ctx, gen.New(s.pool.Reader), id)
}

// getGuideRowQ loads the guide through any querier so write paths can
// reload inside the write transaction — a post-commit reload can error
// after the write committed, reporting failure for a write that succeeded.
func getGuideRowQ(ctx context.Context, q *gen.Queries, id pgtype.UUID) (GuideRow, error) {
	row, err := q.GetHousingGuideByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return GuideRow{}, pgx.ErrNoRows
		}

		return GuideRow{}, fmt.Errorf("housingguide: scan guide row: %w", err)
	}

	return guideRowFromFields(
		row.ID, row.DestinationSpaceID, row.CitySpaceID,
		row.AccommodationType, row.SearchPlatforms, row.LandlordRequirements,
		row.RentRanges, row.ScamCategories, row.Tips, row.Status, row.IsActive,
		row.AiGenerated, row.AiModel, row.AiPromptHash,
		row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes,
		row.LastVerifiedAt, isJapabotIndexed(row.IsJapabotIndexed),
		row.CreatedAt, row.UpdatedAt,
		row.DestSpaceName, row.DestSpaceCode, row.CitySpaceName, row.CitySpaceCode, row.ReviewerName,
	), nil
}

// GetPublishedGuideByID returns a single PUBLISHED, ACTIVE housing guide
// by id — the only read the public GET /housing-guide/:id handler may
// use. Non-published rows resolve as pgx.ErrNoRows → 404.
func (s *Store) GetPublishedGuideByID(ctx context.Context, id pgtype.UUID) (GuideRow, error) {
	row, err := gen.New(s.pool.Reader).GetPublishedHousingGuideByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return GuideRow{}, pgx.ErrNoRows
		}

		return GuideRow{}, fmt.Errorf("housingguide: scan guide row: %w", err)
	}

	return guideRowFromFields(
		row.ID, row.DestinationSpaceID, row.CitySpaceID,
		row.AccommodationType, row.SearchPlatforms, row.LandlordRequirements,
		row.RentRanges, row.ScamCategories, row.Tips, row.Status, row.IsActive,
		row.AiGenerated, row.AiModel, row.AiPromptHash,
		row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes,
		row.LastVerifiedAt, isJapabotIndexed(row.IsJapabotIndexed),
		row.CreatedAt, row.UpdatedAt,
		row.DestSpaceName, row.DestSpaceCode, row.CitySpaceName, row.CitySpaceCode, row.ReviewerName,
	), nil
}

// CreateGuide inserts a new housing_guides row and returns the id of the
// newly created guide.
func (s *Store) CreateGuide(ctx context.Context, input CreateGuideInput) (GuideRow, error) {
	searchPlatforms := input.SearchPlatforms
	if searchPlatforms == nil {
		searchPlatforms = []byte("[]")
	}

	rentRanges := input.RentRanges
	if rentRanges == nil {
		rentRanges = []byte("{}")
	}
	// Per ADR-088, admin-created guides enter as 'draft' and require HITL
	// approval before publishing. Only the Approve handler sets 'published'.
	status := input.Status
	if status == "" {
		status = StatusDraft
	}

	// ON CONFLICT on the NULLS NOT DISTINCT natural-key index
	// (migration 001222) — a concurrent insert of the same
	// destination × city × accommodation_type combination yields zero
	// RETURNING rows, surfacing as pgx.ErrNoRows so callers can either
	// claim the winner (editorial hook) or report a duplicate (admin).
	var row GuideRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		id, err := q.CreateHousingGuide(ctx, gen.CreateHousingGuideParams{
			DestinationSpaceID:   input.DestinationSpaceID,
			CitySpaceID:          input.CitySpaceID,
			AccommodationType:    input.AccommodationType,
			SearchPlatforms:      searchPlatforms,
			LandlordRequirements: input.LandlordRequirements,
			RentRanges:           rentRanges,
			ScamCategories:       input.ScamCategories,
			Tips:                 input.Tips,
			Status:               status,
			IsActive:             input.IsActive,
			AiGenerated:          input.AIGenerated,
			AiModel:              input.AIModel,
			AiPromptHash:         input.AIPromptHash,
			LastVerifiedAt:       input.LastVerifiedAt,
			GuideText:            uuidOrEmpty(input.GuideID),
			HitlReviewNotes:      input.HITLReviewNotes,
		})
		if err != nil {
			return fmt.Errorf("housingguide: create guide: %w", err)
		}

		// Reload inside the transaction — the caller builds its response
		// from the joined row, and a post-commit reload failure must not
		// error a write that already committed.
		row, err = getGuideRowQ(ctx, q, id)
		return err
	})
	if err != nil {
		return GuideRow{}, err
	}

	return row, nil
}

// UpdateGuide updates the mutable fields on a housing_guides row. Only
// the fields set on UpdateGuideInput are applied.
func (s *Store) UpdateGuide(ctx context.Context, id pgtype.UUID, input UpdateGuideInput) (GuideRow, error) {
	// The original builder returned without writing when nothing was set —
	// the no-op shortcut is preserved so an empty patch neither bumps
	// updated_at nor errors.
	if !input.DestinationSpaceID.Valid && !input.ClearCitySpaceID && !input.CitySpaceID.Valid &&
		input.AccommodationType == nil && input.SearchPlatforms == nil && input.LandlordRequirements == nil &&
		input.RentRanges == nil && input.ScamCategories == nil && input.Tips == nil &&
		input.Status == nil && input.IsActive == nil && input.AIModel == nil && input.AIPromptHash == nil &&
		!input.LastVerifiedAt.Valid && !input.ClearLastVerified {
		return s.GetGuideByID(ctx, id)
	}

	// Validity-as-set adapters: an invalid pgtype encodes NULL and rides
	// the COALESCE arm exactly like an omitted SET clause; the valid value
	// binds through. The tri-states are asymmetric by design — city clear
	// wins over set, last_verified set wins over clear (the original
	// if/else-if ordering, now embedded in the static CASE arms).
	var lastVerified pgtype.Date
	if input.LastVerifiedAt.Valid {
		lastVerified = input.LastVerifiedAt
	}

	var row GuideRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		cmd, err := q.UpdateHousingGuide(ctx, gen.UpdateHousingGuideParams{
			DestinationSpaceID:   input.DestinationSpaceID,
			ClearCity:            input.ClearCitySpaceID,
			CitySpaceID:          input.CitySpaceID,
			AccommodationType:    input.AccommodationType,
			SearchPlatforms:      input.SearchPlatforms,
			LandlordRequirements: input.LandlordRequirements,
			RentRanges:           input.RentRanges,
			ScamCategories:       input.ScamCategories,
			Tips:                 input.Tips,
			Status:               input.Status,
			IsActive:             input.IsActive,
			AiModel:              input.AIModel,
			AiPromptHash:         input.AIPromptHash,
			LastVerifiedAt:       lastVerified,
			ClearVerified:        input.ClearLastVerified,
			ID:                   id,
		})
		if err != nil {
			return fmt.Errorf("housingguide: update guide: %w", err)
		}

		if cmd == 0 {
			return pgx.ErrNoRows
		}

		row, err = getGuideRowQ(ctx, q, id)
		return err

	})
	if err != nil {
		return GuideRow{}, err
	}

	return row, nil
}

// ApproveGuide marks a housing guide as reviewed, active, and published
// by an admin (HITL approval). Sets hitl_reviewed_by,
// hitl_reviewed_at=now(), status='published', is_active=true, and
// optional review notes.
func (s *Store) ApproveGuide(ctx context.Context, id, reviewerID pgtype.UUID, notes *string) error {
	// status != 'published' matches the attestation ApprovePathway guard:
	// re-approving a live guide must not silently re-stamp the reviewer.
	// is_active = true revives AI drafts (GenerateDraft lands them
	// is_active=false) — approval must make the row publicly visible, and
	// last_verified_at is stamped by the same act: HITL approval IS the
	// content verification that ADR-104's freshness display reports.
	cmd, err := gen.New(s.pool.Writer).ApproveHousingGuide(ctx, gen.ApproveHousingGuideParams{
		Reviewer: reviewerID,
		Notes:    notes,
		ID:       id,
	})
	if err != nil {
		return fmt.Errorf("housingguide: approve guide: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// RejectGuide rejects a housing guide, setting its status to 'rejected'
// and recording the reviewer and review notes. A guide may be rejected
// from any non-published, non-rejected status (draft, ai_draft, pending)
// per the ADR-088 lifecycle.
func (s *Store) RejectGuide(ctx context.Context, id, reviewerID pgtype.UUID, notes *string) error {
	cmd, err := gen.New(s.pool.Writer).RejectHousingGuide(ctx, gen.RejectHousingGuideParams{
		Reviewer: reviewerID,
		Notes:    notes,
		ID:       id,
	})
	if err != nil {
		return fmt.Errorf("housingguide: reject guide: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// AdminListFilter holds filter parameters for the admin management list.
type AdminListFilter struct {
	Status            string      // optional
	AccommodationType string      // optional
	DestSpaceID       pgtype.UUID // optional
	CitySpaceID       pgtype.UUID // optional
	Q                 string      // optional: search tips/landlord_requirements
	IsActive          *bool       // optional
	Limit             int32
	Offset            int32
}

// AdminList returns all housing guides (any status) for the admin
// management queue.
func (s *Store) AdminList(ctx context.Context, f AdminListFilter) ([]GuideRow, int64, error) {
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

	params := gen.AdminListHousingGuidesParams{
		Status:            f.Status,
		AccommodationType: f.AccommodationType,
		DestSpace:         f.DestSpaceID,
		CitySpace:         f.CitySpaceID,
		IsActive:          f.IsActive,
		Q:                 f.Q,
		LimitRows:         limit,
		OffsetRows:        offset,
	}

	rows, err := gen.New(s.pool.Reader).AdminListHousingGuides(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("housingguide: admin list guides: %w", err)
	}

	out := make([]GuideRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, guideRowFromFields(
			row.ID, row.DestinationSpaceID, row.CitySpaceID,
			row.AccommodationType, row.SearchPlatforms, row.LandlordRequirements,
			row.RentRanges, row.ScamCategories, row.Tips, row.Status, row.IsActive,
			row.AiGenerated, row.AiModel, row.AiPromptHash,
			row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes,
			row.LastVerifiedAt, isJapabotIndexed(row.IsJapabotIndexed),
			row.CreatedAt, row.UpdatedAt,
			row.DestSpaceName, row.DestSpaceCode, row.CitySpaceName, row.CitySpaceCode, row.ReviewerName,
		))
	}

	total, err := gen.New(s.pool.Reader).CountAdminHousingGuides(ctx, gen.CountAdminHousingGuidesParams{
		Status:            params.Status,
		AccommodationType: params.AccommodationType,
		DestSpace:         params.DestSpace,
		CitySpace:         params.CitySpace,
		IsActive:          params.IsActive,
		Q:                 params.Q,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("housingguide: admin count guides: %w", err)
	}

	return out, total, nil
}

// ── Editorial integration helpers (§96 — /studio/create?type=guide) ────
// Mirror the §97 attestation / §109 ECA pattern: guide→tool resolution runs
// on the (destination_space, city_space, accommodation_type) natural key;
// the tool→guide half resolves an explicit claim (contents.field_values.
// guide_id or housing_guides.guide_id) before falling back to the
// combination match.

// PublishedGuideIDForContent resolves the canonical editorial reverse
// link — the published, active guide whose guide_id points at this
// content row (conventions/guide-tool-binding.md precedence step 1).
// Returns pgx.ErrNoRows when nothing is canonically bound.
func (s *Store) PublishedGuideIDForContent(ctx context.Context, contentID pgtype.UUID) (pgtype.UUID, error) {
	id, err := gen.New(s.pool.Reader).HousingPublishedGuideIDForContent(ctx, contentID)
	if err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// SpaceIDByCountryGeoCode resolves a country-level geo space by its
// geo_code (case-insensitive) — the reverse of the /geo/countries list
// the editorial guide fields are sourced from.
func (s *Store) SpaceIDByCountryGeoCode(ctx context.Context, geoCode string) (pgtype.UUID, error) {
	id, err := gen.New(s.pool.Reader).HousingSpaceIDByCountryGeoCode(ctx, geoCode)
	if err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// CitySpaceIDByName resolves a city-level space by name inside the given
// destination country. The spaces hierarchy is city → state → country via
// parent_id, so a city matches when its parent is the destination or its
// parent's parent is. Returns pgx.ErrNoRows when no city matches — the
// caller treats that as a country-level guide (NULL city_space_id).
func (s *Store) CitySpaceIDByName(ctx context.Context, destSpaceID pgtype.UUID, name string) (pgtype.UUID, error) {
	id, err := gen.New(s.pool.Reader).HousingCitySpaceIDByName(ctx, gen.HousingCitySpaceIDByNameParams{
		Name:      name,
		DestSpace: destSpaceID,
	})
	if err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// GuideIDForCombination returns the id of the guide matching the
// (destination, city, accommodation_type) natural key, in any status — a
// draft still claims the combination so the publish hook never
// duplicates it. NULL-safe on city_space_id/accommodation_type: an unset
// city is part of the key (country-level guide). Read off Writer: this
// feeds a write decision. Returns pgx.ErrNoRows when no guide matches.
func (s *Store) GuideIDForCombination(ctx context.Context, destSpaceID, citySpaceID pgtype.UUID, accommodationType string) (pgtype.UUID, error) {
	var typeArg *string
	if accommodationType != "" {
		typeArg = &accommodationType
	}

	id, err := gen.New(s.pool.Writer).HousingGuideIDForCombination(ctx, gen.HousingGuideIDForCombinationParams{
		DestSpace:         destSpaceID,
		CitySpace:         citySpaceID,
		AccommodationType: typeArg,
	})
	if err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// LinkGuideToContent stamps the bidirectional editorial link: the
// housing_guides row's guide_id points at the guide content (first-wins,
// non-stealing per conventions/guide-tool-binding.md), and the guide's
// field_values.guide_id is backfilled so the link becomes explicit rather
// than computed (§97 precedent). field_values is JSONB-merged, not
// rewritten — concurrent edits to other keys survive.
func (s *Store) LinkGuideToContent(ctx context.Context, guideID, contentID pgtype.UUID) error {
	// Both writes commit together (attestation tx precedent): a
	// half-applied link would leave the housing row claiming a guide
	// that has no backfilled guide_id to claim it back.
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("housingguide: link tx begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Do not steal a guide row already canonically linked to another editorial
	// guide. COALESCE keeps repeated publication idempotent and preserves the
	// oldest claimed relationship — the same first-wins semantics as
	// attestation, ECA, and credential (conventions/guide-tool-binding.md);
	// the new content still carries its explicit mirror for fallback
	// resolution, so neither claimant loses its deep link.
	cmd, err := gen.New(tx).LinkHousingGuideContentID(ctx, gen.LinkHousingGuideContentIDParams{
		ContentID: contentID,
		GuideID:   guideID,
	})
	if err != nil {
		return fmt.Errorf("housingguide: link guide to content: %w", err)
	}
	if cmd == 0 {
		return pgx.ErrNoRows
	}

	if err := gen.New(tx).BackfillHousingGuideContentMirror(ctx, gen.BackfillHousingGuideContentMirrorParams{
		GuideText: guideID.String(),
		ContentID: contentID,
	}); err != nil {
		return fmt.Errorf("housingguide: backfill guide guide_id: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("housingguide: link tx commit: %w", err)
	}

	return nil
}

// GuideSlugForGuide returns the slug of the published editorial guide
// (guide_category='accommodation') linked to the given housing_guides row
// — the tool→guide half of the cross-link. A guide claims the row either
// explicitly (field_values.guide_id, or the row's guide_id column
// pointing at the content) or via the matching natural key (destination
// geo code + city name + accommodation_type). Explicit claims win over
// combination matches. Returns "" with nil error when unclaimed.
func (s *Store) GuideSlugForGuide(ctx context.Context, g GuideRow) (string, error) {
	if !g.ID.Valid {
		return "", nil
	}

	var destGeo, cityName *string
	if geo, err := gen.New(s.pool.Reader).HousingSpaceGeoCode(ctx, g.DestinationSpaceID); err == nil {
		destGeo = geo
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("housingguide: dest geo lookup: %w", err)
	}
	if g.CitySpaceID.Valid {
		if nm, err := gen.New(s.pool.Reader).HousingSpaceCityName(ctx, g.CitySpaceID); err == nil {
			cityName = &nm
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("housingguide: city name lookup: %w", err)
		}
	}

	// The combination arm matches on the editorial field values. City is
	// symmetric: a country-level row (NULL city) requires an empty guide
	// city field; a city row requires the same city name. An unset/empty
	// accommodation_type on either side means "not type-scoped" and only
	// matches the same emptiness — an editorial guide typed 'flatshare'
	// must not claim the generic country guide.
	slug, err := gen.New(s.pool.Reader).HousingGuideSlugForGuide(ctx, gen.HousingGuideSlugForGuideParams{
		GuideText:         g.ID.String(),
		DestGeo:           destGeo,
		CityName:          cityName,
		AccommodationType: g.AccommodationType,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}

		return "", fmt.Errorf("housingguide: guide slug for guide: %w", err)
	}

	return slug, nil
}

// uuidOrEmpty renders a pgtype.UUID for NULLIF inserts — an invalid UUID
// yields "" so the column lands NULL instead of a zero-value.
func uuidOrEmpty(id pgtype.UUID) string {
	if !id.Valid {
		return ""
	}

	return id.String()
}
