// Package digest implements the Community Digest Widget (§84, ADR-092).
// // Periodic round-ups of community activity (new posts, trending threads,
// upcoming events, notable wiki edits) surfaced as a widget on the space
// home and optionally delivered via email. Editions move through a
// draft → scheduled → published lifecycle and are reviewed by a moderator+
// before publication.
// // Ref: japaconnect-engineering/sections/84-community-digest.md
// //	japaconnect-engineering/adr/ADR-092-community-digest.md
package digest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Store is the data-access layer for digest_editions.
type Store struct {
	pool *db.DB
}

// NewStore creates a digest store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// DigestEdition represents a single digest_editions row.
// //nolint:revive // exported: stutter naming is intentional.
type DigestEdition struct {
	ID pgtype.UUID

	SpaceID      pgtype.UUID
	Cadence      string
	Status       string // draft|review|published|cancelled (§84)
	ScheduledFor pgtype.Timestamptz
	PublishedAt  pgtype.Timestamptz
	Content      []byte // jsonb
	EmailSent    bool
	EmailSentAt  pgtype.Timestamptz
	GeneratedBy  string // TEXT per §84 schema ('system'|'ai'|'manual')
	ReviewedBy   pgtype.UUID
	CreatedAt    pgtype.Timestamptz

	// Resolved display names — populated by the LEFT JOINs in
	// GetEdition/ListEditions for admin surfaces (audit BUG-015). Not
	// table columns.
	SpaceName    string
	SpaceSlug    string
	ReviewerName string
}

// EditionRow is the full row shape for digest_editions returned by update
// and read-back operations. JSON tags keep AI tool payloads snake_case.
type EditionRow struct {
	ID pgtype.UUID `json:"id"`

	SpaceID      pgtype.UUID        `json:"space_id,omitempty"`
	Cadence      string             `json:"cadence"`
	Status       string             `json:"status"`
	ScheduledFor pgtype.Timestamptz `json:"scheduled_for,omitempty"`
	PublishedAt  pgtype.Timestamptz `json:"published_at,omitempty"`
	Content      json.RawMessage    `json:"content"`
	EmailSent    bool               `json:"email_sent"`
	EmailSentAt  pgtype.Timestamptz `json:"email_sent_at,omitempty"`
	GeneratedBy  string             `json:"generated_by"`
	ReviewedBy   pgtype.UUID        `json:"reviewed_by,omitempty"`
	CreatedAt    pgtype.Timestamptz `json:"created_at"`
}

// UpdateEditionInput holds the mutable fields for a partial update of
// digest_editions. Pointer fields mean "leave unchanged"; non-nil values
// replace the existing column.
type UpdateEditionInput struct {
	SpaceID      *pgtype.UUID        `json:"space_id,omitempty"`
	Cadence      *string             `json:"cadence,omitempty"`
	Status       *string             `json:"status,omitempty"`
	ScheduledFor *pgtype.Timestamptz `json:"scheduled_for,omitempty"`
	PublishedAt  *pgtype.Timestamptz `json:"published_at,omitempty"`
	Content      *json.RawMessage    `json:"content,omitempty"`
	EmailSent    *bool               `json:"email_sent,omitempty"`
	EmailSentAt  *pgtype.Timestamptz `json:"email_sent_at,omitempty"`
	GeneratedBy  *string             `json:"generated_by,omitempty"`
	ReviewedBy   *pgtype.UUID        `json:"reviewed_by,omitempty"`

	// ExpectedStatuses, when non-empty, appends AND status = ANY($n) to the
	// UPDATE so lifecycle preconditions are enforced atomically in the same
	// statement — a Go-side status pre-check would race a concurrent
	// publish (cancel/delay/PATCH clobbering a just-published edition).
	// A mismatched row yields pgx.ErrNoRows, identical to PublishEdition's
	// guarded UPDATE.
	ExpectedStatuses []string `json:"-"`
}

