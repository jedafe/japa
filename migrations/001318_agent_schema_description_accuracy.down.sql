BEGIN;

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,featured_image_id}',
    '{"type":"string","description":"Media library UUID of the featured image"}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.update';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,visibility}',
    '{"type":"string","description":"Content visibility — defaults to public when omitted","enum":["public","members","private"]}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.update';

COMMIT;
