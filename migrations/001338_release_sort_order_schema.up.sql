-- 001338_release_sort_order_schema.up.sql
-- Roadmap release sort_order catalog parity (§113 amendment, 2026-12-14).
--
-- The release create/update handlers have always accepted sort_order as part
-- of the mutable release field set, but the seeded MCP schemas omitted it.
-- MCP/LLM callers cannot plan a write argument the catalog does not expose.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,sort_order}',
        '{"type":"integer","description":"Release ordering position (lower sorts earlier)"}'::jsonb,
        false
    ),
    updated_at = now()
WHERE name IN ('roadmap.release.create', 'roadmap.release.update');

COMMIT;
