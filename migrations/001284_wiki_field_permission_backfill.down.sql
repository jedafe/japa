-- Reverse 001284_wiki_field_permission_backfill. Permission rows inserted by
-- the up migration carry an exact source marker, so rollback does not remove
-- pre-existing manual or seed grants that happen to match the same defaults.

BEGIN;

DELETE FROM custom_field_permissions
WHERE source = 'migration:001284_wiki_field_permission_backfill';

ALTER TABLE custom_field_permissions
    DROP COLUMN IF EXISTS source;

DELETE FROM role_permissions rp
USING user_roles ur, permissions p
WHERE rp.role_id = ur.id
  AND rp.permission_id = p.id
  AND ur.slug = 'admin-group-role'
  AND p.key IN ('wiki.lock', 'wiki.delete');

COMMIT;
