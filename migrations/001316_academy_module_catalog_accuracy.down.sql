BEGIN;

UPDATE ai_tools
SET description = 'Delete a module. The database refuses deletion while lessons still reference the module.'
WHERE name = 'academy.modules.delete';

UPDATE ai_tools
SET description = 'Reorder the modules of a track — module_ids position equals array index.'
WHERE name = 'academy.modules.reorder';

COMMIT;
