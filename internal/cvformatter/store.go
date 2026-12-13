// Package cvformatter implements the International CV / Resume Formatter
// (§95, ADR-103).
// // The package manages two tables created by migration 000333:
// cv_standards (per-destination-space formatting guidance) and
// cv_format_sessions (individual CV formatting requests submitted by
// users). Standards are public; sessions are owner-scoped. The actual
// AI formatting is performed by an Asynq task — this package creates
// the session row, returns 202 Accepted, and exposes a poll/download
// endpoint.
// // Ref: japaconnect-engineering/sections/95-cv-formatter.md
// //	japaconnect-engineering/adr/ADR-103-cv-formatter.md
package cvformatter

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"

	"github.com/jedafe/japa/internal/db"
)

// Photo policies (§95).
const (
	PhotoPolicyRequired       = "required"
	PhotoPolicyOptional       = "optional"
	PhotoPolicyNotRecommended = "not_recommended"
	PhotoPolicyProhibited     = "prohibited"
)

// Session statuses (§95).
const (
	SessionStatusPending  = "pending"
	SessionStatusComplete = "complete"
	SessionStatusFailed   = "failed"
)

// Output formats (§95).
const (
	OutputFormatDOCX = "docx"
	OutputFormatPDF  = "pdf"
)

// Store is the data-access layer for cv_standards and cv_format_sessions.
// It uses direct pgx queries because these tables do not have
// sqlc-generated queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a CV formatter store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// StandardRow holds a single cv_standards row joined with the destination
// space name and geo_code.
type StandardRow struct {
	ID                     pgtype.UUID
	DestinationSpaceID     pgtype.UUID
	DestinationSpaceName   *string
	DestinationSpaceCode   *string
	RecommendedLengthPages *string
	PhotoPolicy            *string
	DateFormat             *string
	RecommendedSections    []string
	ToneGuidance           *string
	CommonPitfalls         *string
	CreatedAt              pgtype.Timestamptz
	UpdatedAt              pgtype.Timestamptz
}

// SessionRow holds a single cv_format_sessions row.
type SessionRow struct {
	ID pgtype.UUID

	UserID             pgtype.UUID
	OriginSpaceID      pgtype.UUID
	DestinationSpaceID pgtype.UUID
	InputText          string
	OutputText         *string
	OutputFormat       string
	Status             string
	AIModel            *string
	TokensUsed         *int32
	CreatedAt          pgtype.Timestamptz
	ExpiresAt          pgtype.Timestamptz
	// ADR-088 provenance columns (migration 000473).
	AIGenerated     bool
	AIPromptHash    *string
	HITLReviewedBy  pgtype.UUID
	HITLReviewedAt  pgtype.Timestamptz
	HITLReviewNotes *string
	// File upload metadata (migration 000487).
	OriginalFilename *string
	FileStoragePath  *string
	FileMimeType     *string
	FileSizeBytes    *int64
}

// ListStandards returns all cv_standards rows joined with destination
// space info, ordered by destination space name.
func standardFromGen(id, destinationSpaceID pgtype.UUID, destName string, destCode *string,
	recommendedLengthPages *string, photoPolicy, dateFormat *string, recommendedSections []string,
	toneGuidance, commonPitfalls *string, createdAt, updatedAt pgtype.Timestamptz) StandardRow {
	return StandardRow{
		ID:                     id,
		DestinationSpaceID:     destinationSpaceID,
		DestinationSpaceName:   &destName,
		DestinationSpaceCode:   destCode,
		RecommendedLengthPages: recommendedLengthPages,
		PhotoPolicy:            photoPolicy,
		DateFormat:             dateFormat,
		RecommendedSections:    recommendedSections,
		ToneGuidance:           toneGuidance,
		CommonPitfalls:         commonPitfalls,
		CreatedAt:              createdAt,
		UpdatedAt:              updatedAt,
	}
}

func (s *Store) ListStandards(ctx context.Context) ([]StandardRow, error) {
	rows, err := gen.New(s.pool.Reader).ListCVStandards(ctx)
	if err != nil {
		return nil, fmt.Errorf("cvformatter: list standards: %w", err)
	}

	out := make([]StandardRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, standardFromGen(
			row.ID, row.DestinationSpaceID, row.DestSpaceName, row.DestSpaceCode,
			row.RecommendedLengthPages, row.PhotoPolicy, row.DateFormat, row.RecommendedSections,
			row.ToneGuidance, row.CommonPitfalls, row.CreatedAt, row.UpdatedAt,
		))
	}

	return out, nil
}

// GetStandardByDest returns the cv_standards row for the given
// destination_space_id, joined with destination space info.
func (s *Store) GetStandardByDest(ctx context.Context, destSpaceID pgtype.UUID) (StandardRow, error) {
	row, err := gen.New(s.pool.Reader).GetCVStandardByDest(ctx, destSpaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return StandardRow{}, pgx.ErrNoRows
		}

		return StandardRow{}, fmt.Errorf("cvformatter: get standard by dest: %w", err)
	}

	return standardFromGen(
		row.ID, row.DestinationSpaceID, row.DestSpaceName, row.DestSpaceCode,
		row.RecommendedLengthPages, row.PhotoPolicy, row.DateFormat, row.RecommendedSections,
		row.ToneGuidance, row.CommonPitfalls, row.CreatedAt, row.UpdatedAt,
	), nil
}

