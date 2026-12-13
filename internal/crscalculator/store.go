// Package crscalculator implements the Express Entry CRS Calculator
// (§107, ADR-118).
//
// The package provides versioned CRS scoring tables (crs_rulesets +
// crs_factor_points), draw history (crs_draws), and authenticated score
// history (crs_score_history). Point values are data — the engine in
// service.go interprets factor rows against a submitted profile, so an
// IRCC rules change lands as a new ruleset, not a code deploy.
// // Ref: japaconnect-engineering/sections/107-crs-calculator.md
// //	japaconnect-engineering/adr/ADR-118-crs-calculator.md
package crscalculator

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Factor groups (§107).
const (
	GroupCore            = "core"
	GroupSpouse          = "spouse"
	GroupTransferability = "transferability"
	GroupAdditional      = "additional"
)

// Ruleset statuses.
const (
	RulesetDraft      = "draft"
	RulesetActive     = "active"
	RulesetSuperseded = "superseded"
)

// Draw categories.
const (
	DrawGeneral     = "general"
	DrawCEC         = "cec"
	DrawPNP         = "pnp"
	DrawFrench      = "french"
	DrawSTEM        = "stem"
	DrawHealth      = "health"
	DrawTrades      = "trades"
	DrawAgriculture = "agriculture"
	DrawEducation   = "education"
	DrawTransport   = "transport"
)

// Store is the data-access layer for the crs_* tables. Direct pgx
// queries — no sqlc-generated queries for these tables yet. No business
// logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a CRS calculator store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// RulesetRow is a single crs_rulesets row.
type RulesetRow struct {
	ID            pgtype.UUID
	VersionLabel  string
	EffectiveDate pgtype.Date
	Status        string
	SourceURL     *string
}

// FactorRow is a single crs_factor_points row.
type FactorRow struct {
	ID               pgtype.UUID
	RulesetID        pgtype.UUID
	FactorGroup      string
	FactorKey        string
	InputDescriptor  []byte // jsonb
	Label            string
	PointsSingle     int32
	PointsWithSpouse pgtype.Int4
	SortOrder        int32
}

// DrawRow is a single crs_draws row.
type DrawRow struct {
	ID                pgtype.UUID
	DrawNumber        pgtype.Int4
	DrawDate          pgtype.Date
	Category          string
	CRSCutoff         int32
	InvitationsIssued int32
	TieBreakRule      *string
	SourceURL         *string
	Status            string
}

// ScoreHistoryRow is a single crs_score_history row.
type ScoreHistoryRow struct {
	ID        pgtype.UUID
	UserID    pgtype.UUID
	RulesetID pgtype.UUID
	Inputs    []byte
	Score     int32
	Breakdown []byte
	CreatedAt pgtype.Timestamptz
}

// GetActiveRuleset returns the most recent active ruleset.
func (s *Store) GetActiveRuleset(ctx context.Context) (RulesetRow, error) {
	row, err := gen.New(s.pool.Reader).GetActiveCRSRuleset(ctx)
	return rulesetFromFields(row.ID, row.VersionLabel, row.EffectiveDate, row.Status, row.SourceUrl), err
}

// GetRulesetByVersion returns a ruleset by its version label. Public
// callers may score against active or superseded (historical) rulesets —
// draft/rejected rulesets are admin-only and resolve to ErrNoRows here.
func (s *Store) GetRulesetByVersion(ctx context.Context, version string) (RulesetRow, error) {
	row, err := gen.New(s.pool.Reader).GetCRSRulesetByVersion(ctx, version)
	return rulesetFromFields(row.ID, row.VersionLabel, row.EffectiveDate, row.Status, row.SourceUrl), err
}

// ListRulesets returns all rulesets (admin).
func (s *Store) ListRulesets(ctx context.Context) ([]RulesetRow, error) {
	rows, err := gen.New(s.pool.Reader).ListCRSRulesets(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]RulesetRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, rulesetFromFields(row.ID, row.VersionLabel, row.EffectiveDate, row.Status, row.SourceUrl))
	}

	return out, nil
}

