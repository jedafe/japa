// Package calendar implements the Community Calendar (§86, ADR-094).
// // A community-driven event calendar for each destination Space. Members
// submit events (festivals, meetups, markets) which enter a pending review
// queue. Moderators approve, archive, or flag submissions. Authenticated
// users can save individual events and subscribe to category/destination
// notifications.
// // BUG-007: fixed-shape queries are now sqlc-generated (Rule 2). The
// dynamic-filter queries (ListEntries, AdminListEntries,
// UpcomingEntriesForReminders) remain hand-written pgx because sqlc
// cannot express dynamic WHERE clauses or dynamic OR builders.
// // Ref: japaconnect-engineering/sections/86-community-calendar.md
// //	japaconnect-engineering/adr/ADR-094-community-calendar.md
package calendar

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
)

// Store is the data-access layer for calendar_entries, calendar_saves,
// and calendar_subscriptions. Fixed-shape queries use sqlc-generated
// methods (read/write split); dynamic-filter queries use hand-written
// pgx on the raw pool.
type Store struct {
	pool  *db.DB
	read  *gen.Queries
	write *gen.Queries
}

// NewStore creates a calendar store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{
		pool:  database,
		read:  gen.New(database.Reader),
		write: gen.New(database.Writer),
	}
}

// ResolveSpaceTimezone walks the space's parent chain (university → city →
// state → country) and returns the first seeded IANA timezone — the country
// ancestor's primary zone. Falls back to UTC when the chain resolves nothing
// (uninhabited territories, custom spaces with no geographic parentage).
func strPtr(v string) *string {
	return &v
}

func calendarEntryFromParts(id pgtype.UUID, title string, description *string, category string,
	destinationSpaceID, originSpaceID pgtype.UUID,
	occursAt, endsAt pgtype.Timestamptz, timezone *string, isRecurring bool, recurrencePattern *string,
	sourceURL string, status string, submittedBy, reviewedBy pgtype.UUID, reviewedAt pgtype.Timestamptz,
	stalenessCheckDue pgtype.Timestamptz,
	aiGenerated bool, aiModel *string, hitlReviewedBy pgtype.UUID, aiGeneratedAt pgtype.Timestamptz,
	aiPromptHash *string, hitlReviewedAt pgtype.Timestamptz, hitlReviewNotes *string,
	createdAt, updatedAt, deletedAt pgtype.Timestamptz) CalendarEntry {
	return CalendarEntry{
		ID: id, Title: title, Description: description, Category: category,
		DestinationSpaceID: destinationSpaceID, OriginSpaceID: originSpaceID,
		OccursAt: occursAt, EndsAt: endsAt, Timezone: tzOrUTC(timezone),
		IsRecurring: isRecurring, RecurrencePattern: recurrencePattern,
		SourceURL: sourceURL, Status: status, SubmittedBy: submittedBy, ReviewedBy: reviewedBy,
		ReviewedAt: reviewedAt, StalenessCheckDue: stalenessCheckDue,
		AiGenerated: aiGenerated, AiModel: aiModel, HitlReviewedBy: hitlReviewedBy, AiGeneratedAt: aiGeneratedAt,
		AiPromptHash: aiPromptHash, HitlReviewedAt: hitlReviewedAt, HitlReviewNotes: hitlReviewNotes,
		CreatedAt: createdAt, UpdatedAt: updatedAt, DeletedAt: deletedAt,
	}
}

func (s *Store) ResolveSpaceTimezone(ctx context.Context, spaceID pgtype.UUID) string {
	current := spaceID
	for range 6 {
		row, err := gen.New(s.pool.Reader).GetCalendarSpaceTimezoneParent(ctx, current)
		if err != nil {
			return "UTC"
		}

		if row.Timezone != nil && *row.Timezone != "" {
			return *row.Timezone
		}
		if !row.ParentID.Valid {
			return "UTC"
		}
		current = row.ParentID
	}

	return "UTC"
}

