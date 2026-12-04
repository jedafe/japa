-- 001244_correct_read_own_fields_privacy_copy.down.sql

BEGIN;

UPDATE ai_tools
SET description = 'Read the calling user own custom field values (including private/ai_exempt fields). Self-only — user_id must match the calling user.',
    config = jsonb_set(
        config,
        '{description}',
        to_jsonb('Read own custom field values (including private fields).'::text),
        true
    ),
    updated_at = now()
WHERE name = 'user.read_own_fields';

COMMIT;
