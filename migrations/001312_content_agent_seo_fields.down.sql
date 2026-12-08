BEGIN;

UPDATE ai_tools
SET config = jsonb_set(
    config,
    '{parameters,properties}',
    ((config->'parameters'->'properties')
      - 'meta_title' - 'meta_description' - 'og_image_url' - 'seo_indexable' - 'featured_image_id'),
    false
),
    updated_at = now()
WHERE name IN ('content.create', 'content.update');

COMMIT;
