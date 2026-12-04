-- Reverse 001288_field_permission_matrix_backfill. Rows inserted by the up
-- migration carry an exact source marker, so rollback cannot remove
-- pre-existing manual or seed grants that happen to match the matrix.

BEGIN;

DELETE FROM custom_field_permissions
WHERE source = 'migration:001288_field_permission_matrix_backfill';

COMMIT;
