-- 001265_seed_forum_admin_permission_gaps.up.sql
-- Spec §88 grants forum.ama.create to admin (and super_admin, already held) and
-- §03 grants forum.tag.moderate to admin; neither node was ever wired to the
-- admin role, so an admin holding the full content-moderation surface still
-- could not open AMA sessions or moderate forum tags. (The §88 "professional,
-- agent" grants reference tier roles that the unified-user-tiers redesign
-- removed — they have no role counterpart to seed against.)
--
-- Ref: .jeos/sections/88-ask-an-expat.md (RBAC Permissions),
-- .jeos/sections/03-rbac.md (Forum node table). Same class as 001264.

BEGIN;

INSERT INTO role_permissions (role_id, permission_id, created_at)
SELECT r.id, p.id, now()
FROM user_roles r
JOIN permissions p ON p.key IN ('forum.ama.create', 'forum.tag.moderate')
WHERE r.slug IN ('admin-group-role')
ON CONFLICT DO NOTHING;

COMMIT;
