-- studio.sql — AI Content Studio batch/job creation queries (§75).
-- Batch creation is transactional with its jobs: either the batch and every
-- job commit together or nothing does — partial batches previously caused
-- campaign items to link to the wrong studio jobs by positional index
-- (§104 Concurrency amendment, 2026-12-12).

-- name: CreateStudioBatch :one
INSERT INTO studio_batches (name, description, created_by) VALUES (@name, @description, @created_by)
RETURNING id, name, description, created_by, created_at;

-- name: CreateStudioJob :one
INSERT INTO studio_jobs (batch_id, persona_id, content_type, guide_category,
                         topic_prompt, target_space_id, target_tags, intel_record_id,
                         ai_model, voice_id, created_by)
VALUES (@batch_id, @persona_id, @content_type, @guide_category,
        @topic_prompt, @target_space_id, @target_tags, @intel_record_id,
        @ai_model, @voice_id, @created_by)
RETURNING *;

-- name: GetStudioJob :one
SELECT * FROM studio_jobs WHERE id = @id;

-- name: ListStudioJobs :many
-- Optional-filter listing: null narg parameters disable their predicate,
-- null limit means unlimited (Postgres treats LIMIT NULL as no limit),
-- matching the pre-sqlc dynamic query semantics exactly.
SELECT * FROM studio_jobs
WHERE (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status'))
  AND (sqlc.narg('persona_id')::uuid IS NULL OR persona_id = sqlc.narg('persona_id'))
  AND (sqlc.narg('content_type')::text IS NULL OR content_type = sqlc.narg('content_type'))
  AND (sqlc.narg('batch_id')::uuid IS NULL OR batch_id = sqlc.narg('batch_id'))
ORDER BY created_at DESC
LIMIT sqlc.narg('lim') OFFSET sqlc.arg('off');

-- name: CountStudioJobs :one
SELECT count(*) FROM studio_jobs
WHERE (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status'))
  AND (sqlc.narg('persona_id')::uuid IS NULL OR persona_id = sqlc.narg('persona_id'))
  AND (sqlc.narg('content_type')::text IS NULL OR content_type = sqlc.narg('content_type'))
  AND (sqlc.narg('batch_id')::uuid IS NULL OR batch_id = sqlc.narg('batch_id'));

-- name: MarkStudioJobFailedIfActive :execrows
-- Only transitions active-generation states — a late failure must not regress
-- a job that already produced a draft or entered review. Fenced on the
-- execution attempt (ADR-076 final hardening): a zombie execution's failure
-- write must not regress a job another execution reclaimed and advanced.
UPDATE studio_jobs SET status = 'failed', error_message = @error_message
WHERE id = @id AND status IN ('queued','generating') AND generation_attempt_id = @attempt_id;

-- name: UpdateStudioJobStatus :exec
UPDATE studio_jobs SET status = @status, error_message = @error_message WHERE id = @id;

-- name: MarkStudioJobGeneratingCAS :execrows
-- Ownership-claim CAS (ADR-076 amendment): claims from 'queued' — first-claim
-- arbitration between duplicate chains is atomic, exactly one wins — or
-- re-claims from 'generating' when the executing task already owns the job
-- (asynq task IDs are stable across retries, so error retries and crash
-- redeliveries match; foreign duplicate chains never do). The claim stamps
-- the task ID, the execution-unique attempt fence, and the start timestamp
-- the staleness sweep measures against. 0 rows means another chain owns it.
UPDATE studio_jobs
SET status = 'generating',
    generation_task_id = @task_id,
    generation_attempt_id = @attempt_id,
    generation_started_at = now()
WHERE id = @id
  AND (status = 'queued' OR (status = 'generating' AND generation_task_id = @task_id));

-- name: UpdateStudioJobGenerated :execrows
-- Fenced (ADR-076 final hardening): the write lands only for the execution
-- that currently owns the claim — a zombie execution's late write bounces
-- instead of corrupting a reclaimed job. Status must still be 'generating':
-- the first transition out is this one, so a mismatch means someone else
-- already advanced the job.
UPDATE studio_jobs SET draft_content_id = @draft_content_id, status = 'draft_ready',
       generated_at = now(), ai_generated_at = now(), ai_model = NULLIF(@ai_model::text, '')
WHERE id = @id AND status = 'generating' AND generation_attempt_id = @attempt_id;

-- name: UpdateStudioJobRoutedToReview :execrows
-- Fenced like UpdateStudioJobGenerated — predecessor is 'draft_ready'.
UPDATE studio_jobs SET review_id = @review_id, status = 'in_review'
WHERE id = @id AND status = 'draft_ready' AND generation_attempt_id = @attempt_id;

-- name: UpdateStudioJobPublished :execrows
-- Fenced like UpdateStudioJobGenerated. Predecessor is 'generating' (direct
-- auto-publish) or 'draft_ready' (publish after generation) — a zombie whose
-- fence no longer matches bounces either way.
UPDATE studio_jobs SET draft_content_id = @draft_content_id, status = 'published',
       generated_at = now(), ai_generated_at = now(), ai_model = NULLIF(@ai_model::text, ''), published_at = now()
WHERE id = @id AND status IN ('generating','draft_ready') AND generation_attempt_id = @attempt_id;

-- name: ListStudioBatches :many
SELECT id, name, description, created_by, created_at
FROM studio_batches ORDER BY created_at DESC
LIMIT @lim OFFSET @off;

-- name: CountStudioBatches :one
SELECT count(*) FROM studio_batches;

-- name: GetStudioBatch :one
SELECT id, name, description, created_by, created_at
FROM studio_batches WHERE id = @id;

-- name: GetStudioBatchStatusCounts :many
SELECT status, count(*)::int AS count FROM studio_jobs WHERE batch_id = @batch_id GROUP BY status;

-- name: ListFailedStudioJobs :many
SELECT * FROM studio_jobs WHERE batch_id = @batch_id AND status = 'failed';

-- name: GetStudioJobStats :one
SELECT count(*) AS total_jobs,
       count(*) FILTER (WHERE status = 'queued') AS queued,
       count(*) FILTER (WHERE status = 'generating') AS generating,
       count(*) FILTER (WHERE status = 'draft_ready') AS draft_ready,
       count(*) FILTER (WHERE status = 'in_review') AS in_review,
       count(*) FILTER (WHERE status = 'published') AS published,
       count(*) FILTER (WHERE status = 'rejected') AS rejected,
       count(*) FILTER (WHERE status = 'failed') AS failed,
       COALESCE(
         count(*) FILTER (WHERE status = 'published')::float /
         NULLIF(count(*) FILTER (WHERE status IN ('published','rejected','failed')), 0),
         0
       )::float8 AS publish_rate,
       COALESCE(
         avg(EXTRACT(EPOCH FROM (reviewed_at - generated_at)) / 3600)
           FILTER (WHERE reviewed_at IS NOT NULL AND generated_at IS NOT NULL),
         0
       )::float8 AS avg_review_hours
FROM studio_jobs;

-- name: CountActiveStudioJobs :one
SELECT count(*)::int FROM studio_jobs WHERE status IN ('queued','generating');

-- name: GetStudioJobByReviewID :one
SELECT * FROM studio_jobs WHERE review_id = @review_id;

-- name: UpdateStudioJobReviewed :exec
UPDATE studio_jobs SET status = @status, reviewed_at = now(),
       hitl_reviewed_by = @hitl_reviewed_by, hitl_reviewed_at = now(),
       published_at = CASE WHEN @status = 'published' THEN now() ELSE published_at END
WHERE id = @id;

-- name: ListStudioBatchesWithQueuedJobs :many
-- Refill-chain scan (ADR-076 refill amendment): the concurrency window is
-- global across batches, so a completing job must re-trigger every batch
-- that still has queued work — a batch starved at creation time (zero free
-- slots) would otherwise never be re-triggered by completions in OTHER
-- batches.
SELECT DISTINCT batch_id FROM studio_jobs WHERE status = 'queued';

-- name: CancelStudioJobIfCancellable :execrows
-- Cancellation is a state transition, not a row delete (ADR-076 amendment):
-- content_campaign_items.studio_job_id references this table with no ON
-- DELETE action, so deleting linked jobs fails outright — and orphaned jobs
-- then generated content for cancelled campaigns. The row stays and moves
-- to 'failed'; the generation CAS can never claim it. Already-failed rows
-- keep their original error message (the cancel is a no-op acknowledgement);
-- only queued rows are stamped 'cancelled'. 0 rows means the job is in an
-- active or terminal non-cancellable state.
UPDATE studio_jobs
SET status = 'failed',
    error_message = CASE WHEN status = 'queued' THEN 'cancelled' ELSE error_message END
WHERE id = @id AND status IN ('queued', 'failed');

-- name: ListQueuedStudioJobsForDispatch :many
-- Dispatch-ordered queued jobs for a batch (ADR-076 FIFO amendment):
-- oldest first, so the window admits jobs in submission order. The shared
-- ListStudioJobs query orders newest-first for admin display and must not
-- be reused for draining.
SELECT * FROM studio_jobs
WHERE batch_id = @batch_id AND status = 'queued'
ORDER BY created_at ASC
LIMIT @lim;

-- name: ReclaimStaleGeneratingStudioJobs :many
-- Staleness reclamation (ADR-076 final hardening): a job in 'generating'
-- whose claim is older than the stale threshold is orphaned — the owning
-- task crashed without any retry remaining, or the chain evaporated. Reset
-- to 'queued' with ownership stamps cleared so any future chain claims it
-- cleanly. Safe against false positives because terminal writes are fenced:
-- a merely-slow execution whose job is reclaimed finds its writes bouncing.
-- Returns the affected batch ids so the sweep can re-trigger the fan-out.
UPDATE studio_jobs
SET status = 'queued', generation_task_id = NULL, generation_attempt_id = NULL,
    generation_started_at = NULL
WHERE status = 'generating'
  AND generation_started_at IS NOT NULL
  AND generation_started_at < now() - make_interval(mins => @stale_minutes)
RETURNING batch_id;
