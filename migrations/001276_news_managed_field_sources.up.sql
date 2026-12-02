-- 001276_news_managed_field_sources.up.sql
-- §14 news composer fields keep their string[] repeater storage shape, but
-- their row values now come from managed platform sources instead of free
-- text: countries use geo country codes and topics use canonical tag slugs.

BEGIN;

UPDATE custom_fields cf
SET options = '{"source":"geo_countries"}'::jsonb,
    placeholder = 'Search countries…'
FROM custom_field_groups g
WHERE cf.group_id = g.id
  AND g.slug = 'news_fields'
  AND cf.key = 'countries'
  AND cf.field_type = 'repeater';

UPDATE custom_fields cf
SET options = '{"source":"tags"}'::jsonb,
    placeholder = 'Search tags…'
FROM custom_field_groups g
WHERE cf.group_id = g.id
  AND g.slug = 'news_fields'
  AND cf.key = 'topics'
  AND cf.field_type = 'repeater';

COMMIT;
