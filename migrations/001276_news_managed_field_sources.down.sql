-- 001276_news_managed_field_sources.down.sql

BEGIN;

UPDATE custom_fields cf
SET options = NULL,
    placeholder = CASE cf.key
      WHEN 'countries' THEN 'Country code or name (e.g. NG or Nigeria)'
      WHEN 'topics' THEN 'e.g. immigration, visa, relocation'
      ELSE cf.placeholder
    END
FROM custom_field_groups g
WHERE cf.group_id = g.id
  AND g.slug = 'news_fields'
  AND cf.key IN ('countries', 'topics')
  AND cf.field_type = 'repeater';

COMMIT;
