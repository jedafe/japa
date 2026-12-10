-- 001325_read_tool_description_accuracy.up.sql
-- Correct read-tool descriptions to match the cross-surface read
-- enforcement shipped with the §103 amendment (2026-12-10): several
-- descriptions still promised the unrestricted administrative view to
-- every caller, which the handlers no longer serve. Descriptions are
-- the contract LLM callers plan against — they must describe what the
-- caller actually sees.

BEGIN;

UPDATE ai_tools
SET description = 'List documentation pages visible to the caller. Staff holding docs.admin see every page in any review status and audience; everyone else sees only published pages in audiences they may read (internal audiences — moderators, admin, superadmin — require the matching permission node).',
    updated_at = now()
WHERE name = 'docs.list';

UPDATE ai_tools
SET description = 'Read a single documentation page by ID, including its content, audience, review status, and nav position. Non-staff callers can read only published pages in audiences they may read; anything else returns doc_not_found.',
    updated_at = now()
WHERE name = 'docs.read';

UPDATE ai_tools
SET description = 'List learning tracks visible to the caller. Staff holding academy.admin.manage see all tracks including drafts; everyone else sees published tracks only.',
    updated_at = now()
WHERE name = 'academy.tracks.list';

UPDATE ai_tools
SET description = 'List lessons visible to the caller. Staff holding academy.admin.manage see all lessons including drafts; everyone else sees only published lessons whose parent track is also published.',
    updated_at = now()
WHERE name = 'academy.lessons.list';

UPDATE ai_tools
SET description = 'Read a comparison with its full items x dimensions value matrix. Returns the parent content metadata, items, dimensions, and all cell values. The backing content row visibility gate applies — drafts and non-public comparisons are readable only by their author or editorial staff. Content marked ai_exempt is blocked by the privacy gate.',
    updated_at = now()
WHERE name = 'comparison.read';

UPDATE ai_tools
SET description = 'List comparisons in the JCE directory with optional type, status, visibility, depth, space, and text filters plus sorting and pagination. Returns listing metadata (id, slug, title, status, visibility, depth, counts) — use comparison.read for the full matrix. Results are always constrained to what the caller may see: published public detailed comparisons, plus members-visibility comparisons for authenticated callers, plus the caller''s own rows at any status; the filter arguments narrow within that envelope. Defaults to published/public/detailed when no filters are given.',
    updated_at = now()
WHERE name = 'comparison.list';

UPDATE ai_tools
SET description = 'Read custom field values for an entity. Values marked ai_exempt are filtered out. For content entities the parent row visibility gate applies — field values of drafts or non-public content are readable only by the author or editorial staff.',
    updated_at = now()
WHERE name = 'custom_field_values.read';

UPDATE ai_tools
SET description = 'Post-write read-back verification: reports live state and every machine-checkable defect for a content row or an academy/wiki/docs entity. Entities the caller may not see verify as absent (exists: false) — verification never leaks their metadata.',
    updated_at = now()
WHERE name = 'publishing.verify';

COMMIT;
