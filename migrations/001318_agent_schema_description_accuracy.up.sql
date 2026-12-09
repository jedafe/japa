-- 001318_agent_schema_description_accuracy.up.sql
-- Advertised-schema accuracy: the update semantics of featured_image_id
-- and visibility were undocumented — LLM clients cannot discover that
-- omission preserves values or that the empty string clears the image.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,featured_image_id}',
    '{"type":"string","description":"Media library UUID of the featured image. Omit to leave unchanged; pass the empty string to clear the image."}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.update';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,featured_image_id}',
    '{"type":"string","description":"Media library UUID of the featured image"}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.create';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,visibility}',
    '{"type":"string","description":"Content visibility — omit to leave unchanged","enum":["public","members","private"]}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.update';

COMMIT;
