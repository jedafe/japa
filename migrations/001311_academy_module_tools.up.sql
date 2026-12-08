-- 001311_academy_module_tools.up.sql
-- Academy module tools (§103 "Academy Module Tools") — completes the
-- track → module → lesson chain for MCP clients; academy.lessons.create
-- requires a module_id that was previously undiscoverable through the
-- executor.

BEGIN;

INSERT INTO public.ai_tools (id, name, description, category, config, is_enabled, required_permission, created_at, updated_at)
VALUES
    ('a3110001-0000-4000-8000-000000000001', 'academy.modules.list',
     'List the modules of an academy track in sort order.',
     'agent_academy',
     '{"handler":"AcademyModulesList","is_blocked":false,"parameters":{"type":"object","required":["track_id"],"properties":{"track_id":{"type":"string","description":"Track UUID"}}},"description":"List modules of a track.","function_name":"academy.modules.list","requires_hitl":false,"reads_user_data":false,"writes_user_data":false}'::jsonb,
     true, 'academy.admin.manage', now(), now()),
    ('a3110001-0000-4000-8000-000000000002', 'academy.modules.create',
     'Create a module in an academy track.',
     'agent_academy',
     '{"handler":"AcademyModulesCreate","is_blocked":false,"parameters":{"type":"object","required":["track_id","title"],"properties":{"track_id":{"type":"string","description":"Track UUID"},"title":{"type":"string"},"slug":{"type":"string","description":"Optional slug — derived from title when omitted"},"description":{"type":"string"},"sort_order":{"type":"integer"}}},"description":"Create a module in a track.","function_name":"academy.modules.create","requires_hitl":false,"reads_user_data":false,"writes_user_data":true}'::jsonb,
     true, 'academy.admin.manage', now(), now()),
    ('a3110001-0000-4000-8000-000000000003', 'academy.modules.update',
     'Update a module title, description, or sort order. Omitted fields are left untouched.',
     'agent_academy',
     '{"handler":"AcademyModulesUpdate","is_blocked":false,"parameters":{"type":"object","required":["module_id"],"properties":{"module_id":{"type":"string","description":"Module UUID"},"title":{"type":"string"},"description":{"type":"string"},"sort_order":{"type":"integer"}}},"description":"Update a module.","function_name":"academy.modules.update","requires_hitl":false,"reads_user_data":false,"writes_user_data":true}'::jsonb,
     true, 'academy.admin.manage', now(), now()),
    ('a3110001-0000-4000-8000-000000000004', 'academy.modules.reorder',
     'Reorder the modules of a track — module_ids position equals array index.',
     'agent_academy',
     '{"handler":"AcademyModulesReorder","is_blocked":false,"parameters":{"type":"object","required":["track_id","module_ids"],"properties":{"track_id":{"type":"string","description":"Track UUID"},"module_ids":{"type":"array","items":{"type":"string"},"description":"Module UUIDs in desired order"}}},"description":"Reorder modules of a track.","function_name":"academy.modules.reorder","requires_hitl":false,"reads_user_data":false,"writes_user_data":true}'::jsonb,
     true, 'academy.admin.manage', now(), now()),
    ('a3110001-0000-4000-8000-000000000005', 'academy.modules.delete',
     'Delete a module. The database refuses deletion while lessons still reference the module.',
     'agent_academy',
     '{"handler":"AcademyModulesDelete","is_blocked":false,"parameters":{"type":"object","required":["module_id"],"properties":{"module_id":{"type":"string","description":"Module UUID"}}},"description":"Delete a module.","function_name":"academy.modules.delete","requires_hitl":false,"reads_user_data":false,"writes_user_data":true}'::jsonb,
     true, 'academy.admin.manage', now(), now())
ON CONFLICT (name) DO NOTHING;

COMMIT;
