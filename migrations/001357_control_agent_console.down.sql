-- 001357_control_agent_console.down.sql

BEGIN;

DELETE FROM role_permissions
WHERE permission_id IN (
    SELECT id FROM permissions WHERE key IN (
        'control.console.view', 'control.console.create',
        'control.console.edit', 'control.console.delete'
    )
);

DELETE FROM permissions
WHERE key IN (
    'control.console.view', 'control.console.create',
    'control.console.edit', 'control.console.delete'
);

DROP TABLE IF EXISTS console_jobs;

COMMIT;
