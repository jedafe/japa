-- 001326_llm_description_visibility_accuracy.up.sql
-- Correct the LLM-facing config descriptions that promise "all" rows to
-- every caller after cross-surface read enforcement shipped: non-staff
-- callers see the visibility-filtered view, and a listing contract that
-- says "all" teaches agents to expect rows the gate correctly hides.
-- Kept terse by design — these strings ship inside LLM tool listings.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(config, '{description}', '"List documentation pages visible to you — published pages in audiences you may read; staff holding docs.admin see every page."'::jsonb, false),
    updated_at = now()
WHERE name = 'docs.list';

UPDATE ai_tools
SET config = jsonb_set(config, '{description}', '"Read a documentation page by ID. Non-staff callers can read published pages in audiences they may read only; anything else returns doc_not_found."'::jsonb, false),
    updated_at = now()
WHERE name = 'docs.read';

UPDATE ai_tools
SET config = jsonb_set(config, '{description}', '"List learning tracks visible to you — published tracks; staff holding academy.admin.manage also see drafts."'::jsonb, false),
    updated_at = now()
WHERE name = 'academy.tracks.list';

UPDATE ai_tools
SET config = jsonb_set(config, '{description}', '"List lessons visible to you — published lessons inside published tracks; staff holding academy.admin.manage also see drafts."'::jsonb, false),
    updated_at = now()
WHERE name = 'academy.lessons.list';

UPDATE ai_tools
SET config = jsonb_set(config, '{description}', '"Read a comparison with its full value matrix. Invisible backing content (drafts, non-public) reads as comparison_not_found unless you are the author or editorial staff."'::jsonb, false),
    updated_at = now()
WHERE name = 'comparison.read';

UPDATE ai_tools
SET config = jsonb_set(config, '{description}', '"Read custom field values for an entity (privacy-filtered). For content entities the parent row must be visible to you."'::jsonb, false),
    updated_at = now()
WHERE name = 'custom_field_values.read';

UPDATE ai_tools
SET config = jsonb_set(config, '{description}', '"Read back an entity and verify its publish state. Entities you may not see verify as absent (exists: false)."'::jsonb, false),
    updated_at = now()
WHERE name = 'publishing.verify';

COMMIT;
