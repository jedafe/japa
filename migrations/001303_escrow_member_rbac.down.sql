-- 001303_escrow_member_rbac.down.sql

BEGIN;

DELETE FROM role_permissions rp
USING user_roles ur, permissions p
WHERE rp.role_id = ur.id AND rp.permission_id = p.id
  AND ur.slug IN ('member', 'pro_member', 'business_member')
  AND p.key = 'escrow.use';

COMMIT;
