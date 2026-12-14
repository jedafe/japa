-- 001334_content_agent_catalog_accuracy.down.sql
-- Reverts the catalog exposure corrections. The down state reintroduces the
-- create_draft schema omission and the pre-parity content.read description;
-- it exists only for migration rollback symmetry.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties}',
        (config->'parameters'->'properties') - 'tags',
        false
    ),
    updated_at = now()
WHERE name = 'content.create_draft';

UPDATE ai_tools
SET description = 'Read a single content record by ID, including its non-exempt custom field values. Content marked ai_exempt is blocked by the privacy gate.',
    config = jsonb_set(
        config,
        '{description}',
        '"Read a content record and its custom field values."'::jsonb,
        false
    ),
    updated_at = now()
WHERE name = 'content.read';

COMMIT;
