// Package sopgenerator implements the AI SOP Generator (§110, ADR-121).
//
// Three content tiers: sop_templates (admin-managed structure scaffolds),
// sop_samples (HITL-published reference SOPs, JapaBot-indexed), and
// sop_drafts (private user-owned generation output, soft-deleted). Draft
// generation is asynchronous via the sop:generate Asynq task.
// // Ref: japaconnect-engineering/sections/110-sop-generator.md
// //	japaconnect-engineering/adr/ADR-121-sop-generator.md
package sopgenerator

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"encoding/json"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Content statuses.
const (
	StatusDraft     = "draft"
	StatusAIDraft   = "ai_draft"
	StatusPending   = "pending"
	StatusPublished = "published"
	StatusRejected  = "rejected"
)

// Draft statuses.
const (
	DraftQueued    = "queued"
	DraftGenerated = "generated"
	DraftFailed    = "failed"
)

// Store is the data-access layer for the sop_* tables. Direct pgx — no
// sqlc queries for these tables yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates an SOP store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// TemplateRow is a single sop_templates row.
type TemplateRow struct {
	ID                 pgtype.UUID
	DestinationSpaceID pgtype.UUID
	Purpose            string
	Title              string
	Structure          []byte // jsonb
	Status             string
	IsActive           pgtype.Bool
	AIGenerated        bool
	CreatedAt          pgtype.Timestamptz
	UpdatedAt          pgtype.Timestamptz
}

// SampleRow is a single sop_samples row.
type SampleRow struct {
	ID                 pgtype.UUID
	DestinationSpaceID pgtype.UUID
	DestinationName    *string
	ProgramLevel       string
	FieldOfStudy       *string
	Title              string
	Body               string
	WordCount          pgtype.Int4
	Status             string
	AIGenerated        bool
	IsJapabotIndexed   bool
	CreatedAt          pgtype.Timestamptz
}

// DraftRow is a single sop_drafts row.
type DraftRow struct {
	ID                 pgtype.UUID
	UserID             pgtype.UUID
	DestinationSpaceID pgtype.UUID
	Purpose            string
	Program            *string
	Institution        *string
	Title              *string
	Inputs             []byte // jsonb
	GeneratedText      *string
	Status             string
	AIModel            *string
	AIPromptHash       *string
	Version            int32
	CreatedAt          pgtype.Timestamptz
	UpdatedAt          pgtype.Timestamptz
}

// --- sqlc row mapping helpers -------------------------------------------
// The store's public row structs predate the generated types; mapping is
// field-for-field with pgtype validity reconstruction — NOT NULL columns
// were always valid under positional scans, nullable columns map nil ↔
// invalid.

