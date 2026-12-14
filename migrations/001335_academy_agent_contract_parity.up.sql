-- 001335_academy_agent_contract_parity.up.sql
-- Academy agent lesson/update contract parity (§103 amendment, 2026-12-14).
--
-- The Phase 9 catalog still taught MCP callers that lesson_type was
-- text/video/quiz with a text default. The platform vocabulary is now the
-- §36 player/authoring vocabulary and article is the default. The update
-- schemas also required title even though the tools mirror sparse PATCH
-- semantics: only the entity id is required and omitted fields preserve
-- stored values.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,lesson_type}',
        '{"type":"string","description":"Lesson type — defaults to article when omitted","enum":["article","video","quiz","checklist","youtube","screencast","document","audio","link"]}'::jsonb,
        false
    ),
    description = 'Create a lesson in a module. Requires academy.admin.manage. module_id is required — lessons attach to modules. lesson_type uses the current academy vocabulary and defaults to article.',
    updated_at = now()
WHERE name = 'academy.lessons.create';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,required}',
        '["lesson_id"]'::jsonb,
        false
    ),
    description = 'Update a lesson with sparse PATCH semantics. Requires academy.admin.manage. Only lesson_id is required; omitted fields leave stored values untouched. media_id is tri-state: omit to preserve, empty string to detach, UUID to replace.',
    updated_at = now()
WHERE name = 'academy.lessons.update';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,lesson_type}',
        '{"type":"string","description":"New lesson type — omit to leave unchanged","enum":["article","video","quiz","checklist","youtube","screencast","document","audio","link"]}'::jsonb,
        false
    ),
    updated_at = now()
WHERE name = 'academy.lessons.update';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,required}',
        '["track_id"]'::jsonb,
        false
    ),
    description = 'Update an academy track with sparse PATCH semantics. Requires academy.admin.manage. Only track_id is required; omitted fields leave stored values untouched.',
    updated_at = now()
WHERE name = 'academy.tracks.update';

COMMIT;
