// Package taxcalculator implements the Tax & Financial Obligations
// Calculator (§100, ADR-108).
// // The package exposes two domain tables. tax_treaty_pairs records whether
// a double-taxation treaty exists between an origin and destination space
// (country-level spaces per ADR-053). tax_obligation_guides stores
// per-employment-status tax obligation guides — including residency
// triggers, first-year obligations, an action checklist (JSONB), and
// Human-in-the-Loop review tracking for AI-generated drafts. The package
// provides public lookup (by destination/origin/employment), public
// treaty-status lookup, admin CRUD, a Content Agent draft placeholder,
// and HITL approval.
// // Ref: japaconnect-engineering/sections/100-tax-calculator.md
// //	japaconnect-engineering/adr/ADR-108-tax-calculator.md
package taxcalculator

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Employment statuses (§100).
const (
	EmploymentEmployed     = "employed"
	EmploymentSelfEmployed = "self_employed"
	EmploymentContractor   = "contractor"
	EmploymentUnemployed   = "unemployed"
)

// Guide statuses (§100).
const (
	GuideStatusDraft     = "draft"
	GuideStatusAIDraft   = "ai_draft"
	GuideStatusPending   = "pending"
	GuideStatusPublished = "published"
	GuideStatusRejected  = "rejected"
)

// Store is the data-access layer for tax_treaty_pairs and
// tax_obligation_guides. It uses direct pgx queries because these are new
// tables without sqlc-generated queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a tax calculator store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// GuideRow is the row shape returned by list and get-by-id queries for
// tax_obligation_guides, joined with spaces for origin/destination names.
type GuideRow struct {
	ID pgtype.UUID

	OriginSpaceID        pgtype.UUID
	OriginSpaceName      *string
	DestinationSpaceID   pgtype.UUID
	DestinationSpaceName *string
	EmploymentStatus     string
	ResidencyTrigger     *string
	WorldwideIncomeTaxed *bool
	FirstYearObligations *string
	ActionChecklist      []byte // JSONB array
	Status               string
	IsActive             bool
	AIGenerated          bool
	AIModel              *string
	AIPromptHash         *string
	HITLReviewedBy       pgtype.UUID
	HITLReviewedAt       pgtype.Timestamptz
	HITLReviewNotes      *string
	CreatedAt            pgtype.Timestamptz
	UpdatedAt            pgtype.Timestamptz
}

// TreatyRow is the row shape returned by treaty lookups for
// tax_treaty_pairs, joined with spaces for origin/destination names.
type TreatyRow struct {
	ID pgtype.UUID

	OriginSpaceID        pgtype.UUID
	OriginSpaceName      *string
	DestinationSpaceID   pgtype.UUID
	DestinationSpaceName *string
	TreatyExists         bool
	TreatySummary        *string
	TreatySourceURL      *string
	CreatedAt            pgtype.Timestamptz
	UpdatedAt            pgtype.Timestamptz
}

// ListGuidesFilter holds the filter parameters for listing published guides.
type ListGuidesFilter struct {
	DestinationSpaceID pgtype.UUID // optional
	OriginSpaceID      pgtype.UUID // optional
	EmploymentStatus   string      // optional
	OnlyActive         bool        // default true for public list
	Limit              int32
	Offset             int32
}