// StandardUpsert holds the mutable fields for creating or updating a
// cv_standards row.
type StandardUpsert struct {
	DestinationSpaceID     pgtype.UUID
	RecommendedLengthPages *string
	PhotoPolicy            *string
	DateFormat             *string
	RecommendedSections    []string
	ToneGuidance           *string
	CommonPitfalls         *string
}

// CreateStandard inserts a new cv_standards row. Returns
// pgx.ErrNoRows-equivalent unique-violation if the destination already
// has a standard — callers should use UpdateStandard in that case.
func (s *Store) CreateStandard(ctx context.Context, input StandardUpsert) (StandardRow, error) {
	row, err := gen.New(s.pool.Writer).CreateCVStandard(ctx, gen.CreateCVStandardParams{
		DestinationSpaceID:     input.DestinationSpaceID,
		RecommendedLengthPages: input.RecommendedLengthPages,
		PhotoPolicy:            input.PhotoPolicy,
		DateFormat:             input.DateFormat,
		RecommendedSections:    input.RecommendedSections,
		ToneGuidance:           input.ToneGuidance,
		CommonPitfalls:         input.CommonPitfalls,
	})
	if err != nil {
		return StandardRow{}, fmt.Errorf("cvformatter: create standard: %w", err)
	}

	return StandardRow{
		ID:                     row.ID,
		DestinationSpaceID:     row.DestinationSpaceID,
		RecommendedLengthPages: row.RecommendedLengthPages,
		PhotoPolicy:            row.PhotoPolicy,
		DateFormat:             row.DateFormat,
		RecommendedSections:    row.RecommendedSections,
		ToneGuidance:           row.ToneGuidance,
		CommonPitfalls:         row.CommonPitfalls,
		CreatedAt:              row.CreatedAt,
		UpdatedAt:              row.UpdatedAt,
	}, nil
}

