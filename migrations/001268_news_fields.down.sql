-- 001268_news_fields.down.sql

BEGIN;

DELETE FROM custom_field_group_assignments
WHERE group_id IN (SELECT id FROM custom_field_groups WHERE slug = 'news_fields');

DELETE FROM custom_fields
WHERE group_id IN (SELECT id FROM custom_field_groups WHERE slug = 'news_fields');

DELETE FROM custom_field_groups
WHERE slug = 'news_fields';

COMMIT;
