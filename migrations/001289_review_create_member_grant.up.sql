-- 001289_review_create_member_grant.up.sql
-- §14/§80 product reviews are member self-serve content. 001073 seeded the
-- review.create node but granted it only to super_admin, which made the composer
-- surface unreachable to member-tier users despite the member-facing contract.

BEGIN;

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM user_roles r
JOIN permissions p ON p.key = 'review.create'
WHERE r.slug IN ('member', 'pro_member', 'business_member')
ON CONFLICT DO NOTHING;

COMMIT;
