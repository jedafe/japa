-- 001274_jsonld_publisher_logo_url.up.sql
-- Every seeded JSON-LD template references https://japa.to/logo.png as the
-- publisher logo, but no such file exists in the site static assets — the
-- real logo lives at /logos/logo-light.png (the configured appearance.logo_url
-- value). Google fetches publisher logos for Article/WebPage rich results, so
-- the dead URL suppresses the publisher treatment. Rewrite the URL inside any
-- template that still carries it; other admin customizations are untouched.

BEGIN;

UPDATE content_type_jsonld_templates
SET template = REPLACE(template::text, 'https://japa.to/logo.png', 'https://japa.to/logos/logo-light.png')::jsonb,
    updated_at = now()
WHERE template::text LIKE '%https://japa.to/logo.png%';

COMMIT;
