-- ADR-076 ownership-claim CAS amendment: the generation claim stamps the
-- executing asynq task's ID so that error retries and crash redeliveries
-- (same task ID, per asynq's stable-ID guarantee) can re-claim a job left
-- in 'generating', while foreign duplicate chains still cannot.
ALTER TABLE studio_jobs ADD COLUMN IF NOT EXISTS generation_task_id text;
