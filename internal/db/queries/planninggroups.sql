-- Planning groups — cohort store (§82, ADR-090)

-- name: CreatePlanningGroup :one
INSERT INTO planning_groups (
    name, description, destination_space_id, visa_category,
    target_departure_window, target_departure_at, max_members, is_open_join,
    owner_id, expires_at
) VALUES (@name, @description, @destination_space_id, @visa_category,
    @target_departure_window, @target_departure_at, @max_members, @is_open_join,
    @owner_id, @expires_at)
RETURNING id, name, description, destination_space_id, visa_category,
          target_departure_window, target_departure_at, max_members, is_open_join,
          owner_id, expires_at, created_at, updated_at, deleted_at;

-- name: CountPlanningGroupMembers :one
SELECT COUNT(*) FROM planning_group_members
WHERE group_id = @group_id;

-- name: IsPlanningGroupMember :one
SELECT EXISTS(SELECT 1 FROM planning_group_members
WHERE group_id = @group_id AND user_id = @user_id);

-- name: GetPlanningGroup :one
SELECT g.id, g.name, g.description, g.destination_space_id, g.visa_category,
       g.target_departure_window, g.target_departure_at, g.max_members, g.is_open_join,
       g.owner_id, g.expires_at, g.created_at, g.updated_at, g.deleted_at,
       COALESCE(m.cnt, 0) AS member_count
FROM planning_groups g
LEFT JOIN (SELECT group_id, COUNT(*) AS cnt FROM planning_group_members GROUP BY group_id) m
  ON m.group_id = g.id
WHERE g.id = @id AND g.deleted_at IS NULL;

-- name: ListPlanningGroups :many
SELECT g.id, g.name, g.description, g.destination_space_id, g.visa_category,
       g.target_departure_window, g.target_departure_at, g.max_members, g.is_open_join,
       g.owner_id, g.expires_at, g.created_at, g.updated_at, g.deleted_at,
       COALESCE(m.cnt, 0) AS member_count
FROM planning_groups g
LEFT JOIN (SELECT group_id, COUNT(*) AS cnt FROM planning_group_members GROUP BY group_id) m
  ON m.group_id = g.id
WHERE g.deleted_at IS NULL
  AND (@destination_space_id::uuid IS NULL OR g.destination_space_id = @destination_space_id)
  AND (@visa_category::text = '' OR g.visa_category = @visa_category)
ORDER BY g.created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountPlanningGroups :one
SELECT COUNT(*) FROM planning_groups
WHERE deleted_at IS NULL
  AND (@destination_space_id::uuid IS NULL OR destination_space_id = @destination_space_id)
  AND (@visa_category::text = '' OR visa_category = @visa_category);

-- name: UpdatePlanningGroup :execrows
UPDATE planning_groups SET
    name = COALESCE(sqlc.narg(name), name),
    description = COALESCE(sqlc.narg(description), description),
    destination_space_id = COALESCE(sqlc.narg(destination_space_id), destination_space_id),
    visa_category = COALESCE(sqlc.narg(visa_category), visa_category),
    target_departure_window = COALESCE(sqlc.narg(target_departure_window), target_departure_window),
    target_departure_at = COALESCE(sqlc.narg(target_departure_at), target_departure_at),
    max_members = COALESCE(sqlc.narg(max_members), max_members),
    is_open_join = COALESCE(sqlc.narg(is_open_join), is_open_join),
    expires_at = COALESCE(sqlc.narg(expires_at), expires_at),
    updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: SoftDeletePlanningGroup :execrows
UPDATE planning_groups SET deleted_at = now(), updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: JoinPlanningGroup :exec
INSERT INTO planning_group_members (group_id, user_id, departure_date)
VALUES (@group_id, @user_id, @departure_date)
ON CONFLICT (group_id, user_id) DO NOTHING;

-- name: LeavePlanningGroup :execrows
DELETE FROM planning_group_members
WHERE group_id = @group_id AND user_id = @user_id;

-- name: ListPlanningGroupMembers :many
SELECT m.group_id, m.user_id, m.departure_date, m.joined_at,
       u.username, up.avatar_url, u.verified, u.verification_type
