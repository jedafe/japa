-- 001341_content_author_provenance_schema.up.sql
-- Content authorship/provenance catalog parity (§103, 2026-12-14).
--
-- 1. content.update implements the same permission-gated author_id override
--    as the REST PATCH composer path and the agent behavior rules describe,
--    but the advertised MCP schema omitted it.
-- 2. The field_values descriptions now expose the provenance merge contract
--    instead of leaving callers to infer why nested _ai_provenance keys do
--    or do not survive create/update.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,author_id}',
        '{"type":"string","description":"Author UUID. Omit to keep the current author. Changing authorship requires content.assign_author; non-self targets must be AI persona bot accounts"}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name = 'content.update';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,field_values}',
        '{"type":"object","description":"Replacement editorial JSONB bag for contents.field_values. Omitted top-level keys whose names begin with _ are preserved server-side, but nested _ai_provenance objects are not deep-merged — read content.field_values, merge provenance keys, resubmit the complete bag, and verify the readback. Not for structured custom field values."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name = 'content.update';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,field_values}',
        '{"type":"object","description":"Free-form JSONB for the contents.field_values column (page builder blocks, workflow provenance). A caller-supplied _ai_provenance object keeps workflow extension keys, while server-resolved ai_generated, prompted_by_user_id, ai_persona_id, and original_prompt fields remain authoritative. Not for structured custom field values — use custom_field_values.bulk_set after content creation."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('content.create', 'content.create_draft');

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,items,items,properties,field_values}',
        '{"type":"object","description":"Free-form JSONB for contents.field_values. A caller-supplied _ai_provenance object keeps workflow extension keys, while server-owned authorship baseline fields remain authoritative."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name = 'content.bulk_create';

COMMIT;
