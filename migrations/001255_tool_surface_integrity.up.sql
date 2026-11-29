-- 001255_tool_surface_integrity.up.sql
-- Integrity follow-up for the guide/tool surface integration:
-- 1) one canonical editorial guide per ECA/credential tool row, matching the
--    attestation guide_content_id cardinality;
-- 2) constrain CFV provenance to the documented vocabulary;
-- 3) mark untouched migration-seeded pathway_steps rows as seed provenance.
--
-- If duplicate editorial links already exist, the unique index creation fails
-- loudly rather than silently discarding an editorial relationship. Operators
-- should reconcile the duplicate guide rows and rerun the migration.

BEGIN;

CREATE UNIQUE INDEX IF NOT EXISTS eca_guides_guide_id_key
    ON public.eca_guides (guide_id)
    WHERE guide_id IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS credential_pathways_guide_id_key
    ON public.credential_pathways (guide_id)
    WHERE guide_id IS NOT NULL;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'custom_field_values_source_check'
    ) THEN
        ALTER TABLE public.custom_field_values
            ADD CONSTRAINT custom_field_values_source_check
            CHECK (source IS NULL OR source IN ('seed', 'editorial', 'admin', 'community', 'wiki'));
    END IF;
END $$;

-- Rows inserted by 001245/001246 in their original, never-updated state are
-- the migration seeds. NULL is still treated as overwritable legacy data;
-- this backfill improves auditability without changing protection behavior.
UPDATE public.custom_field_values cfv
SET source = 'seed'
FROM public.custom_fields f
JOIN public.custom_field_groups g ON g.id = f.group_id
WHERE cfv.field_id = f.id
  AND f.key = 'pathway_steps'
  AND cfv.entity_type IN ('attestation_guide', 'eca_guide', 'credential_pathway')
  AND cfv.source IS NULL
  AND cfv.created_at = cfv.updated_at;

COMMIT;
