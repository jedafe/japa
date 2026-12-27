BEGIN;

DELETE FROM ai_tools WHERE name = 'content.compose_status';

COMMIT;
