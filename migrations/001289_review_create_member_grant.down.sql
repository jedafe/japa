-- 001289_review_create_member_grant.down.sql

BEGIN;

DELETE FROM role_permissions rp
USING user_roles r, permissions p
WHERE rp.role_id = r.id
  AND rp.permission_id = p.id
  AND r.slug IN ('member', 'pro_member', 'business_member')
  AND p.key = 'review.create';

COMMIT;