// CalendarEntry represents a single calendar_entries row.
// //nolint:revive // exported: stutter naming is intentional.
type CalendarEntry struct {
	ID pgtype.UUID

	Title              string
	Description        *string
	Category           string
	DestinationSpaceID pgtype.UUID
	OriginSpaceID      pgtype.UUID
	OccursAt           pgtype.Timestamptz
	EndsAt             pgtype.Timestamptz
	IsRecurring        bool
	RecurrencePattern  *string
	SourceURL          string // NOT NULL since 000378
	// Timezone is the IANA timezone of the destination the wall time was
	// entered against, resolved at write time by walking the destination
	// space's parent chain to its country (§86/ADR-094 destination-tz
	// modeling). occurs_at/ends_at remain instants; rendering converts them
	// back into this zone so every viewer sees the destination-local wall
	// time regardless of their own timezone.
	Timezone          string
	Status            string // pending|published|archived|unverified (§86)
	SubmittedBy       pgtype.UUID
	ReviewedBy        pgtype.UUID
	ReviewedAt        pgtype.Timestamptz
	StalenessCheckDue pgtype.Timestamptz
	// ADR-088 universal AI content generation columns.
	AiGenerated     bool
	AiModel         *string
	HitlReviewedBy  pgtype.UUID
	AiGeneratedAt   pgtype.Timestamptz
	AiPromptHash    *string
	HitlReviewedAt  pgtype.Timestamptz
	HitlReviewNotes *string
	CreatedAt       pgtype.Timestamptz
	UpdatedAt       pgtype.Timestamptz
	DeletedAt       pgtype.Timestamptz
}

// tzParam converts the entry's timezone to a nullable text param.
func tzParam(tz string) *string {
	if tz == "" {
		return nil
	}

	return &tz
}

// tzOrUTC dereferences a nullable timezone column, defaulting to UTC for
// rows written before destination-timezone modeling (migration 001261).
func tzOrUTC(tz *string) string {
	if tz != nil && *tz != "" {
		return *tz
	}

	return "UTC"
}

// fromGetRow converts a sqlc-generated CalendarGetEntryRow to CalendarEntry.
func fromGetRow(r gen.CalendarGetEntryRow) CalendarEntry {
	return CalendarEntry{
		ID: r.ID, Title: r.Title, Description: r.Description,
		Category: r.Category, DestinationSpaceID: r.DestinationSpaceID, OriginSpaceID: r.OriginSpaceID,
		OccursAt: r.OccursAt, EndsAt: r.EndsAt, IsRecurring: r.IsRecurring, RecurrencePattern: r.RecurrencePattern,
		Timezone:  tzOrUTC(r.Timezone),
		SourceURL: r.SourceUrl, Status: r.Status, SubmittedBy: r.SubmittedBy, ReviewedBy: r.ReviewedBy, ReviewedAt: r.ReviewedAt,
		StalenessCheckDue: r.StalenessCheckDue,
		AiGenerated:       r.AiGenerated, AiModel: r.AiModel, HitlReviewedBy: r.HitlReviewedBy, AiGeneratedAt: r.AiGeneratedAt,
		AiPromptHash: r.AiPromptHash, HitlReviewedAt: r.HitlReviewedAt, HitlReviewNotes: r.HitlReviewNotes,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, DeletedAt: r.DeletedAt,
	}
}

// fromSavedRow converts a sqlc-generated CalendarListSavedEntriesRow to CalendarEntry.
func fromSavedRow(r gen.CalendarListSavedEntriesRow) CalendarEntry {
	return CalendarEntry{
		ID: r.ID, Title: r.Title, Description: r.Description,
		Category: r.Category, DestinationSpaceID: r.DestinationSpaceID, OriginSpaceID: r.OriginSpaceID,
		OccursAt: r.OccursAt, EndsAt: r.EndsAt, IsRecurring: r.IsRecurring, RecurrencePattern: r.RecurrencePattern,
		Timezone:  tzOrUTC(r.Timezone),
		SourceURL: r.SourceUrl, Status: r.Status, SubmittedBy: r.SubmittedBy, ReviewedBy: r.ReviewedBy, ReviewedAt: r.ReviewedAt,
		StalenessCheckDue: r.StalenessCheckDue,
		AiGenerated:       r.AiGenerated, AiModel: r.AiModel, HitlReviewedBy: r.HitlReviewedBy, AiGeneratedAt: r.AiGeneratedAt,
		AiPromptHash: r.AiPromptHash, HitlReviewedAt: r.HitlReviewedAt, HitlReviewNotes: r.HitlReviewNotes,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, DeletedAt: r.DeletedAt,
	}
}

