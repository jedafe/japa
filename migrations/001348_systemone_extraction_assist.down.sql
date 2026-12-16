-- Reverse 001348_systemone_extraction_assist: remove the seeded rollout keys.
-- Operator customization of these keys is intentionally discarded on rollback,
-- matching the existing settings-seed migration convention.

BEGIN;

DELETE FROM system_settings
WHERE key IN (
    'intel.extraction_assist_backend',
    'intel.extraction_assist_model',
    'intel.extraction_assist_timeout_ms',
    'intel.extraction_assist_max_records',
    'intel.extraction_assist_max_fields',
    'intel.extraction_assist_max_evidence_chars',
    'intel.extraction_assist_support_threshold',
    'intel.extraction_assist_contradict_threshold'
);

COMMIT;
