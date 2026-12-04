-- 001252_oga9_locator_sync.down.sql
-- Drops the sync bookkeeping. Rows already synced from OGA9 keep their data
-- as native rows (sync_source reverts via the column drop — the data itself
-- is never destroyed by a rollback).

BEGIN;

DROP TABLE IF EXISTS oga9_sync_receipts;

ALTER TABLE community_organisations
    DROP COLUMN sync_source,
    DROP COLUMN oga9_org_id,
    DROP COLUMN oga9_slug,
    DROP COLUMN sync_meta,
    DROP COLUMN last_synced_at,
    DROP COLUMN sync_missing_count,
    DROP COLUMN pairing_credential_ref;

-- Restoring NOT NULL is only safe when no synced rows remain NULL; the
-- backfill turns NULLs into the legacy catch-all rather than failing.
UPDATE community_organisations SET origin_community = 'other' WHERE origin_community IS NULL;

ALTER TABLE community_organisations
    ALTER COLUMN origin_community SET NOT NULL;

COMMIT;
