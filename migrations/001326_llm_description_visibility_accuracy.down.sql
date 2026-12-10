-- 001326_llm_description_visibility_accuracy.down.sql
-- Restore the pre-correction config descriptions.

BEGIN;

UPDATE ai_tools SET config = jsonb_set(config, '{description}', '"List all documentation pages."'::jsonb, false), updated_at = now() WHERE name = 'docs.list';
UPDATE ai_tools SET config = jsonb_set(config, '{description}', '"Read a documentation page by ID."'::jsonb, false), updated_at = now() WHERE name = 'docs.read';
UPDATE ai_tools SET config = jsonb_set(config, '{description}', '"List all learning tracks."'::jsonb, false), updated_at = now() WHERE name = 'academy.tracks.list';
UPDATE ai_tools SET config = jsonb_set(config, '{description}', '"List all lessons."'::jsonb, false), updated_at = now() WHERE name = 'academy.lessons.list';
UPDATE ai_tools SET config = jsonb_set(config, '{description}', '"Read a comparison with its full value matrix."'::jsonb, false), updated_at = now() WHERE name = 'comparison.read';
UPDATE ai_tools SET config = jsonb_set(config, '{description}', '"Read custom field values for an entity (privacy-filtered)."'::jsonb, false), updated_at = now() WHERE name = 'custom_field_values.read';
UPDATE ai_tools SET config = jsonb_set(config, '{description}', '"Read back a content row and verify its publish state."'::jsonb, false), updated_at = now() WHERE name = 'publishing.verify';

COMMIT;
