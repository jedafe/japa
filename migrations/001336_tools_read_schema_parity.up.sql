-- 001336_tools_read_schema_parity.up.sql
-- Generic tools catalog readback schema parity (§103 amendment, 2026-12-14).
--
-- The tools.read handler has always required tool_type + tool_id, and
-- tools.list accepts an optional category filter, but the ai_tools catalog
-- rows still advertised the pre-registry baseline schema (tool_id only for
-- read, no properties for list). MCP/LLM callers plan from the advertised
-- schema, so the generic record-readback path was effectively invisible.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters}',
        '{"type":"object","properties":{"category":{"type":"string","description":"Optional tool category filter (e.g. immigration, financial, community)"}}}'::jsonb,
        false
    ),
    description = 'List available Japa tools and per-type record counts. Optionally filter by category.',
    updated_at = now()
WHERE name = 'tools.list';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters}',
        '{"type":"object","properties":{"tool_type":{"type":"string","description":"Tool record type (e.g. scholarship, visa_route, housing_guide)"},"tool_id":{"type":"string","description":"Tool record UUID"}},"required":["tool_type","tool_id"]}'::jsonb,
        false
    ),
    description = 'Read a single tool record by tool_type and tool_id (UUID).',
    updated_at = now()
WHERE name = 'tools.read';

COMMIT;
