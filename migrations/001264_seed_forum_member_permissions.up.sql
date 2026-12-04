-- 001264_seed_forum_member_permissions.up.sql
-- Grants the member+ forum nodes that were seeded in `permissions` but never
-- assigned to any role. 000735_baseline_seed wired forum.vote, forum.poll.create,
-- forum.bookmark.manage, the *_own nodes, forum.tag.create and forum.tag.assign
-- to member/pro_member/business_member but skipped forum.thread.create,
-- forum.reply.create and forum.poll.vote — so every member-tier user was 403'd
-- on POST /thread, POST /thread/{id}/replies and poll voting while legitimately
-- holding the rest of the forum member surface. forum.tag.edit (spec grant:
-- admin) was never granted to any role either.
--
-- Ref: .jeos/conventions/permission-key-naming.md (Forum / Section 08 —
-- forum.thread.create, forum.reply.create, forum.poll.vote are member+;
-- forum.tag.edit is admin). Same bug class as 001231 (dm.* nodes).

BEGIN;

INSERT INTO role_permissions (role_id, permission_id, created_at)
SELECT r.id, p.id, now()
FROM user_roles r
JOIN permissions p ON p.key IN ('forum.thread.create', 'forum.reply.create', 'forum.poll.vote')
WHERE r.slug IN ('member', 'pro_member', 'business_member')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id, created_at)
SELECT r.id, p.id, now()
FROM user_roles r
JOIN permissions p ON p.key IN ('forum.tag.edit')
WHERE r.slug IN ('admin-group-role')
ON CONFLICT DO NOTHING;

COMMIT;
