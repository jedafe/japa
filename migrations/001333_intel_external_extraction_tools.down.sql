-- 001333_intel_external_extraction_tools.down.sql
--
-- Remove the three external-extraction agent tools. The reused permission
-- nodes (intel.review.view, intel.review.edit) are left in place — they
-- predate this migration and gate other surfaces.

DELETE FROM public.ai_tools
WHERE name IN ('intel.raw_document.get', 'intel.extraction_schema.get', 'intel.extract_external');
