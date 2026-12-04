-- 001244_correct_read_own_fields_privacy_copy.up.sql
-- Correct the seeded user.read_own_fields contract. AI exemption is a hard
-- boundary even for self-requested reads: exempt values must not enter LLM
-- provider context (§103 confidentiality amendment).

BEGIN;

UPDATE ai_tools
SET description = 'Read the calling user''s own non-exempt custom field values. Self-only — user_id must match the calling user. AI-exempt profile data is never sent to the AI provider.',
    config = jsonb_set(
        config,
        '{description}',
        to_jsonb('Read own non-exempt custom field values.'::text),
        true
    ),
    updated_at = now()
WHERE name = 'user.read_own_fields';

COMMIT;
