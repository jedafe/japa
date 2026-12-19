-- Agent console dispatch job queries (specs/2026-12-19-control-agent-console.md)

-- name: CreateConsoleJob :one
INSERT INTO console_jobs (workflow, goal, params, kickoff, client_operation_id, created_by)
VALUES (@workflow, @goal, @params::jsonb, @kickoff, @client_operation_id, @created_by)
RETURNING id, workflow, goal, params, kickoff, client_operation_id, status, session_ref, error, created_by, created_at, updated_at, dispatched_at;

-- name: GetConsoleJob :one
SELECT id, workflow, goal, params, kickoff, client_operation_id, status, session_ref, error, created_by, created_at, updated_at, dispatched_at
FROM console_jobs WHERE id = @id;

-- name: ListConsoleJobs :many
SELECT id, workflow, goal, params, kickoff, client_operation_id, status, session_ref, error, created_by, created_at, updated_at, dispatched_at
FROM console_jobs
WHERE (@status::text = '' OR status = @status)
  AND (@q::text = '' OR workflow ILIKE '%' || @q || '%' OR goal ILIKE '%' || @q || '%')
ORDER BY created_at DESC
LIMIT @result_limit OFFSET @result_offset;

-- name: CountConsoleJobs :one
SELECT count(*)
FROM console_jobs
WHERE (@status::text = '' OR status = @status)
  AND (@q::text = '' OR goal ILIKE '%' || @q || '%' OR workflow ILIKE '%' || @q || '%');

-- name: UpdateConsoleJobKickoff :one
-- Pre-dispatch kickoff edit only — once dispatched the delivered text is
-- immutable evidence of what was typed into the terminal.
UPDATE console_jobs
SET kickoff = @kickoff, updated_at = now()
WHERE id = @id AND status = 'pending'
RETURNING id, workflow, goal, params, kickoff, client_operation_id, status, session_ref, error, created_by, created_at, updated_at, dispatched_at;

-- name: MarkConsoleJobDispatched :one
UPDATE console_jobs
SET status = 'dispatched', session_ref = @session_ref, error = NULL,
    dispatched_at = now(), updated_at = now()
WHERE id = @id AND status = 'pending'
RETURNING id, workflow, goal, params, kickoff, client_operation_id, status, session_ref, error, created_by, created_at, updated_at, dispatched_at;

-- name: MarkConsoleJobDeliveryFailed :one
UPDATE console_jobs
SET status = 'delivery_failed', session_ref = @session_ref, error = @error, updated_at = now()
WHERE id = @id AND status IN ('pending', 'delivery_failed')
RETURNING id, workflow, goal, params, kickoff, client_operation_id, status, session_ref, error, created_by, created_at, updated_at, dispatched_at;

-- name: CancelConsoleJob :one
UPDATE console_jobs
SET status = 'cancelled', updated_at = now()
WHERE id = @id AND status IN ('pending', 'delivery_failed')
RETURNING id, workflow, goal, params, kickoff, client_operation_id, status, session_ref, error, created_by, created_at, updated_at, dispatched_at;

-- name: DeleteConsoleJob :execrows
DELETE FROM console_jobs WHERE id = @id;

-- name: ClearConsoleJobsFinished :execrows
-- Bulk-remove finished rows; pending rows are never cleared — they are
-- undelivered intent, not history.
DELETE FROM console_jobs
WHERE status IN ('dispatched', 'delivery_failed', 'cancelled')
  AND (@older_than::timestamptz IS NULL OR created_at < @older_than);
