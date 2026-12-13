// Package japastage — journeys_store.go is the data-access layer for
// user_journeys (ADR-136 Concurrent Journeys). Queries are
// sqlc-generated (db/queries/japastage_journeys.sql); no business logic
// here — lifecycle and class-rule validation live in journeys.go.
//
// Ref: japaconnect-engineering/sections/87-japa-stage-profiles.md
//
//	japaconnect-engineering/adr/ADR-136-concurrent-journeys.md
package japastage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
)

// JourneyRow is the user_journeys row shape, joined to spaces for the
// destination display fields.
type JourneyRow struct {
	ID            pgtype.UUID
	UserID        pgtype.UUID
	Intent        *string
	Stage         *string
	DestSpaceID   pgtype.UUID
	DestSpaceName *string
	DestSpaceCode *string
	Label         *string
	TravelStart   pgtype.Date
	TravelEnd     pgtype.Date
	Status        *string
	IsPublic      bool
	History       []byte // raw jsonb
	CreatedAt     pgtype.Timestamptz
	UpdatedAt     pgtype.Timestamptz
}

// ListJourneys returns the member's non-deleted journeys (including
// cancelled — ADR-136 keeps cancelled trips visible) ordered by recency.
// journeyStrPtr adapts schema-NOT-NULL text columns to the domain's
// pointer shape — pgx scanned into *string always allocated for these,
// so the pointer form is part of the package contract.
func journeyStrPtr(v string) *string {
	return &v
}

func journeyFromJoinRow(row gen.ListUserJourneysRow) JourneyRow {
	return JourneyRow{
		ID:            row.ID,
		UserID:        row.UserID,
		Intent:        journeyStrPtr(row.Intent),
		Stage:         journeyStrPtr(row.Stage),
		DestSpaceID:   row.DestinationSpaceID,
		DestSpaceName: row.DestSpaceName,
		DestSpaceCode: row.DestSpaceCode,
		Label:         row.Label,
		TravelStart:   row.TravelStart,
		TravelEnd:     row.TravelEnd,
		Status:        journeyStrPtr(row.Status),
		IsPublic:      row.IsPublic,
		History:       row.History,
		CreatedAt:     row.CreatedAt,
		UpdatedAt:     row.UpdatedAt,
	}
}

func (s *Store) ListJourneys(ctx context.Context, userID pgtype.UUID) ([]JourneyRow, error) {
	rows, err := gen.New(s.pool.Reader).ListUserJourneys(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("japastage: list journeys: %w", err)
	}

	out := make([]JourneyRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, journeyFromJoinRow(row))
	}

	return out, nil
}

// GetJourney returns a single journey owned by the member, or
// pgx.ErrNoRows when absent/deleted/foreign.
func (s *Store) GetJourney(ctx context.Context, userID, journeyID pgtype.UUID) (JourneyRow, error) {
	row, err := gen.New(s.pool.Reader).GetUserJourney(ctx, gen.GetUserJourneyParams{
		JourneyID: journeyID,
		UserID:    userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return JourneyRow{}, pgx.ErrNoRows
		}

		return JourneyRow{}, fmt.Errorf("japastage: get journey: %w", err)
	}

	return JourneyRow{
		ID:            row.ID,
		UserID:        row.UserID,
		Intent:        journeyStrPtr(row.Intent),
		Stage:         journeyStrPtr(row.Stage),
		DestSpaceID:   row.DestinationSpaceID,
		DestSpaceName: row.DestSpaceName,
		DestSpaceCode: row.DestSpaceCode,
		Label:         row.Label,
		TravelStart:   row.TravelStart,
		TravelEnd:     row.TravelEnd,
		Status:        journeyStrPtr(row.Status),
		IsPublic:      row.IsPublic,
		History:       row.History,
		CreatedAt:     row.CreatedAt,
		UpdatedAt:     row.UpdatedAt,
	}, nil
}

// CountLiveJourneys counts the member's non-deleted journeys in a live
// lifecycle state (planned|active) — the input to the
// japa_stage.max_journeys cap (ADR-136). Completed and cancelled journeys
// are history and do not count against the cap.
func (s *Store) CountLiveJourneys(ctx context.Context, userID pgtype.UUID) (int64, error) {
	n, err := gen.New(s.pool.Reader).CountLiveUserJourneys(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("japastage: count journeys: %w", err)
	}

	return n, nil
}

// CreateJourney inserts a journey row and seeds history with the initial
// state (source 'journey_ui' — members create journeys from the
// /japa-stage/me surface). Returns the full row via RETURNING.
func journeyFromReturning(id, userID pgtype.UUID, intent, stage string, destinationSpaceID pgtype.UUID,
	label *string, travelStart, travelEnd pgtype.Date, status string, isPublic bool,
	history []byte, createdAt, updatedAt pgtype.Timestamptz) JourneyRow {
	return JourneyRow{
		ID:          id,
		UserID:      userID,
		Intent:      journeyStrPtr(intent),
		Stage:       journeyStrPtr(stage),
		DestSpaceID: destinationSpaceID,
		Label:       label,
		TravelStart: travelStart,
		TravelEnd:   travelEnd,
		Status:      journeyStrPtr(status),
		IsPublic:    isPublic,
		History:     history,
		CreatedAt:   createdAt,
		UpdatedAt:   updatedAt,
	}
}

