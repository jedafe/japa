// Package pofcalculator implements the Proof of Funds (POF) Calculator
// (§108, ADR-119).
//
// pof_requirements holds admin-curated settlement-fund schedules keyed by
// destination space × visa type. Amount schedules are data (JSONB); the
// service resolves household size → required amount and converts to
// NGN/USD via the shared §74 remittance FX service.
// // Ref: japaconnect-engineering/sections/108-pof-calculator.md
// //	japaconnect-engineering/adr/ADR-119-pof-calculator.md
package pofcalculator

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Requirement statuses.
const (
	StatusDraft     = "draft"
	StatusAIDraft   = "ai_draft"
	StatusPending   = "pending"
	StatusPublished = "published"
	StatusRejected  = "rejected"
)

// Store is the data-access layer for pof_requirements. Direct pgx — no
// sqlc-generated queries for this table yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a POF store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// RequirementRow is a single pof_requirements row joined to its
// destination space name.
type RequirementRow struct {
	ID                   pgtype.UUID
	DestinationSpaceID   pgtype.UUID
	DestinationSpaceName *string
	DestinationSpaceCode *string
	VisaType             string
	ProgramLabel         string
	AmountSchedule       []byte // jsonb
	Currency             string
	FundsMustBeLiquid    pgtype.Bool
	AcceptedProof        []byte // jsonb
	Notes                *string
	EffectiveDate        pgtype.Date
	SourceURL            *string
	SourceURLLastChecked pgtype.Date
	Status               string
	IsActive             pgtype.Bool
	AIGenerated          bool
	HITLReviewedAt       pgtype.Timestamptz
	IsJapabotIndexed     bool
	CreatedAt            pgtype.Timestamptz
	UpdatedAt            pgtype.Timestamptz
}

func requirementsFromGen(rows []gen.ListPublishedPofRequirementsRow) []RequirementRow {
	out := make([]RequirementRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, requirementRowFields(
			row.ID, row.DestinationSpaceID, row.Name, row.GeoCode,
			row.VisaType, row.ProgramLabel, row.AmountSchedule, row.Currency,
			row.FundsMustBeLiquid, row.AcceptedProof, row.Notes,
			row.EffectiveDate, row.SourceUrl, row.SourceUrlLastChecked,
			row.Status, row.IsActive, row.AiGenerated, row.HitlReviewedAt,
			row.IsJapabotIndexed, row.CreatedAt, row.UpdatedAt))
	}

	return out
}

