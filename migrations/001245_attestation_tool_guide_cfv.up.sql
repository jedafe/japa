-- 001245_attestation_tool_guide_cfv.up.sql
-- §97 CFV/four-surface integration: one logical attestation item projected
-- through editorial guides, the interactive tool, wiki contribution, and JCE.
--
-- 1) Register attestation_guide as the tool entity type and expose the shared
--    guide_attestation_fields schema to wiki/JCE through jce_entity.
-- 2) Add attestation_pathways.guide_content_id as the canonical editorial
--    link. Legacy field_values.pathway_id and natural-key matching remain
--    fallback resolution only.
-- 3) Backfill pathway_steps into CFV for the tool entity. The typed JSONB
--    column remains the admin-authored base/compatibility projection; public
--    reads overlay CFV with CFV winning.
--
-- Ref: japaconnect-engineering/sections/97-attestation-guide.md
-- Ref: japaconnect-engineering/sections/80-destination-wiki.md

BEGIN;

ALTER TABLE public.attestation_pathways
    ADD COLUMN IF NOT EXISTS guide_content_id uuid;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conname = 'attestation_pathways_guide_content_id_fkey'
    ) THEN
        ALTER TABLE public.attestation_pathways
            ADD CONSTRAINT attestation_pathways_guide_content_id_fkey
            FOREIGN KEY (guide_content_id)
            REFERENCES public.contents(id)
            ON DELETE SET NULL;
    END IF;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS attestation_pathways_guide_content_id_key
    ON public.attestation_pathways (guide_content_id)
    WHERE guide_content_id IS NOT NULL;

INSERT INTO custom_field_entity_types (value, label, is_system, sort_order)
VALUES ('attestation_guide', 'Attestation Pathway', true, 15)
ON CONFLICT (value) DO NOTHING;

INSERT INTO custom_field_group_assignments (group_id, entity_class, entity_id, position)
SELECT g.id, 'jce_entity:attestation_guide', NULL, 0
FROM custom_field_groups g
WHERE g.slug = 'guide_attestation_fields'
  AND NOT EXISTS (
      SELECT 1 FROM custom_field_group_assignments a
      WHERE a.group_id = g.id AND a.entity_class = 'jce_entity:attestation_guide'
  );

-- Explicit legacy links win during the canonical-link backfill. If multiple
-- guides claim one pathway, the oldest deterministic guide becomes canonical;
-- the others remain editorial duplicates discoverable through fallback logic.
WITH ranked AS (
    SELECT p.id AS pathway_id, c.id AS content_id,
           row_number() OVER (PARTITION BY p.id ORDER BY CASE WHEN c.status = 'published' THEN 0 ELSE 1 END, c.created_at, c.id) AS rn
    FROM attestation_pathways p
    JOIN contents c
      ON c.content_type = 'guide'
     AND c.guide_category = 'attestation'
     AND c.deleted_at IS NULL
     AND c.field_values->>'pathway_id' = p.id::text
)
UPDATE attestation_pathways p
SET guide_content_id = r.content_id
FROM ranked r
WHERE p.id = r.pathway_id
  AND r.rn = 1
  AND p.guide_content_id IS NULL;

-- Natural-key backfill for guides without an explicit pathway_id. Geo codes
-- in editorial field_values resolve through the pathway's country spaces.
WITH ranked AS (
    SELECT p.id AS pathway_id, c.id AS content_id,
           row_number() OVER (PARTITION BY p.id ORDER BY CASE WHEN c.status = 'published' THEN 0 ELSE 1 END, c.created_at, c.id) AS rn
    FROM attestation_pathways p
    JOIN spaces iss ON iss.id = p.issuing_space_id
    JOIN spaces dest ON dest.id = p.destination_space_id
    JOIN contents c
      ON c.content_type = 'guide'
     AND c.guide_category = 'attestation'
     AND c.deleted_at IS NULL
     AND COALESCE(BTRIM(c.field_values->>'pathway_id'), '') = ''
     AND lower(c.field_values->>'document_type') = lower(p.document_type)
     AND upper(c.field_values->>'issuing_country') = upper(iss.geo_code)
     AND upper(c.field_values->>'destination_country') = upper(dest.geo_code)
)
UPDATE attestation_pathways p
SET guide_content_id = r.content_id
FROM ranked r
WHERE p.id = r.pathway_id
  AND r.rn = 1
  AND p.guide_content_id IS NULL;

-- Seed the community-editable structured field into CFV. ON CONFLICT preserves
-- any value already contributed through wiki/custom-field writes.
INSERT INTO custom_field_values (
    field_id, entity_type, entity_id, value_json, created_at, updated_at
)
SELECT f.id, 'attestation_guide', p.id, p.pathway_steps, now(), now()
FROM attestation_pathways p
JOIN custom_field_groups g ON g.slug = 'guide_attestation_fields'
JOIN custom_fields f ON f.group_id = g.id AND f.key = 'pathway_steps'
WHERE p.pathway_steps IS NOT NULL
ON CONFLICT (field_id, entity_type, entity_id) DO NOTHING;

COMMIT;
