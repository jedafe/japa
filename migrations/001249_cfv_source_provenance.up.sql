-- 001249_cfv_source_provenance.up.sql
-- Provenance for custom field values (conventions/guide-tool-binding.md —
-- "Editorial propagation post-publication"). NULL rows are pre-provenance
-- legacy; the propagation protection rule treats them as overwritable.
-- Writers annotate going forward: seed / editorial / admin / community / wiki.
ALTER TABLE public.custom_field_values
    ADD COLUMN IF NOT EXISTS source text;