FROM planning_group_members m
LEFT JOIN users u ON u.id = m.user_id
LEFT JOIN user_profiles up ON up.user_id = m.user_id
WHERE m.group_id = @group_id
ORDER BY m.joined_at ASC;

-- name: CreatePlanningGroupMilestone :one
INSERT INTO planning_group_milestones (group_id, user_id, title)
VALUES (@group_id, @user_id, @title)
RETURNING id, group_id, user_id, title, completed, completed_at, created_at;

-- name: ListPlanningGroupMilestones :many
SELECT id, group_id, user_id, title, completed, completed_at, created_at
FROM planning_group_milestones
WHERE group_id = @group_id AND user_id = @user_id
ORDER BY created_at ASC;

-- name: CompletePlanningGroupMilestone :execrows
UPDATE planning_group_milestones
SET completed = true, completed_at = now()
WHERE id = @id AND group_id = @group_id AND user_id = @user_id;

-- name: UncompletePlanningGroupMilestone :execrows
UPDATE planning_group_milestones
SET completed = false, completed_at = NULL
WHERE id = @id AND group_id = @group_id AND user_id = @user_id;

-- name: CountIncompletePlanningMilestones :one
SELECT count(*) FROM planning_group_milestones
WHERE group_id = @group_id AND user_id = @user_id AND completed = false;

-- name: CreatePlanningGroupCheckin :one
INSERT INTO planning_group_checkins (group_id, user_id, note)
VALUES (@group_id, @user_id, @note)
RETURNING id, group_id, user_id, note, created_at;

-- name: ListPlanningGroupCheckins :many
SELECT c.id, c.group_id, c.user_id, c.note, c.created_at,
       u.username, u.verified, u.verification_type
FROM planning_group_checkins c
LEFT JOIN users u ON u.id = c.user_id
WHERE c.group_id = @group_id
  AND c.created_at >= now() - interval '7 days'
ORDER BY c.created_at DESC;

-- name: ExtendPlanningGroupExpiry :execrows
UPDATE planning_groups SET expires_at = @expires_at, updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: AdminListPlanningGroups :many
SELECT g.id, g.name, g.description, g.destination_space_id, g.visa_category,
       g.target_departure_window, g.target_departure_at, g.max_members, g.is_open_join,
       g.owner_id, g.expires_at, g.created_at, g.updated_at, g.deleted_at,
       COALESCE(m.cnt, 0) AS member_count
FROM planning_groups g
LEFT JOIN (SELECT group_id, COUNT(*) AS cnt FROM planning_group_members GROUP BY group_id) m
  ON m.group_id = g.id
WHERE (@destination_space_id::uuid IS NULL OR g.destination_space_id = @destination_space_id)
  AND (@search::text = '' OR g.name ILIKE '%' || @search || '%')
ORDER BY g.created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: AdminCountPlanningGroups :one
SELECT COUNT(*) FROM planning_groups g
WHERE (@destination_space_id::uuid IS NULL OR g.destination_space_id = @destination_space_id)
  AND (@search::text = '' OR g.name ILIKE '%' || @search || '%');

-- name: ExpirePlanningGroups :execrows
UPDATE planning_groups
SET deleted_at = now(), updated_at = now()
WHERE expires_at IS NOT NULL
  AND expires_at < now()
  AND deleted_at IS NULL;

-- name: ListPlanningMembersWithoutWeeklyCheckin :many
SELECT m.group_id, m.user_id
FROM planning_group_members m
JOIN planning_groups g ON g.id = m.group_id AND g.deleted_at IS NULL
WHERE NOT EXISTS (
    SELECT 1 FROM planning_group_checkins c
    WHERE c.group_id = m.group_id
      AND c.user_id = m.user_id
      AND c.created_at >= date_trunc('week', now())
);

-- name: InvitePlanningGroupMember :exec
INSERT INTO planning_group_members (group_id, user_id)
VALUES (@group_id, @user_id)
ON CONFLICT (group_id, user_id) DO NOTHING;
