-- Reverse 001284_wiki_field_permission_backfill. Existing pre-migration rows
-- cannot be distinguished from rows inserted by the backfill, so the rollback
-- removes the canonical default grant set for wiki_* fields.
BEGIN;

DELETE FROM custom_field_permissions cfp
USING custom_fields f, custom_field_groups g
WHERE cfp.field_id = f.id
  AND f.group_id = g.id
  AND g.slug LIKE 'wiki\_%' ESCAPE '\';

DELETE FROM role_permissions rp
USING user_roles ur, permissions p
WHERE rp.role_id = ur.id
  AND rp.permission_id = p.id
  AND (
       (ur.slug = 'admin-group-role' AND p.key IN ('wiki.lock', 'wiki.delete'))
       OR
       (ur.slug IN ('forum-moderators-role', 'blog-moderator-role', 'staff-role') AND p.key = 'wiki.review')
      );

COMMIT;
