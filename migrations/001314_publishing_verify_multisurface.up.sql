-- 001314_publishing_verify_multisurface.up.sql
-- publishing.verify multi-surface args (§103 "Multi-Surface
-- publishing.verify"): entity_type + entity_id for academy/docs entities,
-- space_slug + page_slug for wiki pages. content_id stays as-is.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,entity_type}',
    '{"type":"string","description":"Surface entity to verify: academy_track, academy_module, academy_lesson, wiki_page, docs_page — omit for content","enum":["academy_track","academy_module","academy_lesson","wiki_page","docs_page"]}'::jsonb, true),
    updated_at = now()
WHERE name = 'publishing.verify';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,entity_id}',
    '{"type":"string","description":"Entity UUID for academy/docs entity types"}'::jsonb, true),
    updated_at = now()
WHERE name = 'publishing.verify';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,space_slug}',
    '{"type":"string","description":"Wiki space slug — required with entity_type=wiki_page"}'::jsonb, true),
    updated_at = now()
WHERE name = 'publishing.verify';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,page_slug}',
    '{"type":"string","description":"Wiki page slug — required with entity_type=wiki_page"}'::jsonb, true),
    updated_at = now()
WHERE name = 'publishing.verify';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,required}', '[]'::jsonb, false),
    updated_at = now()
WHERE name = 'publishing.verify';

COMMIT;
