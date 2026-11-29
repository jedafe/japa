-- 001255_tool_surface_integrity.up.sql
-- Integrity follow-up for the guide/tool surface integration:
-- 1) one canonical editorial guide per ECA/credential tool row, matching the
--    attestation guide_content_id cardinality;
-- 2) constrain CFV provenance to the documented vocabulary;
-- 3) label pre-provenance pathway_steps rows as seed provenance;
-- 4) drop the non-unique ECA guide_id index the unique constraint replaces.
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

-- The unique index covers every lookup the non-unique partial index served;
-- keeping both would double the write cost on eca_guides forever.
DROP INDEX IF EXISTS public.idx_eca_guides_guide_id;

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

-- Every NULL-source pathway_steps row for the guide tools predates provenance
-- annotation (001249) — production is entirely pre-provenance at deploy time,
-- so these rows are the 001245-001247 migration seeds by construction. A
-- pristine-timestamp heuristic cannot identify them: 001254 legitimately
-- rewrites the mismatched legacy rows first, bumping updated_at. 'seed' is
-- therefore the best-fit label for all of them. This is protection-neutral in
-- every case — guideprop treats NULL and 'seed' identically (both
-- overwritable) — so even a hypothetical pre-provenance community correction
-- keeps exactly the overwrite behavior it already had as NULL.
UPDATE public.custom_field_values cfv
SET source = 'seed'
FROM public.custom_fields f
JOIN public.custom_field_groups g ON g.id = f.group_id
WHERE cfv.field_id = f.id
  AND f.key = 'pathway_steps'
  AND cfv.entity_type IN ('attestation_guide', 'eca_guide', 'credential_pathway')
  AND cfv.source IS NULL;

COMMIT;