// CreateEntry inserts a new calendar entry with status='pending'.
func (s *Store) CreateEntry(ctx context.Context, entry CalendarEntry) (pgtype.UUID, error) {
	id, err := s.write.CalendarCreateEntry(ctx, gen.CalendarCreateEntryParams{
		Title:              entry.Title,
		Description:        entry.Description,
		Category:           entry.Category,
		DestinationSpaceID: entry.DestinationSpaceID,
		OriginSpaceID:      entry.OriginSpaceID,
		OccursAt:           entry.OccursAt,
		EndsAt:             entry.EndsAt,
		IsRecurring:        entry.IsRecurring,
		RecurrencePattern:  entry.RecurrencePattern,
		Timezone:           tzParam(entry.Timezone),
		SourceUrl:          entry.SourceURL,
		SubmittedBy:        entry.SubmittedBy,
		StalenessCheckDue:  entry.StalenessCheckDue,
	})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("calendar: create entry: %w", err)
	}

	return id, nil
}

// MarkAIGenerated stamps the ADR-088 AI provenance columns on an existing
// calendar entry. Called after CreateEntry for AI-generated drafts.
// BUG-004: now stores ai_prompt_hash for audit reproducibility.
func (s *Store) MarkAIGenerated(ctx context.Context, id pgtype.UUID, aiModel, aiPromptHash string) error {
	if err := gen.New(s.pool.Writer).MarkCalendarEntryAIGenerated(ctx, gen.MarkCalendarEntryAIGeneratedParams{
		AiModel:      strPtr(aiModel),
		AiPromptHash: strPtr(aiPromptHash),
		ID:           id,
	}); err != nil {
		return fmt.Errorf("calendar: mark ai generated: %w", err)
	}

	return nil
}

// GetEntryForReview fetches the fields needed for the ADR-088 HITL gate
// check before publishing. Used by Service.AdminUpdate to verify that
// AI-generated entries have been reviewed before allowing publication.
func (s *Store) GetEntryForReview(ctx context.Context, id pgtype.UUID) (gen.CalendarGetEntryForReviewRow, error) {
	row, err := s.read.CalendarGetEntryForReview(ctx,
		id,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.CalendarGetEntryForReviewRow{}, pgx.ErrNoRows
		}

		return gen.CalendarGetEntryForReviewRow{}, fmt.Errorf("calendar: get entry for review: %w", err)
	}

	return row, nil
}

// SetStalenessCheckDue sets staleness_check_due = occurs_at - 60 days for
// recurring entries. Non-recurring entries get a NULL staleness_check_due.
// Ref: §86 Staleness Management, ADR-094.
func (s *Store) SetStalenessCheckDue(ctx context.Context, id pgtype.UUID) error {
	if err := s.write.CalendarSetStalenessCheckDue(ctx, id); err != nil {
		return fmt.Errorf("calendar: set staleness_check_due: %w", err)
	}

	return nil
}

// FlagStaleEntries marks entries as 'unverified' when their
// staleness_check_due date has passed. Returns the count of flagged entries.
// Ref: §86 Staleness Management — nightly Asynq task calendar:staleness_check.
// StaleEntry is one entry flipped to 'unverified' by the nightly staleness
// sweep — the worker fans a re-verification notification out to
// calendar.review holders per entry (§86 Staleness Management: "admin
// notified to re-verify").
type StaleEntry struct {
	ID    pgtype.UUID
	Title string
}

func (s *Store) FlagStaleEntries(ctx context.Context) ([]StaleEntry, error) {
	// RETURNING in the same statement as the UPDATE is the only race-free way
	// to know exactly which rows this sweep flipped — a follow-up SELECT could
	// pick up rows flipped by a concurrent run or miss rows re-published in
	// between.
	rows, err := gen.New(s.pool.Writer).FlagStaleCalendarEntries(ctx)
	if err != nil {
		return nil, fmt.Errorf("calendar: flag stale entries: %w", err)
	}

	out := make([]StaleEntry, 0, len(rows))
	for _, row := range rows {
		out = append(out, StaleEntry{ID: row.ID, Title: row.Title})
	}

	return out, nil
}

