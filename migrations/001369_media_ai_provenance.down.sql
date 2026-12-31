-- 001369 down
BEGIN;

ALTER TABLE media DROP COLUMN provenance;
ALTER TABLE ai_usage_log DROP COLUMN meta;

COMMIT;
