-- 001342_moderation_flag_idempotency_schema.up.sql
-- Catalog hygiene for the disabled legacy moderation.flag_content row.
-- Migration 001328 intended to declare client_operation_id on every
-- write-classified row, but its jsonb_set guard skipped rows whose seed
-- config had no parameters.properties object. The row is disabled/blocked
-- because it has no executor handler; keep the schema minimal rather than
-- inventing the future handler contract.

BEGIN;

UPDATE ai_tools
SET config = config || '{"parameters":{"type":"object","properties":{"client_operation_id":{"type":"string","maxLength":128,"description":"Optional idempotency key that makes this write retry-safe. Generate one unique key per logical write operation (a UUID is recommended), pass it on the first attempt, and reuse it verbatim on any retry: a repeated call carrying the same key with an identical payload replays the original response instead of executing twice. Never reuse a key with a different payload — the call fails with idempotency_key_reuse. Must be a non-blank string of at most 128 characters."}}}}'::jsonb,
    updated_at = now()
WHERE name = 'moderation.flag_content'
  AND config->'parameters'->'properties' IS NULL;

COMMIT;
