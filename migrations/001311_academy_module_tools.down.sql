BEGIN;
DELETE FROM public.ai_tools WHERE name IN (
    'academy.modules.list', 'academy.modules.create', 'academy.modules.update',
    'academy.modules.reorder', 'academy.modules.delete');
COMMIT;
