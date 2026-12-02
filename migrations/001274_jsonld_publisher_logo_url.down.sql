-- 001274_jsonld_publisher_logo_url.down.sql
-- Restores the pre-migration publisher logo URL. Only rows still carrying the
-- post-migration value are rewritten.

BEGIN;

UPDATE content_type_jsonld_templates
SET template = REPLACE(template::text, 'https://japa.to/logos/logo-light.png', 'https://japa.to/logo.png')::jsonb,
    updated_at = now()
WHERE template::text LIKE '%"https://japa.to/logos/logo-light.png"%';

COMMIT;
