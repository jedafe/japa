-- 001243_seed_ai_privacy_admin_permission.down.sql

BEGIN;

DELETE FROM role_permissions
WHERE permission_id IN (
    SELECT id FROM permissions WHERE key = 'agent.privacy.manage'
);

DELETE FROM permissions
WHERE key = 'agent.privacy.manage';

COMMIT;
