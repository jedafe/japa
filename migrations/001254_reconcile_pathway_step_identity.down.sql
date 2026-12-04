-- 001254_reconcile_pathway_step_identity.down.sql
-- Data correction is irreversible: the pre-fix random locator pairs were not
-- captured anywhere durable, and restoring them would reintroduce the defect
-- or overwrite post-fix community edits. This statement intentionally leaves
-- reconciled step identity in place.
SELECT 1;
