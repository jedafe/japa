BEGIN;

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties}',
    (config->'parameters'->'properties') - 'entity_type' - 'entity_id' - 'space_slug' - 'page_slug', false),
    updated_at = now()
WHERE name = 'publishing.verify';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,required}', '["content_id"]'::jsonb, false),
    updated_at = now()
WHERE name = 'publishing.verify';

COMMIT;
