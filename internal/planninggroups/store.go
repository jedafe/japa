// Package planninggroups implements the Japa Planning Groups feature
// (§82, ADR-090).
//
// A Planning Group is a temporary, destination-scoped cohort of users
// preparing to relocate to the same country/city around the same time
// window. Members share milestones, weekly check-ins, and departure
// countdowns. Groups auto-expire after the target departure window to
// keep the cohort focused and prevent stale groups from accumulating.
//
// Tables:
//   - planning_groups            — the group itself
//   - planning_group_members     — membership rows (group_id, user_id)
//   - planning_group_milestones  — per-user milestone tracking
//   - planning_group_checkins    — weekly progress check-ins
//
// Ref: japaconnect-engineering/sections/82-planning-groups.md
//
//	japaconnect-engineering/adr/ADR-090-planning-groups.md
package planninggroups

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"

	"github.com/jedafe/japa/internal/db"
)

// Store is the data-access layer for planning groups and their companion
// tables (members, milestones, check-ins). It uses direct pgx queries
// because these are new tables without sqlc-generated queries yet. No
// business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a planning-groups store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// PlanningGroup represents a single planning_groups row.
type PlanningGroup struct {
	ID                    pgtype.UUID
	Name                  string
	Description           *string
	DestinationSpaceID    pgtype.UUID
	VisaCategory          *string
	TargetDepartureWindow *string
	TargetDepartureAt     pgtype.Timestamptz
	MaxMembers            pgtype.Int4
	IsOpenJoin            bool
	OwnerID               pgtype.UUID
	ExpiresAt             pgtype.Timestamptz
	CreatedAt             pgtype.Timestamptz
	UpdatedAt             pgtype.Timestamptz
	DeletedAt             pgtype.Timestamptz
	MemberCount           int64
}

// PlanningGroupMember represents a single planning_group_members row.
type PlanningGroupMember struct {
	GroupID          pgtype.UUID
	UserID           pgtype.UUID
	DepartureDate    pgtype.Date
	JoinedAt         pgtype.Timestamptz
	Username         *string
	AvatarURL        *string
	Verified         bool
	VerificationType *string
}

// PlanningGroupMilestone represents a single planning_group_milestones row.
type PlanningGroupMilestone struct {
	ID          pgtype.UUID
	GroupID     pgtype.UUID
	UserID      pgtype.UUID
	Title       string
	Completed   bool
	CompletedAt pgtype.Timestamptz
	CreatedAt   pgtype.Timestamptz
}

// PlanningGroupCheckin represents a single planning_group_checkins row.
type PlanningGroupCheckin struct {
	ID               pgtype.UUID
	GroupID          pgtype.UUID
	UserID           pgtype.UUID
	Note             string
	CreatedAt        pgtype.Timestamptz
	Username         *string
	Verified         bool
	VerificationType *string
}

// planningGroupFromFields copies the shared 14-column group shape. sqlc
// emits distinct row types per query; the non-member-count prefix is
// identical across them, so callers set MemberCount separately.
func planningGroupFromFields(row gen.PlanningGroup) PlanningGroup {
	// target_departure_at is a DATE column; the original direct scan decoded
	// it into a timestamptz target at midnight — preserve that shape.
	departureAt := pgtype.Timestamptz{}
	if row.TargetDepartureAt.Valid {
		departureAt = pgtype.Timestamptz{Time: row.TargetDepartureAt.Time, Valid: true}
	}

	return PlanningGroup{
		ID: row.ID, Name: row.Name, Description: row.Description,
		DestinationSpaceID: row.DestinationSpaceID, VisaCategory: row.VisaCategory,
		TargetDepartureWindow: row.TargetDepartureWindow, TargetDepartureAt: departureAt,
		MaxMembers: pgtype.Int4{Int32: row.MaxMembers, Valid: true}, IsOpenJoin: row.IsOpenJoin, OwnerID: row.OwnerID,
		ExpiresAt: row.ExpiresAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		DeletedAt: row.DeletedAt,
	}
}

