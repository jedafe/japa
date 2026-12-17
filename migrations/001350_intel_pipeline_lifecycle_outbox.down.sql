-- Reverse 001350_intel_pipeline_lifecycle_outbox. Dropping
-- intel_projection_links also reverses the backfill without rewriting the
-- legacy promoted_record_id column.

BEGIN;

DELETE FROM system_settings
WHERE key = 'intel.pipeline_outbox_batch';

DROP TABLE IF EXISTS intel_pipeline_outbox;
DROP TABLE IF EXISTS intel_projection_links;

ALTER TABLE intel_records
    DROP COLUMN IF EXISTS pipeline_generation;

COMMIT;
