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
	"strings"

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
func (s *Store) ResolveSpaceTimezone(ctx context.Context, spaceID pgtype.UUID) string {
	current := spaceID

	for range 6 {
		var (
			parentID pgtype.UUID
			tz       *string
		)

		err := s.pool.Reader.QueryRow(ctx,
			`SELECT parent_id, timezone FROM spaces WHERE id = $1`, current,
		).Scan(&parentID, &tz)
		if err != nil {
			return "UTC"
		}

		if tz != nil && *tz != "" {
			return *tz
		}

		if !parentID.Valid {
			return "UTC"
		}

		current = parentID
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
	Timezone           string
	Status             string // pending|published|archived|unverified (§86)
	SubmittedBy        pgtype.UUID
	ReviewedBy         pgtype.UUID
	ReviewedAt         pgtype.Timestamptz
	StalenessCheckDue  pgtype.Timestamptz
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
	_, err := s.pool.Writer.Exec(ctx, `
UPDATE calendar_entries
SET ai_generated = true,
    ai_model = $2,
    ai_generated_at = NOW(),
    ai_prompt_hash = $3
WHERE id = $1
`, id, aiModel, aiPromptHash)
	if err != nil {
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
	rows, err := s.pool.Writer.Query(ctx, `
UPDATE calendar_entries
SET status = 'unverified', updated_at = now()
WHERE staleness_check_due IS NOT NULL
  AND staleness_check_due <= now()
  AND status = 'published'
  AND deleted_at IS NULL
RETURNING id, title
`)
	if err != nil {
		return nil, fmt.Errorf("calendar: flag stale entries: %w", err)
	}
	defer rows.Close()

	var out []StaleEntry

	for rows.Next() {
		var se StaleEntry
		if err := rows.Scan(&se.ID, &se.Title); err != nil {
			return nil, fmt.Errorf("calendar: scan stale entry: %w", err)
		}

		out = append(out, se)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("calendar: iterate stale entries: %w", err)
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
	// Build a parameterised OR clause matching entries whose destination-
	// local calendar date is exactly d days after the destination-local
	// today. Args start at $1.
	args := make([]any, 0, len(dayMarks))
	clauses := make([]string, 0, len(dayMarks))
	argIdx := 1

	// §86/ADR-094 destination-tz modeling: the window is computed in each
	// entry's OWN timezone — the entry matches mark N when its destination-
	// local calendar date is exactly N days after the destination-local
	// today. A UTC-anchored window misfires by up to a day for destinations
	// far from Greenwich (e.g. a 9am Auckland deadline is already "tomorrow"
	// in UTC terms for most of the prior day).
	for _, d := range dayMarks {
		clauses = append(clauses, fmt.Sprintf(
			"((e.occurs_at AT TIME ZONE COALESCE(e.timezone, 'UTC'))::date - (now() AT TIME ZONE COALESCE(e.timezone, 'UTC'))::date) = $%d",
			argIdx,
		))

		args = append(args, d)
		argIdx++
	}

	whereClause := strings.Join(clauses, " OR ")

	query := fmt.Sprintf(`
SELECT e.id, e.title, e.description, e.category,
       e.destination_space_id, e.origin_space_id,
       e.occurs_at, e.ends_at, e.timezone, e.is_recurring, e.recurrence_pattern,
       e.source_url, e.status, e.submitted_by, e.reviewed_by, e.reviewed_at,
       e.staleness_check_due,
       e.ai_generated, e.ai_model, e.hitl_reviewed_by, e.ai_generated_at,
       e.created_at, e.updated_at, e.deleted_at
FROM calendar_entries e
WHERE e.status = 'published'
  AND e.deleted_at IS NULL
  AND (%s)
ORDER BY e.occurs_at ASC
`, whereClause)

	rows, err := s.pool.Reader.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("calendar: upcoming entries: %w", err)
	}
	defer rows.Close()

	var out []CalendarEntry

	for rows.Next() {
		var e CalendarEntry

		var scanTz *string

		if err := rows.Scan(
			&e.ID, &e.Title, &e.Description, &e.Category,
			&e.DestinationSpaceID, &e.OriginSpaceID,
			&e.OccursAt, &e.EndsAt, &scanTz, &e.IsRecurring, &e.RecurrencePattern,
			&e.SourceURL, &e.Status, &e.SubmittedBy, &e.ReviewedBy, &e.ReviewedAt,
			&e.StalenessCheckDue,
			&e.AiGenerated, &e.AiModel, &e.HitlReviewedBy, &e.AiGeneratedAt,
			&e.CreatedAt, &e.UpdatedAt, &e.DeletedAt,
		); err != nil {
			return nil, fmt.Errorf("calendar: scan upcoming entry: %w", err)
		}

		e.Timezone = tzOrUTC(scanTz)

		out = append(out, e)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("calendar: iterate upcoming entries: %w", err)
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
		Timezone: tzOrUTC(row.Timezone),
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

	rows, err := s.pool.Reader.Query(ctx, `SELECT id, name FROM spaces WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, fmt.Errorf("calendar: space names: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id pgtype.UUID

		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("calendar: scan space name: %w", err)
		}

		names[id.String()] = name
	}

	return names, rows.Err()
}

// GetEntryForUpdate returns a single non-deleted calendar entry by id,
// regardless of status. Used by the public edit path.
func (s *Store) GetEntryForUpdate(ctx context.Context, id pgtype.UUID) (CalendarEntry, error) {
	const q = `
SELECT id, title, description, category,
       destination_space_id, origin_space_id,
       occurs_at, ends_at, timezone, is_recurring, recurrence_pattern,
       source_url, status, submitted_by, reviewed_by, reviewed_at,
       staleness_check_due,
       ai_generated, ai_model, hitl_reviewed_by, ai_generated_at,
       ai_prompt_hash, hitl_reviewed_at, hitl_review_notes,
       created_at, updated_at, deleted_at
FROM calendar_entries
WHERE id = $1 AND deleted_at IS NULL
LIMIT 1
`

	var (
		e      CalendarEntry
		scanTz *string
	)

	err := s.pool.Writer.QueryRow(ctx, q, id).Scan(
		&e.ID, &e.Title, &e.Description, &e.Category,
		&e.DestinationSpaceID, &e.OriginSpaceID,
		&e.OccursAt, &e.EndsAt, &scanTz, &e.IsRecurring, &e.RecurrencePattern,
		&e.SourceURL, &e.Status, &e.SubmittedBy, &e.ReviewedBy, &e.ReviewedAt,
		&e.StalenessCheckDue,
		&e.AiGenerated, &e.AiModel, &e.HitlReviewedBy, &e.AiGeneratedAt,
		&e.AiPromptHash, &e.HitlReviewedAt, &e.HitlReviewNotes,
		&e.CreatedAt, &e.UpdatedAt, &e.DeletedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CalendarEntry{}, pgx.ErrNoRows
		}

		return CalendarEntry{}, fmt.Errorf("calendar: get entry for update: %w", err)
	}

	e.Timezone = tzOrUTC(scanTz)

	return e, nil
}

// UpdateEntry updates the editable content fields of a calendar entry and
// returns the refreshed row. Status, moderation and ownership fields are
// left unchanged.
func (s *Store) UpdateEntry(ctx context.Context, id pgtype.UUID, entry CalendarEntry) (CalendarEntry, error) {
	cmd, err := s.pool.Writer.Exec(ctx, `
UPDATE calendar_entries
SET title = $2,
    description = $3,
    category = $4,
    destination_space_id = $5,
    origin_space_id = $6,
    occurs_at = $7,
    ends_at = $8,
    is_recurring = $9,
    recurrence_pattern = $10,
    source_url = $11,
    staleness_check_due = $12,
    timezone = $13,
    updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
`, id, entry.Title, entry.Description, entry.Category, entry.DestinationSpaceID, entry.OriginSpaceID, entry.OccursAt, entry.EndsAt, entry.IsRecurring, entry.RecurrencePattern, entry.SourceURL, entry.StalenessCheckDue, tzParam(entry.Timezone))
	if err != nil {
		return CalendarEntry{}, fmt.Errorf("calendar: update entry: %w", err)
	}

	if cmd.RowsAffected() == 0 {
		return CalendarEntry{}, pgx.ErrNoRows
	}

	// Re-fetch from the writer connection to avoid read-replica lag.
	return s.GetEntryForUpdate(ctx, id)
}

// ResetStatusToPending returns an entry to the moderation queue after an
// owner edit of live content, clearing the review attribution so the
// re-moderation decision is fresh (ADR-094: publication is
// moderator-verified — owner edits must not carry the prior verification).
func (s *Store) ResetStatusToPending(ctx context.Context, id pgtype.UUID) error {
	cmd, err := s.pool.Writer.Exec(ctx, `
UPDATE calendar_entries
SET status = 'pending', reviewed_by = NULL, reviewed_at = NULL, updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
`, id)
	if err != nil {
		return fmt.Errorf("calendar: reset status to pending: %w", err)
	}

	if cmd.RowsAffected() == 0 {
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
// // This query uses a dynamic WHERE clause and cannot be expressed in sqlc.
func (s *Store) ListEntries(ctx context.Context, f ListEntriesFilter) ([]CalendarEntry, int64, error) {
	var (
		conditions []string
		args       []any
		argIdx     = 1
	)

	// ADR-094: unverified entries are listed publicly with a warning rather
	// than being removed.
	conditions = append(conditions, "status IN ('published', 'unverified')")
	conditions = append(conditions, "deleted_at IS NULL")

	if f.DestinationSpaceID.Valid {
		conditions = append(conditions, fmt.Sprintf("destination_space_id = $%d", argIdx))
		args = append(args, f.DestinationSpaceID)
		argIdx++
	}

	if f.OriginSpaceID.Valid {
		conditions = append(conditions, fmt.Sprintf("origin_space_id = $%d", argIdx))
		args = append(args, f.OriginSpaceID)
		argIdx++
	}

	if f.Category != "" {
		conditions = append(conditions, fmt.Sprintf("category = $%d", argIdx))
		args = append(args, f.Category)
		argIdx++
	}

	if f.From.Valid {
		conditions = append(conditions, fmt.Sprintf("(occurs_at AT TIME ZONE COALESCE(timezone, 'UTC'))::date >= ($%d AT TIME ZONE 'UTC')::date", argIdx))
		args = append(args, f.From)
		argIdx++
	}

	if f.To.Valid {
		conditions = append(conditions, fmt.Sprintf("(occurs_at AT TIME ZONE COALESCE(timezone, 'UTC'))::date <= ($%d AT TIME ZONE 'UTC')::date", argIdx))
		args = append(args, f.To)
		argIdx++
	}

	whereClause := strings.Join(conditions, " AND ")
	if whereClause == "" {
		whereClause = "TRUE"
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

	// BUG-024: use COUNT(*) OVER() to get total in the same query,
	// eliminating the separate COUNT query that doubled query cost.
	listQ := fmt.Sprintf(`
SELECT id, title, description, category,
       destination_space_id, origin_space_id,
       occurs_at, ends_at, timezone, is_recurring, recurrence_pattern,
       source_url, status, submitted_by, reviewed_by, reviewed_at,
       staleness_check_due,
       ai_generated, ai_model, hitl_reviewed_by, ai_generated_at,
       created_at, updated_at, deleted_at,
       COUNT(*) OVER() AS total_count
FROM calendar_entries
WHERE %s
ORDER BY occurs_at ASC
LIMIT $%d OFFSET $%d
`, whereClause, argIdx, argIdx+1)

	args = append(args, limit, offset)

	rows, err := s.pool.Reader.Query(ctx, listQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("calendar: list entries: %w", err)
	}
	defer rows.Close()

	var out []CalendarEntry

	var total int64

	for rows.Next() {
		var e CalendarEntry

		var scanTz *string

		if err := rows.Scan(
			&e.ID, &e.Title, &e.Description, &e.Category,
			&e.DestinationSpaceID, &e.OriginSpaceID,
			&e.OccursAt, &e.EndsAt, &scanTz, &e.IsRecurring, &e.RecurrencePattern,
			&e.SourceURL, &e.Status, &e.SubmittedBy, &e.ReviewedBy, &e.ReviewedAt,
			&e.StalenessCheckDue,
			&e.AiGenerated, &e.AiModel, &e.HitlReviewedBy, &e.AiGeneratedAt,
			&e.CreatedAt, &e.UpdatedAt, &e.DeletedAt,
			&total,
		); err != nil {
			return nil, 0, fmt.Errorf("calendar: scan entry: %w", err)
		}

		e.Timezone = tzOrUTC(scanTz)

		out = append(out, e)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("calendar: iterate entries: %w", err)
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
	var (
		conditions []string
		args       []any
		argIdx     = 1
	)

	switch f.Deleted {
	case "only":
		conditions = append(conditions, "deleted_at IS NOT NULL")
	case "all":
	default:
		conditions = append(conditions, "deleted_at IS NULL")
	}

	if f.DestinationSpaceID.Valid {
		conditions = append(conditions, fmt.Sprintf("destination_space_id = $%d", argIdx))
		args = append(args, f.DestinationSpaceID)
		argIdx++
	}

	if f.OriginSpaceID.Valid {
		conditions = append(conditions, fmt.Sprintf("origin_space_id = $%d", argIdx))
		args = append(args, f.OriginSpaceID)
		argIdx++
	}

	if f.Category != "" {
		conditions = append(conditions, fmt.Sprintf("category = $%d", argIdx))
		args = append(args, f.Category)
		argIdx++
	}

	if f.Status != "" {
		conditions = append(conditions, fmt.Sprintf("status = $%d", argIdx))
		args = append(args, f.Status)
		argIdx++
	}

	if f.From.Valid {
		conditions = append(conditions, fmt.Sprintf("(occurs_at AT TIME ZONE COALESCE(timezone, 'UTC'))::date >= ($%d AT TIME ZONE 'UTC')::date", argIdx))
		args = append(args, f.From)
		argIdx++
	}

	if f.To.Valid {
		conditions = append(conditions, fmt.Sprintf("(occurs_at AT TIME ZONE COALESCE(timezone, 'UTC'))::date <= ($%d AT TIME ZONE 'UTC')::date", argIdx))
		args = append(args, f.To)
		argIdx++
	}

	if f.Q != "" {
		conditions = append(conditions, fmt.Sprintf("title ILIKE $%d", argIdx))
		args = append(args, "%"+f.Q+"%")
		argIdx++
	}

	whereClause := strings.Join(conditions, " AND ")
	if whereClause == "" {
		whereClause = "TRUE"
	}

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

	// Sort: allow created_at, occurs_at, ends_at, title, status, category.
	// The admin review table marks ends_at/category as sortable columns —
	// they must be in the allow-list or the sort silently falls back to
	// created_at. Default created_at DESC.
	sortCol := "created_at"

	switch f.Sort {
	case "occurs_at", "ends_at", "title", "status", "category", "updated_at":
		sortCol = f.Sort
	}

	sortDir := "DESC"
	if f.Order == "asc" {
		sortDir = "ASC"
	}

	// BUG-024: use COUNT(*) OVER() to get total in the same query,
	// eliminating the separate COUNT query that doubled query cost.
	listQ := fmt.Sprintf(`
SELECT id, title, description, category,
       destination_space_id, origin_space_id,
       occurs_at, ends_at, timezone, is_recurring, recurrence_pattern,
       source_url, status, submitted_by, reviewed_by, reviewed_at,
       staleness_check_due,
       ai_generated, ai_model, hitl_reviewed_by, ai_generated_at,
       ai_prompt_hash, hitl_reviewed_at, hitl_review_notes,
       created_at, updated_at, deleted_at,
       COUNT(*) OVER() AS total_count
FROM calendar_entries
WHERE %s
ORDER BY %s %s
LIMIT $%d OFFSET $%d
`, whereClause, sortCol, sortDir, argIdx, argIdx+1)

	args = append(args, limit, offset)

	rows, err := s.pool.Reader.Query(ctx, listQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("calendar: admin list entries: %w", err)
	}
	defer rows.Close()

	var out []CalendarEntry

	var total int64

	for rows.Next() {
		var e CalendarEntry

		var scanTz *string

		if err := rows.Scan(
			&e.ID, &e.Title, &e.Description, &e.Category,
			&e.DestinationSpaceID, &e.OriginSpaceID,
			&e.OccursAt, &e.EndsAt, &scanTz, &e.IsRecurring, &e.RecurrencePattern,
			&e.SourceURL, &e.Status, &e.SubmittedBy, &e.ReviewedBy, &e.ReviewedAt,
			&e.StalenessCheckDue,
			&e.AiGenerated, &e.AiModel, &e.HitlReviewedBy, &e.AiGeneratedAt,
			&e.AiPromptHash, &e.HitlReviewedAt, &e.HitlReviewNotes,
			&e.CreatedAt, &e.UpdatedAt, &e.DeletedAt,
			&total,
		); err != nil {
			return nil, 0, fmt.Errorf("calendar: admin scan entry: %w", err)
		}

		e.Timezone = tzOrUTC(scanTz)

		out = append(out, e)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("calendar: admin iterate entries: %w", err)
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