func requirementRowFields(
	id, destSpaceID pgtype.UUID, name, geoCode *string,
	visaType, programLabel string, amountSchedule []byte, currency string,
	liquid bool, acceptedProof []byte, notes *string,
	effectiveDate pgtype.Date, sourceURL *string, lastChecked pgtype.Date,
	status string, isActive bool, aiGenerated bool, hitlReviewedAt pgtype.Timestamptz,
	japabotIndexed *bool, createdAt, updatedAt pgtype.Timestamptz,
) RequirementRow {
	// The scan targets are pgtype.Bool/bool — non-null columns decode
	// identically; a null is_japabot_indexed reads false as it did in the
	// original scan-into-bool shape (which errored — unreachable in
	// practice since every insert writes the column).
	indexed := false
	if japabotIndexed != nil {
		indexed = *japabotIndexed
	}

	return RequirementRow{
		ID: id, DestinationSpaceID: destSpaceID, DestinationSpaceName: name, DestinationSpaceCode: geoCode,
		VisaType: visaType, ProgramLabel: programLabel, AmountSchedule: amountSchedule, Currency: currency,
		FundsMustBeLiquid: pgtype.Bool{Bool: liquid, Valid: true}, AcceptedProof: acceptedProof, Notes: notes,
		EffectiveDate: effectiveDate, SourceURL: sourceURL, SourceURLLastChecked: lastChecked,
		Status: status, IsActive: pgtype.Bool{Bool: isActive, Valid: true}, AIGenerated: aiGenerated, HITLReviewedAt: hitlReviewedAt,
		IsJapabotIndexed: indexed, CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
}

// ListRequirements returns published, active requirements filtered by
// destination and/or visa type. Public.
func (s *Store) ListRequirements(ctx context.Context, destSpaceID pgtype.UUID, visaType string) ([]RequirementRow, error) {
	rows, err := gen.New(s.pool.Reader).ListPublishedPofRequirements(ctx, gen.ListPublishedPofRequirementsParams{
		DestinationSpaceID: destSpaceID,
		VisaType:           visaType,
	})
	if err != nil {
		return nil, err
	}

	return requirementsFromGen(rows), nil
}

// DistinctVisaTypes returns the visa types present for a destination —
// filter options for the UI (Rule 16: options come from the API).
func (s *Store) DistinctVisaTypes(ctx context.Context, destSpaceID pgtype.UUID) ([]string, error) {
	out, err := gen.New(s.pool.Reader).DistinctPofVisaTypes(ctx, destSpaceID)
	if err != nil {
		return nil, err
	}

	return out, nil
}

// AdminListRequirements returns requirements in any status (admin).
// q matches program_label/visa_type (ILIKE); sort+order select a
// whitelisted column — unknown keys fall back to updated_at DESC.
func (s *Store) AdminListRequirements(ctx context.Context, destSpaceID pgtype.UUID, visaType, status, q, sort, order string, page, limit int32) ([]RequirementRow, int64, error) {
	// Sort keys are whitelisted in Go before binding — unknown keys fall
	// back to updated_at DESC, matching the original builder.
	sortKey := ""
	if _, ok := adminSortColumn(sort); ok {
		sortKey = strings.ToLower(sort)
		if sortKey == "destination_space_name" {
			sortKey = "destination"
		}
	}

	orderDir := "desc"
	if strings.EqualFold(order, "asc") {
		orderDir = "asc"
	}

	total, err := gen.New(s.pool.Reader).AdminCountPofRequirements(ctx, gen.AdminCountPofRequirementsParams{
		DestinationSpaceID: destSpaceID,
		VisaType:           visaType,
		Status:             status,
		Q:                  q,
	})
	if err != nil {
		return nil, 0, err
	}

	rows, err := gen.New(s.pool.Reader).AdminListPofRequirements(ctx, gen.AdminListPofRequirementsParams{
		DestinationSpaceID: destSpaceID,
		VisaType:           visaType,
		Status:             status,
		Q:                  q,
		SortKey:            sortKey,
		SortDir:            orderDir,
		LimitRows:          limit,
		OffsetRows:         (page - 1) * limit,
	})
	if err != nil {
		return nil, 0, err
	}

	out := make([]RequirementRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, requirementRowFields(
			row.ID, row.DestinationSpaceID, row.Name, row.GeoCode,
			row.VisaType, row.ProgramLabel, row.AmountSchedule, row.Currency,
			row.FundsMustBeLiquid, row.AcceptedProof, row.Notes,
			row.EffectiveDate, row.SourceUrl, row.SourceUrlLastChecked,
			row.Status, row.IsActive, row.AiGenerated, row.HitlReviewedAt,
			row.IsJapabotIndexed, row.CreatedAt, row.UpdatedAt))
	}

	return out, total, nil
}

// adminSortColumn maps a user-supplied sort key to a qualified column
// expression. Returns false for unknown columns to prevent SQL injection
// via the sort query param (geo-aware-tool-pattern.md admin list pattern).
func adminSortColumn(key string) (string, bool) {
	switch strings.ToLower(key) {
	case "destination", "destination_space_name":
		return "s.name", true
	case "visa_type":
		return "p.visa_type", true
	case "program_label":
		return "p.program_label", true
	case "currency":
		return "p.currency", true
	case "effective_date":
		return "p.effective_date", true
	case "status":
		return "p.status", true
	case "created_at":
		return "p.created_at", true
	case "updated_at":
		return "p.updated_at", true
	}

	return "", false
}

// CreateRequirement inserts a requirement (admin).
func (s *Store) CreateRequirement(ctx context.Context, r RequirementRow) (pgtype.UUID, error) {
	return gen.New(s.pool.Writer).InsertPofRequirement(ctx, gen.InsertPofRequirementParams{
		DestinationSpaceID: r.DestinationSpaceID,
		VisaType:           r.VisaType,
		ProgramLabel:       r.ProgramLabel,
		AmountSchedule:     r.AmountSchedule,
		Currency:           r.Currency,
		FundsMustBeLiquid:  r.FundsMustBeLiquid.Bool,
		AcceptedProof:      r.AcceptedProof,
		Notes:              r.Notes,
		EffectiveDate:      r.EffectiveDate,
		SourceUrl:          strOrEmpty(r.SourceURL),
		Status:             r.Status,
		AiGenerated:        r.AIGenerated,
	})
}

