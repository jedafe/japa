-- Reverse 001284_wiki_field_permission_backfill. The seed cannot be perfectly
-- inverted because ON CONFLICT preserves pre-existing rows; follow the 000743 /
-- 000799 convention and remove only rows matching the seeded grant patterns.

BEGIN;

-- Seeded can_edit grants on bound/assigned wiki-group fields (non-guest groups).
DELETE FROM custom_field_permissions cfp
USING custom_fields f, custom_field_groups g, user_groups ug
WHERE cfp.field_id = f.id
  AND f.group_id = g.id
  AND cfp.user_group_id = ug.id
  AND g.slug LIKE 'wiki\_%' ESCAPE '\'
  AND ug.slug <> 'guest'
  AND cfp.can_edit = true
  AND (
      EXISTS (SELECT 1 FROM custom_field_group_assignments a WHERE a.group_id = g.id)
      OR EXISTS (SELECT 1 FROM wiki_type_categories c WHERE c.field_group_id = g.id)
      OR EXISTS (SELECT 1 FROM wiki_type_page_templates pt WHERE pt.field_group_id = g.id)
  );

-- Seeded guest view-only grants on the same wiki groups.
DELETE FROM custom_field_permissions cfp
USING custom_fields f, custom_field_groups g, user_groups ug
WHERE cfp.field_id = f.id
  AND f.group_id = g.id
  AND cfp.user_group_id = ug.id
  AND g.slug LIKE 'wiki\_%' ESCAPE '\'
  AND ug.slug = 'guest'
  AND cfp.can_view = true
  AND cfp.can_edit = false
  AND (
      EXISTS (SELECT 1 FROM custom_field_group_assignments a WHERE a.group_id = g.id)
      OR EXISTS (SELECT 1 FROM wiki_type_categories c WHERE c.field_group_id = g.id)
      OR EXISTS (SELECT 1 FROM wiki_type_page_templates pt WHERE pt.field_group_id = g.id)
  );

DELETE FROM role_permissions rp
USING user_roles ur, permissions p
WHERE rp.role_id = ur.id
  AND rp.permission_id = p.id
  AND ur.slug = 'admin-group-role'
  AND p.key IN ('wiki.lock', 'wiki.delete');

COMMIT;