// CreateGroup inserts a new planning group and returns the created row.
func (s *Store) CreateGroup(ctx context.Context, group PlanningGroup) (PlanningGroup, error) {
	var g PlanningGroup
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		row, err := q.CreatePlanningGroup(ctx, gen.CreatePlanningGroupParams{
			Name:                  group.Name,
			Description:           group.Description,
			DestinationSpaceID:    group.DestinationSpaceID,
			VisaCategory:          group.VisaCategory,
			TargetDepartureWindow: group.TargetDepartureWindow,
			TargetDepartureAt:     pgtype.Date{Time: group.TargetDepartureAt.Time, Valid: group.TargetDepartureAt.Valid},
			MaxMembers:            group.MaxMembers.Int32,
			IsOpenJoin:            group.IsOpenJoin,
			OwnerID:               group.OwnerID,
			ExpiresAt:             group.ExpiresAt,
		})
		if err != nil {
			return fmt.Errorf("planninggroups: create group: %w", err)
		}

		// The owner is automatically a member of their own group — in the
		// same transaction, or a join failure would strand a memberless group.
		if err := q.JoinPlanningGroup(ctx, gen.JoinPlanningGroupParams{
			GroupID:       row.ID,
			UserID:        group.OwnerID,
			DepartureDate: pgtype.Date{},
		}); err != nil {
			return fmt.Errorf("planninggroups: create: auto-join owner: %w", err)
		}

		g = planningGroupFromFields(row)
		return nil
	})
	if err != nil {
		return PlanningGroup{}, err
	}

	return g, nil
}

// GetMemberCount returns the number of members in a group.
func (s *Store) GetMemberCount(ctx context.Context, groupID pgtype.UUID) (int64, error) {
	count, err := gen.New(s.pool.Reader).CountPlanningGroupMembers(ctx, groupID)
	if err != nil {
		return 0, fmt.Errorf("planninggroups: get member count: %w", err)
	}

	return count, nil
}

// IsMember returns true if the user is a member of the planning group.
func (s *Store) IsMember(ctx context.Context, groupID, userID pgtype.UUID) (bool, error) {
	exists, err := gen.New(s.pool.Reader).IsPlanningGroupMember(ctx, gen.IsPlanningGroupMemberParams{
		GroupID: groupID,
		UserID:  userID,
	})
	if err != nil {
		return false, fmt.Errorf("planninggroups: is member: %w", err)
	}

	return exists, nil
}

// GetGroup returns a single planning group by id (must not be soft-deleted).
// Includes a member_count subquery.
func (s *Store) GetGroup(ctx context.Context, id pgtype.UUID) (PlanningGroup, error) {
	return getGroupRowQ(ctx, gen.New(s.pool.Reader), id)
}

// getGroupRowQ loads the group through any querier so the update path can
// reload inside the write transaction — a post-commit reload can error
// after the write committed, reporting failure for a write that succeeded.
func getGroupRowQ(ctx context.Context, q *gen.Queries, id pgtype.UUID) (PlanningGroup, error) {
	row, err := q.GetPlanningGroup(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PlanningGroup{}, pgx.ErrNoRows
		}

		return PlanningGroup{}, fmt.Errorf("planninggroups: get group: %w", err)
	}
	g := planningGroupFromFields(gen.PlanningGroup{
		ID: row.ID, Name: row.Name, Description: row.Description,
		DestinationSpaceID: row.DestinationSpaceID, VisaCategory: row.VisaCategory,
		TargetDepartureWindow: row.TargetDepartureWindow, TargetDepartureAt: row.TargetDepartureAt,
		MaxMembers: row.MaxMembers, IsOpenJoin: row.IsOpenJoin, OwnerID: row.OwnerID,
		ExpiresAt: row.ExpiresAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		DeletedAt: row.DeletedAt,
	})
	g.MemberCount = row.MemberCount

	return g, nil
}

// ListGroupsFilter holds the filter parameters for listing planning groups.
type ListGroupsFilter struct {
	DestinationSpaceID pgtype.UUID // optional
	VisaCategory       string      // optional
	Limit              int32
	Offset             int32
}

