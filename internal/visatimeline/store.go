// Package visatimeline implements the Visa Timeline Tracker (§83, ADR-091).
// // Members record their visa application journey as a timeline of milestones
// (application submitted, biometrics, interview, decision, etc.). Aggregated,
// anonymised statistics feed a public processing-time dashboard so others can
// gauge realistic timelines for a given origin → destination → visa category
// → consulate combination. Each member controls the visibility (shared vs
// private) of their own timeline.
// // Ref: japaconnect-engineering/sections/83-visa-timeline-tracker.md
// //	japaconnect-engineering/adr/ADR-091-visa-timeline-tracker.md
package visatimeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Store is the data-access layer for visa_timelines, visa_timeline_milestones,
// and visa_processing_stats. It uses direct pgx queries because these are new
// tables without sqlc-generated queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a visa-timeline store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// Timeline holds a single visa_timelines row.
type Timeline struct {
	ID pgtype.UUID

	UserID             pgtype.UUID
	OriginSpaceID      pgtype.UUID
	DestinationSpaceID pgtype.UUID
	VisaCategory       string
	Consulate          *string
	ApplicationMethod  *string
	Outcome            *string
	IsShared           bool
	AnonymisedAt       pgtype.Timestamptz
	CreatedAt          pgtype.Timestamptz
	UpdatedAt          pgtype.Timestamptz
	DeletedAt          pgtype.Timestamptz
	// Milestones is populated by ListUserTimelines / AdminList via a
	// LATERAL join so the API can return timelines with their milestones
	// in a single round-trip (§83 — no separate list-milestones route).
	Milestones []Milestone
}

// Milestone holds a single visa_timeline_milestones row.
type Milestone struct {
	ID pgtype.UUID

	TimelineID    pgtype.UUID
	MilestoneType string
	OccurredAt    pgtype.Timestamptz
	Notes         *string
	CreatedAt     pgtype.Timestamptz
}

// ProcessingStat holds a single visa_processing_stats row.
type ProcessingStat struct {
	ID pgtype.UUID

	OriginSpaceID      pgtype.UUID
	DestinationSpaceID pgtype.UUID
	VisaCategory       string
	Consulate          *string
	PeriodStart        pgtype.Timestamptz
	SampleCount        int32
	AvgDays            *float64
	MedianDays         *float64
	P10Days            *float64
	P90Days            *float64
	RefreshedAt        pgtype.Timestamptz
}

// TrendPoint is one month in the monthly trend series.
type TrendPoint struct {
	PeriodStart pgtype.Timestamptz
	SampleCount int32
	AvgDays     *float64
	MedianDays  *float64
}

// CreateTimeline inserts a new visa_timelines row and returns the created row.
// numericToFloat converts a nullable numeric scan target into the domain's
// *float64 — the hand-written scans let pgx do this conversion implicitly.
func dateToTimestamptz(d pgtype.Date) pgtype.Timestamptz {
	if !d.Valid {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: d.Time, Valid: true}
}

func timestamptzPtrToDate(t *pgtype.Timestamptz) pgtype.Date {
	if t == nil {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: t.Time, Valid: true}
}

func timestamptzToDate(t pgtype.Timestamptz) pgtype.Date {
	if !t.Valid {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: t.Time, Valid: true}
}

func numericToFloat(v pgtype.Numeric) *float64 {
	if !v.Valid {
		return nil
	}
	f, err := v.Float64Value()
	if err != nil {
		return nil
	}
	out := f.Float64
	return &out
}

// floatToNumeric binds the domain's *float64 for a numeric column —
// nil encodes NULL. pgtype.Numeric cannot scan a float64 directly
// ("cannot scan float64"), so the value crosses as its string form —
// scanning the float itself silently yields an invalid numeric and the
// write binds NULL (data loss observed on visa_processing_stats.avg_days).
func floatToNumeric(v *float64) pgtype.Numeric {
	if v == nil {
		return pgtype.Numeric{}
	}

	var n pgtype.Numeric
	if err := n.Scan(strconv.FormatFloat(*v, 'f', -1, 64)); err != nil {
		// FormatFloat of a finite float64 always scans — NaN/Inf are the only
		// failure shapes, and those must not persist either.
		return pgtype.Numeric{}
	}

	return n
}