func templateRowFromGen(r gen.ListPublishedSOPTemplatesRow) TemplateRow {
	return TemplateRow{
		ID: r.ID, DestinationSpaceID: r.DestinationSpaceID, Purpose: r.Purpose,
		Title: r.Title, Structure: []byte(r.Structure), Status: r.Status,
		IsActive: pgtype.Bool{Bool: r.IsActive, Valid: true}, AIGenerated: r.AiGenerated,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func templateRowFromAdminGen(r gen.ListAllSOPTemplatesRow) TemplateRow {
	return TemplateRow{
		ID: r.ID, DestinationSpaceID: r.DestinationSpaceID, Purpose: r.Purpose,
		Title: r.Title, Structure: []byte(r.Structure), Status: r.Status,
		IsActive: pgtype.Bool{Bool: r.IsActive, Valid: true}, AIGenerated: r.AiGenerated,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func int4FromPtr(v *int32) pgtype.Int4 {
	if v == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: *v, Valid: true}
}

func sampleRowFromGen(r gen.ListPublishedSOPSamplesRow) SampleRow {
	return SampleRow{
		ID: r.ID, DestinationSpaceID: r.DestinationSpaceID, DestinationName: r.DestinationName,
		ProgramLevel: r.ProgramLevel, FieldOfStudy: r.FieldOfStudy, Title: r.Title,
		Body: r.Body, WordCount: int4FromPtr(r.WordCount), Status: r.Status,
		AIGenerated: r.AiGenerated, IsJapabotIndexed: r.IsJapabotIndexed != nil && *r.IsJapabotIndexed, CreatedAt: r.CreatedAt,
	}
}

func sampleRowFromAdminGen(r gen.ListAdminSOPSamplesRow) SampleRow {
	return SampleRow{
		ID: r.ID, DestinationSpaceID: r.DestinationSpaceID, DestinationName: r.DestinationName,
		ProgramLevel: r.ProgramLevel, FieldOfStudy: r.FieldOfStudy, Title: r.Title,
		Body: r.Body, WordCount: int4FromPtr(r.WordCount), Status: r.Status,
		AIGenerated: r.AiGenerated, IsJapabotIndexed: r.IsJapabotIndexed != nil && *r.IsJapabotIndexed, CreatedAt: r.CreatedAt,
	}
}

func sampleRowFromOneGen(r gen.GetPublishedSOPSampleRow) SampleRow {
	return SampleRow{
		ID: r.ID, DestinationSpaceID: r.DestinationSpaceID, DestinationName: r.DestinationName,
		ProgramLevel: r.ProgramLevel, FieldOfStudy: r.FieldOfStudy, Title: r.Title,
		Body: r.Body, WordCount: int4FromPtr(r.WordCount), Status: r.Status,
		AIGenerated: r.AiGenerated, IsJapabotIndexed: r.IsJapabotIndexed != nil && *r.IsJapabotIndexed, CreatedAt: r.CreatedAt,
	}
}

func draftRowFromGen(r gen.GetSOPDraftRow) DraftRow {
	return DraftRow{
		ID: r.ID, UserID: r.UserID, DestinationSpaceID: r.DestinationSpaceID,
		Purpose: r.Purpose, Program: r.Program, Institution: r.Institution,
		Title: r.Title, Inputs: []byte(r.Inputs), GeneratedText: r.GeneratedText,
		Status: r.Status, AIModel: r.AiModel, AIPromptHash: r.AiPromptHash,
		Version: r.Version, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func draftRowFromListGen(r gen.ListSOPDraftsRow) DraftRow {
	return DraftRow{
		ID: r.ID, UserID: r.UserID, DestinationSpaceID: r.DestinationSpaceID,
		Purpose: r.Purpose, Program: r.Program, Institution: r.Institution,
		Title: r.Title, Inputs: []byte(r.Inputs), GeneratedText: r.GeneratedText,
		Status: r.Status, AIModel: r.AiModel,
		Version: r.Version, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func fieldRowFromGen(r gen.SopField) FieldRow {
	return FieldRow{ID: r.ID, Name: r.Name, IsActive: r.IsActive, SortOrder: r.SortOrder, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

// strPtr keeps a non-nil pointer so the empty-disable truth table in
// the generated queries sees ” (never NULL) for text filters.
func strPtr(v string) *string { return &v }

// int32Ptr flattens pgtype.Int4 into the nilable form narg params expect.
func int32Ptr(v pgtype.Int4) *int32 {
	if !v.Valid {
		return nil
	}
	return &v.Int32
}

// boolPtr flattens pgtype.Bool into the nilable form narg params expect.
func boolPtr(v pgtype.Bool) *bool {
	if !v.Valid {
		return nil
	}
	return &v.Bool
}

// nullJSON replicates the pre-conversion nullBytes contract: empty input
// encodes SQL NULL so the COALESCE partial-update arms keep existing values.
func nullJSON(b []byte) json.RawMessage {
	if len(b) == 0 {
		return nil
	}
	return json.RawMessage(b)
}

// ListTemplates returns published templates for a destination (plus
// generic NULL-destination templates) and purpose.
func (s *Store) ListTemplates(ctx context.Context, destSpaceID pgtype.UUID, purpose string) ([]TemplateRow, error) {
	rows, err := gen.New(s.pool.Reader).ListPublishedSOPTemplates(ctx, gen.ListPublishedSOPTemplatesParams{
		DestinationSpaceID: destSpaceID,
		Purpose:            strPtr(purpose),
	})
	if err != nil {
		return nil, err
	}

	out := make([]TemplateRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, templateRowFromGen(r))
	}

	return out, nil
}

// ListSamples returns published samples filtered by dest/level/field.
func (s *Store) ListSamples(ctx context.Context, destSpaceID pgtype.UUID, level, field string, page, limit int32) ([]SampleRow, int64, error) {
	filter := gen.CountPublishedSOPSamplesParams{
		DestinationSpaceID: destSpaceID,
		ProgramLevel:       strPtr(level),
		FieldOfStudy:       strPtr(field),
	}
	total, err := gen.New(s.pool.Reader).CountPublishedSOPSamples(ctx, filter)
	if err != nil {
		return nil, 0, err
	}

	rows, err := gen.New(s.pool.Reader).ListPublishedSOPSamples(ctx, gen.ListPublishedSOPSamplesParams{
		DestinationSpaceID: destSpaceID,
		ProgramLevel:       strPtr(level),
		FieldOfStudy:       strPtr(field),
		Lim:                limit,
		Off:                (page - 1) * limit,
	})
	if err != nil {
		return nil, 0, err
	}

	out := make([]SampleRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, sampleRowFromGen(r))
	}

	return out, total, nil
}

// GetSample returns one published sample by id.
func (s *Store) GetSample(ctx context.Context, id pgtype.UUID) (SampleRow, error) {
	r, err := gen.New(s.pool.Reader).GetPublishedSOPSample(ctx, id)
	if err != nil {
		return SampleRow{}, err
	}

	return sampleRowFromOneGen(r), nil
}

// CreateDraft inserts a queued draft owned by the user.
func (s *Store) CreateDraft(ctx context.Context, d DraftRow) (pgtype.UUID, error) {
	return gen.New(s.pool.Writer).CreateSOPDraft(ctx, gen.CreateSOPDraftParams{
		UserID:             d.UserID,
		DestinationSpaceID: d.DestinationSpaceID,
		Purpose:            d.Purpose,
		Program:            d.Program,
		Institution:        d.Institution,
		Title:              d.Title,
		Inputs:             json.RawMessage(d.Inputs),
		AiPromptHash:       d.AIPromptHash,
	})
}

// GetDraft returns a draft by id (any status). Callers must check
// ownership.
func (s *Store) GetDraft(ctx context.Context, id pgtype.UUID) (DraftRow, error) {
	r, err := gen.New(s.pool.Reader).GetSOPDraft(ctx, id)
	if err != nil {
		return DraftRow{}, err
	}

	return draftRowFromGen(r), nil
}

// ListDrafts returns a user's drafts, newest first.
func (s *Store) ListDrafts(ctx context.Context, userID pgtype.UUID, page, limit int32) ([]DraftRow, int64, error) {
	total, err := gen.New(s.pool.Reader).CountSOPDrafts(ctx, userID)
	if err != nil {
		return nil, 0, err
	}

	rows, err := gen.New(s.pool.Reader).ListSOPDrafts(ctx, gen.ListSOPDraftsParams{
		UserID: userID,
		Lim:    limit,
		Off:    (page - 1) * limit,
	})
	if err != nil {
		return nil, 0, err
	}

	out := make([]DraftRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, draftRowFromListGen(r))
	}

	return out, total, nil
}

// UpdateDraft edits a user draft (title, program, institution, and manual
// text edits — bumps version).
func (s *Store) UpdateDraft(ctx context.Context, id, userID pgtype.UUID, title, program, institution, generatedText *string) error {
	rows, err := gen.New(s.pool.Writer).UpdateSOPDraft(ctx, gen.UpdateSOPDraftParams{
		Title:         title,
		Program:       program,
		Institution:   institution,
		GeneratedText: generatedText,
		ID:            id,
		UserID:        userID,
	})
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// SoftDeleteDraft marks a draft deleted (Rule 11).
func (s *Store) SoftDeleteDraft(ctx context.Context, id, userID pgtype.UUID) error {
	rows, err := gen.New(s.pool.Writer).SoftDeleteSOPDraft(ctx, gen.SoftDeleteSOPDraftParams{ID: id, UserID: userID})
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// MarkDraftGenerated stores the generated output (sop:generate worker).
func (s *Store) MarkDraftGenerated(ctx context.Context, id pgtype.UUID, text string, model *string) error {
	rows, err := gen.New(s.pool.Writer).MarkSOPDraftGenerated(ctx, gen.MarkSOPDraftGeneratedParams{
		GeneratedText: &text,
		AiModel:       model,
		ID:            id,
	})
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// MarkDraftFailed flips a queued draft to failed (sop:generate worker).
func (s *Store) MarkDraftFailed(ctx context.Context, id pgtype.UUID) error {
	return gen.New(s.pool.Writer).MarkSOPDraftFailed(ctx, id)
}

// CountDraftsThisMonth is the quota fallback when Valkey is unavailable —
// counts drafts created in the current UTC month.
func (s *Store) CountDraftsThisMonth(ctx context.Context, userID pgtype.UUID) (int64, error) {
	return gen.New(s.pool.Reader).CountSOPDraftsThisMonth(ctx, userID)
}

// AdminListTemplates returns templates in any status (admin).
func (s *Store) AdminListTemplates(ctx context.Context, page, limit int32) ([]TemplateRow, int64, error) {
	total, err := gen.New(s.pool.Reader).CountSOPTemplates(ctx)
	if err != nil {
		return nil, 0, err
	}

	rows, err := gen.New(s.pool.Reader).ListAllSOPTemplates(ctx, gen.ListAllSOPTemplatesParams{
		Lim: limit,
		Off: (page - 1) * limit,
	})
	if err != nil {
		return nil, 0, err
	}

	out := make([]TemplateRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, templateRowFromAdminGen(r))
	}

	return out, total, nil
}

// CreateTemplate inserts a template (admin form or tool:generate_draft
// Content Agent output).
func (s *Store) CreateTemplate(ctx context.Context, t TemplateRow) (pgtype.UUID, error) {
	return gen.New(s.pool.Writer).CreateSOPTemplate(ctx, gen.CreateSOPTemplateParams{
		DestinationSpaceID: t.DestinationSpaceID,
		Purpose:            t.Purpose,
		Title:              t.Title,
		Structure:          json.RawMessage(t.Structure),
		Status:             t.Status,
		AiGenerated:        t.AIGenerated,
	})
}

// ApproveSample publishes a sample (HITL).
func (s *Store) ApproveSample(ctx context.Context, id, reviewerID pgtype.UUID, notes string) error {
	rows, err := gen.New(s.pool.Writer).ApproveSOPSample(ctx, gen.ApproveSOPSampleParams{ID: id, ReviewerID: reviewerID, Notes: notes})
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ApproveTemplate publishes a template (HITL approve path for Content
// Agent drafts).
func (s *Store) ApproveTemplate(ctx context.Context, id, reviewerID pgtype.UUID, notes string) error {
	rows, err := gen.New(s.pool.Writer).ApproveSOPTemplate(ctx, gen.ApproveSOPTemplateParams{ID: id, ReviewerID: reviewerID, Notes: notes})
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// RejectTemplate marks a template draft rejected (HITL).
func (s *Store) RejectTemplate(ctx context.Context, id pgtype.UUID) error {
	rows, err := gen.New(s.pool.Writer).RejectSOPTemplate(ctx, id)
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// RejectSample marks a pending/draft sample rejected (HITL).
func (s *Store) RejectSample(ctx context.Context, id, reviewerID pgtype.UUID, notes string) error {
	rows, err := gen.New(s.pool.Writer).RejectSOPSample(ctx, gen.RejectSOPSampleParams{ID: id, ReviewerID: reviewerID, Notes: notes})
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// UpdateTemplate applies a partial update (admin).
func (s *Store) UpdateTemplate(ctx context.Context, id pgtype.UUID, t TemplateRow) error {
	rows, err := gen.New(s.pool.Writer).UpdateSOPTemplate(ctx, gen.UpdateSOPTemplateParams{
		DestinationSpaceID: t.DestinationSpaceID,
		Purpose:            strPtr(t.Purpose),
		Title:              strPtr(t.Title),
		Structure:          nullJSON(t.Structure),
		IsActive:           boolPtr(t.IsActive),
		ID:                 id,
	})
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// DeleteTemplate removes a non-published template.
func (s *Store) DeleteTemplate(ctx context.Context, id pgtype.UUID) error {
	rows, err := gen.New(s.pool.Writer).DeleteSOPTemplate(ctx, id)
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// AdminListSamples returns all samples regardless of status (admin).
func (s *Store) AdminListSamples(ctx context.Context, destSpaceID pgtype.UUID, status string, page, limit int32) ([]SampleRow, int64, error) {
	filter := gen.CountAdminSOPSamplesParams{
		DestinationSpaceID: destSpaceID,
		Status:             strPtr(status),
	}
	total, err := gen.New(s.pool.Reader).CountAdminSOPSamples(ctx, filter)
	if err != nil {
		return nil, 0, err
	}

	rows, err := gen.New(s.pool.Reader).ListAdminSOPSamples(ctx, gen.ListAdminSOPSamplesParams{
		DestinationSpaceID: destSpaceID,
		Status:             strPtr(status),
		Lim:                limit,
		Off:                (page - 1) * limit,
	})
	if err != nil {
		return nil, 0, err
	}

	out := make([]SampleRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, sampleRowFromAdminGen(r))
	}

	return out, total, nil
}

// CreateSample inserts a sample (admin).
func (s *Store) CreateSample(ctx context.Context, r SampleRow) (pgtype.UUID, error) {
	return gen.New(s.pool.Writer).CreateSOPSample(ctx, gen.CreateSOPSampleParams{
		DestinationSpaceID: r.DestinationSpaceID,
		ProgramLevel:       r.ProgramLevel,
		FieldOfStudy:       r.FieldOfStudy,
		Title:              r.Title,
		Body:               r.Body,
		WordCount:          int32Ptr(r.WordCount),
		Status:             r.Status,
		AiGenerated:        r.AIGenerated,
	})
}

// UpdateSample applies a partial update (admin).
func (s *Store) UpdateSample(ctx context.Context, id pgtype.UUID, r SampleRow) error {
	rows, err := gen.New(s.pool.Writer).UpdateSOPSample(ctx, gen.UpdateSOPSampleParams{
		DestinationSpaceID: r.DestinationSpaceID,
		ProgramLevel:       strPtr(r.ProgramLevel),
		FieldOfStudy:       r.FieldOfStudy,
		Title:              strPtr(r.Title),
		Body:               strPtr(r.Body),
		WordCount:          int32Ptr(r.WordCount),
		ID:                 id,
	})
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// DeleteSample removes a non-published sample.
func (s *Store) DeleteSample(ctx context.Context, id pgtype.UUID) error {
	rows, err := gen.New(s.pool.Writer).DeleteSOPSample(ctx, id)
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ---------------------------------------------------------------------
// Fields (sop_fields) — curated field-of-study dictionary
// ---------------------------------------------------------------------

// FieldRow is the internal sop_fields representation.
type FieldRow struct {
	ID        pgtype.UUID        `json:"id"`
	Name      string             `json:"name"`
	IsActive  bool               `json:"is_active"`
	SortOrder int32              `json:"sort_order"`
	CreatedAt pgtype.Timestamptz `json:"created_at"`
	UpdatedAt pgtype.Timestamptz `json:"updated_at"`
}

// ListActiveFields returns active field options for the public select,
// ordered by sort_order then name.
func (s *Store) ListActiveFields(ctx context.Context) ([]FieldRow, error) {
	rows, err := gen.New(s.pool.Reader).ListActiveSOPFields(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]FieldRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, fieldRowFromGen(r))
	}

	return out, nil
}

// AdminListFields returns all field rows (any is_active) matching an
// optional case-insensitive name search, with total count for pagination.
func (s *Store) AdminListFields(ctx context.Context, q string, page, limit int32) ([]FieldRow, int64, error) {
	total, err := gen.New(s.pool.Reader).CountAdminSOPFields(ctx, strPtr(q))
	if err != nil {
		return nil, 0, err
	}

	rows, err := gen.New(s.pool.Reader).ListAdminSOPFields(ctx, gen.ListAdminSOPFieldsParams{
		NameSearch: strPtr(q),
		Lim:        limit,
		Off:        (page - 1) * limit,
	})
	if err != nil {
		return nil, 0, err
	}

	out := make([]FieldRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, fieldRowFromGen(r))
	}

	return out, total, nil
}

// CreateField inserts a field row and returns its id.
func (s *Store) CreateField(ctx context.Context, r FieldRow) (pgtype.UUID, error) {
	return gen.New(s.pool.Writer).CreateSOPField(ctx, gen.CreateSOPFieldParams{
		Name:      r.Name,
		IsActive:  r.IsActive,
		SortOrder: r.SortOrder,
	})
}

// UpdateField applies a partial update via COALESCE (admin).
func (s *Store) UpdateField(ctx context.Context, id pgtype.UUID, name *string, isActive *bool, sortOrder *int32) error {
	rows, err := gen.New(s.pool.Writer).UpdateSOPField(ctx, gen.UpdateSOPFieldParams{
		Name:      name,
		IsActive:  isActive,
		SortOrder: sortOrder,
		ID:        id,
	})
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// EnsureField inserts a field row when absent — auto-curates the
// dictionary when a sample carries a field_of_study value not yet in the
// managed list. ON CONFLICT DO NOTHING makes repeated writes idempotent.
func (s *Store) EnsureField(ctx context.Context, name string) error {
	return gen.New(s.pool.Writer).EnsureSOPField(ctx, name)
}

// DeleteField removes a field row. Samples keep their stored
// field_of_study text — deleting a field only removes the option.
func (s *Store) DeleteField(ctx context.Context, id pgtype.UUID) error {
	rows, err := gen.New(s.pool.Writer).DeleteSopField(ctx, id)
	if err != nil {
		return err
	}

	if rows == 0 {
		return pgx.ErrNoRows
	}

	return nil
}