// CreateEdition records a freshly generated edition, idempotent per
// (space_id, cadence, period): a pending draft/review row for the same
// scope is refreshed in place (new content snapshot + new review window);
// a period that already shipped a published edition yields pgx.ErrNoRows
// so the generator can skip instead of double-mailing subscribers.
// A cancelled row neither blocks nor is touched — cancelled is terminal,
// so a manual re-generate after cancel produces a fresh edition.
// Period boundaries follow the cadence: ISO week for weekly, calendar
// month for monthly. space_id IS NOT DISTINCT FROM keeps the platform
// (NULL) scope comparable.
func (s *Store) CreateEdition(ctx context.Context, edition DigestEdition) (pgtype.UUID, error) {
	var id pgtype.UUID

	var status string
	if edition.Status != "" {
		status = edition.Status
	}

	id, err := gen.New(s.pool.Writer).CreateDigestEdition(ctx, gen.CreateDigestEditionParams{
		SpaceID:      edition.SpaceID,
		Cadence:      edition.Cadence,
		Status:       status,
		ScheduledFor: edition.ScheduledFor,
		Content:      edition.Content,
		GeneratedBy:  edition.GeneratedBy,
	})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("digest: create edition: %w", err)
	}

	return id, nil
}

// digestEditionFromJoined copies one edition row plus its resolved display
// names — sqlc emits distinct row types per query and the callers pass the
// fields through.
func digestEditionFromJoined(id, spaceID pgtype.UUID, cadence, status string,
	scheduledFor, publishedAt pgtype.Timestamptz, content []byte, emailSent bool,
	emailSentAt pgtype.Timestamptz, generatedBy string, reviewedBy pgtype.UUID,
	createdAt pgtype.Timestamptz, spaceName, spaceSlug, reviewerName string) DigestEdition {
	return DigestEdition{
		ID: id, SpaceID: spaceID, Cadence: cadence, Status: status,
		ScheduledFor: scheduledFor, PublishedAt: publishedAt, Content: content,
		EmailSent: emailSent, EmailSentAt: emailSentAt, GeneratedBy: generatedBy,
		ReviewedBy: reviewedBy, CreatedAt: createdAt,
		SpaceName: spaceName, SpaceSlug: spaceSlug, ReviewerName: reviewerName,
	}
}

// GetEdition returns a single digest edition by id within a platform.
func (s *Store) GetEdition(ctx context.Context, id pgtype.UUID) (DigestEdition, error) {
	row, err := gen.New(s.pool.Reader).GetDigestEdition(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return DigestEdition{}, pgx.ErrNoRows
		}

		return DigestEdition{}, fmt.Errorf("digest: get edition: %w", err)
	}
	e := digestEditionFromJoined(row.ID, row.SpaceID, row.Cadence, row.Status, row.ScheduledFor,
		row.PublishedAt, row.Content, row.EmailSent, row.EmailSentAt, row.GeneratedBy,
		row.ReviewedBy, row.CreatedAt, row.SpaceName, row.SpaceSlug, row.ReviewerName)

	return e, nil
}

// GetLatestPublished returns the most recently published edition for a platform
// (and optionally a space). If spaceID is not valid, the platform-wide digest
// is returned.
func (s *Store) GetLatestPublished(ctx context.Context, spaceID pgtype.UUID) (DigestEdition, error) {
	// §84 scope preference is embedded in the static query: a Space-scoped
	// lookup accepts that space or the platform-wide edition (space_id IS
	// NULL sorts false before true, so the Space's own wins over a newer
	// platform-wide one); an invalid space id reads platform-wide only.
	row, err := gen.New(s.pool.Reader).GetLatestPublishedDigestEdition(ctx, spaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return DigestEdition{}, pgx.ErrNoRows
		}

		return DigestEdition{}, fmt.Errorf("digest: get latest published: %w", err)
	}
	e := digestEditionFromJoined(row.ID, row.SpaceID, row.Cadence, row.Status, row.ScheduledFor,
		row.PublishedAt, row.Content, row.EmailSent, row.EmailSentAt, row.GeneratedBy,
		row.ReviewedBy, row.CreatedAt, "", "", "")

	return e, nil
}

// ListEditionsFilter holds filter parameters for the admin edition list.
type ListEditionsFilter struct {
	SpaceID pgtype.UUID
	Status  string
	Query   string // free-text search over cadence/status/generated_by
	Sort    string // cadence|status|email_sent|created_at|published_at|scheduled_for (default: created_at)
	Order   string // asc|desc (default: desc)
	Limit   int32
	Offset  int32
}

