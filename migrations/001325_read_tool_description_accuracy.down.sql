-- 001325_read_tool_description_accuracy.down.sql
-- Restore the pre-correction descriptions.

BEGIN;

UPDATE ai_tools SET description = 'List all documentation pages (any status, any audience — admin view).', updated_at = now() WHERE name = 'docs.list';
UPDATE ai_tools SET description = 'Read a single documentation page by ID, including its content, audience, review status, and nav position.', updated_at = now() WHERE name = 'docs.read';
UPDATE ai_tools SET description = 'List all learning tracks (admin view, including drafts).', updated_at = now() WHERE name = 'academy.tracks.list';
UPDATE ai_tools SET description = 'List all lessons (admin view, including drafts).', updated_at = now() WHERE name = 'academy.lessons.list';
UPDATE ai_tools SET description = 'Read a comparison with its full items x dimensions value matrix. Returns the parent content metadata, items, dimensions, and all cell values. Content marked ai_exempt is blocked by the privacy gate.', updated_at = now() WHERE name = 'comparison.read';
UPDATE ai_tools SET description = 'List comparisons in the JCE directory with optional type, status, visibility, depth, space, and text filters plus sorting and pagination. Returns listing metadata (id, slug, title, status, visibility, depth, counts) — use comparison.read for the full matrix. Defaults to published/public/detailed when no filters are given.', updated_at = now() WHERE name = 'comparison.list';
UPDATE ai_tools SET description = 'Read custom field values for an entity. Values marked ai_exempt are filtered out.', updated_at = now() WHERE name = 'custom_field_values.read';
UPDATE ai_tools SET description = 'Post-write read-back verification for a content row: reports live state, visibility, body presence, field values, and every machine-checkable defect.', updated_at = now() WHERE name = 'publishing.verify';

COMMIT;
