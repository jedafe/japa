package rbac

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Store provides CRUD operations for RBAC entities.
// After any mutation that affects permission resolution, the Store calls
// InvalidateUserCache on affected users so the L1/L2 caches stay consistent.
type Store struct {
	read  *gen.Queries
	write *gen.Queries
	db    *db.DB
	rbac  *RBAC // nil-safe: if nil, cache invalidation is skipped
}

// NewStore creates a Store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{
		read:  gen.New(database.Reader),
		write: gen.New(database.Writer),
		db:    database,
	}
}

// SetRBAC wires the RBAC resolver into the store so mutation methods can
// trigger cache invalidation. Must be called before any mutation methods
// are invoked.
func (s *Store) SetRBAC(resolver *RBAC) {
	s.rbac = resolver
}

// invalidateUserCache is a nil-safe helper that triggers L1+L2 cache
// eviction for a single user. Failures are logged, never propagated.
func (s *Store) invalidateUserCache(ctx context.Context, userID pgtype.UUID) {
	if s.rbac == nil {
		return
	}

	s.rbac.InvalidateUserCache(ctx, userID)
}

// InvalidateUserPermCache is the public Rule-6 seam for callers that
// mutate user_group_memberships outside this Store's methods (e.g.
// inside a domain transaction) — same nil-safe L1+L2 eviction.
func (s *Store) InvalidateUserPermCache(ctx context.Context, userID pgtype.UUID) {
	s.invalidateUserCache(ctx, userID)
}

// invalidateGroupCache evicts cache for every member of a group.
// Called when a role is assigned/revoked from a group (affects all members).
func (s *Store) invalidateGroupCache(ctx context.Context, groupID pgtype.UUID) {
	if s.rbac == nil {
		return
	}

	rows, err := s.read.ListGroupMembersByGroupID(ctx, groupID)
	if err != nil {
		slog.Warn("rbac: failed to list group members for cache invalidation", "group_id", groupID, "error", err)
		return
	}

	for _, userID := range rows {
		s.invalidateUserCache(ctx, userID)
	}
}