// UpcomingEntriesForReminders returns published entries occurring at the
// specified day-offset marks (e.g. 90/30/7 days from now) that have
// subscribers. Used by calendar:send_reminders.
// Ref: §86 — reminders fire at 90/30/7 days before each entry.
// // BUG-012: the SQL pre-filters to a 1-day-wide window around each mark so
// the Go loop only processes entries that are actually due a reminder,
// instead of loading the entire 90-day window and skipping most rows.
// The window is [today + days, today + days + 1 day) so that a daily task
// firing at any time of day catches entries whose occurs_at falls on the
// target calendar day.
// // This query uses a dynamic OR clause and cannot be expressed in sqlc.
func (s *Store) UpcomingEntriesForReminders(ctx context.Context, dayMarks []int) ([]CalendarEntry, error) {
	if len(dayMarks) == 0 {
		return nil, nil
	}

	// §86/ADR-094 destination-tz modeling: the window is computed in each
	// entry's OWN timezone — the entry matches mark N when its destination-
	// local calendar date is exactly N days after the destination-local
	// today. The ANY-array form is exactly the dynamic OR chain the
	// hand-written builder produced.
	marks := make([]int32, len(dayMarks))
	for i, d := range dayMarks {
		marks[i] = int32(d)
	}

	rows, err := gen.New(s.pool.Reader).UpcomingCalendarEntriesForReminders(ctx, marks)
	if err != nil {
		return nil, fmt.Errorf("calendar: upcoming entries: %w", err)
	}

	out := make([]CalendarEntry, 0, len(rows))
	for _, row := range rows {
		out = append(out, calendarEntryFromParts(
			row.ID, row.Title, row.Description, row.Category,
			row.DestinationSpaceID, row.OriginSpaceID,
			row.OccursAt, row.EndsAt, row.Timezone, row.IsRecurring, row.RecurrencePattern,
			row.SourceUrl, row.Status, row.SubmittedBy, row.ReviewedBy, row.ReviewedAt,
			row.StalenessCheckDue,
			row.AiGenerated, row.AiModel, row.HitlReviewedBy, row.AiGeneratedAt,
			nil, pgtype.Timestamptz{}, nil,
			row.CreatedAt, row.UpdatedAt, row.DeletedAt,
		))
	}

	return out, nil
}

// SubscribersForEntry returns user IDs subscribed to the entry's
// destination+category combination.
func (s *Store) SubscribersForEntry(ctx context.Context, entry CalendarEntry) ([]pgtype.UUID, error) {
	var catPtr *string
	if entry.Category != "" {
		catPtr = &entry.Category
	}

	users, err := s.read.CalendarSubscribersForEntry(ctx, gen.CalendarSubscribersForEntryParams{
		DestinationSpaceID: entry.DestinationSpaceID,
		Category:           catPtr,
	})
	if err != nil {
		return nil, fmt.Errorf("calendar: subscribers for entry: %w", err)
	}

	return users, nil
}

// GetEntry returns a single published calendar entry by id and platform.
func (s *Store) GetEntry(ctx context.Context, id pgtype.UUID) (CalendarEntry, error) {
	row, err := s.read.CalendarGetEntry(ctx,
		id,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CalendarEntry{}, pgx.ErrNoRows
		}

		return CalendarEntry{}, fmt.Errorf("calendar: get entry: %w", err)
	}

	return fromGetRow(row), nil
}

