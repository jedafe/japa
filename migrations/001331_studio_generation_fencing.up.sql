-- ADR-076 final hardening: execution fencing and staleness reclamation.
-- generation_attempt_id: unique per generation execution — terminal writes
-- carry it as a fence so zombie executions (partitioned or reclaimed) can
-- never corrupt job state. generation_started_at: the claim timestamp the
-- studio:reclaim_stale sweep measures staleness against.
ALTER TABLE studio_jobs ADD COLUMN IF NOT EXISTS generation_attempt_id uuid;
ALTER TABLE studio_jobs ADD COLUMN IF NOT EXISTS generation_started_at timestamptz;

-- contents provenance for draft adoption: a re-claiming execution adopts
-- the prior attempt's draft instead of regenerating (no duplicate provider
-- spend, no orphaned rows). Follows the intel_record_id/video_source_id
-- provenance precedent.
ALTER TABLE contents ADD COLUMN IF NOT EXISTS studio_job_id uuid REFERENCES studio_jobs(id);
CREATE INDEX IF NOT EXISTS idx_contents_studio_job ON contents(studio_job_id) WHERE studio_job_id IS NOT NULL;