// UpdateRequirement applies a partial update (admin). Only non-nil fields
// change; NULL JSONB fields are left untouched via COALESCE.
func (s *Store) UpdateRequirement(ctx context.Context, id pgtype.UUID, r RequirementRow) error {
	// Nil-means-unchanged adapters: empty byte slices, invalid pgtype
	// values, and empty strings all rode as NULL in the original — the
	// COALESCE arms fell through and the column survived.
	var liquid *bool
	if r.FundsMustBeLiquid.Valid {
		v := r.FundsMustBeLiquid.Bool
		liquid = &v
	}

	var isActive *bool
	if r.IsActive.Valid {
		v := r.IsActive.Bool
		isActive = &v
	}

	var amountSchedule []byte
	if len(r.AmountSchedule) > 0 {
		amountSchedule = r.AmountSchedule
	}

	var acceptedProof []byte
	if len(r.AcceptedProof) > 0 {
		acceptedProof = r.AcceptedProof
	}

	res, err := gen.New(s.pool.Writer).UpdatePofRequirement(ctx, gen.UpdatePofRequirementParams{
		DestinationSpaceID: r.DestinationSpaceID,
		VisaType:           r.VisaType,
		ProgramLabel:       r.ProgramLabel,
		AmountSchedule:     amountSchedule,
		Currency:           r.Currency,
		FundsMustBeLiquid:  liquid,
		AcceptedProof:      acceptedProof,
		Notes:              r.Notes,
		EffectiveDate:      r.EffectiveDate,
		SourceUrl:          r.SourceURL,
		Status:             r.Status,
		IsActive:           isActive,
		ID:                 id,
	})
	if err != nil {
		return err
	}

	if res == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ApproveRequirement publishes a requirement (HITL). Only rows awaiting
// review may be approved — re-approving published rows or resurrecting
// rejected ones is rejected by the status guard.
func (s *Store) ApproveRequirement(ctx context.Context, id, reviewerID pgtype.UUID, notes string) error {
	res, err := gen.New(s.pool.Writer).ApprovePofRequirement(ctx, gen.ApprovePofRequirementParams{
		HitlReviewedBy:  reviewerID,
		HitlReviewNotes: notes,
		ID:              id,
	})
	if err != nil {
		return err
	}

	if res == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// helpers — arg placeholders and nullable coercion

func strOrEmpty(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}

// GetRequirement returns a requirement by ID regardless of status
// (admin detail view).
func (s *Store) GetRequirement(ctx context.Context, id pgtype.UUID) (RequirementRow, error) {
	row, err := gen.New(s.pool.Reader).GetPofRequirementByID(ctx, id)
	if err != nil {
		return RequirementRow{}, err
	}

	return requirementRowFields(
		row.ID, row.DestinationSpaceID, row.Name, row.GeoCode,
		row.VisaType, row.ProgramLabel, row.AmountSchedule, row.Currency,
		row.FundsMustBeLiquid, row.AcceptedProof, row.Notes,
		row.EffectiveDate, row.SourceUrl, row.SourceUrlLastChecked,
		row.Status, row.IsActive, row.AiGenerated, row.HitlReviewedAt,
		row.IsJapabotIndexed, row.CreatedAt, row.UpdatedAt), nil
}

// DeleteRequirement removes a non-published requirement. Published rows
// are protected — they feed the public calculator.
func (s *Store) DeleteRequirement(ctx context.Context, id pgtype.UUID) error {
	res, err := gen.New(s.pool.Writer).DeletePofRequirement(ctx, id)
	if err != nil {
		return err
	}

	if res == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// RejectRequirement marks a pending/draft requirement rejected (HITL).
// Published rows are protected — a live requirement is withdrawn via
// is_active, not rejected back into the review queue.
func (s *Store) RejectRequirement(ctx context.Context, id, reviewerID pgtype.UUID, notes string) error {
	res, err := gen.New(s.pool.Writer).RejectPofRequirement(ctx, gen.RejectPofRequirementParams{
		HitlReviewedBy:  reviewerID,
		HitlReviewNotes: notes,
		ID:              id,
	})
	if err != nil {
		return err
	}

	if res == 0 {
		return pgx.ErrNoRows
	}

	return nil
}