// GetEntryAnyStatus returns a single non-deleted calendar entry by id
// regardless of status. The service layer enforces visibility rules
// (published|unverified are public; pending|archived are submitter/reviewer
// only) — ADR-094: unverified entries display a warning, not a 404.
func (s *Store) GetEntryAnyStatus(ctx context.Context, id pgtype.UUID) (CalendarEntry, error) {
	row, err := s.read.CalendarGetEntryAnyStatus(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CalendarEntry{}, pgx.ErrNoRows
		}

		return CalendarEntry{}, fmt.Errorf("calendar: get entry any status: %w", err)
	}

	return CalendarEntry{
		ID: row.ID, Title: row.Title, Description: row.Description,
		Category: row.Category, DestinationSpaceID: row.DestinationSpaceID, OriginSpaceID: row.OriginSpaceID,
		OccursAt: row.OccursAt, EndsAt: row.EndsAt, IsRecurring: row.IsRecurring, RecurrencePattern: row.RecurrencePattern,
		Timezone:  tzOrUTC(row.Timezone),
		SourceURL: row.SourceUrl, Status: row.Status, SubmittedBy: row.SubmittedBy, ReviewedBy: row.ReviewedBy, ReviewedAt: row.ReviewedAt,
		StalenessCheckDue: row.StalenessCheckDue,
		AiGenerated:       row.AiGenerated, AiModel: row.AiModel, HitlReviewedBy: row.HitlReviewedBy, AiGeneratedAt: row.AiGeneratedAt,
		AiPromptHash: row.AiPromptHash, HitlReviewedAt: row.HitlReviewedAt, HitlReviewNotes: row.HitlReviewNotes,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, DeletedAt: row.DeletedAt,
	}, nil
}

// SavedEntryIDs returns the subset of entryIDs that the user has saved —
// one query for the whole page instead of a per-entry EXISTS loop (N+1).
func (s *Store) SavedEntryIDs(ctx context.Context, userID pgtype.UUID, entryIDs []pgtype.UUID) (map[string]bool, error) {
	saved := make(map[string]bool, len(entryIDs))
	if len(entryIDs) == 0 {
		return saved, nil
	}

	ids, err := s.read.CalendarSavedEntryIDs(ctx, gen.CalendarSavedEntryIDsParams{
		UserID:   userID,
		EntryIds: entryIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("calendar: saved entry ids: %w", err)
	}

	for _, id := range ids {
		saved[id.String()] = true
	}

	return saved, nil
}

// IsSubscribed reports whether the user has an exact (destination, category)
// subscription. A nil/empty category means the all-categories subscription.
func (s *Store) IsSubscribed(ctx context.Context, userID, destSpaceID pgtype.UUID, category string) (bool, error) {
	var catPtr *string
	if category != "" {
		catPtr = &category
	}

	subscribed, err := s.read.CalendarIsSubscribed(ctx, gen.CalendarIsSubscribedParams{
		UserID:             userID,
		DestinationSpaceID: destSpaceID,
		Category:           catPtr,
	})
	if err != nil {
		return false, fmt.Errorf("calendar: is subscribed: %w", err)
	}

	return subscribed, nil
}

// SpaceNames batch-resolves space names (countries) for a set of space ids,
// used to label destination/origin on calendar entry DTOs.
func (s *Store) SpaceNames(ctx context.Context, ids []pgtype.UUID) (map[string]string, error) {
	names := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return names, nil
	}

	spaceRows, err := gen.New(s.pool.Reader).GetSpaceNamesByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("calendar: space names: %w", err)
	}

	for _, sr := range spaceRows {
		id := sr.ID
		name := sr.Name

		names[id.String()] = name
	}

	return names, nil
}

// GetEntryForUpdate returns a single non-deleted calendar entry by id,
// regardless of status. Used by the public edit path.
func (s *Store) GetEntryForUpdate(ctx context.Context, id pgtype.UUID) (CalendarEntry, error) {
	return getEntryForUpdateQ(ctx, gen.New(s.pool.Writer), id)
}

// getEntryForUpdateQ runs the reload through any querier so the update
// path can reload inside the write transaction — otherwise a transient
// read failure errors a write that already committed.
func getEntryForUpdateQ(ctx context.Context, q *gen.Queries, id pgtype.UUID) (CalendarEntry, error) {
	row, err := q.GetCalendarEntryForUpdate(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CalendarEntry{}, pgx.ErrNoRows
		}

		return CalendarEntry{}, fmt.Errorf("calendar: get entry for update: %w", err)
	}

	return calendarEntryFromParts(
		row.ID, row.Title, row.Description, row.Category,
		row.DestinationSpaceID, row.OriginSpaceID,
		row.OccursAt, row.EndsAt, row.Timezone, row.IsRecurring, row.RecurrencePattern,
		row.SourceUrl, row.Status, row.SubmittedBy, row.ReviewedBy, row.ReviewedAt,
		row.StalenessCheckDue,
		row.AiGenerated, row.AiModel, row.HitlReviewedBy, row.AiGeneratedAt,
		row.AiPromptHash, row.HitlReviewedAt, row.HitlReviewNotes,
		row.CreatedAt, row.UpdatedAt, row.DeletedAt,
	), nil
}

