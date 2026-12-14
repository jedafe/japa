-- 001340_roadmap_item_release_schema.up.sql
-- Roadmap item release linkage catalog parity (§113/ADR-135, 2026-12-14).
--
-- roadmap.item.create/update both forward release_id into the roadmap
-- service. The REST item PATCH exposes the same field: nil preserves the
-- current attachment, empty detaches, and a UUID attaches shipped items.
-- The seeded MCP schemas omitted it, making the ADR-135 linkage invisible
-- to schema-following agent callers.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,release_id}',
        '{"type":"string","description":"Release UUID to attach (shipped items only); empty string on update detaches the item from its release"}'::jsonb,
        false
    ),
    updated_at = now()
WHERE name IN ('roadmap.item.create', 'roadmap.item.update');

COMMIT;
