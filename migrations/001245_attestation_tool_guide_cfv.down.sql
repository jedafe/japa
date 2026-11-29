-- Reverses 001245_attestation_tool_guide_cfv.up.sql.
BEGIN;

-- Remove only untouched backfill rows. A CFV row whose value or timestamp
-- changed after the up migration may carry community/admin contribution and is
-- preserved rather than being destroyed by rollback.
DELETE FROM custom_field_values cfv
USING custom_fields f, custom_field_groups g, attestation_pathways p
WHERE cfv.field_id = f.id
  AND f.group_id = g.id
  AND g.slug = 'guide_attestation_fields'
  AND f.key = 'pathway_steps'
  AND cfv.entity_type = 'attestation_guide'
  AND cfv.entity_id = p.id
  AND cfv.created_at = cfv.updated_at
  AND cfv.value_json = p.pathway_steps;

DELETE FROM custom_field_group_assignments a
USING custom_field_groups g
WHERE a.group_id = g.id
  AND g.slug = 'guide_attestation_fields'
  AND a.entity_class = 'jce_entity:attestation_guide';

DELETE FROM custom_field_entity_types
WHERE value = 'attestation_guide';

DROP INDEX IF EXISTS attestation_pathways_guide_content_id_key;

ALTER TABLE public.attestation_pathways
    DROP CONSTRAINT IF EXISTS attestation_pathways_guide_content_id_fkey;

ALTER TABLE public.attestation_pathways
    DROP COLUMN IF EXISTS guide_content_id;

COMMIT;