// ListFactorPoints returns all factor rows for a ruleset, ordered.
func (s *Store) ListFactorPoints(ctx context.Context, rulesetID pgtype.UUID) ([]FactorRow, error) {
	rows, err := gen.New(s.pool.Reader).ListCRSFactorPoints(ctx, rulesetID)
	if err != nil {
		return nil, err
	}

	out := make([]FactorRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, factorFromGen(row))
	}

	return out, nil
}

// ListDraws returns published draws, optionally filtered by category,
// newest first.
func (s *Store) ListDraws(ctx context.Context, category string, limit int32) ([]DrawRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}

	rows, err := gen.New(s.pool.Reader).ListPublishedCRSDraws(ctx, gen.ListPublishedCRSDrawsParams{
		Category:  category,
		LimitRows: limit,
	})
	if err != nil {
		return nil, err
	}

	out := make([]DrawRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, drawFromFields(row.ID, row.DrawNumber, row.DrawDate, row.Category,
			row.CrsCutoff, row.InvitationsIssued, row.TieBreakRule, row.SourceUrl, row.Status))
	}

	return out, nil
}

// AdminListDraws returns draws in any status (admin surface).
func (s *Store) AdminListDraws(ctx context.Context, limit int32) ([]DrawRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 500
	}

	rows, err := gen.New(s.pool.Reader).AdminListCRSDraws(ctx, limit)
	if err != nil {
		return nil, err
	}

	out := make([]DrawRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, drawFromFields(row.ID, row.DrawNumber, row.DrawDate, row.Category,
			row.CrsCutoff, row.InvitationsIssued, row.TieBreakRule, row.SourceUrl, row.Status))
	}

	return out, nil
}

// LatestDraws returns the most recent published draw per category.
func (s *Store) LatestDraws(ctx context.Context) ([]DrawRow, error) {
	rows, err := gen.New(s.pool.Reader).LatestCRSDrawsPerCategory(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]DrawRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, drawFromFields(row.ID, row.DrawNumber, row.DrawDate, row.Category,
			row.CrsCutoff, row.InvitationsIssued, row.TieBreakRule, row.SourceUrl, row.Status))
	}

	return out, nil
}

// The ruleset/draw row types are shape-identical across queries but sqlc
// emits a distinct struct per query — the field-copy mappers below are
// deliberately trivial.
func rulesetFromFields(id pgtype.UUID, versionLabel string, effectiveDate pgtype.Date, status string, sourceURL *string) RulesetRow {
	return RulesetRow{ID: id, VersionLabel: versionLabel, EffectiveDate: effectiveDate, Status: status, SourceURL: sourceURL}
}

func drawFromFields(id pgtype.UUID, drawNumber *int32, drawDate pgtype.Date, category string, cutoff, invitations int32, tieBreak, sourceURL *string, status string) DrawRow {
	var num pgtype.Int4
	if drawNumber != nil {
		num = pgtype.Int4{Int32: *drawNumber, Valid: true}
	}

	return DrawRow{
		ID: id, DrawNumber: num, DrawDate: drawDate, Category: category,
		CRSCutoff: cutoff, InvitationsIssued: invitations, TieBreakRule: tieBreak,
		SourceURL: sourceURL, Status: status,
	}
}

func factorFromGen(row gen.CrsFactorPoint) FactorRow {
	var withSpouse pgtype.Int4
	if row.PointsWithSpouse != nil {
		withSpouse = pgtype.Int4{Int32: *row.PointsWithSpouse, Valid: true}
	}

	var sortOrder int32
	if row.SortOrder != nil {
		sortOrder = *row.SortOrder
	}

	return FactorRow{
		ID:               row.ID,
		RulesetID:        row.RulesetID,
		FactorGroup:      row.FactorGroup,
		FactorKey:        row.FactorKey,
		InputDescriptor:  row.InputDescriptor,
		Label:            row.Label,
		PointsSingle:     row.PointsSingle,
		PointsWithSpouse: withSpouse,
		SortOrder:        sortOrder,
	}
}