// UpdateEntry updates the editable content fields of a calendar entry and
// returns the refreshed row. Status, moderation and ownership fields are
// left unchanged.
func (s *Store) UpdateEntry(ctx context.Context, id pgtype.UUID, entry CalendarEntry) (CalendarEntry, error) {
	var updated CalendarEntry
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		cmd, err := q.UpdateCalendarEntry(ctx, gen.UpdateCalendarEntryParams{
			Title:              entry.Title,
			Description:        entry.Description,
			Category:           entry.Category,
			DestinationSpaceID: entry.DestinationSpaceID,
			OriginSpaceID:      entry.OriginSpaceID,
			OccursAt:           entry.OccursAt,
			EndsAt:             entry.EndsAt,
			IsRecurring:        entry.IsRecurring,
			RecurrencePattern:  entry.RecurrencePattern,
			SourceUrl:          entry.SourceURL,
			StalenessCheckDue:  entry.StalenessCheckDue,
			Timezone:           tzParam(entry.Timezone),
			ID:                 id,
		})
		if err != nil {
			return fmt.Errorf("calendar: update entry: %w", err)
		}

		if cmd == 0 {
			return pgx.ErrNoRows
		}

		updated, err = getEntryForUpdateQ(ctx, q, id)
		return err
	})
	if err != nil {
		return CalendarEntry{}, err
	}

	return updated, nil
}

