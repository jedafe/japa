-- 001375_generate_image_style_param.down.sql
-- Removes the style parameter from the media.generate_image catalog
-- schema and restores the pre-001375 description.

BEGIN;

UPDATE public.ai_tools
SET config = config #- '{parameters,properties,style}'::text[],
    updated_at = now()
WHERE name = 'media.generate_image';

UPDATE public.ai_tools
SET description = 'Generate metered editorial illustration. Returns media_id, serve_url (the stable embed URL — use this in content bodies, never the display-time url), width, height, cost_usd per image.',
    updated_at = now()
WHERE name = 'media.generate_image';

COMMIT;
