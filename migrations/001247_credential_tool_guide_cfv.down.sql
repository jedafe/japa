-- Reverses 001247_credential_tool_guide_cfv.up.sql.
BEGIN;

-- Remove only untouched backfill rows. A CFV row whose value or timestamp
-- changed after the up migration may carry admin contribution and is
-- preserved rather than being destroyed by rollback.
DELETE FROM custom_field_values cfv
USING custom_fields f, custom_field_groups g, credential_pathways p
WHERE cfv.field_id = f.id
  AND f.group_id = g.id
  AND g.slug = 'guide_credential_fields'
  AND f.key = 'pathway_steps'
  AND cfv.entity_type = 'credential_pathway'
  AND cfv.entity_id = p.id
  AND cfv.created_at = cfv.updated_at
  AND cfv.value_json = p.pathway_steps;

DELETE FROM custom_field_group_assignments a
USING custom_field_groups g
WHERE a.group_id = g.id
  AND g.slug = 'guide_credential_fields'
  AND a.entity_class = 'jce_entity:credential_pathway';

DELETE FROM custom_field_entity_types
WHERE value = 'credential_pathway';

COMMIT;