// allowedSortColumns maps sort keys to their qualified column names. Only
// these columns may appear in the ORDER BY clause (SQLi guard).
var allowedSortColumns = map[string]string{
	"cadence":       "cadence",
	"status":        "status",
	"email_sent":    "email_sent",
	"created_at":    "created_at",
	"published_at":  "published_at",
	"scheduled_for": "scheduled_for",
}

// ListEditions returns all digest editions for admin management (paginated,
// filterable, sortable).
func (s *Store) ListEditions(ctx context.Context, f ListEditionsFilter) ([]DigestEdition, int64, error) {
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

	// Sort keys are whitelisted in Go before binding (SQLi guard) —
	// unknown keys fall back to created_at.
	sortKey := f.Sort
	if allowedSortColumns[sortKey] == "" {
		sortKey = "created_at"
	}

	orderDir := "desc"
	if strings.ToUpper(f.Order) == "ASC" {
		orderDir = "asc"
	}

	query := strings.TrimSpace(f.Query)

	rows, err := gen.New(s.pool.Reader).ListDigestEditions(ctx, gen.ListDigestEditionsParams{
		SpaceID:    f.SpaceID,
		Status:     f.Status,
		Query:      query,
		SortKey:    sortKey,
		SortDir:    orderDir,
		LimitRows:  limit,
		OffsetRows: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("digest: list editions: %w", err)
	}

	out := make([]DigestEdition, 0, len(rows))
	for _, row := range rows {
		out = append(out, digestEditionFromJoined(row.ID, row.SpaceID, row.Cadence, row.Status, row.ScheduledFor,
			row.PublishedAt, row.Content, row.EmailSent, row.EmailSentAt, row.GeneratedBy,
			row.ReviewedBy, row.CreatedAt, row.SpaceName, row.SpaceSlug, row.ReviewerName))
	}

	total, err := gen.New(s.pool.Reader).CountDigestEditions(ctx, gen.CountDigestEditionsParams{
		SpaceID: f.SpaceID,
		Status:  f.Status,
		Query:   query,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("digest: count editions: %w", err)
	}

	return out, total, nil
}

// UpdateEdition applies a platform-scoped partial update to a digest_editions
// row. Only non-nil fields in the input are written. The updated row is
// returned. It returns pgx.ErrNoRows when the row does not exist for the
// platform.
func (s *Store) UpdateEdition(ctx context.Context, id pgtype.UUID, in UpdateEditionInput) (EditionRow, error) {
	// Nil-means-unchanged adapters: pointer inputs ride sqlc.narg arms —
	// NULL falls through the COALESCE exactly like the omitted SET clause
	// in the original builder.
	var spaceID, reviewedBy pgtype.UUID
	if in.SpaceID != nil {
		spaceID = *in.SpaceID
	}
	if in.ReviewedBy != nil {
		reviewedBy = *in.ReviewedBy
	}

	var scheduledFor, publishedAt, emailSentAt pgtype.Timestamptz
	if in.ScheduledFor != nil {
		scheduledFor = *in.ScheduledFor
	}
	if in.PublishedAt != nil {
		publishedAt = *in.PublishedAt
	}
	if in.EmailSentAt != nil {
		emailSentAt = *in.EmailSentAt
	}

	var emailSent *bool
	if in.EmailSent != nil {
		emailSent = in.EmailSent
	}

	var content []byte
	if in.Content != nil {
		content = []byte(*in.Content)
	}

	row, err := gen.New(s.pool.Writer).UpdateDigestEdition(ctx, gen.UpdateDigestEditionParams{
		SpaceID:          spaceID,
		Cadence:          in.Cadence,
		Status:           in.Status,
		ScheduledFor:     scheduledFor,
		PublishedAt:      publishedAt,
		Content:          content,
		EmailSent:        emailSent,
		EmailSentAt:      emailSentAt,
		GeneratedBy:      in.GeneratedBy,
		ReviewedBy:       reviewedBy,
		ExpectedStatuses: in.ExpectedStatuses,
		ID:               id,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return EditionRow{}, pgx.ErrNoRows
		}

		return EditionRow{}, fmt.Errorf("digest: update edition: %w", err)
	}

	return editionRowFromGen(row.ID, row.SpaceID, row.Cadence, row.Status, row.ScheduledFor,
		row.PublishedAt, row.Content, row.EmailSent, row.EmailSentAt, row.GeneratedBy,
		row.ReviewedBy, row.CreatedAt), nil
}

// editionRowFromGen copies one edition table row.
func editionRowFromGen(id, spaceID pgtype.UUID, cadence, status string,
	scheduledFor, publishedAt pgtype.Timestamptz, content []byte, emailSent bool,
	emailSentAt pgtype.Timestamptz, generatedBy string, reviewedBy pgtype.UUID,
	createdAt pgtype.Timestamptz) EditionRow {
	return EditionRow{
		ID: id, SpaceID: spaceID, Cadence: cadence, Status: status,
		ScheduledFor: scheduledFor, PublishedAt: publishedAt, Content: json.RawMessage(content),
		EmailSent: emailSent, EmailSentAt: emailSentAt, GeneratedBy: generatedBy,
		ReviewedBy: reviewedBy, CreatedAt: createdAt,
	}
}

// DeleteEdition hard-deletes a single digest edition scoped to a platform.
// It returns pgx.ErrNoRows if the row does not exist for the platform.
func (s *Store) DeleteEdition(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).DeleteDigestEdition(ctx, id)
	if err != nil {
		return fmt.Errorf("digest: delete edition: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// GetEditionRow returns a single digest edition row for tool read-backs.
func (s *Store) GetEditionRow(ctx context.Context, id pgtype.UUID) (EditionRow, error) {
	row, err := gen.New(s.pool.Reader).GetDigestEditionRow(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return EditionRow{}, pgx.ErrNoRows
		}

		return EditionRow{}, fmt.Errorf("digest: get edition row: %w", err)
	}

	return editionRowFromGen(row.ID, row.SpaceID, row.Cadence, row.Status, row.ScheduledFor,
		row.PublishedAt, row.Content, row.EmailSent, row.EmailSentAt, row.GeneratedBy,
		row.ReviewedBy, row.CreatedAt), nil
}

// PublishEdition marks an edition as published and stamps the reviewer.
// Accepts editions in draft or review status (§84 lifecycle).
func (s *Store) PublishEdition(ctx context.Context, id, reviewerID pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).PublishDigestEdition(ctx, gen.PublishDigestEditionParams{
		ReviewedBy: reviewerID,
		ID:         id,
	})
	if err != nil {
		return fmt.Errorf("digest: publish edition: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// PublishedEdition is the minimal row returned by AutoPublishDueEditions so
// the service can clear draft locks and enqueue digest:send_email per
// platform-wide edition. SpaceID lets the service skip the email fan-out
// for per-Space editions (audit BUG-001).
type PublishedEdition struct {
	ID      pgtype.UUID
	SpaceID pgtype.UUID
}

// AutoPublishDueEditions publishes every draft/review edition whose
// 1-hour admin review window has elapsed (scheduled_for <= now()). This is
// the digest:auto_publish cron body (§84: "A 1-hour review window opens after
// generation before auto-publish"). The UPDATE is atomic and returns the
// (id, space_id) pairs it transitioned to 'published' so the caller can fire
// digest:send_email per platform-wide edition. Idempotent: once
// status='published' the row no longer matches the WHERE clause, so a
// duplicate cron run is a no-op.
func (s *Store) AutoPublishDueEditions(ctx context.Context) ([]PublishedEdition, error) {
	rows, err := gen.New(s.pool.Writer).AutoPublishDueDigestEditions(ctx)
	if err != nil {
		return nil, fmt.Errorf("digest: auto-publish due editions: %w", err)
	}

	out := make([]PublishedEdition, 0, len(rows))
	for _, row := range rows {
		out = append(out, PublishedEdition{ID: row.ID, SpaceID: row.SpaceID})
	}

	return out, nil
}

// MarkEmailSent stamps email_sent=true and email_sent_at=now() on a
// published edition after the digest:send_email task completes.
func (s *Store) MarkEmailSent(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).MarkDigestEmailSent(ctx, id)
	if err != nil {
		return fmt.Errorf("digest: mark email sent: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// DigestContent is the JSON shape stored in digest_editions.content. Each
// section is assembled by AssembleDigestContent per §84 generation logic.
// JSON keys follow the §84 schema comment: top_threads, new_members, events,
// story, poll. UnmarshalJSON additionally accepts the legacy key spellings
// (upcoming_events, featured_story) so editions stored before the contract
// fix still render.
// //nolint:revive // exported: stutter naming is intentional.
type DigestContent struct {
	TopThreads     []DigestThread `json:"top_threads"`
	NewMembers     []DigestMember `json:"new_members"`
	UpcomingEvents []DigestEvent  `json:"events"`
	FeaturedStory  *DigestStory   `json:"story,omitempty"`
	Poll           *DigestPoll    `json:"poll,omitempty"`
}

// UnmarshalJSON decodes digest content, mapping the legacy
// upcoming_events/featured_story keys onto the §84 events/story contract.
func (c *DigestContent) UnmarshalJSON(data []byte) error {
	type plain DigestContent

	var aux struct {
		plain
		LegacyEvents []DigestEvent  `json:"upcoming_events"`
		LegacyStory  *DigestStory   `json:"featured_story"`
		Members      []DigestMember `json:"members"`
	}

	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	*c = DigestContent(aux.plain)
	if len(c.UpcomingEvents) == 0 && len(aux.LegacyEvents) > 0 {
		c.UpcomingEvents = aux.LegacyEvents
	}

	if c.FeaturedStory == nil && aux.LegacyStory != nil {
		c.FeaturedStory = aux.LegacyStory
	}

	if len(c.NewMembers) == 0 && len(aux.Members) > 0 {
		c.NewMembers = aux.Members
	}

	return nil
}

// NormalizeContent rewrites a stored content blob so the API always emits the
// §84 key spellings (events/story), even for rows persisted with the legacy
// upcoming_events/featured_story keys. Unknown keys are preserved; unparseable
// blobs are returned as-is.
func NormalizeContent(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}

	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return raw
	}

	moved := false
	rename := func(from, to string) {
		v, ok := m[from]
		if !ok {
			return
		}

		if _, exists := m[to]; !exists {
			m[to] = v
		}

		delete(m, from)

		moved = true
	}
	rename("upcoming_events", "events")
	rename("featured_story", "story")
	rename("members", "new_members")

	if !moved {
		return raw
	}

	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}

	return out
}

// DigestThread is a top forum thread summary.
// //nolint:revive // exported: stutter naming is intentional.
type DigestThread struct {
	Title      string `json:"title"`
	Slug       string `json:"slug"`
	VoteScore  int    `json:"vote_score"`
	ReplyCount int    `json:"reply_count"`
}

// DigestMember is a new-member summary (display_name only — no PII leak).
// //nolint:revive // exported: stutter naming is intentional.
type DigestMember struct {
	Username         string `json:"username"`
	DisplayName      string `json:"display_name,omitempty"`
	Verified         bool   `json:"verified,omitempty"`
	VerificationType string `json:"verification_type,omitempty"`
}

// DigestEvent is an upcoming event summary.
// //nolint:revive // exported: stutter naming is intentional.
type DigestEvent struct {
	Title    string `json:"title"`
	Slug     string `json:"slug"`
	StartsAt string `json:"starts_at,omitempty"`
}

// DigestStory is the featured story summary.
// //nolint:revive // exported: stutter naming is intentional.
type DigestStory struct {
	Title string `json:"title"`
	Slug  string `json:"slug"`
}

// DigestPoll is the community poll section (§84 item 5 — admin-seeded or
// auto-suggested poll question; reserved for the poll generation phase).
// //nolint:revive // exported: stutter naming is intentional.
type DigestPoll struct {
	Question string `json:"question"`
	URL      string `json:"url,omitempty"`
}

// DigestGenConfig carries the tunable generation windows/limits sourced
// from system_settings (digest.* keys — see system-settings-catalog.md).
type DigestGenConfig struct {
	ThreadsLimit     int
	MembersLimit     int
	EventsLimit      int
	RecentWindowDays int
	StoryWindowDays  int
}

// AssembleDigestContent queries platform analytics and assembles the five
// digest sections per §84 generation logic: top threads, new members,
// upcoming events, a featured story, and the most-voted open forum poll.
// When spaceID is valid, results are scoped to that Space; otherwise the
// platform-wide digest is assembled.
// // Ref: japaconnect-engineering/sections/84-community-digest-widget.md.
func (s *Store) AssembleDigestContent(ctx context.Context, spaceID pgtype.UUID, gated map[string]bool, cfg DigestGenConfig) (json.RawMessage, error) {
	content := DigestContent{}
	recent := fmt.Sprintf("%d days", cfg.RecentWindowDays)

	// 1. Top threads: top forum threads by (vote_score × 3 + reply_count × 5)
	// in the recent window (§84). §42: skipped when the forum feature is off.
	if !gated["forum_thread"] {
		trows, err := gen.New(s.pool.Reader).DigestTopThreads(ctx, gen.DigestTopThreadsParams{
			Recent:    recent,
			SpaceID:   spaceID,
			LimitRows: int32(cfg.ThreadsLimit),
		})
		if err != nil {
			return nil, fmt.Errorf("digest: assemble: top threads: %w", err)
		}

		for _, row := range trows {
			content.TopThreads = append(content.TopThreads, DigestThread{
				Title: row.Title, Slug: row.Slug, VoteScore: int(row.VoteScore), ReplyCount: int(row.ReplyCount),
			})
		}
	}

	// 2. New members: users created in the recent window who completed
	// onboarding (§84). Privacy opt-out: only members whose
	// profile_visibility is 'public' are featured — 'members'/'followers'
	// profiles opted out of public surfaces and must not appear in the
	// digest (audit DG-02). Space editions scope the section to members
	// anchored to that geo Space (audit BUG-003 — the unscoped query used
	// to show platform-wide members inside a Space digest).
	mrows, err := gen.New(s.pool.Reader).DigestNewMembers(ctx, gen.DigestNewMembersParams{
		Recent:    recent,
		SpaceID:   spaceID,
		LimitRows: int32(cfg.MembersLimit),
	})
	if err != nil {
		return nil, fmt.Errorf("digest: assemble: new members: %w", err)
	}

	for _, row := range mrows {
		content.NewMembers = append(content.NewMembers, DigestMember{
			Username: row.Username, DisplayName: row.DisplayName, Verified: row.Verified, VerificationType: row.VerificationType,
		})
	}

	// 3. Upcoming events: next 5 published events (content_type='event'),
	// geo-filtered to the digest's Space where applicable (§84).
	// §42: skipped when the calendar feature is off.
	if !gated["event"] {
		erows, err := gen.New(s.pool.Reader).DigestUpcomingEvents(ctx, gen.DigestUpcomingEventsParams{
			SpaceID:   spaceID,
			LimitRows: int32(cfg.EventsLimit),
		})
		if err != nil {
			return nil, fmt.Errorf("digest: assemble: upcoming events: %w", err)
		}

		for _, row := range erows {
			var e DigestEvent

			if row.PublishAt.Valid {
				e.StartsAt = row.PublishAt.Time.UTC().Format(time.RFC3339)
			}
			e.Title = row.Title
			e.Slug = row.Slug

			content.UpcomingEvents = append(content.UpcomingEvents, e)
		}
	}

	// 4. Featured story: highest engagement story (content_type='story') in
	// the story window (§84). Engagement proxy: comment_count + share_count
	// + reshare_count (content_scores not reliably maintained for all
	// content types). §42: skipped when the stories feature is off.
	if !gated["story"] {
		row, err := gen.New(s.pool.Reader).DigestFeaturedStory(ctx, gen.DigestFeaturedStoryParams{
			StoryWindow: fmt.Sprintf("%d days", cfg.StoryWindowDays),
			SpaceID:     spaceID,
		})
		if err == nil {
			content.FeaturedStory = &DigestStory{Title: row.Title, Slug: row.Slug}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("digest: assemble: featured story: %w", err)
		}
	}

	// 5. Poll: the open forum poll with the most votes in the recent window
	// (§84 item 5 — auto-suggested; admins can still hand-edit the content
	// JSON to seed a different question). §42: skipped when the forum
	// feature is off — polls live on forum threads.
	if !gated["forum_thread"] {
		row, err := gen.New(s.pool.Reader).DigestTopPoll(ctx, gen.DigestTopPollParams{
			Recent:  recent,
			SpaceID: spaceID,
		})
		if err == nil {
			content.Poll = &DigestPoll{Question: row.Question, URL: "/thread/" + row.Slug}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("digest: assemble: poll: %w", err)
		}
	}

	raw, err := json.Marshal(content)
	if err != nil {
		return nil, fmt.Errorf("digest: assemble: marshal content: %w", err)
	}

	return raw, nil
}

// GetDigestSubscriberEmailsPage returns one keyset page of subscriber
// emails with digest_enabled=true — callers pass the last email of the
// previous page ("" for the first). Keyset is stable under mid-scan
// subscribe/unsubscribe where OFFSET would skip or dupe recipients.
// SendEditionEmail consumes pages directly so the full recipient list is
// never materialized in memory (audit DG-11 — mirrors newsletter:send's
// paged fan-out).
func (s *Store) GetDigestSubscriberEmailsPage(ctx context.Context, afterEmail string, limit int32) ([]string, error) {
	q := gen.New(s.pool.Reader)

	emails, err := q.ListDigestSubscriberEmailsPage(ctx, gen.ListDigestSubscriberEmailsPageParams{
		AfterEmail: afterEmail,
		PageLimit:  limit,
	})
	if err != nil {
		return nil, fmt.Errorf("digest: get subscribers page: %w", err)
	}

	return emails, nil
}

// GetEmailTemplateBySlug returns the active email_templates row for the
// slug (ADR-055). Returns an error (pgx.ErrNoRows when absent/inactive) —
// callers fall back to the inline branded shell.
func (s *Store) GetEmailTemplateBySlug(ctx context.Context, slug string) (gen.GetEmailTemplateBySlugRow, error) {
	return gen.New(s.pool.Reader).GetEmailTemplateBySlug(ctx, slug)
}

// CreateUnsubscribeTokenForEmail resolves the newsletter subscriber by email
// and creates a one-click unsubscribe token, returning the token string.
// Returns ("", nil) if the subscriber is not found (best-effort — the email
// is still sent without an unsubscribe header).
func (s *Store) CreateUnsubscribeTokenForEmail(ctx context.Context, emailAddr string) (string, error) {
	// Writer pool for both ops: the token INSERT fails outright on a
	// read replica (SQLSTATE 25006), and the subscriber lookup needs
	// read-your-writes — a just-subscribed recipient could miss on Reader
	// and the mail would go out with no unsubscribe link (§62 Compliance).
	q := gen.New(s.pool.Writer)

	sub, err := q.GetSubscriberByEmail(ctx,
		emailAddr,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}

		return "", fmt.Errorf("digest: resolve subscriber: %w", err)
	}

	token, err := generateUnsubscribeToken()
	if err != nil {
		return "", fmt.Errorf("digest: generate token: %w", err)
	}

	// Community digest editions are the digest stream — the token scope
	// stamps 'digest' so one-click redemption flips only digest_enabled
	// instead of the global subscription (migration 001356, §62).
	if _, err := q.CreateUnsubscribeToken(ctx, gen.CreateUnsubscribeTokenParams{
		Token:        token,
		SubscriberID: sub.ID,
		Scope:        "digest",
	}); err != nil {
		return "", fmt.Errorf("digest: persist token: %w", err)
	}

	return token, nil
}

// SpaceExists reports whether a space id resolves to a live (non-deleted)
// space — used by admin generation to reject bogus space_id payloads
// before they reach the Asynq queue (audit BUG-013).
func (s *Store) SpaceExists(ctx context.Context, spaceID pgtype.UUID) (bool, error) {
	exists, err := gen.New(s.pool.Reader).DigestSpaceExists(ctx, spaceID)
	if err != nil {
		return false, fmt.Errorf("digest: space exists: %w", err)
	}

	return exists, nil
}

// generateUnsubscribeToken generates a 32-byte hex token for one-click
// unsubscribe, mirroring the worker package's newsletterGenerateUnsubscribeToken.
func generateUnsubscribeToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("digest: generate token: %w", err)
	}

	return hex.EncodeToString(b), nil
}
