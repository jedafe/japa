-- 001336_tools_read_schema_parity.down.sql
-- Restores the stale pre-parity generic tools schemas for rollback symmetry.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters}',
        '{"type":"object","properties":{}}'::jsonb,
        false
    ),
    description = 'List available Japa tools and per-type record counts.',
    updated_at = now()
WHERE name = 'tools.list';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters}',
        '{"type":"object","properties":{"tool_id":{"type":"string","description":"Tool UUID"}},"required":["tool_id"]}'::jsonb,
        false
    ),
    description = 'Read a single tool record by tool_type + UUID.',
    updated_at = now()
WHERE name = 'tools.read';

COMMIT;
