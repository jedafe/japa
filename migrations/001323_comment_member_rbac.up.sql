-- 001323_comment_member_rbac.up.sql
-- Grants the member+ comment nodes that were seeded in `permissions` but
-- never assigned to any member role. Migration 000144 added the comment CRUD
-- nodes, while the baseline grants covered only the moderator nodes — so an
-- ordinary member could not hold comments.create/edit_own/delete_own/vote.
-- That also makes the ADR-143 api.write.comments OAuth scope empty for the
-- users it is meant to serve.
--
-- Ref: .jeos/conventions/permission-key-naming.md (Comments / Section 49):
-- comments.create/edit_own/delete_own/vote are member-level nodes. Same bug
-- class as 001231 (dm.*) and 001264 (forum.*).

BEGIN;

INSERT INTO role_permissions (role_id, permission_id, created_at)
SELECT r.id, p.id, now()
FROM user_roles r
JOIN permissions p ON p.key IN ('comments.create', 'comments.edit_own', 'comments.delete_own', 'comments.vote')
WHERE r.slug IN ('member', 'pro_member', 'business_member')
ON CONFLICT DO NOTHING;

COMMIT;
