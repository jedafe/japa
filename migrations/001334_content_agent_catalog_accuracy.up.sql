-- 001334_content_agent_catalog_accuracy.up.sql
-- Agent catalog exposure parity (§103 amendment, 2026-12-14):
--
-- 1. content.create_draft implements the same create-time tagging contract
--    as content.create, but its advertised schema omitted the top-level
--    tags array. MCP/LLM callers strictly following the schema therefore
--    could not discover the argument even though the handler accepts it.
--
-- 2. content.read now exposes the decoded contents.field_values row bag at
--    content.field_values. The catalog description must distinguish that
--    row bag from the top-level custom-field-values collection so agents
--    can discover where _ai_provenance is read back.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,tags}',
        '{"type":"array","items":{"type":"string"},"description":"Topic tag slugs — merged with field_values.tags, attached as real content_tags rows after creation, and read by the high-stakes HITL gate"}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name = 'content.create_draft';

UPDATE ai_tools
SET description = 'Read a single content record by ID. The content object includes the decoded contents.field_values row bag at content.field_values ({} when empty) and attached tag slugs; the top-level field_values collection remains the non-exempt structured custom field values. Content marked ai_exempt is blocked by the privacy gate.',
    config = jsonb_set(
        config,
        '{description}',
        '"Read a content record: row field values at content.field_values, structured custom field values at top-level field_values."'::jsonb,
        false
    ),
    updated_at = now()
WHERE name = 'content.read';

COMMIT;