// ListGuides returns a paginated, filtered list of tax obligation guides.
// Public callers pass OnlyActive=true and rely on status='published'.
func guideRowFromGen(id, originSpaceID pgtype.UUID, originSpaceName *string,
	destinationSpaceID pgtype.UUID, destinationSpaceName *string,
	employmentStatus string, residencyTrigger *string, worldwideIncomeTaxed *bool,
	firstYearObligations *string, actionChecklist []byte,
	status string, isActive, aiGenerated bool, aiModel, aiPromptHash *string,
	hitlReviewedBy pgtype.UUID, hitlReviewedAt pgtype.Timestamptz, hitlReviewNotes *string,
	createdAt, updatedAt pgtype.Timestamptz) GuideRow {
	return GuideRow{
		ID: id, OriginSpaceID: originSpaceID, OriginSpaceName: originSpaceName,
		DestinationSpaceID: destinationSpaceID, DestinationSpaceName: destinationSpaceName,
		EmploymentStatus: employmentStatus, ResidencyTrigger: residencyTrigger,
		WorldwideIncomeTaxed: worldwideIncomeTaxed, FirstYearObligations: firstYearObligations,
		ActionChecklist: actionChecklist, Status: status, IsActive: isActive,
		AIGenerated: aiGenerated, AIModel: aiModel, AIPromptHash: aiPromptHash,
		HITLReviewedBy: hitlReviewedBy, HITLReviewedAt: hitlReviewedAt, HITLReviewNotes: hitlReviewNotes,
		CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
}

func treatyRowFromGen(id, originSpaceID pgtype.UUID, originSpaceName *string,
	destinationSpaceID pgtype.UUID, destinationSpaceName *string,
	treatyExists bool, treatySummary, treatySourceURL *string,
	createdAt, updatedAt pgtype.Timestamptz) TreatyRow {
	return TreatyRow{
		ID: id, OriginSpaceID: originSpaceID, OriginSpaceName: originSpaceName,
		DestinationSpaceID: destinationSpaceID, DestinationSpaceName: destinationSpaceName,
		TreatyExists: treatyExists, TreatySummary: treatySummary, TreatySourceURL: treatySourceURL,
		CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
}

func listTaxGuideRowFromGen(row gen.ListTaxGuidesRow) GuideRow {
	return guideRowFromGen(row.ID, row.OriginSpaceID, row.OriginSpaceName, row.DestinationSpaceID,
		row.DestinationSpaceName, row.EmploymentStatus, row.ResidencyTrigger, row.WorldwideIncomeTaxed,
		row.FirstYearObligations, row.ActionChecklist, row.Status, row.IsActive, row.AiGenerated,
		row.AiModel, row.AiPromptHash, row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes,
		row.CreatedAt, row.UpdatedAt)
}

func adminTaxGuideRowFromGen(row gen.AdminListTaxGuidesRow) GuideRow {
	return guideRowFromGen(row.ID, row.OriginSpaceID, row.OriginSpaceName, row.DestinationSpaceID,
		row.DestinationSpaceName, row.EmploymentStatus, row.ResidencyTrigger, row.WorldwideIncomeTaxed,
		row.FirstYearObligations, row.ActionChecklist, row.Status, row.IsActive, row.AiGenerated,
		row.AiModel, row.AiPromptHash, row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes,
		row.CreatedAt, row.UpdatedAt)
}

func getTaxGuideRowFromGen(row gen.GetTaxGuideByIDRow) GuideRow {
	return guideRowFromGen(row.ID, row.OriginSpaceID, row.OriginSpaceName, row.DestinationSpaceID,
		row.DestinationSpaceName, row.EmploymentStatus, row.ResidencyTrigger, row.WorldwideIncomeTaxed,
		row.FirstYearObligations, row.ActionChecklist, row.Status, row.IsActive, row.AiGenerated,
		row.AiModel, row.AiPromptHash, row.HitlReviewedBy, row.HitlReviewedAt, row.HitlReviewNotes,
		row.CreatedAt, row.UpdatedAt)
}

func (s *Store) ListGuides(ctx context.Context, f ListGuidesFilter) ([]GuideRow, int64, error) {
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

	params := gen.ListTaxGuidesParams{
		DestinationSpaceID: f.DestinationSpaceID,
		OriginSpaceID:      f.OriginSpaceID,
		EmploymentStatus:   f.EmploymentStatus,
		OnlyActive:         f.OnlyActive,
		LimitRows:          limit,
		OffsetRows:         offset,
	}

	rows, err := gen.New(s.pool.Reader).ListTaxGuides(ctx, params)
	if err != nil {
		return nil, 0, fmt.Errorf("taxcalculator: list guides: %w", err)
	}

	out := make([]GuideRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, listTaxGuideRowFromGen(row))
	}

	total, err := gen.New(s.pool.Reader).CountTaxGuides(ctx, gen.CountTaxGuidesParams{
		DestinationSpaceID: params.DestinationSpaceID,
		OriginSpaceID:      params.OriginSpaceID,
		EmploymentStatus:   params.EmploymentStatus,
		OnlyActive:         params.OnlyActive,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("taxcalculator: count guides: %w", err)
	}

	return out, total, nil
}

// GetGuideByID returns a single tax obligation guide by its primary key.
func (s *Store) GetGuideByID(ctx context.Context, id pgtype.UUID) (GuideRow, error) {
	return getTaxGuideRowQ(ctx, gen.New(s.pool.Reader), id)
}

// getTaxGuideRowQ loads the guide through any querier so write paths can
// reload inside the write transaction — a post-commit reload can error
// (or miss the row under replica lag) after the write committed.
func getTaxGuideRowQ(ctx context.Context, q *gen.Queries, id pgtype.UUID) (GuideRow, error) {
	row, err := q.GetTaxGuideByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return GuideRow{}, pgx.ErrNoRows
		}

		return GuideRow{}, fmt.Errorf("taxcalculator: get guide by id: %w", err)
	}

	return getTaxGuideRowFromGen(row), nil
}

