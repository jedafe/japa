-- 001341_content_author_provenance_schema.down.sql
-- Roll back the content authorship/provenance schema exposure and restore
-- the previous field_values descriptions.

BEGIN;

UPDATE ai_tools
SET config = config #- '{parameters,properties,author_id}',
    updated_at = now()
WHERE name = 'content.update';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,field_values}',
        '{"type":"object","description":"Updated field values"}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name = 'content.update';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,field_values}',
        '{"type":"object","description":"Free-form JSONB for the contents.field_values column (e.g. page builder blocks, _ai_provenance). NOT for structured custom field values — use custom_field_values.bulk_set after content creation."}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name IN ('content.create', 'content.create_draft');

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,items,items,properties,field_values}',
        '{"type":"object","description":"Free-form JSONB for contents.field_values"}'::jsonb,
        true
    ),
    updated_at = now()
WHERE name = 'content.bulk_create';

COMMIT;