// CreateGroup creates a new user group. System groups cannot be created
// via this method - they are seeded at install time only.
func (s *Store) CreateGroup(ctx context.Context, name, slug, description string) (pgtype.UUID, error) {
	if IsSystemGroup(slug) {
		return pgtype.UUID{}, fmt.Errorf("cannot create system group %s via API", slug)
	}

	var descPtr *string
	if description != "" {
		descPtr = &description
	}

	// Group insert + §06 field-permission matrix seed must be atomic — a
	// group without its matrix rows drifts fail-closed out of the "every
	// non-guest user group" invariant.
	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return pgtype.UUID{}, err
	}
	defer tx.Rollback(ctx)

	q := gen.New(tx)

	id, err := q.CreateUserGroup(ctx, gen.CreateUserGroupParams{
		Name:        name,
		Slug:        slug,
		Description: descPtr,
	})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("creating group: %w", err)
	}

	if err := q.SeedFieldPermissionsForGroup(ctx, id); err != nil {
		return pgtype.UUID{}, fmt.Errorf("seeding field permissions for group: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// CreateGroupWithRole creates a user group, its backing role, the role's
// permission set, and the group→role assignment in a single transaction.
// A failure at any step rolls the whole create back — the previous
// sequential version could leave an orphaned group or role behind.
func (s *Store) CreateGroupWithRole(ctx context.Context, name, slug, description string, permKeys []string) (pgtype.UUID, error) {
	if IsSystemGroup(slug) {
		return pgtype.UUID{}, fmt.Errorf("cannot create system group %s via API", slug)
	}

	if err := s.validatePermissionKeys(ctx, permKeys); err != nil {
		return pgtype.UUID{}, err
	}

	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return pgtype.UUID{}, err
	}
	defer tx.Rollback(ctx)

	q := gen.New(tx)

	var descPtr *string
	if description != "" {
		descPtr = &description
	}

	groupID, err := q.CreateUserGroup(ctx, gen.CreateUserGroupParams{
		Name:        name,
		Slug:        slug,
		Description: descPtr,
	})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("creating group: %w", err)
	}

	if len(permKeys) > 0 {
		roleName := groupBackingRoleName(name)
		roleID, err := q.CreateUserRole(ctx, gen.CreateUserRoleParams{
			Name: roleName,
			Slug: slugify(roleName),
		})
		if err != nil {
			return pgtype.UUID{}, fmt.Errorf("creating role for group: %w", err)
		}

		for _, key := range permKeys {
			if err := q.InsertRolePermissionByKey(ctx, gen.InsertRolePermissionByKeyParams{
				RoleID:  roleID,
				PermKey: key,
			}); err != nil {
				return pgtype.UUID{}, fmt.Errorf("setting role permissions: %w", err)
			}
		}

		if err := q.AssignRoleToGroup(ctx, gen.AssignRoleToGroupParams{
			GroupID: groupID,
			RoleID:  roleID,
		}); err != nil {
			return pgtype.UUID{}, fmt.Errorf("assigning role to group: %w", err)
		}
	}

	// §06 runtime twin: seed the new group's full field-permission matrix
	// in the same transaction (assigned-group fields can_view+can_edit,
	// all other non-system fields view-only).
	if err := q.SeedFieldPermissionsForGroup(ctx, groupID); err != nil {
		return pgtype.UUID{}, fmt.Errorf("seeding field permissions for group: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return pgtype.UUID{}, err
	}

	return groupID, nil
}

// DeleteGroupByID deletes a user group by its UUID. System groups cannot be
// deleted (the sqlc query enforces is_system = false). The filter
// prevents cross-platform deletion. After deletion, it invalidates the
// permission cache for all former members (Rule 6).
func (s *Store) DeleteGroupByID(ctx context.Context, groupID pgtype.UUID) error {
	// Collect member IDs before deletion so we can invalidate their caches
	// after the group is removed.
	memberIDs, err := s.read.ListGroupMembersByGroupID(ctx, groupID)
	if err != nil {
		slog.Warn("rbac: failed to list group members for cache invalidation", "group_id", groupID, "error", err)

		memberIDs = nil // proceed — don't block the mutation
	}

	if err := s.write.DeleteUserGroupByID(ctx,
		groupID,
	); err != nil {
		return fmt.Errorf("deleting group by ID: %w", err)
	}

	// §102/000824: members who lost mentorship.become_mentor with the group
	// get their shadow listing retired — same sweep as single-member removal.
	for _, userID := range memberIDs {
		if err := s.write.RetireMentorWithoutBecomeMentorPerm(ctx, userID); err != nil {
			slog.Warn("rbac: mentor retire sweep failed after group delete", "user_id", userID, "error", err)
		}
	}

	// Invalidate cache for all former members (Rule 6).
	for _, userID := range memberIDs {
		s.invalidateUserCache(ctx, userID)
	}

	return nil
}

// AddUserToGroup adds a user to a group and invalidates the user's cache.
func (s *Store) AddUserToGroup(ctx context.Context, userID, groupID pgtype.UUID) error {
	if err := s.write.AddUserToGroup(ctx, gen.AddUserToGroupParams{
		UserID:  userID,
		GroupID: groupID,
	}); err != nil {
		return fmt.Errorf("adding user to group: %w", err)
	}

	s.invalidateUserCache(ctx, userID)

	return nil
}

// RemoveUserFromGroup removes a user from a group and invalidates the user's cache.
func (s *Store) RemoveUserFromGroup(ctx context.Context, userID, groupID pgtype.UUID) error {
	if err := s.write.RemoveUserFromGroup(ctx, gen.RemoveUserFromGroupParams{
		UserID:  userID,
		GroupID: groupID,
	}); err != nil {
		return fmt.Errorf("removing user from group: %w", err)
	}

	// §03 alias amendment: if the removed group was the user's public role,
	// clear the dangling pointer so public surfaces stop showing it.
	if err := s.write.ClearPublicGroupRole(ctx, gen.ClearPublicGroupRoleParams{
		UserID:  userID,
		GroupID: groupID,
	}); err != nil {
		return fmt.Errorf("clearing public role: %w", err)
	}

	// §102/000824: if this removal stripped mentorship.become_mentor, retire
	// the mentor profile + shadow listing — a published shadow whose mentor
	// can no longer respond must not keep minting bookings. No-op when the
	// node survives on another group.
	if err := s.write.RetireMentorWithoutBecomeMentorPerm(ctx, userID); err != nil {
		return fmt.Errorf("retiring mentor shadow after group removal: %w", err)
	}

	s.invalidateUserCache(ctx, userID)

	return nil
}

// ErrUnknownPermissionKey is returned when a grant references a permission
// key that is not registered in the permissions table. Grants must fail
// loudly — the INSERT...SELECT used for role_permissions silently no-ops on
// unknown keys, which let typo'd permissions appear to save successfully.
var ErrUnknownPermissionKey = errors.New("unknown permission key")

// UnknownPermissionError carries the rejected keys so handlers can report
// exactly which permission keys failed validation.
type UnknownPermissionError struct {
	Keys []string
}

func (e *UnknownPermissionError) Error() string {
	return fmt.Sprintf("unknown permission keys: %s", strings.Join(e.Keys, ", "))
}

func (e *UnknownPermissionError) Unwrap() error { return ErrUnknownPermissionKey }

// validatePermissionKeys rejects keys that are not registered in the
// permissions table. An empty input is a no-op.
func (s *Store) validatePermissionKeys(ctx context.Context, permKeys []string) error {
	if len(permKeys) == 0 {
		return nil
	}

	rows, err := s.read.ListAllPermissions(ctx)
	if err != nil {
		return fmt.Errorf("loading permission catalog: %w", err)
	}

	known := make(map[string]struct{}, len(rows))
	for _, r := range rows {
		known[r.Key] = struct{}{}
	}

	var unknown []string
	seen := make(map[string]struct{}, len(permKeys))
	for _, key := range permKeys {
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		if _, ok := known[key]; !ok {
			unknown = append(unknown, key)
		}
	}

	if len(unknown) > 0 {
		return &UnknownPermissionError{Keys: unknown}
	}

	return nil
}

// AssignPermissionToRole grants a permission to a role and invalidates cache
// for every user in groups that hold this role.
func (s *Store) AssignPermissionToRole(ctx context.Context, roleID pgtype.UUID, permKey string) error {
	if err := s.validatePermissionKeys(ctx, []string{permKey}); err != nil {
		return err
	}

	s.auditWildcardGrant(ctx, roleID, permKey)

	if err := s.write.AssignPermissionToRole(ctx, gen.AssignPermissionToRoleParams{
		RoleID:  roleID,
		PermKey: permKey,
	}); err != nil {
		return fmt.Errorf("assigning permission %s to role: %w", permKey, err)
	}

	// Find all groups that hold this role and invalidate their members' caches.
	groupIDs, err := s.read.ListGroupsByRoleID(ctx, roleID)
	if err != nil {
		slog.Warn("rbac: failed to list groups for role cache invalidation", "role_id", roleID, "error", err)
		return nil // mutation succeeded — don't fail on cache invalidation
	}

	for _, groupID := range groupIDs {
		s.invalidateGroupCache(ctx, groupID)
	}

	return nil
}

// AssignRoleToGroup grants a role to a group and invalidates cache for every
// member of that group (their permissions just changed).
func (s *Store) AssignRoleToGroup(ctx context.Context, groupID, roleID pgtype.UUID) error {
	if err := s.write.AssignRoleToGroup(ctx, gen.AssignRoleToGroupParams{
		GroupID: groupID,
		RoleID:  roleID,
	}); err != nil {
		return fmt.Errorf("assigning role to group: %w", err)
	}

	s.invalidateGroupCache(ctx, groupID)

	return nil
}

// ---------------------------------------------------------------------------
// List / query methods for admin RBAC management
// ---------------------------------------------------------------------------

// ListGroups returns all user groups for a platform, ordered by name.
// Uses three batch queries (groups, member counts, permissions) instead of
// per-group N+1 lookups.
func (s *Store) ListGroups(ctx context.Context) ([]Group, error) {
	rows, err := s.read.ListUserGroups(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing groups: %w", err)
	}

	// Batch query 1: member counts for all groups in this platform.
	memberCountRows, err := s.read.CountGroupMembers(ctx)
	if err != nil {
		slog.Warn("rbac: failed to batch count group members", "error", err)

		memberCountRows = nil
	}

	memberCounts := make(map[pgtype.UUID]int32, len(memberCountRows))
	for _, r := range memberCountRows {
		memberCounts[r.GroupID] = r.MemberCount
	}

	// Batch query 2: all permissions for all groups in this platform.
	permRows, err := s.read.ListGroupPermissions(ctx)
	if err != nil {
		slog.Warn("rbac: failed to batch list group permissions", "error", err)

		permRows = nil
	}

	groupPerms := make(map[pgtype.UUID]map[string]struct{})
	for _, r := range permRows {
		if groupPerms[r.GroupID] == nil {
			groupPerms[r.GroupID] = make(map[string]struct{})
		}

		groupPerms[r.GroupID][r.Key] = struct{}{}
	}

	groups := make([]Group, 0, len(rows))

	for _, r := range rows {
		g := Group{
			ID: r.ID,

			Name:        r.Name,
			Slug:        r.Slug,
			IsSystem:    r.IsSystem,
			MemberCount: memberCounts[r.ID],
		}
		if r.Description != nil {
			g.Description = *r.Description
		}

		if perms, ok := groupPerms[r.ID]; ok {
			g.Permissions = make([]string, 0, len(perms))
			for k := range perms {
				g.Permissions = append(g.Permissions, k)
			}
		}

		groups = append(groups, g)
	}

	return groups, nil
}

// groupSortKeys is the whitelist of ListUserGroupsPaged sort columns.
var groupSortKeys = map[string]bool{"name": true, "member_count": true}

// ListGroupsPaged returns a searched/sorted/paginated list of groups for
// the admin groups table, plus the total match count for pagination.
// Permission sets are batch-loaded the same way as ListGroups.
func (s *Store) ListGroupsPaged(ctx context.Context, search, sortKey, sortDir string, limit, offset int32) ([]Group, int32, error) {
	if !groupSortKeys[sortKey] {
		sortKey = "name"
	}

	if sortDir != "desc" {
		sortDir = "asc"
	}

	rows, err := s.read.ListUserGroupsPaged(ctx, gen.ListUserGroupsPagedParams{
		Search:     search,
		SortKey:    sortKey,
		SortDir:    sortDir,
		PageLimit:  limit,
		PageOffset: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("listing groups paged: %w", err)
	}

	total, err := s.read.CountUserGroups(ctx,
		search,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("counting groups: %w", err)
	}

	// Batch-load permissions for the page's groups only (same enrichment
	// as ListGroups — the query returns every group's permission rows and
	// we filter to the page's IDs).
	permRows, err := s.read.ListGroupPermissions(ctx)
	if err != nil {
		slog.Warn("rbac: failed to batch list group permissions", "error", err)

		permRows = nil
	}

	groupPerms := make(map[pgtype.UUID]map[string]struct{})
	for _, r := range permRows {
		if groupPerms[r.GroupID] == nil {
			groupPerms[r.GroupID] = make(map[string]struct{})
		}

		groupPerms[r.GroupID][r.Key] = struct{}{}
	}

	groups := make([]Group, 0, len(rows))

	for _, r := range rows {
		g := Group{
			ID: r.ID,

			Name:        r.Name,
			Slug:        r.Slug,
			IsSystem:    r.IsSystem,
			MemberCount: r.MemberCount,
		}
		if r.Description != nil {
			g.Description = *r.Description
		}

		if perms, ok := groupPerms[r.ID]; ok {
			g.Permissions = make([]string, 0, len(perms))
			for k := range perms {
				g.Permissions = append(g.Permissions, k)
			}
		}

		groups = append(groups, g)
	}

	return groups, total, nil
}

// GroupMember represents a user within a group.
type GroupMember struct {
	ID          pgtype.UUID `json:"id"`
	Username    string      `json:"username"`
	DisplayName string      `json:"display_name"`
}

// ListGroupMembers returns all members of a group.
func (s *Store) ListGroupMembers(ctx context.Context, groupID pgtype.UUID) ([]GroupMember, error) {
	rows, err := s.read.ListGroupMembersWithUser(ctx,
		groupID,
	)
	if err != nil {
		return nil, fmt.Errorf("listing group members: %w", err)
	}

	members := make([]GroupMember, 0, len(rows))

	for _, r := range rows {
		members = append(members, GroupMember{
			ID:          r.ID,
			Username:    r.Username,
			DisplayName: r.DisplayName,
		})
	}

	return members, nil
}

// ListGroupMembersPaged returns a searched/paginated member list plus the
// total match count. Use this for any surface that can hit the members
// system group (every registered user is a member — the unbounded variant
// would return the whole user table).
func (s *Store) ListGroupMembersPaged(ctx context.Context, groupID pgtype.UUID, search string, limit, offset int32) ([]GroupMember, int32, error) {
	rows, err := s.read.ListGroupMembersPaged(ctx, gen.ListGroupMembersPagedParams{
		GroupID:    groupID,
		Search:     search,
		PageLimit:  limit,
		PageOffset: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("listing group members paged: %w", err)
	}

	total, err := s.read.CountGroupMembersFiltered(ctx, gen.CountGroupMembersFilteredParams{
		GroupID: groupID,
		Search:  search,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("counting group members: %w", err)
	}

	members := make([]GroupMember, 0, len(rows))
	for _, r := range rows {
		members = append(members, GroupMember{
			ID:          r.ID,
			Username:    r.Username,
			DisplayName: r.DisplayName,
		})
	}

	return members, total, nil
}

// ListPermissions returns all registered permission nodes.
func (s *Store) ListPermissions(ctx context.Context) ([]Permission, error) {
	rows, err := s.read.ListAllPermissions(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing permissions: %w", err)
	}

	perms := make([]Permission, 0, len(rows))

	for _, r := range rows {
		desc := ""
		if r.Description != nil {
			desc = *r.Description
		}

		perms = append(perms, Permission{
			Key:         r.Key,
			Description: desc,
		})
	}

	return perms, nil
}

// Role represents a user role.
type Role struct {
	ID          pgtype.UUID `json:"id"`
	Name        string      `json:"name"`
	Slug        string      `json:"slug"`
	Permissions []string    `json:"permissions"`
	UserCount   int32       `json:"user_count"`
	// GroupCount is how many user groups the role is attached to — the
	// blast radius of a delete (members of all of them lose the grants).
	GroupCount int32 `json:"group_count"`
	// IsSystem marks the seeded roles backing the is_system/tier groups —
	// DeleteRole refuses them (ErrSystemRole), so the admin UI hides the
	// delete affordance instead of surfacing a guaranteed 409.
	IsSystem bool `json:"is_system"`
}

// roleSortKeys is the whitelist of ListRolesPaginated sort columns.
var roleSortKeys = map[string]bool{"name": true, "user_count": true}

// ListRolesPaginated returns a paginated list of roles with optional search.
// user_count comes from the SQL (distinct users holding the role via group
// memberships); permissions are batch-loaded to avoid N+1 lookups.
func (s *Store) ListRolesPaginated(ctx context.Context, search, sortKey, sortDir string, limit, offset int32) ([]Role, int32, error) {
	if !roleSortKeys[sortKey] {
		sortKey = "name"
	}

	if sortDir != "desc" {
		sortDir = "asc"
	}

	rows, err := s.read.ListRolesPaginated(ctx, gen.ListRolesPaginatedParams{
		Search:     search,
		SortKey:    sortKey,
		SortDir:    sortDir,
		PageLimit:  limit,
		PageOffset: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("listing roles paginated: %w", err)
	}

	// Batch query: all role permissions for this platform.
	permRows, err := s.read.ListRolePermissions(ctx)
	if err != nil {
		slog.Warn("rbac: failed to batch list role permissions", "error", err)

		permRows = nil
	}

	rolePerms := make(map[pgtype.UUID][]string)
	for _, r := range permRows {
		rolePerms[r.RoleID] = append(rolePerms[r.RoleID], r.Key)
	}

	// Batch query: group attachment counts per role (same no-N+1 pattern).
	countRows, err := s.read.CountGroupsByRole(ctx)
	if err != nil {
		slog.Warn("rbac: failed to batch count groups by role", "error", err)

		countRows = nil
	}

	groupCounts := make(map[pgtype.UUID]int32, len(countRows))
	for _, r := range countRows {
		groupCounts[r.RoleID] = r.GroupCount
	}

	// DeleteRole also refuses roles backing an is_system group regardless of
	// slug — resolve that set once so IsSystem matches the real guard
	// (system groups are a small fixed set, so this stays bounded).
	systemRoleIDs := make(map[pgtype.UUID]bool)
	if allGroups, err := s.read.ListUserGroups(ctx); err == nil {
		for _, g := range allGroups {
			if !g.IsSystem {
				continue
			}
			if rids, lErr := s.read.ListGroupRolesByGroupID(ctx, g.ID); lErr == nil {
				for _, rid := range rids {
					systemRoleIDs[rid.ID] = true
				}
			}
		}
	}

	roles := make([]Role, 0, len(rows))

	for _, r := range rows {
		role := Role{
			ID:         r.ID,
			Name:       r.Name,
			Slug:       r.Slug,
			UserCount:  r.UserCount,
			GroupCount: groupCounts[r.ID],
			IsSystem:   systemRoleSlugs[r.Slug] || systemRoleIDs[r.ID],
		}
		role.Permissions = rolePerms[r.ID]

		roles = append(roles, role)
	}

	total, err := s.read.CountRoles(ctx,

		search,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("counting roles: %w", err)
	}

	return roles, total, nil
}

// CreateRole creates a new role and returns its ID.
func (s *Store) CreateRole(ctx context.Context, name string) (pgtype.UUID, error) {
	id, err := s.write.CreateUserRole(ctx, gen.CreateUserRoleParams{
		Name: name,
		Slug: slugify(name),
	})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("creating role: %w", err)
	}

	return id, nil
}

// ListRolePermissions returns all permissions assigned to a role.
func (s *Store) ListRolePermissions(ctx context.Context, roleID pgtype.UUID) ([]Permission, error) {
	rows, err := s.read.ListRolePermissionsByKey(ctx, roleID)
	if err != nil {
		return nil, fmt.Errorf("listing role permissions: %w", err)
	}

	perms := make([]Permission, 0, len(rows))

	for _, r := range rows {
		desc := ""
		if r.Description != nil {
			desc = *r.Description
		}

		perms = append(perms, Permission{
			Key:         r.Key,
			Description: desc,
		})
	}

	return perms, nil
}

// ListGroupRoles returns all roles assigned to a group.
func (s *Store) ListGroupRoles(ctx context.Context, groupID pgtype.UUID) ([]Role, error) {
	rows, err := s.read.ListGroupRolesByGroupID(ctx, groupID)
	if err != nil {
		return nil, fmt.Errorf("listing group roles: %w", err)
	}

	roles := make([]Role, 0, len(rows))

	for _, r := range rows {
		roles = append(roles, Role{
			ID:   r.ID,
			Name: r.Name,
		})
	}

	return roles, nil
}

// RemoveRoleFromGroup removes a role from a group and invalidates cache.
func (s *Store) RemoveRoleFromGroup(ctx context.Context, groupID, roleID pgtype.UUID) error {
	if err := s.write.RemoveRoleFromGroup(ctx, gen.RemoveRoleFromGroupParams{
		GroupID: groupID,
		RoleID:  roleID,
	}); err != nil {
		return fmt.Errorf("removing role from group: %w", err)
	}

	// §102/000824: members who lost mentorship.become_mentor with this
	// detach get their shadow retired (no-op for unaffected members).
	if err := s.write.RetireGroupMentorsWithoutBecomeMentorPerm(ctx, groupID); err != nil {
		return fmt.Errorf("retiring mentors after role detach: %w", err)
	}

	s.invalidateGroupCache(ctx, groupID)

	return nil
}

// RemovePermissionFromRole revokes a permission from a role and invalidates
// cache for all affected groups.
func (s *Store) RemovePermissionFromRole(ctx context.Context, roleID pgtype.UUID, permKey string) error {
	if err := s.write.RemovePermissionFromRole(ctx, gen.RemovePermissionFromRoleParams{
		RoleID:  roleID,
		PermKey: permKey,
	}); err != nil {
		return fmt.Errorf("removing permission from role: %w", err)
	}

	// §102/000824: same demotion sweep for every group that held the role.
	if groupIDs, gerr := s.read.ListGroupsByRoleID(ctx, roleID); gerr == nil {
		for _, gid := range groupIDs {
			if rerr := s.write.RetireGroupMentorsWithoutBecomeMentorPerm(ctx, gid); rerr != nil {
				slog.Warn("rbac: mentor retire sweep failed", "group_id", gid, "error", rerr)
			}
		}
	}

	// Invalidate cache for all groups that hold this role.
	groupIDs, err := s.read.ListGroupsByRoleID(ctx, roleID)
	if err != nil {
		slog.Warn("rbac: failed to list groups for cache invalidation", "role_id", roleID, "error", err)
		return nil
	}

	for _, groupID := range groupIDs {
		s.invalidateGroupCache(ctx, groupID)
	}

	return nil
}

// slugify converts a name to a URL-safe slug: lowercase, hyphens for
// whitespace/underscores, every other byte dropped, runs collapsed. The
// previous version passed punctuation through verbatim ("Mod's!" →
// "mod's!"), producing unusable slugs and opaque unique-violation 500s.
func slugify(name string) string {
	var b strings.Builder
	b.Grow(len(name))

	prevDash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			prevDash = false
		case r == ' ', r == '_', r == '-', r == '.':
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		default:
			// drop every other character
		}
	}

	return strings.TrimSuffix(b.String(), "-")
}

// systemRoleSlugs are the seeded role slugs that must not be deleted — they
// back the is_system user groups (and the tier groups), so removing one
// would silently strip a whole system group's permission set.
var systemRoleSlugs = map[string]bool{
	"super_admin":      true,
	"super_admin_role": true,
	"member":           true,
	"guest":            true,
	"pro_member":       true,
	"business_member":  true,
	"admin-group-role": true,
}

// ErrSystemRole is returned when a delete targets a seeded/system role.
var ErrSystemRole = errors.New("system role cannot be deleted")

// DeleteRole removes a role and all its permission/group assignments (P5.6).
// role_permissions and group_rows cascade-delete with the user_roles row.
// Roles backing a system group (or carrying a seeded system slug) are
// protected — deleting e.g. the member role would demote every member.
// After deletion, it invalidates the permission cache for every group that
// held this role so members don't retain the role's capabilities for up to
// 5 minutes (Rule 6).
func (s *Store) DeleteRole(ctx context.Context, roleID pgtype.UUID) error {
	role, err := s.read.GetUserRoleByID(ctx, roleID)
	if err != nil {
		return fmt.Errorf("looking up role: %w", err)
	}

	if systemRoleSlugs[role.Slug] {
		return ErrSystemRole
	}

	// Collect affected groups before deletion so we can invalidate their
	// members' caches after the role is removed — and refuse the delete
	// when the role backs a system group.
	groupIDs, err := s.read.ListGroupsByRoleID(ctx, roleID)
	if err != nil {
		slog.Warn("rbac: failed to list groups for role cache invalidation", "role_id", roleID, "error", err)

		groupIDs = nil // proceed — don't block the mutation
	}

	for _, groupID := range groupIDs {
		if g, err := s.read.GetUserGroupByID(ctx, groupID); err == nil && g.IsSystem {
			return ErrSystemRole
		}
	}

	if err := s.write.DeleteUserRole(ctx,
		roleID,
	); err != nil {
		return fmt.Errorf("deleting role: %w", err)
	}

	// §102/000824: members who lost mentorship.become_mentor with this role
	// get their shadow listing retired (same sweep as permission revoke).
	for _, groupID := range groupIDs {
		if err := s.write.RetireGroupMentorsWithoutBecomeMentorPerm(ctx, groupID); err != nil {
			slog.Warn("rbac: mentor retire sweep failed", "group_id", groupID, "error", err)
		}
	}

	// Invalidate cache for all groups that held this role (Rule 6).
	for _, groupID := range groupIDs {
		s.invalidateGroupCache(ctx, groupID)
	}

	return nil
}

// UpdateRole updates a role's name and re-derives its slug (P5.6). Role
// slugs are display/catalog values — nothing resolves a role by slug at
// runtime — so re-deriving on rename keeps the two in sync safely.
// Exception: roles carrying a seeded system slug keep it — re-deriving
// would evict them from systemRoleSlugs protection.
func (s *Store) UpdateRole(ctx context.Context, roleID pgtype.UUID, name string) error {
	slug := slugify(name)

	if current, err := s.read.GetUserRoleByID(ctx, roleID); err == nil && systemRoleSlugs[current.Slug] {
		slug = current.Slug
	}

	if err := s.write.UpdateUserRole(ctx, gen.UpdateUserRoleParams{
		ID:   roleID,
		Name: name,
		Slug: slug,
	}); err != nil {
		return fmt.Errorf("updating role: %w", err)
	}

	return nil
}

// SetRolePermissions replaces all permissions for a role (P5.6).
// After the transaction commits, it invalidates the permission cache for
// every group that holds this role so members don't retain stale capabilities
// for up to 5 minutes (Rule 6).
func (s *Store) SetRolePermissions(ctx context.Context, roleID pgtype.UUID, permKeys []string) error {
	if err := s.validatePermissionKeys(ctx, permKeys); err != nil {
		return err
	}

	// Collect affected groups before the transaction so we can invalidate
	// their members' caches after commit.
	groupIDs, err := s.read.ListGroupsByRoleID(ctx, roleID)
	if err != nil {
		slog.Warn("rbac: failed to list groups for role cache invalidation", "role_id", roleID, "error", err)

		groupIDs = nil // proceed — don't block the mutation
	}

	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// Audit any wildcard grant before committing so the log survives even
	// when invalidation below is skipped.
	for _, key := range permKeys {
		if key == SystemWildcardPermission {
			s.auditWildcardGrant(ctx, roleID, key)
			break
		}
	}

	q := gen.New(tx)

	// Remove existing
	if err := q.DeleteRolePermissionsByRoleID(ctx, roleID); err != nil {
		return err
	}
	// Add new
	for _, key := range permKeys {
		if err := q.InsertRolePermissionByKey(ctx, gen.InsertRolePermissionByKeyParams{
			RoleID:  roleID,
			PermKey: key,
		}); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}

	// §102/000824: members who lost mentorship.become_mentor through this
	// replace get their shadow listing retired — the PATCH path previously
	// skipped the sweep that RemovePermissionFromRole already ran.
	for _, groupID := range groupIDs {
		if err := s.write.RetireGroupMentorsWithoutBecomeMentorPerm(ctx, groupID); err != nil {
			slog.Warn("rbac: mentor retire sweep failed", "group_id", groupID, "error", err)
		}
	}

	// Invalidate cache for all groups that hold this role (Rule 6).
	for _, groupID := range groupIDs {
		s.invalidateGroupCache(ctx, groupID)
	}

	return nil
}

// UpdateGroup updates a group's name, slug, and description (P5.6).
// The filter prevents cross-platform updates.
func (s *Store) UpdateGroup(ctx context.Context, groupID pgtype.UUID, name, slug, description string) error {
	var descPtr *string
	if description != "" {
		descPtr = &description
	}

	if err := s.write.UpdateUserGroup(ctx, gen.UpdateUserGroupParams{
		ID: groupID,

		Name:        name,
		Slug:        slug,
		Description: descPtr,
	}); err != nil {
		return fmt.Errorf("updating group: %w", err)
	}

	return nil
}

// IsSystemGroupByID checks whether the group with the given ID is one of the
// three system defaults (super_admin, members, guest). Used by handlers to
// prevent dangerous slug changes on system groups.
func (s *Store) IsSystemGroupByID(ctx context.Context, groupID pgtype.UUID) (bool, error) {
	g, err := s.read.GetUserGroupByID(ctx,
		groupID,
	)
	if err != nil {
		return false, fmt.Errorf("looking up group: %w", err)
	}

	return g.IsSystem, nil
}

// GetGroupByID returns the user group with the given ID, including its
// current slug, is_system flag, and description. Used by handlers that need
// to preserve the slug of system groups during updates. The filter
// prevents cross-platform reads.
func (s *Store) GetGroupByID(ctx context.Context, groupID pgtype.UUID) (Group, error) {
	g, err := s.read.GetUserGroupByID(ctx,
		groupID,
	)
	if err != nil {
		return Group{}, fmt.Errorf("looking up group: %w", err)
	}

	group := Group{
		ID: g.ID,

		Name:     g.Name,
		Slug:     g.Slug,
		IsSystem: g.IsSystem,
	}
	if g.Description != nil {
		group.Description = *g.Description
	}

	return group, nil
}

// auditWildcardGrant logs a warning whenever the system wildcard permission
// ("*") is granted to a role held by a non-super_admin group. The wildcard
// implicitly satisfies every permission node, so any grant outside the
// super_admin group is a privilege-escalation risk that must leave an audit
// trail. Failures to resolve group membership are fail-open for the mutation
// itself but still logged.
func (s *Store) auditWildcardGrant(ctx context.Context, roleID pgtype.UUID, permKey string) {
	if permKey != SystemWildcardPermission {
		return
	}

	groupIDs, err := s.read.ListGroupsByRoleID(ctx, roleID)
	if err != nil {
		slog.Warn("rbac: wildcard grant audit — failed to resolve groups for role",
			"role_id", roleID.String(), "error", err)
		return
	}

	for _, groupID := range groupIDs {
		g, err := s.read.GetUserGroupByID(ctx, groupID)
		if err != nil {
			slog.Warn("rbac: wildcard grant audit — failed to resolve group",
				"role_id", roleID.String(), "group_id", groupID.String(), "error", err)
			continue
		}

		if g.Slug == SystemGroupSuperAdmin {
			continue
		}

		slog.Warn("rbac: system wildcard permission granted to non-super_admin group",
			"role_id", roleID.String(),
			"group_id", groupID.String(),
			"group_slug", g.Slug)
	}
}