// GetTreatyByPair returns the tax_treaty_pairs row for a given
// origin/destination space pair within a platform.
func (s *Store) GetTreatyByPair(ctx context.Context, originSpaceID, destSpaceID pgtype.UUID) (TreatyRow, error) {
	row, err := gen.New(s.pool.Reader).GetTaxTreatyByPair(ctx, gen.GetTaxTreatyByPairParams{
		OriginSpaceID:      originSpaceID,
		DestinationSpaceID: destSpaceID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return TreatyRow{}, pgx.ErrNoRows
		}

		return TreatyRow{}, fmt.Errorf("taxcalculator: get treaty by pair: %w", err)
	}

	return treatyRowFromGen(row.ID, row.OriginSpaceID, row.OriginSpaceName, row.DestinationSpaceID,
		row.DestinationSpaceName, row.TreatyExists, row.TreatySummary, row.TreatySourceUrl,
		row.CreatedAt, row.UpdatedAt), nil
}

// CreateGuideInput holds the fields needed to insert a new
// tax_obligation_guides row.
type CreateGuideInput struct {
	OriginSpaceID        pgtype.UUID
	DestinationSpaceID   pgtype.UUID
	EmploymentStatus     string
	ResidencyTrigger     *string
	WorldwideIncomeTaxed *bool
	FirstYearObligations *string
	ActionChecklist      []byte // JSONB
	Status               string
	IsActive             bool
	AIGenerated          bool
	AIModel              *string
	AIPromptHash         *string
}

// CreateGuide inserts a new tax_obligation_guides row and returns the
// newly created row.
func (s *Store) CreateGuide(ctx context.Context, in CreateGuideInput) (GuideRow, error) {
	checklist := in.ActionChecklist
	if checklist == nil {
		checklist = []byte("[]")
	}
	// BUG-004: HITL is mandatory for all tax content (§100/ADR-108).
	// New guides default to 'draft' — only ApproveGuide may set
	// 'published'. Reject any caller-supplied 'published' status here.
	status := in.Status
	if status == "" || status == GuideStatusPublished {
		status = GuideStatusDraft
	}

	var row GuideRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		id, err := q.CreateTaxGuide(ctx, gen.CreateTaxGuideParams{
			OriginSpaceID:        in.OriginSpaceID,
			DestinationSpaceID:   in.DestinationSpaceID,
			EmploymentStatus:     in.EmploymentStatus,
			ResidencyTrigger:     in.ResidencyTrigger,
			WorldwideIncomeTaxed: in.WorldwideIncomeTaxed,
			FirstYearObligations: in.FirstYearObligations,
			ActionChecklist:      checklist,
			Status:               status,
			IsActive:             in.IsActive,
			AiGenerated:          in.AIGenerated,
			AiModel:              in.AIModel,
			AiPromptHash:         in.AIPromptHash,
		})
		if err != nil {
			return fmt.Errorf("taxcalculator: create guide: %w", err)
		}

		row, err = getTaxGuideRowQ(ctx, q, id)
		return err
	})
	if err != nil {
		return GuideRow{}, err
	}

	return row, nil
}

// UpdateGuideInput holds the mutable fields for a guide update. Only
// non-nil fields are applied.
type UpdateGuideInput struct {
	ResidencyTrigger     *string
	WorldwideIncomeTaxed *bool
	FirstYearObligations *string
	ActionChecklist      []byte // JSONB; nil means leave unchanged
	Status               *string
	IsActive             *bool
}

