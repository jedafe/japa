-- 001343_seed_academy_admin_permission.down.sql

BEGIN;

DELETE FROM role_permissions
WHERE permission_id IN (
    SELECT id FROM permissions WHERE key = 'academy.admin.manage'
);

DELETE FROM permissions
WHERE key = 'academy.admin.manage';

COMMIT;
