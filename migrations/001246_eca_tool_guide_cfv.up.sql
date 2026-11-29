-- 001246_eca_tool_guide_cfv.up.sql
-- §109 CFV/surface integration, mirroring the §97 attestation reference
-- implementation shipped in 001245. One logical ECA item projected through
-- editorial guides, the interactive tool, and JCE comparison. ECA has no wiki
-- surface per conventions/tool-surface-fit-matrix.md (procedural,
-- provider-centric knowledge fails the reading-fabric test).
--
-- 1) Register eca_guide as the tool entity type and expose the shared
--    guide_eca_fields schema to comparison through jce_entity.
-- 2) Backfill pathway_steps into CFV for the tool entity. The typed JSONB
--    column remains the admin-authored base/compatibility projection; public
--    reads overlay CFV with CFV winning.
--
-- eca_guides.guide_id already exists (001217) as the canonical editorial
-- link, so no link column or link backfill is needed here.
--
-- Ref: japaconnect-engineering/sections/109-eca-guide.md
-- Ref: japaconnect-engineering/conventions/tool-surface-fit-matrix.md

BEGIN;

INSERT INTO custom_field_entity_types (value, label, is_system, sort_order)
VALUES ('eca_guide', 'ECA Guide', true, 17)
ON CONFLICT (value) DO NOTHING;

INSERT INTO custom_field_group_assignments (group_id, entity_class, entity_id, position)
SELECT g.id, 'jce_entity:eca_guide', NULL, 0
FROM custom_field_groups g
WHERE g.slug = 'guide_eca_fields'
  AND NOT EXISTS (
      SELECT 1 FROM custom_field_group_assignments a
      WHERE a.group_id = g.id AND a.entity_class = 'jce_entity:eca_guide'
  );

-- Seed the community-editable structured field into CFV. ON CONFLICT preserves
-- any value already contributed through custom-field writes.
INSERT INTO custom_field_values (
    field_id, entity_type, entity_id, value_json, created_at, updated_at
)
SELECT f.id, 'eca_guide', p.id, p.pathway_steps, now(), now()
FROM eca_guides p
JOIN custom_field_groups g ON g.slug = 'guide_eca_fields'
JOIN custom_fields f ON f.group_id = g.id AND f.key = 'pathway_steps'
WHERE p.pathway_steps IS NOT NULL
ON CONFLICT (field_id, entity_type, entity_id) DO NOTHING;

COMMIT;