// UpdateGuide updates the mutable fields on a tax_obligation_guides row.
func (s *Store) UpdateGuide(ctx context.Context, id pgtype.UUID, in UpdateGuideInput) (GuideRow, error) {
	if in.ResidencyTrigger == nil && in.WorldwideIncomeTaxed == nil &&
		in.FirstYearObligations == nil && in.ActionChecklist == nil &&
		in.Status == nil && in.IsActive == nil {
		return s.GetGuideByID(ctx, id)
	}

	// BUG-004: Only ApproveGuide may set status='published'.
	// UpdateGuide is for editing content fields, not for
	// publishing. Silently downgrade any 'published' to 'pending'
	// so the HITL gate is never bypassed via the update path.
	var status *string
	if in.Status != nil {
		st := *in.Status
		if st == GuideStatusPublished {
			st = GuideStatusPending
		}
		status = &st
	}

	var row GuideRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		cmd, err := q.UpdateTaxGuide(ctx, gen.UpdateTaxGuideParams{
			ResidencyTrigger:     in.ResidencyTrigger,
			WorldwideIncomeTaxed: in.WorldwideIncomeTaxed,
			FirstYearObligations: in.FirstYearObligations,
			ActionChecklist:      in.ActionChecklist,
			Status:               status,
			IsActive:             in.IsActive,
			ID:                   id,
		})
		if err != nil {
			return fmt.Errorf("taxcalculator: update guide: %w", err)
		}

		if cmd == 0 {
			return pgx.ErrNoRows
		}

		row, err = getTaxGuideRowQ(ctx, q, id)
		return err
	})
	if err != nil {
		return GuideRow{}, err
	}

	return row, nil
}

// DeleteGuide deletes a tax_obligation_guides row by id and .
func (s *Store) DeleteGuide(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).DeleteTaxGuide(ctx, id)
	if err != nil {
		return fmt.Errorf("taxcalculator: delete guide: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ApproveGuide performs the Human-in-the-Loop approval: sets
// hitl_reviewed_by, hitl_reviewed_at = now(), status = 'published', and
// optional review notes.
func (s *Store) ApproveGuide(ctx context.Context, id, reviewerID pgtype.UUID, notes *string) (GuideRow, error) {
	var row GuideRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		cmd, err := q.ApproveTaxGuide(ctx, gen.ApproveTaxGuideParams{
			Reviewer: reviewerID,
			Notes:    notes,
			ID:       id,
		})
		if err != nil {
			return fmt.Errorf("taxcalculator: approve guide: %w", err)
		}

		if cmd == 0 {
			return pgx.ErrNoRows
		}

		row, err = getTaxGuideRowQ(ctx, q, id)
		return err
	})
	if err != nil {
		return GuideRow{}, err
	}

	return row, nil
}

// TreatyUpsertInput holds the fields for creating or updating a
// tax_treaty_pairs row via upsert.
type TreatyUpsertInput struct {
	OriginSpaceID      pgtype.UUID
	DestinationSpaceID pgtype.UUID
	TreatyExists       bool
	TreatySummary      *string
	TreatySourceURL    *string
}

// CreateOrUpdateTreaty upserts a tax_treaty_pairs row keyed by
// ( origin_space_id, destination_space_id). On conflict it
// updates the mutable fields and returns the resulting row.
func (s *Store) CreateOrUpdateTreaty(ctx context.Context, in TreatyUpsertInput) (TreatyRow, error) {
	var row TreatyRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		if _, err := q.UpsertTaxTreaty(ctx, gen.UpsertTaxTreatyParams{
			OriginSpaceID:      in.OriginSpaceID,
			DestinationSpaceID: in.DestinationSpaceID,
			TreatyExists:       in.TreatyExists,
			TreatySummary:      in.TreatySummary,
			TreatySourceUrl:    in.TreatySourceURL,
		}); err != nil {
			return fmt.Errorf("taxcalculator: upsert treaty: %w", err)
		}

		// Reload inside the transaction — a post-commit reload failure
		// must not error a write that already committed.
		r, err := q.GetTaxTreatyByPair(ctx, gen.GetTaxTreatyByPairParams{
			OriginSpaceID:      in.OriginSpaceID,
			DestinationSpaceID: in.DestinationSpaceID,
		})
		if err != nil {
			return fmt.Errorf("taxcalculator: upsert treaty: reload: %w", err)
		}

		row = treatyRowFromGen(r.ID, r.OriginSpaceID, r.OriginSpaceName, r.DestinationSpaceID,
			r.DestinationSpaceName, r.TreatyExists, r.TreatySummary, r.TreatySourceUrl,
			r.CreatedAt, r.UpdatedAt)
		return nil
	})
	if err != nil {
		return TreatyRow{}, err
	}

	return row, nil
}

// UpdateTreatyInput holds the mutable fields for a tax_treaty_pairs
// update. Unlike TreatyUpsertInput, the row is identified by id.
type UpdateTreatyInput struct {
	TreatyExists    *bool
	TreatySummary   *string
	TreatySourceURL *string
}

// getTreatyByID returns a tax_treaty_pairs row by its primary key and
// , joined with spaces for origin/destination names.
func (s *Store) getTreatyByID(ctx context.Context, id pgtype.UUID) (TreatyRow, error) {
	return getTreatyRowQ(ctx, gen.New(s.pool.Reader), id)
}

