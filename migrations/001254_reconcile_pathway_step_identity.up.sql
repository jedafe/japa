-- 001254_reconcile_pathway_step_identity.up.sql
-- Reconcile typed/CFV pathway_steps step_id values. 001248 backfilled the
-- two copies in separate UPDATE statements, so legacy rows received different
-- random locators even though CFV is the canonical public projection. Choose
-- the CFV locator when present (falling back to the typed locator, then one
-- freshly generated locator) and write the same locator to both copies.
--
-- Every UPDATE is guarded by a real mismatch check: rows whose locators
-- already agree (everything written after the converged-write integration)
-- are not rewritten and keep their original updated_at — byte-identical
-- rewrites would churn row versions on large JSONB columns and falsify
-- updated_at freshness for no effect.

BEGIN;

CREATE TEMPORARY TABLE step_identity_map AS
WITH step_rows AS (
    SELECT 'attestation_guide'::text AS entity_type, p.id AS entity_id,
           p.pathway_steps AS typed_steps, cfv.value_json AS cfv_steps
    FROM public.attestation_pathways p
    LEFT JOIN public.custom_field_groups g ON g.slug = 'guide_attestation_fields'
    LEFT JOIN public.custom_fields f ON f.group_id = g.id AND f.key = 'pathway_steps'
    LEFT JOIN public.custom_field_values cfv
      ON cfv.field_id = f.id AND cfv.entity_type = 'attestation_guide' AND cfv.entity_id = p.id
    WHERE jsonb_typeof(p.pathway_steps) = 'array'

    UNION ALL

    SELECT 'eca_guide'::text AS entity_type, p.id AS entity_id,
           p.pathway_steps AS typed_steps, cfv.value_json AS cfv_steps
    FROM public.eca_guides p
    LEFT JOIN public.custom_field_groups g ON g.slug = 'guide_eca_fields'
    LEFT JOIN public.custom_fields f ON f.group_id = g.id AND f.key = 'pathway_steps'
    LEFT JOIN public.custom_field_values cfv
      ON cfv.field_id = f.id AND cfv.entity_type = 'eca_guide' AND cfv.entity_id = p.id
    WHERE jsonb_typeof(p.pathway_steps) = 'array'
), elements AS (
    SELECT sr.entity_type, sr.entity_id, e.ord,
           COALESCE(
               NULLIF(e.cfv_elem ->> 'step_id', ''),
               NULLIF(e.typed_elem ->> 'step_id', ''),
               gen_random_uuid()::text
           ) AS step_id
    FROM step_rows sr
    CROSS JOIN LATERAL (
        SELECT t.ord,
               t.elem AS typed_elem,
               CASE
                   WHEN jsonb_typeof(sr.cfv_steps) = 'array'
                    AND jsonb_array_length(sr.cfv_steps) >= t.ord
                   THEN sr.cfv_steps -> ((t.ord - 1)::int)
                   ELSE NULL
               END AS cfv_elem
        FROM jsonb_array_elements(sr.typed_steps) WITH ORDINALITY AS t(elem, ord)
    ) e
    WHERE jsonb_typeof(e.typed_elem) = 'object'
)
SELECT * FROM elements;

UPDATE public.attestation_pathways p
SET pathway_steps = (
    SELECT jsonb_agg(
        CASE
            WHEN m.step_id IS NOT NULL
            THEN e.elem || jsonb_build_object('step_id', m.step_id)
            ELSE e.elem
        END
        ORDER BY e.ord
    )
    FROM jsonb_array_elements(p.pathway_steps) WITH ORDINALITY AS e(elem, ord)
    LEFT JOIN step_identity_map m
      ON m.entity_type = 'attestation_guide'
     AND m.entity_id = p.id
     AND m.ord = e.ord
),
    updated_at = now()
WHERE EXISTS (
    -- Rewrite only when at least one step locator actually differs from the
    -- canonical choice. Missing/empty locators normalize to '' and therefore
    -- always mismatch the non-empty canonical id, so they are backfilled.
    SELECT 1
    FROM jsonb_array_elements(p.pathway_steps) WITH ORDINALITY AS e(elem, ord)
    JOIN step_identity_map m
      ON m.entity_type = 'attestation_guide'
     AND m.entity_id = p.id
     AND m.ord = e.ord
    WHERE COALESCE(NULLIF(e.elem ->> 'step_id', ''), '') <> m.step_id
);

UPDATE public.eca_guides p
SET pathway_steps = (
    SELECT jsonb_agg(
        CASE
            WHEN m.step_id IS NOT NULL
            THEN e.elem || jsonb_build_object('step_id', m.step_id)
            ELSE e.elem
        END
        ORDER BY e.ord
    )
    FROM jsonb_array_elements(p.pathway_steps) WITH ORDINALITY AS e(elem, ord)
    LEFT JOIN step_identity_map m
      ON m.entity_type = 'eca_guide'
     AND m.entity_id = p.id
     AND m.ord = e.ord
),
    updated_at = now()
WHERE EXISTS (
    SELECT 1
    FROM jsonb_array_elements(p.pathway_steps) WITH ORDINALITY AS e(elem, ord)
    JOIN step_identity_map m
      ON m.entity_type = 'eca_guide'
     AND m.entity_id = p.id
     AND m.ord = e.ord
    WHERE COALESCE(NULLIF(e.elem ->> 'step_id', ''), '') <> m.step_id
);

UPDATE public.custom_field_values cfv
SET value_json = (
    SELECT jsonb_agg(
        CASE
            WHEN m.step_id IS NOT NULL AND jsonb_typeof(e.elem) = 'object'
            THEN e.elem || jsonb_build_object('step_id', m.step_id)
            ELSE e.elem
        END
        ORDER BY e.ord
    )
    FROM jsonb_array_elements(cfv.value_json) WITH ORDINALITY AS e(elem, ord)
    LEFT JOIN step_identity_map m
      ON m.entity_type = cfv.entity_type
     AND m.entity_id = cfv.entity_id
     AND m.ord = e.ord
),
    updated_at = now()
FROM public.custom_fields f
JOIN public.custom_field_groups g ON g.id = f.group_id
WHERE cfv.field_id = f.id
  AND f.key = 'pathway_steps'
  AND ((g.slug = 'guide_attestation_fields' AND cfv.entity_type = 'attestation_guide')
    OR (g.slug = 'guide_eca_fields' AND cfv.entity_type = 'eca_guide'))
  AND jsonb_typeof(cfv.value_json) = 'array'
  AND EXISTS (
    SELECT 1
    FROM jsonb_array_elements(cfv.value_json) WITH ORDINALITY AS e(elem, ord)
    JOIN step_identity_map m
      ON m.entity_type = cfv.entity_type
     AND m.entity_id = cfv.entity_id
     AND m.ord = e.ord
    WHERE jsonb_typeof(e.elem) = 'object'
      AND COALESCE(NULLIF(e.elem ->> 'step_id', ''), '') <> m.step_id
  );

DROP TABLE step_identity_map;

COMMIT;
