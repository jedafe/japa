-- 001288_field_permission_matrix_backfill.up.sql
-- Completes the §06 custom_field_permissions matrix for every user group.
-- 000743 fixed the bootstrap-time semantics, but fields created afterwards
-- (readiness assessment, guide tool groups, news, claim steps, product type
-- groups, ...) never received permission rows, and groups created after the
-- bootstrap (staff, mentors, wiki-moderators, admin-created) never received
-- the non-wiki matrix. Fail-closed resolution makes those fields invisible
-- and uneditable even though assignment is the opt-in to community editing.
--
-- Matrix (exact 000743 semantics, now also the runtime group-creation twin):
--   * fields in groups assigned to an entity class — can_view for every
--     group, can_edit for every non-guest group, regardless of is_system;
--   * all other non-system fields — view-only for every group;
--   * unassigned system fields — no rows (fail-closed, manage-only).
--
-- Rows carry source='migration:001288_field_permission_matrix_backfill' so
-- the down migration is precise; ON CONFLICT preserves every pre-existing
-- grant or admin narrowing.
--
-- Ref: japaconnect-engineering/sections/06-custom-field-builder-form-builder.md

BEGIN;

-- 1. Assigned-group fields: can_view all groups, can_edit non-guest groups.
INSERT INTO custom_field_permissions (field_id, user_group_id, can_view, can_edit, source)
SELECT cf.id, ug.id, true, ug.slug <> 'guest',
       'migration:001288_field_permission_matrix_backfill'
FROM custom_fields cf
CROSS JOIN user_groups ug
WHERE EXISTS (
    SELECT 1 FROM custom_field_group_assignments a
    WHERE a.group_id = cf.group_id
)
ON CONFLICT (field_id, user_group_id) DO NOTHING;

-- 2. Unassigned non-system fields: view-only for every group.
INSERT INTO custom_field_permissions (field_id, user_group_id, can_view, can_edit, source)
SELECT cf.id, ug.id, true, false,
       'migration:001288_field_permission_matrix_backfill'
FROM custom_fields cf
CROSS JOIN user_groups ug
WHERE cf.is_system = false
  AND NOT EXISTS (
      SELECT 1 FROM custom_field_group_assignments a
      WHERE a.group_id = cf.group_id
  )
ON CONFLICT (field_id, user_group_id) DO NOTHING;

COMMIT;