// SaveScoreHistory inserts a score-history row for an authenticated user.
func (s *Store) SaveScoreHistory(ctx context.Context, userID, rulesetID pgtype.UUID, inputs, breakdown []byte, score int32) (pgtype.UUID, error) {
	return gen.New(s.pool.Writer).InsertCRSScoreHistory(ctx, gen.InsertCRSScoreHistoryParams{
		UserID:    userID,
		RulesetID: rulesetID,
		Inputs:    inputs,
		Score:     score,
		Breakdown: breakdown,
	})
}

// ListScoreHistory returns a user's score history, newest first.
func (s *Store) ListScoreHistory(ctx context.Context, userID pgtype.UUID, page, limit int32) ([]ScoreHistoryRow, int64, error) {
	total, err := gen.New(s.pool.Reader).CountCRSScoreHistory(ctx, userID)
	if err != nil {
		return nil, 0, err
	}

	rows, err := gen.New(s.pool.Reader).ListCRSScoreHistory(ctx, gen.ListCRSScoreHistoryParams{
		UserID:     userID,
		LimitRows:  limit,
		OffsetRows: (page - 1) * limit,
	})
	if err != nil {
		return nil, 0, err
	}

	out := make([]ScoreHistoryRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, ScoreHistoryRow{
			ID:        row.ID,
			UserID:    row.UserID,
			RulesetID: row.RulesetID,
			Inputs:    row.Inputs,
			Score:     row.Score,
			Breakdown: row.Breakdown,
			CreatedAt: row.CreatedAt,
		})
	}

	return out, total, nil
}

// CreateRuleset inserts a new ruleset in the given status ('draft' for
// admin rows, 'ai_draft' for Content Agent output).
func (s *Store) CreateRuleset(ctx context.Context, tx pgx.Tx, versionLabel string, effectiveDate pgtype.Date, sourceURL string, aiGenerated bool) (pgtype.UUID, error) {
	status := "draft"
	if aiGenerated {
		status = "ai_draft"
	}

	return gen.New(tx).InsertCRSRuleset(ctx, gen.InsertCRSRulesetParams{
		VersionLabel:  versionLabel,
		EffectiveDate: effectiveDate,
		SourceUrl:     sourceURL,
		Status:        status,
		AiGenerated:   aiGenerated,
	})
}

// CreateFactorPoint inserts a factor row under a ruleset.
func (s *Store) CreateFactorPoint(ctx context.Context, tx pgx.Tx, f FactorRow) error {
	var withSpouse *int32
	if f.PointsWithSpouse.Valid {
		v := f.PointsWithSpouse.Int32
		withSpouse = &v
	}

	sortOrder := f.SortOrder

	return gen.New(tx).InsertCRSFactorPoint(ctx, gen.InsertCRSFactorPointParams{
		RulesetID:        f.RulesetID,
		FactorGroup:      f.FactorGroup,
		FactorKey:        f.FactorKey,
		InputDescriptor:  f.InputDescriptor,
		Label:            f.Label,
		PointsSingle:     f.PointsSingle,
		PointsWithSpouse: withSpouse,
		SortOrder:        &sortOrder,
	})
}

// ApproveRuleset marks a ruleset active and supersedes the prior active
// one, atomically.
func (s *Store) ApproveRuleset(ctx context.Context, id, reviewerID pgtype.UUID) error {
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return err
	}

	defer func() { _ = tx.Rollback(ctx) }()

	if err := gen.New(tx).SupersedeActiveCRSRulesets(ctx); err != nil {
		return err
	}

	res, err := gen.New(tx).ActivateCRSRuleset(ctx, gen.ActivateCRSRulesetParams{
		HitlReviewedBy: reviewerID,
		ID:             id,
	})
	if err != nil {
		return err
	}

	if res == 0 {
		return pgx.ErrNoRows
	}

	return tx.Commit(ctx)
}

