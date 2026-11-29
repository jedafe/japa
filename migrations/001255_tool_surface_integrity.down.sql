-- 001255_tool_surface_integrity.down.sql
-- Reverses the schema-side integrity additions. The seed provenance backfill
-- is intentionally left in place: resetting it to NULL would falsify audit
-- metadata and cannot reconstruct rows' pre-backfill uncertainty.

BEGIN;

DROP INDEX IF EXISTS eca_guides_guide_id_key;
DROP INDEX IF EXISTS credential_pathways_guide_id_key;

ALTER TABLE public.custom_field_values
    DROP CONSTRAINT IF EXISTS custom_field_values_source_check;

COMMIT;
