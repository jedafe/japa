-- 001358_cli_agent_provider.down.sql

BEGIN;

DELETE FROM role_permissions
WHERE permission_id IN (
    SELECT id FROM permissions WHERE key = 'agent.cli.use'
);

DELETE FROM permissions WHERE key = 'agent.cli.use';

DROP TABLE IF EXISTS ai_cli_session_links;

COMMIT;