// CreateDraw inserts a draw entry.
func (s *Store) CreateDraw(ctx context.Context, d DrawRow) (pgtype.UUID, error) {
	var insertDrawNumber *int32
	if d.DrawNumber.Valid {
		v := d.DrawNumber.Int32
		insertDrawNumber = &v
	}

	return gen.New(s.pool.Writer).InsertCRSDraw(ctx, gen.InsertCRSDrawParams{
		DrawNumber:        insertDrawNumber,
		DrawDate:          d.DrawDate,
		Category:          d.Category,
		CrsCutoff:         d.CRSCutoff,
		InvitationsIssued: d.InvitationsIssued,
		TieBreakRule:      d.TieBreakRule,
		SourceUrl:         d.SourceURL,
	})
}

// UpdateDraw updates mutable fields of a draw entry.
func (s *Store) UpdateDraw(ctx context.Context, id pgtype.UUID, d DrawRow) error {
	var drawNumber *int32
	if d.DrawNumber.Valid {
		v := d.DrawNumber.Int32
		drawNumber = &v
	}

	res, err := gen.New(s.pool.Writer).UpdateCRSDraw(ctx, gen.UpdateCRSDrawParams{
		DrawNumber:        drawNumber,
		DrawDate:          d.DrawDate,
		Category:          d.Category,
		CrsCutoff:         d.CRSCutoff,
		InvitationsIssued: d.InvitationsIssued,
		TieBreakRule:      d.TieBreakRule,
		SourceUrl:         d.SourceURL,
		ID:                id,
	})
	if err != nil {
		return err
	}

	if res == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// BeginTx exposes a transaction for multi-row admin writes.
func (s *Store) BeginTx(ctx context.Context) (pgx.Tx, error) {
	return s.pool.Writer.Begin(ctx)
}

// RejectRuleset marks a draft ruleset rejected (HITL reject path).
func (s *Store) RejectRuleset(ctx context.Context, id, reviewerID pgtype.UUID, notes string) error {
	res, err := gen.New(s.pool.Writer).RejectCRSRuleset(ctx, gen.RejectCRSRulesetParams{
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

// GetRuleset returns a ruleset by ID regardless of status (admin detail).
func (s *Store) GetRuleset(ctx context.Context, id pgtype.UUID) (RulesetRow, error) {
	row, err := gen.New(s.pool.Reader).GetCRSRulesetByID(ctx, id)
	return rulesetFromFields(row.ID, row.VersionLabel, row.EffectiveDate, row.Status, row.SourceUrl), err
}

// UpdateRuleset updates a non-active ruleset's metadata. Active/superseded
// rulesets are immutable — create a new version instead (§107 versioning).
// Factor rows are replaced wholesale when the request carries a factors list.
func (s *Store) UpdateRuleset(ctx context.Context, id pgtype.UUID, versionLabel string, effectiveDate pgtype.Date, sourceURL string, factors []FactorRow) error {
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return err
	}

	defer func() { _ = tx.Rollback(ctx) }()

	res, err := gen.New(tx).UpdateCRSRulesetMetadata(ctx, gen.UpdateCRSRulesetMetadataParams{
		VersionLabel:  versionLabel,
		EffectiveDate: effectiveDate,
		SourceUrl:     sourceURL,
		ID:            id,
	})
	if err != nil {
		return err
	}

	if res == 0 {
		return pgx.ErrNoRows
	}

	if factors != nil {
		if err := gen.New(tx).DeleteCRSFactorPointsForRuleset(ctx, id); err != nil {
			return err
		}

		for _, f := range factors {
			if err := s.CreateFactorPoint(ctx, tx, f); err != nil {
				return err
			}
		}
	}

	return tx.Commit(ctx)
}

// DeleteRuleset removes a draft/rejected ruleset. Active and superseded
// rulesets are protected — they may be referenced by crs_score_history.
func (s *Store) DeleteRuleset(ctx context.Context, id pgtype.UUID) error {
	res, err := gen.New(s.pool.Writer).DeleteCRSRuleset(ctx, id)
	if err != nil {
		return err
	}

	if res == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// DeleteDraw removes a draw entry.
func (s *Store) DeleteDraw(ctx context.Context, id pgtype.UUID) error {
	res, err := gen.New(s.pool.Writer).DeleteCRSDraw(ctx, id)
	if err != nil {
		return err
	}

	if res == 0 {
		return pgx.ErrNoRows
	}

	return nil
}