func timelineFromGen(id, userID, originSpaceID, destinationSpaceID pgtype.UUID,
	visaCategory string, consulate, applicationMethod, outcome *string, isShared bool,
	anonymisedAt, createdAt, updatedAt, deletedAt pgtype.Timestamptz, milestones []byte) Timeline {
	t := Timeline{
		ID: id, UserID: userID, OriginSpaceID: originSpaceID, DestinationSpaceID: destinationSpaceID,
		VisaCategory: visaCategory, Consulate: consulate, ApplicationMethod: applicationMethod,
		Outcome: outcome, IsShared: isShared, AnonymisedAt: anonymisedAt,
		CreatedAt: createdAt, UpdatedAt: updatedAt, DeletedAt: deletedAt,
	}
	if milestones != nil {
		t.Milestones = decodeMilestonesJSON(milestones)
	}
	return t
}

func processingStatFromGen(id, originSpaceID, destinationSpaceID pgtype.UUID, visaCategory string,
	consulate *string, periodStart pgtype.Timestamptz, sampleCount int32,
	avgDays, medianDays, p10Days, p90Days pgtype.Numeric, refreshedAt pgtype.Timestamptz) ProcessingStat {
	return ProcessingStat{
		ID: id, OriginSpaceID: originSpaceID, DestinationSpaceID: destinationSpaceID,
		VisaCategory: visaCategory, Consulate: consulate, PeriodStart: periodStart,
		SampleCount: sampleCount,
		AvgDays:     numericToFloat(avgDays), MedianDays: numericToFloat(medianDays),
		P10Days: numericToFloat(p10Days), P90Days: numericToFloat(p90Days),
		RefreshedAt: refreshedAt,
	}
}

func (s *Store) CreateTimeline(ctx context.Context, t Timeline) (Timeline, error) {
	row, err := gen.New(s.pool.Writer).CreateVisaTimeline(ctx, gen.CreateVisaTimelineParams{
		UserID:             t.UserID,
		OriginSpaceID:      t.OriginSpaceID,
		DestinationSpaceID: t.DestinationSpaceID,
		VisaCategory:       t.VisaCategory,
		Consulate:          t.Consulate,
		ApplicationMethod:  t.ApplicationMethod,
		Outcome:            t.Outcome,
		IsShared:           t.IsShared,
	})
	if err != nil {
		return Timeline{}, fmt.Errorf("visatimeline: create timeline: %w", err)
	}

	return timelineFromGen(row.ID, row.UserID, row.OriginSpaceID, row.DestinationSpaceID,
		row.VisaCategory, row.Consulate, row.ApplicationMethod, row.Outcome, row.IsShared,
		row.AnonymisedAt, row.CreatedAt, row.UpdatedAt, row.DeletedAt, nil), nil
}

// GetTimeline retrieves a single non-deleted timeline by id within a platform.
func (s *Store) GetTimeline(ctx context.Context, id pgtype.UUID) (Timeline, error) {
	row, err := gen.New(s.pool.Reader).GetVisaTimeline(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Timeline{}, pgx.ErrNoRows
		}

		return Timeline{}, fmt.Errorf("visatimeline: get timeline: %w", err)
	}

	return timelineFromGen(row.ID, row.UserID, row.OriginSpaceID, row.DestinationSpaceID,
		row.VisaCategory, row.Consulate, row.ApplicationMethod, row.Outcome, row.IsShared,
		row.AnonymisedAt, row.CreatedAt, row.UpdatedAt, row.DeletedAt, nil), nil
}

// ListUserTimelines returns all non-deleted timelines owned by a user within
// a platform, newest first.
func (s *Store) ListUserTimelines(ctx context.Context, userID pgtype.UUID) ([]Timeline, error) {
	rows, err := gen.New(s.pool.Reader).ListUserVisaTimelines(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("visatimeline: list user timelines: %w", err)
	}

	out := make([]Timeline, 0, len(rows))
	for _, row := range rows {
		out = append(out, timelineFromGen(row.ID, row.UserID, row.OriginSpaceID, row.DestinationSpaceID,
			row.VisaCategory, row.Consulate, row.ApplicationMethod, row.Outcome, row.IsShared,
			row.AnonymisedAt, row.CreatedAt, row.UpdatedAt, row.DeletedAt, row.Milestones))
	}

	return out, nil
}

