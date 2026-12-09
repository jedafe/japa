-- 001316_academy_module_catalog_accuracy.up.sql
-- Catalog description corrections after the review hardening pass:
-- 1. academy.modules.delete is refused BY THE HANDLER while lessons
--    remain — the academy_lessons module FK is ON DELETE CASCADE, so an
--    unguarded delete would cascade-destroy lessons. The previous
--    description claimed the database refuses, which was never true.
-- 2. academy.modules.reorder validates track membership of every module
--    before writing any position.

BEGIN;

UPDATE ai_tools
SET description = 'Delete a module. Refused while lessons remain in the module — move or delete the lessons first (the lessons FK cascades, so this guard prevents data loss).'
WHERE name = 'academy.modules.delete';

UPDATE ai_tools
SET description = 'Reorder the modules of a track — module_ids position equals array index. Every module must belong to the track; validation completes before any position is written.'
WHERE name = 'academy.modules.reorder';

COMMIT;