// getTreatyRowQ loads the treaty through any querier so the update path
// can reload inside the write transaction.
func getTreatyRowQ(ctx context.Context, q *gen.Queries, id pgtype.UUID) (TreatyRow, error) {
	row, err := q.GetTaxTreatyByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return TreatyRow{}, pgx.ErrNoRows
		}

		return TreatyRow{}, fmt.Errorf("taxcalculator: get treaty by id: %w", err)
	}

	return treatyRowFromGen(row.ID, row.OriginSpaceID, row.OriginSpaceName, row.DestinationSpaceID,
		row.DestinationSpaceName, row.TreatyExists, row.TreatySummary, row.TreatySourceUrl,
		row.CreatedAt, row.UpdatedAt), nil
}

// UpdateTreaty updates the mutable fields on a tax_treaty_pairs row
// identified by id and , returning the updated row.
func (s *Store) UpdateTreaty(ctx context.Context, id pgtype.UUID, in UpdateTreatyInput) (TreatyRow, error) {
	if in.TreatyExists == nil && in.TreatySummary == nil && in.TreatySourceURL == nil {
		return s.getTreatyByID(ctx, id)
	}

	var row TreatyRow
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		cmd, err := q.UpdateTaxTreaty(ctx, gen.UpdateTaxTreatyParams{
			TreatyExists:    in.TreatyExists,
			TreatySummary:   in.TreatySummary,
			TreatySourceUrl: in.TreatySourceURL,
			ID:              id,
		})
		if err != nil {
			return fmt.Errorf("taxcalculator: update treaty: %w", err)
		}

		if cmd == 0 {
			return pgx.ErrNoRows
		}

		row, err = getTreatyRowQ(ctx, q, id)
		return err
	})
	if err != nil {
		return TreatyRow{}, err
	}

	return row, nil
}

// DeleteTreaty deletes a tax_treaty_pairs row by id and .
func (s *Store) DeleteTreaty(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).DeleteTaxTreaty(ctx, id)
	if err != nil {
		return fmt.Errorf("taxcalculator: delete treaty: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// AdminListFilter holds filter parameters for the admin guide list.
type AdminListFilter struct {
	Status             string      // optional
	EmploymentStatus   string      // optional
	DestinationSpaceID pgtype.UUID // optional
	OriginSpaceID      pgtype.UUID // optional
	Q                  string      // optional: search summary/obligations
	Limit              int32
	Offset             int32
}

// AdminList returns all guides (any status) for the admin management view.
func (s *Store) AdminList(ctx context.Context, f AdminListFilter) ([]GuideRow, []TreatyRow, int64, error) {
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

	params := gen.AdminListTaxGuidesParams{
		Status:             f.Status,
		EmploymentStatus:   f.EmploymentStatus,
		DestinationSpaceID: f.DestinationSpaceID,
		OriginSpaceID:      f.OriginSpaceID,
		Q:                  f.Q,
		LimitRows:          limit,
		OffsetRows:         offset,
	}

	rows, err := gen.New(s.pool.Reader).AdminListTaxGuides(ctx, params)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("taxcalculator: admin list guides: %w", err)
	}

	out := make([]GuideRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, adminTaxGuideRowFromGen(row))
	}

	total, err := gen.New(s.pool.Reader).AdminCountTaxGuides(ctx, gen.AdminCountTaxGuidesParams{
		Status:             params.Status,
		EmploymentStatus:   params.EmploymentStatus,
		DestinationSpaceID: params.DestinationSpaceID,
		OriginSpaceID:      params.OriginSpaceID,
		Q:                  params.Q,
	})
	if err != nil {
		return nil, nil, 0, fmt.Errorf("taxcalculator: admin count guides: %w", err)
	}

	// Fetch all treaty pairs for the platform so the admin view can show
	// them alongside guides without a second paginated request.
	tRows, err := gen.New(s.pool.Reader).ListAllTaxTreaties(ctx)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("taxcalculator: admin list treaties: %w", err)
	}

	treaties := make([]TreatyRow, 0, len(tRows))
	for _, row := range tRows {
		treaties = append(treaties, treatyRowFromGen(row.ID, row.OriginSpaceID, row.OriginSpaceName,
			row.DestinationSpaceID, row.DestinationSpaceName, row.TreatyExists, row.TreatySummary,
			row.TreatySourceUrl, row.CreatedAt, row.UpdatedAt))
	}

	return out, treaties, total, nil
}