// ListGroups returns a paginated list of non-deleted planning groups,
// optionally filtered by destination space and visa category.
func (s *Store) ListGroups(ctx context.Context, f ListGroupsFilter) ([]PlanningGroup, int64, error) {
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

	rows, err := gen.New(s.pool.Reader).ListPlanningGroups(ctx, gen.ListPlanningGroupsParams{
		DestinationSpaceID: f.DestinationSpaceID,
		VisaCategory:       f.VisaCategory,
		LimitRows:          limit,
		OffsetRows:         offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("planninggroups: list groups: %w", err)
	}

	out := make([]PlanningGroup, 0, len(rows))
	for _, row := range rows {
		g := planningGroupFromFields(gen.PlanningGroup{
			ID: row.ID, Name: row.Name, Description: row.Description,
			DestinationSpaceID: row.DestinationSpaceID, VisaCategory: row.VisaCategory,
			TargetDepartureWindow: row.TargetDepartureWindow, TargetDepartureAt: row.TargetDepartureAt,
			MaxMembers: row.MaxMembers, IsOpenJoin: row.IsOpenJoin, OwnerID: row.OwnerID,
			ExpiresAt: row.ExpiresAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
			DeletedAt: row.DeletedAt,
		})
		g.MemberCount = row.MemberCount

		out = append(out, g)
	}

	total, err := gen.New(s.pool.Reader).CountPlanningGroups(ctx, gen.CountPlanningGroupsParams{
		DestinationSpaceID: f.DestinationSpaceID,
		VisaCategory:       f.VisaCategory,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("planninggroups: count groups: %w", err)
	}

	return out, total, nil
}

// StoreUpdateInput holds the mutable fields for updating a planning group.
// Only non-nil fields are updated. This is the store-level input using
// pgtype values; the service exposes a JSON-friendly UpdateGroupInput.
type StoreUpdateInput struct {
	Name                  *string
	Description           *string
	DestinationSpaceID    *pgtype.UUID
	VisaCategory          *string
	TargetDepartureWindow *string
	TargetDepartureAt     *pgtype.Timestamptz
	MaxMembers            *int32
	IsOpenJoin            *bool
	ExpiresAt             *pgtype.Timestamptz
}

// UpdateGroup updates the mutable fields on a planning group. Only the
// provided (non-nil) fields are written.
func (s *Store) UpdateGroup(ctx context.Context, id pgtype.UUID, input StoreUpdateInput) (PlanningGroup, error) {
	var destSpaceID pgtype.UUID
	if input.DestinationSpaceID != nil {
		destSpaceID = *input.DestinationSpaceID
	}

	var departureAt pgtype.Date
	if input.TargetDepartureAt != nil {
		departureAt = pgtype.Date{Time: input.TargetDepartureAt.Time, Valid: true}
	}

	var expiresAt pgtype.Timestamptz
	if input.ExpiresAt != nil {
		expiresAt = *input.ExpiresAt
	}

	var g PlanningGroup
	err := db.WithTx(ctx, s.pool.Writer, func(q *gen.Queries) error {
		res, err := q.UpdatePlanningGroup(ctx, gen.UpdatePlanningGroupParams{
			Name:                  input.Name,
			Description:           input.Description,
			DestinationSpaceID:    destSpaceID,
			VisaCategory:          input.VisaCategory,
			TargetDepartureWindow: input.TargetDepartureWindow,
			TargetDepartureAt:     departureAt,
			MaxMembers:            input.MaxMembers,
			IsOpenJoin:            input.IsOpenJoin,
			ExpiresAt:             expiresAt,
			ID:                    id,
		})
		if err != nil {
			return fmt.Errorf("planninggroups: update group: %w", err)
		}

		if res == 0 {
			return pgx.ErrNoRows
		}

		g, err = getGroupRowQ(ctx, q, id)
		return err
	})
	if err != nil {
		return PlanningGroup{}, err
	}

	return g, nil
}

// DeleteGroup soft-deletes a planning group by setting deleted_at.
func (s *Store) DeleteGroup(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).SoftDeletePlanningGroup(ctx, id)
	if err != nil {
		return fmt.Errorf("planninggroups: delete group: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// JoinGroup inserts a membership row for the given user in the given group.
// departureDate is optional (may be NULL).
func (s *Store) JoinGroup(ctx context.Context, groupID, userID pgtype.UUID, departureDate pgtype.Date) error {
	err := gen.New(s.pool.Writer).JoinPlanningGroup(ctx, gen.JoinPlanningGroupParams{
		GroupID:       groupID,
		UserID:        userID,
		DepartureDate: departureDate,
	})
	if err != nil {
		return fmt.Errorf("planninggroups: join group: %w", err)
	}

	return nil
}

// LeaveGroup removes a membership row for the given user.
func (s *Store) LeaveGroup(ctx context.Context, groupID, userID pgtype.UUID) error {
	cmd, err := gen.New(s.pool.Writer).LeavePlanningGroup(ctx, gen.LeavePlanningGroupParams{
		GroupID: groupID,
		UserID:  userID,
	})
	if err != nil {
		return fmt.Errorf("planninggroups: leave group: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// GetMembers returns all members of a planning group, joining users for
// display name and avatar.
func (s *Store) GetMembers(ctx context.Context, groupID pgtype.UUID) ([]PlanningGroupMember, error) {
	rows, err := gen.New(s.pool.Reader).ListPlanningGroupMembers(ctx, groupID)
	if err != nil {
		return nil, fmt.Errorf("planninggroups: get members: %w", err)
	}

	out := make([]PlanningGroupMember, 0, len(rows))
	for _, row := range rows {
		verified := false
		if row.Verified != nil {
			verified = *row.Verified
		}

		out = append(out, PlanningGroupMember{
			GroupID: row.GroupID, UserID: row.UserID, DepartureDate: row.DepartureDate,
			JoinedAt: row.JoinedAt, Username: row.Username, AvatarURL: row.AvatarUrl,
			Verified: verified, VerificationType: row.VerificationType,
		})
	}

	return out, nil
}

// CreateMilestone inserts a new milestone for a user in a group.
func (s *Store) CreateMilestone(ctx context.Context, groupID, userID pgtype.UUID, title string) (PlanningGroupMilestone, error) {
	row, err := gen.New(s.pool.Writer).CreatePlanningGroupMilestone(ctx, gen.CreatePlanningGroupMilestoneParams{
		GroupID: groupID,
		UserID:  userID,
		Title:   title,
	})
	if err != nil {
		return PlanningGroupMilestone{}, fmt.Errorf("planninggroups: create milestone: %w", err)
	}
	m := PlanningGroupMilestone{
		ID: row.ID, GroupID: row.GroupID, UserID: row.UserID, Title: row.Title,
		Completed: row.Completed, CompletedAt: row.CompletedAt, CreatedAt: row.CreatedAt,
	}

	return m, nil
}

// ListMilestones returns all milestones for a user in a group.
func (s *Store) ListMilestones(ctx context.Context, groupID, userID pgtype.UUID) ([]PlanningGroupMilestone, error) {
	rows, err := gen.New(s.pool.Reader).ListPlanningGroupMilestones(ctx, gen.ListPlanningGroupMilestonesParams{
		GroupID: groupID,
		UserID:  userID,
	})
	if err != nil {
		return nil, fmt.Errorf("planninggroups: list milestones: %w", err)
	}

	out := make([]PlanningGroupMilestone, 0, len(rows))
	for _, row := range rows {
		out = append(out, PlanningGroupMilestone{
			ID: row.ID, GroupID: row.GroupID, UserID: row.UserID, Title: row.Title,
			Completed: row.Completed, CompletedAt: row.CompletedAt, CreatedAt: row.CreatedAt,
		})
	}

	return out, nil
}

// UpdateMilestone updates the completed state of a milestone. When marking
// completed, completed_at is stamped; when un-completing, it is cleared.
// The milestone must belong to the given group and user (ownership check).
func (s *Store) UpdateMilestone(ctx context.Context, milestoneID, groupID, userID pgtype.UUID, completed bool) error {
	params := gen.CompletePlanningGroupMilestoneParams{
		ID:      milestoneID,
		GroupID: groupID,
		UserID:  userID,
	}

	var cmd int64
	var err error
	if completed {
		cmd, err = gen.New(s.pool.Writer).CompletePlanningGroupMilestone(ctx, params)
	} else {
		cmd, err = gen.New(s.pool.Writer).UncompletePlanningGroupMilestone(ctx, gen.UncompletePlanningGroupMilestoneParams(params))
	}
	if err != nil {
		return fmt.Errorf("planninggroups: update milestone: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// CountIncompleteMilestones returns the number of milestones for the given
// user in the given group that are not yet completed. Used by the service
// to detect "all milestones complete" after a milestone update (§82
// Integration with §89 Achievement Feed).
func (s *Store) CountIncompleteMilestones(ctx context.Context, groupID, userID pgtype.UUID) (int64, error) {
	count, err := gen.New(s.pool.Reader).CountIncompletePlanningMilestones(ctx, gen.CountIncompletePlanningMilestonesParams{
		GroupID: groupID,
		UserID:  userID,
	})
	if err != nil {
		return 0, fmt.Errorf("planninggroups: count incomplete milestones: %w", err)
	}

	return count, nil
}

// derefStr reads a nullable note column — the original scanned into a
// plain string (NULL would have errored; notes are always written).
func derefStr(v *string) string {
	if v == nil {
		return ""
	}

	return *v
}

// ErrAlreadyCheckedIn is returned when a user submits a second check-in in
// the same week. The weekly unique index idx_planning_group_checkins_weekly
// enforces one check-in per user per group per week (§82).
var ErrAlreadyCheckedIn = errors.New("already checked in this week")

// CreateCheckin inserts a new weekly check-in for a user in a group.
// Returns ErrAlreadyCheckedIn if the user has already checked in this week
// (unique violation on idx_planning_group_checkins_weekly).
func (s *Store) CreateCheckin(ctx context.Context, groupID, userID pgtype.UUID, note string) (PlanningGroupCheckin, error) {
	row, err := gen.New(s.pool.Writer).CreatePlanningGroupCheckin(ctx, gen.CreatePlanningGroupCheckinParams{
		GroupID: groupID,
		UserID:  userID,
		Note:    &note,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return PlanningGroupCheckin{}, ErrAlreadyCheckedIn
		}

		return PlanningGroupCheckin{}, fmt.Errorf("planninggroups: create checkin: %w", err)
	}
	c := PlanningGroupCheckin{
		ID: row.ID, GroupID: row.GroupID, UserID: row.UserID, Note: derefStr(row.Note), CreatedAt: row.CreatedAt,
	}

	return c, nil
}

// ListCheckins returns this week's check-ins for a group, joining users for
// display name. "This week" is the trailing 7 days from now.
func (s *Store) ListCheckins(ctx context.Context, groupID pgtype.UUID) ([]PlanningGroupCheckin, error) {
	rows, err := gen.New(s.pool.Reader).ListPlanningGroupCheckins(ctx, groupID)
	if err != nil {
		return nil, fmt.Errorf("planninggroups: list checkins: %w", err)
	}

	out := make([]PlanningGroupCheckin, 0, len(rows))
	for _, row := range rows {
		verified := false
		if row.Verified != nil {
			verified = *row.Verified
		}

		out = append(out, PlanningGroupCheckin{
			ID: row.ID, GroupID: row.GroupID, UserID: row.UserID, Note: derefStr(row.Note),
			CreatedAt: row.CreatedAt, Username: row.Username, Verified: verified,
			VerificationType: row.VerificationType,
		})
	}

	return out, nil
}

// ExtendExpiry updates the expires_at timestamp on a planning group. Used by
// admins to keep a group alive past its original auto-expiry.
func (s *Store) ExtendExpiry(ctx context.Context, id pgtype.UUID, newExpiry pgtype.Timestamptz) error {
	cmd, err := gen.New(s.pool.Writer).ExtendPlanningGroupExpiry(ctx, gen.ExtendPlanningGroupExpiryParams{
		ExpiresAt: newExpiry,
		ID:        id,
	})
	if err != nil {
		return fmt.Errorf("planninggroups: extend expiry: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// AdminListGroupsFilter holds the filter parameters for the admin list.
type AdminListGroupsFilter struct {
	DestinationSpaceID pgtype.UUID // optional
	Search             string      // optional — case-insensitive ILIKE on name
	Limit              int32
	Offset             int32
}

// AdminListGroups returns a paginated list of all planning groups for the
// admin review queue (including soft-deleted ones), with member_count.
// Supports optional destination filter and name search.
func (s *Store) AdminListGroups(ctx context.Context, f AdminListGroupsFilter) ([]PlanningGroup, int64, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 25
	}

	if limit > 100 {
		limit = 100
	}

	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	rows, err := gen.New(s.pool.Reader).AdminListPlanningGroups(ctx, gen.AdminListPlanningGroupsParams{
		DestinationSpaceID: f.DestinationSpaceID,
		Search:             f.Search,
		LimitRows:          limit,
		OffsetRows:         offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("planninggroups: admin list groups: %w", err)
	}

	out := make([]PlanningGroup, 0, len(rows))
	for _, row := range rows {
		g := planningGroupFromFields(gen.PlanningGroup{
			ID: row.ID, Name: row.Name, Description: row.Description,
			DestinationSpaceID: row.DestinationSpaceID, VisaCategory: row.VisaCategory,
			TargetDepartureWindow: row.TargetDepartureWindow, TargetDepartureAt: row.TargetDepartureAt,
			MaxMembers: row.MaxMembers, IsOpenJoin: row.IsOpenJoin, OwnerID: row.OwnerID,
			ExpiresAt: row.ExpiresAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
			DeletedAt: row.DeletedAt,
		})
		g.MemberCount = row.MemberCount

		out = append(out, g)
	}

	total, err := gen.New(s.pool.Reader).AdminCountPlanningGroups(ctx, gen.AdminCountPlanningGroupsParams{
		DestinationSpaceID: f.DestinationSpaceID,
		Search:             f.Search,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("planninggroups: admin count groups: %w", err)
	}

	return out, total, nil
}

// ExpireGroups soft-deletes planning groups whose expires_at has passed.
// Returns the number of groups expired. Called nightly by the
// planning_group:expire Asynq task (§82, ADR-090).
func (s *Store) ExpireGroups(ctx context.Context) (int64, error) {
	cmd, err := gen.New(s.pool.Writer).ExpirePlanningGroups(ctx)
	if err != nil {
		return 0, fmt.Errorf("planninggroups: expire groups: %w", err)
	}

	return cmd, nil
}

// MemberWithoutCheckin — ExpiringGroupOwner is used by SendCheckinReminders to identify members
// who haven't checked in this week.
type MemberWithoutCheckin struct {
	GroupID pgtype.UUID
	UserID  pgtype.UUID
}

// MembersWithoutWeeklyCheckin returns group members who haven't submitted
// a check-in in the current week. Used by the planning_group:checkin_reminder
// Asynq task (§82, ADR-090) to send weekly reminders.
func (s *Store) MembersWithoutWeeklyCheckin(ctx context.Context) ([]MemberWithoutCheckin, error) {
	rows, err := gen.New(s.pool.Reader).ListPlanningMembersWithoutWeeklyCheckin(ctx)
	if err != nil {
		return nil, fmt.Errorf("planninggroups: members without checkin: %w", err)
	}

	out := make([]MemberWithoutCheckin, 0, len(rows))
	for _, row := range rows {
		out = append(out, MemberWithoutCheckin{GroupID: row.GroupID, UserID: row.UserID})
	}

	return out, nil
}

// InviteMember inserts a membership row for an invited user. Used by the
// POST /planning-groups/:id/invite endpoint (owner only, §82).
func (s *Store) InviteMember(ctx context.Context, groupID, userID pgtype.UUID) error {
	err := gen.New(s.pool.Writer).InvitePlanningGroupMember(ctx, gen.InvitePlanningGroupMemberParams{
		GroupID: groupID,
		UserID:  userID,
	})
	if err != nil {
		return fmt.Errorf("planninggroups: invite member: %w", err)
	}

	return nil
}
