-- 001335_academy_agent_contract_parity.down.sql
-- Restores the pre-parity academy catalog descriptions and update required
-- arrays. The down state reintroduces the stale lesson-type vocabulary; it
-- exists only for migration rollback symmetry.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,lesson_type}',
        '{"type":"string","description":"Lesson type (text, video, quiz) — default text"}'::jsonb,
        false
    ),
    description = 'Create a lesson in a module. Requires learning.admin.manage. HITL-queued. module_id is required — lessons attach to modules.',
    updated_at = now()
WHERE name = 'academy.lessons.create';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,required}',
        '["lesson_id","title"]'::jsonb,
        false
    ),
    description = 'Update a lesson. Requires learning.admin.manage. HITL-queued.',
    updated_at = now()
WHERE name = 'academy.lessons.update';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,properties,lesson_type}',
        '{"type":"string","description":"New lesson type (optional)"}'::jsonb,
        false
    ),
    updated_at = now()
WHERE name = 'academy.lessons.update';

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{parameters,required}',
        '["track_id","title"]'::jsonb,
        false
    ),
    description = 'Update a learning track. Requires learning.admin.manage. HITL-queued.',
    updated_at = now()
WHERE name = 'academy.tracks.update';

COMMIT;
