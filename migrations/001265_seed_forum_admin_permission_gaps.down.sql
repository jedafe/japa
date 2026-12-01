-- 001265_seed_forum_admin_permission_gaps.down.sql
BEGIN;

DELETE FROM role_permissions rp
USING user_roles r, permissions p
WHERE rp.role_id = r.id
  AND rp.permission_id = p.id
  AND r.slug = 'admin-group-role'
  AND p.key IN ('forum.ama.create', 'forum.tag.moderate');

COMMIT;
