-- 001323_comment_member_rbac.down.sql

BEGIN;

DELETE FROM role_permissions
WHERE role_id IN (SELECT id FROM user_roles WHERE slug IN ('member', 'pro_member', 'business_member'))
  AND permission_id IN (SELECT id FROM permissions WHERE key IN ('comments.create', 'comments.edit_own', 'comments.delete_own', 'comments.vote'));

COMMIT;
