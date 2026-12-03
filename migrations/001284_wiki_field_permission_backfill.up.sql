-- 001284_wiki_field_permission_backfill.up.sql
-- Backfill missing custom_field_permissions rows for wiki field groups and
-- align the default wiki RBAC grants with §80.
--
-- Several schema seeds created wiki_* groups/fields without the companion
-- permission rows. Because field visibility and editability are fail-closed,
-- those fields disappeared from reader pages and could not be suggested by
-- members. Missing rows are inserted only; existing grants are preserved.
--
-- Ref: .jeos/sections/80-destination-wiki.md

BEGIN;

-- Community-editable wiki fields are viewable by every user group. Non-system
-- fields are editable by authenticated member tiers; guests never receive edit
-- grants. Existing rows are intentionally left untouched.
INSERT INTO custom_field_permissions (field_id, user_group_id, can_view, can_edit)
SELECT f.id,
       ug.id,
       true,
       (ug.slug <> 'guest' AND NOT f.is_system)
FROM custom_fields f
JOIN custom_field_groups g ON g.id = f.group_id
CROSS JOIN user_groups ug
WHERE g.slug LIKE 'wiki\_%' ESCAPE '\'
  AND f.show_in_frontend = true
ON CONFLICT (field_id, user_group_id) DO NOTHING;

-- §80 RBAC: wiki.lock and wiki.delete are admin-tier controls. Admin Group
-- already held wiki.manage/wiki.review but could not use the lock/delete
-- actions exposed by the admin wiki UI.
INSERT INTO role_permissions (role_id, permission_id)
SELECT ur.id, p.id
FROM user_roles ur
JOIN permissions p ON p.key IN ('wiki.lock', 'wiki.delete')
WHERE ur.slug = 'admin-group-role'
ON CONFLICT DO NOTHING;

-- §80 RBAC: wiki.review is the moderator review node. The platform has no
-- single generic moderator role; grant it to the moderator/staff roles that
-- carry moderation duties so the review queue is not super-admin/admin-only.
INSERT INTO role_permissions (role_id, permission_id)
SELECT ur.id, p.id
FROM user_roles ur
JOIN permissions p ON p.key = 'wiki.review'
WHERE ur.slug IN ('forum-moderators-role', 'blog-moderator-role', 'staff-role')
ON CONFLICT DO NOTHING;

COMMIT;
