-- 001342_moderation_flag_idempotency_schema.down.sql

BEGIN;

UPDATE ai_tools
SET config = config - 'parameters',
    updated_at = now()
WHERE name = 'moderation.flag_content';

COMMIT;
