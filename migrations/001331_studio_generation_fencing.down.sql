DROP INDEX IF EXISTS idx_contents_studio_job;
ALTER TABLE contents DROP COLUMN IF EXISTS studio_job_id;
ALTER TABLE studio_jobs DROP COLUMN IF EXISTS generation_started_at;
ALTER TABLE studio_jobs DROP COLUMN IF EXISTS generation_attempt_id;
