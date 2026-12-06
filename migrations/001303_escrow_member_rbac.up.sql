-- 001303_escrow_member_rbac.up.sql
-- §128.5 GA reachability: once feature.escrow_services is enabled, ordinary
-- members must be able to create/fund/confirm/dispute escrows. The node
-- remains assignable/revocable through RBAC like other member commerce nodes.

BEGIN;

INSERT INTO role_permissions (role_id, permission_id)
SELECT ur.id, p.id FROM user_roles ur, permissions p
WHERE ur.slug IN ('member', 'pro_member', 'business_member')
  AND p.key = 'escrow.use'
ON CONFLICT DO NOTHING;

COMMIT;