func (s *Store) CreateJourney(ctx context.Context, userID pgtype.UUID, intent, stage, destSpaceID, label, travelStart, travelEnd, status string, isPublic *bool) (JourneyRow, error) {
	row, err := gen.New(s.pool.Writer).CreateUserJourney(ctx, gen.CreateUserJourneyParams{
		UserID:             userID,
		Intent:             intent,
		Stage:              stage,
		DestinationSpaceID: uuidOrNil(destSpaceID),
		Label:              label,
		TravelStart:        dateOrNil(travelStart),
		TravelEnd:          dateOrNil(travelEnd),
		Status:             status,
		IsPublic:           isPublic,
	})
	if err != nil {
		return JourneyRow{}, fmt.Errorf("japastage: create journey: %w", err)
	}

	return journeyFromReturning(row.ID, row.UserID, row.Intent, row.Stage, row.DestinationSpaceID,
		row.Label, row.TravelStart, row.TravelEnd, row.Status, row.IsPublic,
		row.History, row.CreatedAt, row.UpdatedAt), nil
}

// UpdateJourney applies a partial update validated by the service. The
// effective intent+stage (already class-checked) are written. A submitted
// value always wins over its Clear* flag; the flag only nulls the column
// when no replacement was submitted. History appends only when
// recordHistory is set — i.e. intent/stage/status actually changed —
// recording the effective triple plus the effective destination
// (destSpaceID, resolved by the service).
func (s *Store) UpdateJourney(ctx context.Context, userID, journeyID pgtype.UUID, intent, stage string, destSpaceID pgtype.UUID, recordHistory bool, in JourneyPatchInput) (JourneyRow, error) {
	// The patch arms carry typed-empty values — uuidOrNil/dateOrNil degrade
	// invalid input to NULL exactly as the create path does, and the
	// submitted-value-wins-over-Clear* contract resolves inside the SQL.
	row, err := gen.New(s.pool.Writer).UpdateUserJourney(ctx, gen.UpdateUserJourneyParams{
		Intent:               intent,
		Stage:                stage,
		PatchDestSpaceID:     uuidOrNil(in.DestSpaceID),
		ClearDest:            in.ClearDest,
		PatchLabel:           in.Label,
		ClearLabel:           in.ClearLabel,
		PatchTravelStart:     dateOrNil(in.TravelStart),
		ClearWindow:          in.ClearWindow,
		PatchTravelEnd:       dateOrNil(in.TravelEnd),
		PatchStatus:          in.Status,
		PatchIsPublic:        in.IsPublic,
		RecordHistory:        recordHistory,
		EffectiveDestSpaceID: destSpaceID,
		JourneyID:            journeyID,
		UserID:               userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return JourneyRow{}, pgx.ErrNoRows
		}

		return JourneyRow{}, fmt.Errorf("japastage: update journey: %w", err)
	}

	return journeyFromReturning(row.ID, row.UserID, row.Intent, row.Stage, row.DestinationSpaceID,
		row.Label, row.TravelStart, row.TravelEnd, row.Status, row.IsPublic,
		row.History, row.CreatedAt, row.UpdatedAt), nil
}

// DeleteJourney soft-deletes a journey owned by the member (Rule 11).
// Returns pgx.ErrNoRows when absent, already deleted, or foreign-owned.
func (s *Store) DeleteJourney(ctx context.Context, userID, journeyID pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).DeleteUserJourney(ctx, gen.DeleteUserJourneyParams{
		JourneyID: journeyID,
		UserID:    userID,
	})
	if err != nil {
		return fmt.Errorf("japastage: delete journey: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// uuidOrNil parses a UUID string into pgtype.UUID, or an invalid (NULL)
// UUID for empty input.
func uuidOrNil(v string) pgtype.UUID {
	if v == "" {
		return pgtype.UUID{}
	}

	var u pgtype.UUID
	if err := u.Scan(v); err != nil {
		return pgtype.UUID{}
	}

	return u
}

// dateOrNil parses a YYYY-MM-DD date string into pgtype.Date, or an
// invalid (NULL) date for empty/invalid input. The service validates
// before calling — a bad date reaching the store degrades to NULL rather
// than erroring mid-update.
func dateOrNil(v string) pgtype.Date {
	if v == "" {
		return pgtype.Date{}
	}

	t, err := time.Parse("2006-01-02", v)
	if err != nil {
		return pgtype.Date{}
	}

	return pgtype.Date{Time: t, Valid: true}
}
