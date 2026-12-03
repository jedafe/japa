-- 001284_wiki_field_permission_backfill.up.sql
-- Backfill missing custom_field_permissions rows for wiki field groups and
-- align the default admin-tier wiki RBAC grants with §80.
--
-- Several schema seeds created wiki_* groups/fields without the companion
-- permission rows. Because field visibility and editability are fail-closed,
-- those fields disappeared from reader pages and could not be suggested by
-- members. Missing rows are inserted only; existing grants are preserved.
--
-- Ref: .jeos/sections/80-destination-wiki.md

BEGIN;

-- Rollback provenance. NULL/manual rows remain distinguishable from rows this
-- migration inserts; the down migration deletes only the exact marker below.
ALTER TABLE custom_field_permissions
    ADD COLUMN IF NOT EXISTS source text;

-- Community-editable wiki fields are viewable by every user group. Fields in
-- groups assigned/bound into the wiki surface are editable by every non-guest
-- group regardless of the field-row is_system flag (the §8.1a/000743 contract;
-- is_system protects the schema definition, not community value editing).
-- Existing rows are intentionally left untouched.
INSERT INTO custom_field_permissions (field_id, user_group_id, can_view, can_edit, source)
SELECT f.id,
       ug.id,
       true,
       ug.slug <> 'guest',
       'migration:001284_wiki_field_permission_backfill'
FROM custom_fields f
JOIN custom_field_groups g ON g.id = f.group_id
CROSS JOIN user_groups ug
WHERE g.slug LIKE 'wiki\_%' ESCAPE '\'
  AND (
      EXISTS (
          SELECT 1 FROM custom_field_group_assignments a
          WHERE a.group_id = g.id
      )
      OR EXISTS (
          SELECT 1 FROM wiki_type_categories c
          WHERE c.field_group_id = g.id
      )
      OR EXISTS (
          SELECT 1 FROM wiki_type_page_templates pt
          WHERE pt.field_group_id = g.id
      )
  )
ON CONFLICT (field_id, user_group_id) DO NOTHING;

-- §80 RBAC: wiki.lock and wiki.delete are admin-tier controls. Admin Group
-- already held wiki.manage/wiki.review but could not use the lock/delete
-- actions exposed by the admin wiki UI. There is no generic moderator role in
-- the seeded RBAC model, so this migration deliberately does not guess a
-- feature-scoped moderator/staff grant for wiki.review.
INSERT INTO role_permissions (role_id, permission_id)
SELECT ur.id, p.id
FROM user_roles ur
JOIN permissions p ON p.key IN ('wiki.lock', 'wiki.delete')
WHERE ur.slug = 'admin-group-role'
ON CONFLICT DO NOTHING;

COMMIT;