// UpdateStandard updates the mutable fields on a cv_standards row
// identified by destination_space_id.
func (s *Store) UpdateStandard(ctx context.Context, input StandardUpsert) error {
	cmd, err := gen.New(s.pool.Writer).UpdateCVStandard(ctx, gen.UpdateCVStandardParams{
		RecommendedLengthPages: input.RecommendedLengthPages,
		PhotoPolicy:            input.PhotoPolicy,
		DateFormat:             input.DateFormat,
		RecommendedSections:    input.RecommendedSections,
		ToneGuidance:           input.ToneGuidance,
		CommonPitfalls:         input.CommonPitfalls,
		DestinationSpaceID:     input.DestinationSpaceID,
	})
	if err != nil {
		return fmt.Errorf("cvformatter: update standard: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// DeleteStandard deletes a cv_standards row by id, scoped to the space's
// platform. Because cv_standards has no column, platform isolation is
// enforced by joining spaces on destination_space_id. Returns pgx.ErrNoRows
// if the row does not exist or does not belong to the platform.
func (s *Store) DeleteStandard(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).DeleteCVStandard(ctx, id)
	if err != nil {
		return fmt.Errorf("cvformatter: delete standard: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// SessionInput holds the fields for creating a new cv_format_sessions row.
type SessionInput struct {
	UserID             pgtype.UUID
	OriginSpaceID      pgtype.UUID
	DestinationSpaceID pgtype.UUID
	InputText          string
	OutputFormat       string
	AIModel            *string
	AIPromptHash       *string // SHA-256 of input_text (ADR-088)
	// File upload metadata (migration 000487). Populated when the user
	// uploads a PDF/DOCX file instead of pasting text. The extracted text
	// is stored in InputText; these columns preserve the original file.
	OriginalFilename *string
	FileStoragePath  *string
	FileMimeType     *string
	FileSizeBytes    *int64
}

// CreateSession inserts a new cv_format_sessions row with status='pending'
// and returns the full row. The expires_at default (now()+24h) is applied
// by the database.
func sessionFromParts(id, userID, originSpaceID, destinationSpaceID pgtype.UUID,
	inputText string, outputText *string, outputFormat, status string, aiModel *string,
	tokensUsed *int32, createdAt, expiresAt pgtype.Timestamptz,
	aiGenerated bool, aiPromptHash *string, hitlReviewedBy pgtype.UUID,
	hitlReviewedAt pgtype.Timestamptz, hitlReviewNotes *string,
	originalFilename, fileStoragePath, fileMimeType *string, fileSizeBytes *int64) SessionRow {
	return SessionRow{
		ID:                 id,
		UserID:             userID,
		OriginSpaceID:      originSpaceID,
		DestinationSpaceID: destinationSpaceID,
		InputText:          inputText,
		OutputText:         outputText,
		OutputFormat:       outputFormat,
		Status:             status,
		AIModel:            aiModel,
		TokensUsed:         tokensUsed,
		CreatedAt:          createdAt,
		ExpiresAt:          expiresAt,
		AIGenerated:        aiGenerated,
		AIPromptHash:       aiPromptHash,
		HITLReviewedBy:     hitlReviewedBy,
		HITLReviewedAt:     hitlReviewedAt,
		HITLReviewNotes:    hitlReviewNotes,
		OriginalFilename:   originalFilename,
		FileStoragePath:    fileStoragePath,
		FileMimeType:       fileMimeType,
		FileSizeBytes:      fileSizeBytes,
	}
}

func (s *Store) CreateSession(ctx context.Context, input SessionInput) (SessionRow, error) {
	outputFormat := input.OutputFormat
	if outputFormat == "" {
		outputFormat = OutputFormatDOCX
	}

	row, err := gen.New(s.pool.Writer).CreateCVFormatSession(ctx, gen.CreateCVFormatSessionParams{
		UserID:             input.UserID,
		OriginSpaceID:      input.OriginSpaceID,
		DestinationSpaceID: input.DestinationSpaceID,
		InputText:          input.InputText,
		OutputFormat:       outputFormat,
		AiModel:            input.AIModel,
		AiPromptHash:       input.AIPromptHash,
		OriginalFilename:   input.OriginalFilename,
		FileStoragePath:    input.FileStoragePath,
		FileMimeType:       input.FileMimeType,
		FileSizeBytes:      input.FileSizeBytes,
	})
	if err != nil {
		return SessionRow{}, fmt.Errorf("cvformatter: create session: %w", err)
	}

	return sessionFromParts(
		row.ID, row.UserID, row.OriginSpaceID, row.DestinationSpaceID,
		row.InputText, row.OutputText, row.OutputFormat, row.Status, row.AiModel,
		row.TokensUsed, row.CreatedAt, row.ExpiresAt,
		row.AiGenerated, row.AiPromptHash, row.HitlReviewedBy,
		row.HitlReviewedAt, row.HitlReviewNotes,
		row.OriginalFilename, row.FileStoragePath, row.FileMimeType, row.FileSizeBytes,
	), nil
}

// GetSessionByID returns a single cv_format_sessions row by its id.
func (s *Store) GetSessionByID(ctx context.Context, id pgtype.UUID) (SessionRow, error) {
	row, err := gen.New(s.pool.Reader).GetCVFormatSessionByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SessionRow{}, pgx.ErrNoRows
		}

		return SessionRow{}, fmt.Errorf("cvformatter: get session by id: %w", err)
	}

	return sessionFromParts(
		row.ID, row.UserID, row.OriginSpaceID, row.DestinationSpaceID,
		row.InputText, row.OutputText, row.OutputFormat, row.Status, row.AiModel,
		row.TokensUsed, row.CreatedAt, row.ExpiresAt,
		row.AiGenerated, row.AiPromptHash, row.HitlReviewedBy,
		row.HitlReviewedAt, row.HitlReviewNotes,
		row.OriginalFilename, row.FileStoragePath, row.FileMimeType, row.FileSizeBytes,
	), nil
}

// UpdateSessionStatus updates a session's status, output_text, tokens_used,
// and ai_model. Called by ProcessSession after the AI Gateway returns.
// outputText, tokensUsed, and model may be nil.
func (s *Store) UpdateSessionStatus(ctx context.Context, id pgtype.UUID, status string, outputText *string, tokensUsed *int32, model *string) error {
	cmd, err := gen.New(s.pool.Writer).UpdateCVFormatSessionStatus(ctx, gen.UpdateCVFormatSessionStatusParams{
		Status:     status,
		OutputText: outputText,
		TokensUsed: tokensUsed,
		AiModel:    model,
		ID:         id,
	})
	if err != nil {
		return fmt.Errorf("cvformatter: update session status: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// DeleteExpiredSessions deletes cv_format_sessions rows past their
// expires_at. Called by the cv_format_sessions:purge nightly Asynq task
// (§95, ADR-103). Returns the number of deleted rows.
func (s *Store) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	cmd, err := gen.New(s.pool.Writer).DeleteExpiredCVFormatSessions(ctx)
	if err != nil {
		return 0, fmt.Errorf("cvformatter: delete expired sessions: %w", err)
	}

	return cmd, nil
}

// CountUserSessionsThisMonth returns the number of cv_format_sessions
// rows created by the given user in the current calendar month. Used by
// the service for the standard-member quota check (§95).
func (s *Store) CountUserSessionsThisMonth(ctx context.Context, userID pgtype.UUID) (int64, error) {
	n, err := gen.New(s.pool.Reader).CountUserCVFormatSessionsThisMonth(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("cvformatter: count user sessions this month: %w", err)
	}

	return n, nil
}
