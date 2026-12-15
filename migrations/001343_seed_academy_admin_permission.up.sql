-- 001343_seed_academy_admin_permission.up.sql
-- Seed the enforced academy administration node and carry forward the legacy
-- learning.admin.manage grants. The academy REST and agent surfaces enforce
-- academy.admin.manage (§36/§103), but only the legacy learning.admin.manage
-- node was seeded. Without this row the node could not be granted to a
-- dedicated publishing identity, and Admin Group's migrated learn.* grant no
-- longer matched the academy.* enforcement key.
--
-- Ref: .jeos/sections/36-academy-platform.md
--      .jeos/sections/103-ai-agent-executor.md

BEGIN;

INSERT INTO permissions (key, description) VALUES
    ('academy.admin.manage', 'Manage academy tracks, modules, and lessons')
ON CONFLICT (key) DO NOTHING;

-- Preserve every role grant made under the legacy learning.* key. This is a
-- copy, not a rename: existing learning.admin.manage rows are left untouched
-- so a rollback of the academy rename does not disturb older deployments.
INSERT INTO role_permissions (role_id, permission_id)
SELECT rp.role_id, academy.id
FROM role_permissions rp
JOIN permissions legacy ON legacy.id = rp.permission_id
                       AND legacy.key = 'learning.admin.manage'
JOIN permissions academy ON academy.key = 'academy.admin.manage'
ON CONFLICT DO NOTHING;

-- Migration 000791 intended Admin Group to administer the learning/academy
-- agent surface through the legacy key. Keep that intent explicit even on a
-- database where the legacy grant was removed before this backfill.
INSERT INTO role_permissions (role_id, permission_id)
SELECT ur.id, p.id
FROM user_roles ur
JOIN permissions p ON p.key = 'academy.admin.manage'
WHERE ur.slug = 'admin-group-role'
ON CONFLICT DO NOTHING;

COMMIT;
