-- Reverse 001349_systemone_relevance_model_override: remove the seeded typed
-- model override. Operator customization is intentionally discarded on
-- rollback, matching the existing settings-seed migration convention.

BEGIN;

DELETE FROM system_settings
WHERE key = 'intel.relevance.systemone_model';

COMMIT;