// ResetStatusToPending returns an entry to the moderation queue after an
// owner edit of live content, clearing the review attribution so the
// re-moderation decision is fresh (ADR-094: publication is
// moderator-verified — owner edits must not carry the prior verification).
func (s *Store) ResetStatusToPending(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).ResetCalendarEntryStatusToPending(ctx, id)
	if err != nil {
		return fmt.Errorf("calendar: reset status to pending: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ListEntriesFilter holds filter parameters for the public entry list.
type ListEntriesFilter struct {
	DestinationSpaceID pgtype.UUID
	OriginSpaceID      pgtype.UUID
	Category           string
	From               pgtype.Timestamptz
	To                 pgtype.Timestamptz
	Limit              int32
	Offset             int32
}

// ListEntries returns published calendar entries matching the filter.
// Uses COUNT(*) OVER() window function to return the total count in the
// same query, avoiding a separate COUNT query (BUG-024).
func (s *Store) ListEntries(ctx context.Context, f ListEntriesFilter) ([]CalendarEntry, int64, error) {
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

	rows, err := gen.New(s.pool.Reader).ListCalendarEntries(ctx, gen.ListCalendarEntriesParams{
		DestinationSpaceID: f.DestinationSpaceID,
		OriginSpaceID:      f.OriginSpaceID,
		Category:           f.Category,
		FromTs:             f.From,
		ToTs:               f.To,
		LimitRows:          limit,
		OffsetRows:         offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("calendar: list entries: %w", err)
	}

	out := make([]CalendarEntry, 0, len(rows))
	var total int64
	for _, row := range rows {
		out = append(out, calendarEntryFromParts(
			row.ID, row.Title, row.Description, row.Category,
			row.DestinationSpaceID, row.OriginSpaceID,
			row.OccursAt, row.EndsAt, row.Timezone, row.IsRecurring, row.RecurrencePattern,
			row.SourceUrl, row.Status, row.SubmittedBy, row.ReviewedBy, row.ReviewedAt,
			row.StalenessCheckDue,
			row.AiGenerated, row.AiModel, row.HitlReviewedBy, row.AiGeneratedAt,
			nil, pgtype.Timestamptz{}, nil,
			row.CreatedAt, row.UpdatedAt, row.DeletedAt,
		))
		total = row.TotalCount
	}

	return out, total, nil
}

// IsSaved returns true if the given user has saved the given entry.
func (s *Store) IsSaved(ctx context.Context, userID, entryID pgtype.UUID) (bool, error) {
	exists, err := s.read.CalendarIsSaved(ctx, gen.CalendarIsSavedParams{
		UserID:  userID,
		EntryID: entryID,
	})
	if err != nil {
		return false, fmt.Errorf("calendar: is saved: %w", err)
	}

	return exists, nil
}

// SaveEntry inserts a calendar_saves row (user bookmarks an event).
func (s *Store) SaveEntry(ctx context.Context, userID, entryID pgtype.UUID) error {
	if err := s.write.CalendarSaveEntry(ctx, gen.CalendarSaveEntryParams{
		UserID: userID, EntryID: entryID,
	}); err != nil {
		return fmt.Errorf("calendar: save entry: %w", err)
	}

	return nil
}

// UnsaveEntry deletes a calendar_saves row.
func (s *Store) UnsaveEntry(ctx context.Context, userID, entryID pgtype.UUID) error {
	if err := s.write.CalendarUnsaveEntry(ctx, gen.CalendarUnsaveEntryParams{
		UserID: userID, EntryID: entryID,
	}); err != nil {
		return fmt.Errorf("calendar: unsave entry: %w", err)
	}

	return nil
}

// ListSavedEntries returns the calendar entries saved by a given user,
// joined via calendar_saves. Used by GET /me/calendar/saved (§86 Integration:
// "Saved entries appear on the user dashboard alongside visa checklists.").
// Only published, non-deleted entries are returned.
func (s *Store) ListSavedEntries(ctx context.Context, userID pgtype.UUID, limit, offset int) ([]CalendarEntry, int64, error) {
	rows, err := s.read.CalendarListSavedEntries(ctx, gen.CalendarListSavedEntriesParams{
		UserID: userID,

		// #nosec G115 // value bounded by caller
		Limit: int32(limit),
		// #nosec G115 // value bounded by caller
		Offset: int32(offset),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("calendar: list saved entries: %w", err)
	}

	out := make([]CalendarEntry, 0, len(rows))

	var total int64
	for _, r := range rows {
		if total == 0 {
			total = r.TotalCount
		}

		out = append(out, fromSavedRow(r))
	}

	return out, total, nil
}

// Subscribe inserts a calendar_subscriptions row.
// BUG-012: an empty string means "all categories" and must be stored as SQL
// NULL, not as a distinct empty-string category, so NULLS NOT DISTINCT and
// delete matching work correctly.
func (s *Store) Subscribe(ctx context.Context, userID, destSpaceID pgtype.UUID, category string) error {
	var catPtr *string
	if category != "" {
		catPtr = &category
	}

	if err := s.write.CalendarSubscribe(ctx, gen.CalendarSubscribeParams{
		UserID: userID,

		DestinationSpaceID: destSpaceID, Column3: catPtr,
	}); err != nil {
		return fmt.Errorf("calendar: subscribe: %w", err)
	}

	return nil
}

// Unsubscribe deletes a calendar_subscriptions row.
func (s *Store) Unsubscribe(ctx context.Context, userID, destSpaceID pgtype.UUID, category string) error {
	var catPtr *string
	if category != "" {
		catPtr = &category
	}

	if err := s.write.CalendarUnsubscribe(ctx, gen.CalendarUnsubscribeParams{
		UserID: userID,

		DestinationSpaceID: destSpaceID,
		Category:           catPtr,
	}); err != nil {
		return fmt.Errorf("calendar: unsubscribe: %w", err)
	}

	return nil
}

// AdminListEntriesFilter holds filter parameters for the admin entry list.
type AdminListEntriesFilter struct {
	DestinationSpaceID pgtype.UUID
	OriginSpaceID      pgtype.UUID
	Category           string
	Status             string
	From               pgtype.Timestamptz
	To                 pgtype.Timestamptz
	Q                  string
	Deleted            string
	Sort               string
	Order              string
	Limit              int32
	Offset             int32
}

// AdminListEntries returns all calendar entries (any status) for admin
// management (paginated). Uses COUNT(*) OVER() window function to return
// the total count in the same query (BUG-024).
// // This query uses a dynamic WHERE clause + dynamic ORDER BY and cannot
// be expressed in sqlc.
func (s *Store) AdminListEntries(ctx context.Context, f AdminListEntriesFilter) ([]CalendarEntry, int64, error) {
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

	sortKey := "created_at"
	switch f.Sort {
	case "occurs_at", "ends_at", "title", "status", "category", "updated_at":
		sortKey = f.Sort
	}

	sortDir := "desc"
	if f.Order == "asc" {
		sortDir = "asc"
	}

	rows, err := gen.New(s.pool.Reader).AdminListCalendarEntries(ctx, gen.AdminListCalendarEntriesParams{
		Deleted:            f.Deleted,
		DestinationSpaceID: f.DestinationSpaceID,
		OriginSpaceID:      f.OriginSpaceID,
		Category:           f.Category,
		Status:             f.Status,
		FromTs:             f.From,
		ToTs:               f.To,
		Q:                  f.Q,
		SortKey:            sortKey,
		SortDir:            sortDir,
		LimitRows:          limit,
		OffsetRows:         offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("calendar: admin list entries: %w", err)
	}

	out := make([]CalendarEntry, 0, len(rows))
	var total int64
	for _, row := range rows {
		out = append(out, calendarEntryFromParts(
			row.ID, row.Title, row.Description, row.Category,
			row.DestinationSpaceID, row.OriginSpaceID,
			row.OccursAt, row.EndsAt, row.Timezone, row.IsRecurring, row.RecurrencePattern,
			row.SourceUrl, row.Status, row.SubmittedBy, row.ReviewedBy, row.ReviewedAt,
			row.StalenessCheckDue,
			row.AiGenerated, row.AiModel, row.HitlReviewedBy, row.AiGeneratedAt,
			row.AiPromptHash, row.HitlReviewedAt, row.HitlReviewNotes,
			row.CreatedAt, row.UpdatedAt, row.DeletedAt,
		))
		total = row.TotalCount
	}

	return out, total, nil
}

// AdminUpdateEntry updates the status of a calendar entry and stamps the
// reviewer. Valid statuses: published, archived, unverified.
func (s *Store) AdminUpdateEntry(ctx context.Context, id, reviewerID pgtype.UUID, status, reason string) error {
	n, err := s.write.CalendarAdminUpdateEntry(ctx, gen.CalendarAdminUpdateEntryParams{
		ID: id,

		Status:     status,
		ReviewedBy: reviewerID, Column4: reason,
	})
	if err != nil {
		return fmt.Errorf("calendar: admin update entry: %w", err)
	}

	if n == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// AdminSoftDeleteEntry soft-deletes a calendar entry by setting deleted_at.
// Per Rule 11, user content (community-submitted entries) must be soft-deleted,
// never hard-deleted. The entry remains in the DB for audit/GDPR purposes but
// is excluded from all list/get queries (which filter deleted_at IS NULL).
// Ref: japaconnect-engineering/sections/86-community-calendar.md
// Ref: japaconnect-engineering/AGENTS.md Rule 11.
func (s *Store) AdminSoftDeleteEntry(ctx context.Context, id pgtype.UUID) error {
	n, err := s.write.CalendarAdminSoftDeleteEntry(ctx,
		id,
	)
	if err != nil {
		return fmt.Errorf("calendar: admin soft delete entry: %w", err)
	}

	if n == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// AdminHardDeleteEntry permanently removes a soft-deleted calendar entry
// (admin ?force=true — gated by admin.hard_delete). Returns pgx.ErrNoRows
// when missing and errpkg.ErrNotDeleted while live.
func (s *Store) AdminHardDeleteEntry(ctx context.Context, id pgtype.UUID) error {
	n, err := s.write.CalendarAdminHardDeleteEntry(ctx, id)
	if err != nil {
		return fmt.Errorf("calendar: admin hard delete entry: %w", err)
	}

	if n == 0 {
		exists, err := s.read.CalendarEntryExistsAny(ctx, id)
		if err != nil {
			return fmt.Errorf("calendar: check entry exists: %w", err)
		}

		if !exists {
			return pgx.ErrNoRows
		}

		return errpkg.ErrNotDeleted
	}

	return nil
}
