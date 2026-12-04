-- Irreversible semantic backfill: rows that previously had no metadata have
-- no reliable pre-migration depth/config state to restore. The inserted rows
-- are required by the canonical comparison read model, so rollback is a no-op.

BEGIN;
-- no-op
COMMIT;
