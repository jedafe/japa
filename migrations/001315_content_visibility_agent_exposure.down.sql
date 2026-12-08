BEGIN;

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties}',
    (config->'parameters'->'properties') - 'visibility', false),
    updated_at = now()
WHERE name IN ('content.create', 'content.update');

COMMIT;
