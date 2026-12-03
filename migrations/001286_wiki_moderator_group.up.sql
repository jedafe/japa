-- 001286_wiki_moderator_group.up.sql
-- §80 concrete moderator tier: a dedicated additive wiki moderation group,
-- distinct from feature-scoped blog/forum moderators and from the staff quota
-- tier. Membership delegates the wiki revision queue without admin-tier
-- manage/lock/delete powers.

BEGIN;

INSERT INTO user_groups (name, slug, description, is_system, max_spaces_creatable)
VALUES (
    'Wiki Moderators',
    'wiki-moderators',
    'Destination Wiki revision moderators',
    false,
    0
)
ON CONFLICT (slug) DO NOTHING;

INSERT INTO user_roles (name, slug)
VALUES ('Wiki Moderators Role', 'wiki-moderators-role')
ON CONFLICT (slug) DO NOTHING;

INSERT INTO group_roles (group_id, role_id)
SELECT g.id, r.id
FROM user_groups g
JOIN user_roles r ON r.slug = 'wiki-moderators-role'
WHERE g.slug = 'wiki-moderators'
ON CONFLICT DO NOTHING;

-- wiki.edit preserves the moderator+ inheritance from the legacy RBAC seed;
-- wiki.review is the actual queue delegation node. Admin-tier manage/lock/delete
-- intentionally stay with admin-group-role/super_admin.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM user_roles r
JOIN permissions p ON p.key IN ('wiki.edit', 'wiki.review')
WHERE r.slug = 'wiki-moderators-role'
ON CONFLICT DO NOTHING;

-- The wiki bootstrap contract treats every non-guest group as a community
-- editor for assigned/bound wiki field groups. Keep the new group in matrix
-- parity; source marks these rows so rollback cannot remove hand-authored grants.
INSERT INTO custom_field_permissions (field_id, user_group_id, can_view, can_edit, source)
SELECT f.id, ug.id, true, true, 'migration:001286_wiki_moderator_group'
FROM custom_fields f
JOIN custom_field_groups g ON g.id = f.group_id
CROSS JOIN user_groups ug
WHERE ug.slug = 'wiki-moderators'
  AND g.slug LIKE 'wiki\_%' ESCAPE '\'
  AND (
      EXISTS (SELECT 1 FROM custom_field_group_assignments a WHERE a.group_id = g.id)
      OR EXISTS (SELECT 1 FROM wiki_type_categories c WHERE c.field_group_id = g.id)
      OR EXISTS (SELECT 1 FROM wiki_type_page_templates pt WHERE pt.field_group_id = g.id)
  )
ON CONFLICT (field_id, user_group_id) DO NOTHING;

COMMIT;