// StoreUpdateTimelineInput holds the mutable fields for a timeline update at
// the store layer. Only non-nil fields are applied.
type StoreUpdateTimelineInput struct {
	Outcome           *string
	IsShared          *bool
	Consulate         *string
	ApplicationMethod *string
}

// UpdateTimeline updates the outcome/share toggle (and optional consulate /
// application method) on a non-deleted timeline within a platform.
func (s *Store) UpdateTimeline(ctx context.Context, id pgtype.UUID, input StoreUpdateTimelineInput) error {
	if input.Outcome == nil && input.IsShared == nil && input.Consulate == nil && input.ApplicationMethod == nil {
		return nil // nothing to update
	}

	// §83/ADR-091: anonymised_at stamps only when this write explicitly
	// enables sharing — not when the row already happened to be shared.
	stampAnonymised := input.IsShared != nil && *input.IsShared

	cmd, err := gen.New(s.pool.Writer).UpdateVisaTimeline(ctx, gen.UpdateVisaTimelineParams{
		Outcome:           input.Outcome,
		IsShared:          input.IsShared,
		StampAnonymised:   stampAnonymised,
		Consulate:         input.Consulate,
		ApplicationMethod: input.ApplicationMethod,
		ID:                id,
	})
	if err != nil {
		return fmt.Errorf("visatimeline: update timeline: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// DeleteTimeline soft-deletes a timeline by stamping deleted_at. The caller
// must verify ownership before calling.
func (s *Store) DeleteTimeline(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).DeleteVisaTimeline(ctx, id)
	if err != nil {
		return fmt.Errorf("visatimeline: delete timeline: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// HardDeleteTimeline permanently removes a soft-deleted timeline (admin
// ?force=true — gated by admin.hard_delete). Milestones cascade via
// ON DELETE CASCADE. Returns pgx.ErrNoRows when missing and
// errpkg.ErrNotDeleted while live.
func (s *Store) HardDeleteTimeline(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).HardDeleteVisaTimeline(ctx, id)
	if err != nil {
		return fmt.Errorf("visatimeline: hard delete timeline: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// AddMilestone inserts a new milestone for a timeline and returns the created
// row.
func (s *Store) AddMilestone(ctx context.Context, timelineID pgtype.UUID, milestoneType string, occurredAt pgtype.Timestamptz, notes *string) (Milestone, error) {
	row, err := gen.New(s.pool.Writer).AddVisaMilestone(ctx, gen.AddVisaMilestoneParams{
		TimelineID:    timelineID,
		MilestoneType: milestoneType,
		OccurredAt:    timestamptzToDate(occurredAt),
		Notes:         notes,
	})
	if err != nil {
		return Milestone{}, fmt.Errorf("visatimeline: add milestone: %w", err)
	}

	return Milestone{
		ID: row.ID, TimelineID: row.TimelineID, MilestoneType: row.MilestoneType,
		OccurredAt: dateToTimestamptz(row.OccurredAt), Notes: row.Notes, CreatedAt: row.CreatedAt,
	}, nil
}

// StoreUpdateMilestoneInput holds the mutable fields for a milestone at the
// store layer. Only non-nil fields are applied.
type StoreUpdateMilestoneInput struct {
	MilestoneType *string
	OccurredAt    *pgtype.Timestamptz
	Notes         *string
}

// UpdateMilestone edits a milestone within a platform.
func (s *Store) UpdateMilestone(ctx context.Context, milestoneID pgtype.UUID, input StoreUpdateMilestoneInput) error {
	if input.MilestoneType == nil && input.OccurredAt == nil && input.Notes == nil {
		return nil
	}

	cmd, err := gen.New(s.pool.Writer).UpdateVisaMilestone(ctx, gen.UpdateVisaMilestoneParams{
		MilestoneType: input.MilestoneType,
		OccurredAt:    timestamptzPtrToDate(input.OccurredAt),
		Notes:         input.Notes,
		ID:            milestoneID,
	})
	if err != nil {
		return fmt.Errorf("visatimeline: update milestone: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// ListMilestones returns the milestones for a timeline, ordered chronologically.
func (s *Store) ListMilestones(ctx context.Context, timelineID pgtype.UUID) ([]Milestone, error) {
	rows, err := gen.New(s.pool.Reader).ListVisaMilestones(ctx, timelineID)
	if err != nil {
		return nil, fmt.Errorf("visatimeline: list milestones: %w", err)
	}

	out := make([]Milestone, 0, len(rows))
	for _, row := range rows {
		out = append(out, Milestone{
			ID: row.ID, TimelineID: row.TimelineID, MilestoneType: row.MilestoneType,
			OccurredAt: dateToTimestamptz(row.OccurredAt), Notes: row.Notes, CreatedAt: row.CreatedAt,
		})
	}

	return out, nil
}

// GetStats returns the aggregated processing-time statistics for a given
// origin → destination → visa category combination (consulate optional). The
// stats are read from the pre-aggregated visa_processing_stats table. When
// months > 0, only periods within the last `months` months are returned.
func (s *Store) GetStats(ctx context.Context, originSpaceID, destSpaceID pgtype.UUID, visaCategory, consulate string, months int) ([]ProcessingStat, error) {
	// months == 0 disables the recency arm (the original only appended it
	// when months > 0); the other four arms use empty-means-unset.
	monthsArg := months
	if monthsArg < 0 {
		monthsArg = 0
	}

	rows, err := gen.New(s.pool.Reader).ListVisaProcessingStats(ctx, gen.ListVisaProcessingStatsParams{
		OriginSpace:  originSpaceID,
		DestSpace:    destSpaceID,
		VisaCategory: visaCategory,
		Consulate:    consulate,
		Months:       int32(monthsArg),
	})
	if err != nil {
		return nil, fmt.Errorf("visatimeline: get stats: %w", err)
	}

	out := make([]ProcessingStat, 0, len(rows))
	for _, row := range rows {
		out = append(out, processingStatFromGen(row.ID, row.OriginSpaceID, row.DestinationSpaceID,
			row.VisaCategory, row.Consulate, dateToTimestamptz(row.PeriodStart), row.SampleCount,
			row.AvgDays, row.MedianDays, row.P10Days, row.P90Days, row.RefreshedAt))
	}

	return out, nil
}

// GetTrend returns a monthly trend series (avg/median processing days) for a
// destination space + visa category over the last `months` months. When
// consulate is non-empty, the trend is filtered to that consulate only.
func (s *Store) GetTrend(ctx context.Context, destSpaceID pgtype.UUID, visaCategory, consulate string, months int) ([]TrendPoint, error) {
	if months <= 0 {
		months = 12
	}

	rows, err := gen.New(s.pool.Reader).ListVisaProcessingTrend(ctx, gen.ListVisaProcessingTrendParams{
		DestSpace:    destSpaceID,
		VisaCategory: visaCategory,
		Consulate:    consulate,
		Months:       int32(months),
	})
	if err != nil {
		return nil, fmt.Errorf("visatimeline: get trend: %w", err)
	}

	out := make([]TrendPoint, 0, len(rows))
	for _, row := range rows {
		out = append(out, TrendPoint{
			PeriodStart: dateToTimestamptz(row.PeriodStart),
			SampleCount: row.SampleCount,
			AvgDays:     numericToFloat(row.AvgDays),
			MedianDays:  numericToFloat(row.MedianDays),
		})
	}

	return out, nil
}

// AdminListFilter holds filter parameters for the admin moderation list.
type AdminListFilter struct {
	UserID             pgtype.UUID // optional: filter by submitter
	DestinationSpaceID pgtype.UUID // optional
	VisaCategory       string      // optional
	Outcome            string      // optional
	Q                  string      // optional: search visa_category/consulate
	Deleted            string      // "": live only, "only": deleted only, "all": both
	Sort               string      // optional: sort column (created_at|updated_at|visa_category|outcome)
	Order              string      // optional: asc|desc (default desc)
	Limit              int32
	Offset             int32
}

// adminListSortColumns is the whitelist of columns the admin list may sort
// by (geo-aware tool pattern: "all admin tables must have filter + sort +
// paginate"). The column key maps to the SQL expression used in ORDER BY.
var adminListSortColumns = map[string]string{
	"created_at":    "t.created_at",
	"updated_at":    "t.updated_at",
	"visa_category": "t.visa_category",
	"outcome":       "t.outcome",
}

// AdminList returns all timelines (any share state) for the moderation queue.
func (s *Store) AdminList(ctx context.Context, f AdminListFilter) ([]Timeline, int64, error) {
	// Tri-state deleted filter: "only" → deleted rows; "all" → no deleted
	// predicate; anything else (including "") → live rows. Preserved from
	// the original switch.
	deletedMode := f.Deleted
	if deletedMode != "only" && deletedMode != "all" {
		deletedMode = ""
	}

	// Sort resolution exactly as the original: unknown keys fall back to
	// created_at; direction clamps to desc unless explicitly asc.
	sortKey := "created_at"
	if _, ok := adminListSortColumns[f.Sort]; ok {
		sortKey = f.Sort
	}

	sortDir := "desc"
	if strings.EqualFold(f.Order, "asc") {
		sortDir = "asc"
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

	rows, err := gen.New(s.pool.Reader).AdminListVisaTimelines(ctx, gen.AdminListVisaTimelinesParams{
		DeletedMode:  deletedMode,
		UserID:       f.UserID,
		DestSpace:    f.DestinationSpaceID,
		VisaCategory: f.VisaCategory,
		Outcome:      f.Outcome,
		SortKey:      sortKey,
		SortDir:      sortDir,
		LimitRows:    int32(limit),
		OffsetRows:   int32(offset),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("visatimeline: admin list: %w", err)
	}

	out := make([]Timeline, 0, len(rows))
	for _, row := range rows {
		out = append(out, timelineFromGen(row.ID, row.UserID, row.OriginSpaceID, row.DestinationSpaceID,
			row.VisaCategory, row.Consulate, row.ApplicationMethod, row.Outcome, row.IsShared,
			row.AnonymisedAt, row.CreatedAt, row.UpdatedAt, row.DeletedAt, row.Milestones))
	}

	total, err := gen.New(s.pool.Reader).CountAdminVisaTimelines(ctx, gen.CountAdminVisaTimelinesParams{
		DeletedMode:  deletedMode,
		UserID:       f.UserID,
		DestSpace:    f.DestinationSpaceID,
		VisaCategory: f.VisaCategory,
		Outcome:      f.Outcome,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("visatimeline: admin count timelines: %w", err)
	}

	return out, total, nil
}

// RefreshStats recomputes the visa_processing_stats aggregate table from
// shared, non-deleted visa_timelines and their milestones. For each
// ( origin_space_id, destination_space_id, visa_category,
// consulate, month) bucket, computes sample_count, avg_days, median_days,
// p10_days, p90_days of the processing span (decision or visa_issued
// milestone occurred_at minus the earliest applied/submitted milestone
// occurred_at). Timelines without a decision/visa_issued milestone are
// excluded (still in progress). Called nightly by the
// visa_timeline:refresh_stats Asynq task (§83, ADR-091).
// // The aggregate is computed fresh each run: existing rows for the affected
// period are deleted then re-inserted in a single transaction.
func (s *Store) RefreshStats(ctx context.Context) (int64, error) {
	cmd, err := gen.New(s.pool.Writer).RefreshVisaProcessingStats(ctx)
	if err != nil {
		return 0, fmt.Errorf("visatimeline: refresh stats: %w", err)
	}

	return cmd, nil
}

// InProgressTimelineOwners — InProgressTimelineOwner identifies (user_id, ) pairs whose shared
// timeline has no decision/visa_issued milestone yet, for the weekly
// visa_timeline:prompt_update nudge (§83, ADR-091). Only timelines updated
// more than 7 days ago are returned so the prompt is not spammy.
func (s *Store) InProgressTimelineOwners(ctx context.Context) ([]struct {
	UserID pgtype.UUID
}, error,
) {
	rows, err := gen.New(s.pool.Reader).InProgressVisaTimelineOwners(ctx)
	if err != nil {
		return nil, fmt.Errorf("visatimeline: in-progress timeline owners: %w", err)
	}

	out := make([]struct {
		UserID pgtype.UUID
	}, 0, len(rows))
	for _, uid := range rows {
		out = append(out, struct {
			UserID pgtype.UUID
		}{UserID: uid})
	}

	return out, nil
}

// UserAccountAge returns the user's created_at timestamp for the anti-gaming
// account-age gate (§83: account age ≥ visa_timeline.min_account_age_days).
// Returns pgtype.Timestamptz{} (Valid=false) if the user does not exist.
func (s *Store) UserAccountAge(ctx context.Context, userID pgtype.UUID) (pgtype.Timestamptz, error) {
	ts, err := gen.New(s.pool.Reader).VisaUserAccountAge(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.Timestamptz{}, nil
		}

		return pgtype.Timestamptz{}, fmt.Errorf("visatimeline: user account age: %w", err)
	}

	return ts, nil
}

// FlagImplausibleSequence records an audit_logs entry when a member
// attempts to add a milestone that violates the canonical chronological
// order (§83 Privacy & Anti-Gaming: "Implausible milestone sequences flagged
// automatically and held for moderator review"). The milestone is rejected
// (not stored), and this audit row lets moderators review flagged attempts.
// Ref: japaconnect-engineering/sections/83-visa-timeline-tracker.md.
func (s *Store) FlagImplausibleSequence(ctx context.Context, userID, timelineID pgtype.UUID, milestoneType string, occurredAt pgtype.Timestamptz) error {
	metadata := fmt.Sprintf(`{"timeline_id":"%s","milestone_type":%q,"occurred_at":"%s"}`,
		timelineID.String(), milestoneType, occurredAt.Time.UTC().Format(time.RFC3339))
	targetType := "visa_timeline_milestone"
	if err := gen.New(s.pool.Writer).InsertVisaSequenceAudit(ctx, gen.InsertVisaSequenceAuditParams{
		ActorUserID: userID,
		ActionType:  "visa_timeline.implausible_sequence",
		TargetType:  &targetType,
		TargetID:    timelineID,
		Metadata:    json.RawMessage(metadata),
	}); err != nil {
		return fmt.Errorf("visatimeline: flag implausible sequence: %w", err)
	}

	return nil
}

// decodeMilestonesJSON parses the JSON array produced by the LATERAL
// json_agg in ListUserTimelines / AdminList into []Milestone. Returns an
// empty slice (not nil) when the JSON is "[]" or null so callers always
// get a non-nil slice.
func decodeMilestonesJSON(raw []byte) []Milestone {
	if len(raw) == 0 || string(raw) == "null" {
		return []Milestone{}
	}

	var raws []struct {
		ID string `json:"id"`

		TimelineID    string  `json:"timeline_id"`
		MilestoneType string  `json:"milestone_type"`
		OccurredAt    string  `json:"occurred_at"`
		Notes         *string `json:"notes"`
		CreatedAt     string  `json:"created_at"`
	}

	if err := json.Unmarshal(raw, &raws); err != nil {
		return []Milestone{}
	}

	out := make([]Milestone, 0, len(raws))

	for _, r := range raws {
		var m Milestone
		_ = m.ID.Scan(r.ID)
		_ = m.TimelineID.Scan(r.TimelineID)

		m.MilestoneType = r.MilestoneType
		if t, err := time.Parse(time.RFC3339Nano, r.OccurredAt); err == nil {
			m.OccurredAt = pgtype.Timestamptz{Time: t, Valid: true}
		}

		m.Notes = r.Notes
		if t, err := time.Parse(time.RFC3339Nano, r.CreatedAt); err == nil {
			m.CreatedAt = pgtype.Timestamptz{Time: t, Valid: true}
		}

		out = append(out, m)
	}

	return out
}

// CreateProcessingTimeInput holds the fields for inserting a processing-time
// stat row. It is used by the service layer after the request has been parsed.
type CreateProcessingTimeInput struct {
	OriginSpaceID      pgtype.UUID
	DestinationSpaceID pgtype.UUID
	VisaCategory       string
	Consulate          *string
	PeriodStart        pgtype.Timestamptz
	SampleCount        int32
	AvgDays            *float64
	MedianDays         *float64
	P10Days            *float64
	P90Days            *float64
}

// CreateProcessingTime inserts a new visa_processing_stats row.
func (s *Store) CreateProcessingTime(ctx context.Context, in CreateProcessingTimeInput) (ProcessingStat, error) {
	row, err := gen.New(s.pool.Writer).CreateVisaProcessingTime(ctx, gen.CreateVisaProcessingTimeParams{
		OriginSpaceID:      in.OriginSpaceID,
		DestinationSpaceID: in.DestinationSpaceID,
		VisaCategory:       in.VisaCategory,
		Consulate:          in.Consulate,
		PeriodStart:        timestamptzToDate(in.PeriodStart),
		SampleCount:        in.SampleCount,
		AvgDays:            floatToNumeric(in.AvgDays),
		MedianDays:         floatToNumeric(in.MedianDays),
		P10Days:            floatToNumeric(in.P10Days),
		P90Days:            floatToNumeric(in.P90Days),
	})
	if err != nil {
		return ProcessingStat{}, fmt.Errorf("visatimeline: create processing time: %w", err)
	}

	return processingStatFromGen(row.ID, row.OriginSpaceID, row.DestinationSpaceID,
		row.VisaCategory, row.Consulate, dateToTimestamptz(row.PeriodStart), row.SampleCount,
		row.AvgDays, row.MedianDays, row.P10Days, row.P90Days, row.RefreshedAt), nil
}

// UpdateProcessingTimeInput holds the mutable fields for a processing-time
// stat update. Only non-nil pointers are applied.
type UpdateProcessingTimeInput struct {
	OriginSpaceID      *pgtype.UUID
	DestinationSpaceID *pgtype.UUID
	VisaCategory       *string
	Consulate          *string
	PeriodStart        *pgtype.Timestamptz
	SampleCount        *int32
	AvgDays            *float64
	MedianDays         *float64
	P10Days            *float64
	P90Days            *float64
}

// UpdateProcessingTime updates a visa_processing_stats row within a platform.
func (s *Store) UpdateProcessingTime(ctx context.Context, id pgtype.UUID, in UpdateProcessingTimeInput) (ProcessingStat, error) {
	if in.OriginSpaceID == nil && in.DestinationSpaceID == nil && in.VisaCategory == nil &&
		in.Consulate == nil && in.PeriodStart == nil && in.SampleCount == nil &&
		in.AvgDays == nil && in.MedianDays == nil && in.P10Days == nil && in.P90Days == nil {
		return s.GetStatByID(ctx, id)
	}

	var origin, dest pgtype.UUID
	if in.OriginSpaceID != nil {
		origin = *in.OriginSpaceID
	}
	if in.DestinationSpaceID != nil {
		dest = *in.DestinationSpaceID
	}

	var period pgtype.Date
	if in.PeriodStart != nil {
		period = pgtype.Date{Time: in.PeriodStart.Time, Valid: true}
	}

	var sampleCount *int32
	if in.SampleCount != nil {
		sampleCount = in.SampleCount
	}

	row, err := gen.New(s.pool.Writer).UpdateVisaProcessingTime(ctx, gen.UpdateVisaProcessingTimeParams{
		OriginSpaceID:      origin,
		DestinationSpaceID: dest,
		VisaCategory:       in.VisaCategory,
		Consulate:          in.Consulate,
		PeriodStart:        period,
		SampleCount:        sampleCount,
		AvgDays:            floatToNumeric(in.AvgDays),
		MedianDays:         floatToNumeric(in.MedianDays),
		P10Days:            floatToNumeric(in.P10Days),
		P90Days:            floatToNumeric(in.P90Days),
		ID:                 id,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProcessingStat{}, pgx.ErrNoRows
		}

		return ProcessingStat{}, fmt.Errorf("visatimeline: update processing time: %w", err)
	}

	return processingStatFromGen(row.ID, row.OriginSpaceID, row.DestinationSpaceID,
		row.VisaCategory, row.Consulate, dateToTimestamptz(row.PeriodStart), row.SampleCount,
		row.AvgDays, row.MedianDays, row.P10Days, row.P90Days, row.RefreshedAt), nil
}

// GetStatByID returns a single visa_processing_stats row by id and platform.
func (s *Store) GetStatByID(ctx context.Context, id pgtype.UUID) (ProcessingStat, error) {
	row, err := gen.New(s.pool.Reader).GetVisaStatByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProcessingStat{}, pgx.ErrNoRows
		}

		return ProcessingStat{}, fmt.Errorf("visatimeline: get stat: %w", err)
	}

	return processingStatFromGen(row.ID, row.OriginSpaceID, row.DestinationSpaceID,
		row.VisaCategory, row.Consulate, dateToTimestamptz(row.PeriodStart), row.SampleCount,
		row.AvgDays, row.MedianDays, row.P10Days, row.P90Days, row.RefreshedAt), nil
}

// DeleteProcessingTime deletes a visa_processing_stats row within a platform.
func (s *Store) DeleteProcessingTime(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).DeleteVisaProcessingTime(ctx, id)
	if err != nil {
		return fmt.Errorf("visatimeline: delete processing time: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}
