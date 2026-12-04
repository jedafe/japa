-- 001248_step_identity_for_pathway_steps.up.sql
-- Stable step_id for community-patched pathway_steps repeaters
-- (conventions/guide-tool-binding.md — "Stable step identity").
--
-- 1) step_id on the two step-targeted community update tables — the
--    authoritative locator going forward; step_index stays as display
--    context.
-- 2) Backfill a uuid step_id into every object element missing one in
--    the typed pathway_steps columns AND the CFV value_json copies —
--    CFV wins on reads, so backfilling only the typed column would make
--    the ids invisible in practice.

ALTER TABLE public.attestation_community_updates
    ADD COLUMN IF NOT EXISTS step_id text;

ALTER TABLE public.eca_community_updates
    ADD COLUMN IF NOT EXISTS step_id text;

-- Typed columns (attestation_pathways, eca_guides). Guarded by EXISTS so
-- rows already fully identified are not rewritten.
UPDATE public.attestation_pathways p
SET pathway_steps = (
    SELECT jsonb_agg(
        CASE
            WHEN jsonb_typeof(elem) = 'object' AND NOT (elem ? 'step_id')
            THEN elem || jsonb_build_object('step_id', gen_random_uuid()::text)
            ELSE elem
        END
        ORDER BY ord
    )
    FROM jsonb_array_elements(p.pathway_steps) WITH ORDINALITY AS t(elem, ord)
)
WHERE jsonb_typeof(p.pathway_steps) = 'array'
  AND EXISTS (
    SELECT 1 FROM jsonb_array_elements(p.pathway_steps) e
    WHERE jsonb_typeof(e) = 'object' AND NOT (e ? 'step_id')
  );

UPDATE public.eca_guides g
SET pathway_steps = (
    SELECT jsonb_agg(
        CASE
            WHEN jsonb_typeof(elem) = 'object' AND NOT (elem ? 'step_id')
            THEN elem || jsonb_build_object('step_id', gen_random_uuid()::text)
            ELSE elem
        END
        ORDER BY ord
    )
    FROM jsonb_array_elements(g.pathway_steps) WITH ORDINALITY AS t(elem, ord)
)
WHERE jsonb_typeof(g.pathway_steps) = 'array'
  AND EXISTS (
    SELECT 1 FROM jsonb_array_elements(g.pathway_steps) e
    WHERE jsonb_typeof(e) = 'object' AND NOT (e ? 'step_id')
  );

-- CFV copies. The field_id resolution mirrors the runtime lookup:
-- group slug + field key.
UPDATE public.custom_field_values cfv
SET value_json = (
    SELECT jsonb_agg(
        CASE
            WHEN jsonb_typeof(elem) = 'object' AND NOT (elem ? 'step_id')
            THEN elem || jsonb_build_object('step_id', gen_random_uuid()::text)
            ELSE elem
        END
        ORDER BY ord
    )
    FROM jsonb_array_elements(cfv.value_json) WITH ORDINALITY AS t(elem, ord)
),
    updated_at = now()
FROM public.custom_fields f
JOIN public.custom_field_groups g ON g.id = f.group_id
WHERE cfv.field_id = f.id
  AND f.key = 'pathway_steps'
  AND g.slug IN ('guide_attestation_fields', 'guide_eca_fields')
  AND cfv.entity_type IN ('attestation_guide', 'eca_guide')
  AND jsonb_typeof(cfv.value_json) = 'array'
  AND EXISTS (
    SELECT 1 FROM jsonb_array_elements(cfv.value_json) e
    WHERE jsonb_typeof(e) = 'object' AND NOT (e ? 'step_id')
  );
