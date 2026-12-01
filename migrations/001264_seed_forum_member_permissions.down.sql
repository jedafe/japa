-- 001264_seed_forum_member_permissions.down.sql

BEGIN;

DELETE FROM role_permissions
WHERE role_id IN (SELECT id FROM user_roles WHERE slug IN ('member', 'pro_member', 'business_member'))
  AND permission_id IN (SELECT id FROM permissions WHERE key IN ('forum.thread.create', 'forum.reply.create', 'forum.poll.vote'));

DELETE FROM role_permissions
WHERE role_id IN (SELECT id FROM user_roles WHERE slug IN ('admin-group-role'))
  AND permission_id IN (SELECT id FROM permissions WHERE key IN ('forum.tag.edit'));

COMMIT;
