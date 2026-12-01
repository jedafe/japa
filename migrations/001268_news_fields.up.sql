-- 001268_news_fields.up.sql
-- Seed the news_fields custom-field group so user-authored news posts collect
-- the same structured projection keys the intelligence pipeline writes for
-- extracted news records (title stays the canonical contents.title field).
-- The composer auto-discovers the group by the content_type:news assignment
-- and persists values in contents.field_values.
--
-- Ref: japaconnect-engineering/sections/14-content-type-system.md
-- Ref: internal/intelligence/extractor/schemas/news.go

BEGIN;

INSERT INTO custom_field_groups (id, name, slug, description, is_system)
VALUES (
	'00000000-0000-0000-0000-000000000268',
	'News Fields',
	'news_fields',
	'Structured fields for immigration and relocation news posts.',
	true
)
ON CONFLICT (slug) DO NOTHING;

INSERT INTO custom_field_group_assignments (group_id, entity_class, entity_id, position)
SELECT g.id, 'content_type:news', NULL, 0
FROM custom_field_groups g
WHERE g.slug = 'news_fields'
  AND NOT EXISTS (
      SELECT 1 FROM custom_field_group_assignments a
      WHERE a.group_id = g.id AND a.entity_class = 'content_type:news' AND a.entity_id IS NULL
  );

INSERT INTO custom_fields (group_id, label, key, field_type, options, placeholder, is_required, is_system, show_in_frontend, filterable, sortable, searchable, position)
SELECT g.id, 'Summary', 'summary', 'textarea', NULL,
	'Short factual summary of the news update', false, true, true, false, false, true, 1
FROM custom_field_groups g WHERE g.slug = 'news_fields'
ON CONFLICT (group_id, key) DO NOTHING;

INSERT INTO custom_fields (group_id, label, key, field_type, options, placeholder, is_required, is_system, show_in_frontend, filterable, sortable, searchable, position)
SELECT g.id, 'Published Date', 'published_date', 'date', NULL,
	NULL, false, true, true, true, true, false, 2
FROM custom_field_groups g WHERE g.slug = 'news_fields'
ON CONFLICT (group_id, key) DO NOTHING;

INSERT INTO custom_fields (group_id, label, key, field_type, options, placeholder, is_required, is_system, show_in_frontend, filterable, sortable, searchable, position)
SELECT g.id, 'Countries', 'countries', 'repeater', NULL,
	'Country code or name (e.g. NG or Nigeria)', false, true, true, true, false, true, 3
FROM custom_field_groups g WHERE g.slug = 'news_fields'
ON CONFLICT (group_id, key) DO NOTHING;

INSERT INTO custom_fields (group_id, label, key, field_type, options, placeholder, is_required, is_system, show_in_frontend, filterable, sortable, searchable, position)
SELECT g.id, 'Topics', 'topics', 'repeater', NULL,
	'e.g. immigration, visa, relocation', false, true, true, true, false, true, 4
FROM custom_field_groups g WHERE g.slug = 'news_fields'
ON CONFLICT (group_id, key) DO NOTHING;

INSERT INTO custom_fields (group_id, label, key, field_type, options, placeholder, is_required, is_system, show_in_frontend, filterable, sortable, searchable, position)
SELECT g.id, 'Key Points', 'key_points', 'repeater', NULL,
	'One key point per row', false, true, true, false, false, true, 5
FROM custom_field_groups g WHERE g.slug = 'news_fields'
ON CONFLICT (group_id, key) DO NOTHING;

INSERT INTO custom_fields (group_id, label, key, field_type, options, placeholder, is_required, is_system, show_in_frontend, filterable, sortable, searchable, position)
SELECT g.id, 'Original Article URL', 'article_url', 'url', NULL,
	'https://…', false, true, true, false, false, false, 6
FROM custom_field_groups g WHERE g.slug = 'news_fields'
ON CONFLICT (group_id, key) DO NOTHING;

INSERT INTO custom_fields (group_id, label, key, field_type, options, placeholder, is_required, is_system, show_in_frontend, filterable, sortable, searchable, position)
SELECT g.id, 'Source Author', 'author', 'text', NULL,
	'Original author or outlet byline', false, true, true, false, false, true, 7
FROM custom_field_groups g WHERE g.slug = 'news_fields'
ON CONFLICT (group_id, key) DO NOTHING;

COMMIT;
