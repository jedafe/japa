-- 001312_content_agent_seo_fields.up.sql
-- content.create / content.update schema exposure: the handlers and the
-- content store input contract already carry meta_title, meta_description,
-- og_image_url, seo_indexable, and featured_image_id, but the advertised
-- agent schemas never listed them — MCP/LLM callers could not discover
-- the SEO/featured-image surface. Advertise them now that the bridge
-- passes them through.

BEGIN;
UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,meta_title}',
    '{"type":"string","description":"SEO meta title override — defaults to the content title when omitted"}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.create';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,meta_description}',
    '{"type":"string","description":"SEO meta description override"}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.create';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,og_image_url}',
    '{"type":"string","description":"Open Graph image URL for social previews"}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.create';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,seo_indexable}',
    '{"type":"boolean","description":"Whether search engines may index this content — defaults to true"}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.create';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,featured_image_id}',
    '{"type":"string","description":"Media library UUID of the featured image"}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.create';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,meta_title}',
    '{"type":"string","description":"SEO meta title override — defaults to the content title when omitted"}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.update';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,meta_description}',
    '{"type":"string","description":"SEO meta description override"}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.update';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,og_image_url}',
    '{"type":"string","description":"Open Graph image URL for social previews"}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.update';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,seo_indexable}',
    '{"type":"boolean","description":"Whether search engines may index this content — defaults to true"}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.update';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,featured_image_id}',
    '{"type":"string","description":"Media library UUID of the featured image"}'::jsonb, true),
    updated_at = now()
WHERE name = 'content.update';

COMMIT;
