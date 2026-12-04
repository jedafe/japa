-- Projection healing is data repair and is intentionally not reversed: there
-- is no safe way to distinguish healed rows from legitimate pre-existing rows.
-- Reverse only the additive admin-group RBAC grants.
DELETE FROM role_permissions rp
USING user_roles r, permissions p
WHERE rp.role_id = r.id
  AND rp.permission_id = p.id
  AND r.slug = 'admin-group-role'
  AND p.key IN ('story.edit_any', 'story.delete_any', 'story.verify');
