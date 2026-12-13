-- Executor-level write idempotency (§103, migration 001309).
-- The handshake stays multi-statement by design: a data-modifying CTE
-- would share one snapshot with the INSERT, so stale reclamation and
-- ownership arbitration must run as separate round trips.

-- name: ReclaimStaleAgentOperation :exec
DELETE FROM public.agent_operation_idempotency
WHERE user_id = @user_id AND tool_name = @tool_name AND client_operation_id = @client_operation_id
	AND status = 'in_progress'
	AND created_at < now() - make_interval(mins => COALESCE(
		(SELECT (value #>> '{}')::int FROM public.system_settings
			WHERE key = 'agent.idempotency_stale_minutes'), 15));

-- name: TryInsertAgentOperation :execrows
INSERT INTO public.agent_operation_idempotency
	(user_id, tool_name, client_operation_id, request_hash, status)
VALUES (@user_id, @tool_name, @client_operation_id, @request_hash, 'in_progress')
ON CONFLICT (user_id, tool_name, client_operation_id) DO NOTHING;

-- name: GetAgentOperation :one
SELECT request_hash, status, response_content, response_metadata
FROM public.agent_operation_idempotency
WHERE user_id = @user_id AND tool_name = @tool_name AND client_operation_id = @client_operation_id;

-- name: CompleteAgentOperation :exec
UPDATE public.agent_operation_idempotency
SET status = @status, response_content = @response_content, response_metadata = @response_metadata,
	completed_at = now()
WHERE user_id = @user_id AND tool_name = @tool_name AND client_operation_id = @client_operation_id;

-- name: AbandonAgentOperation :exec
DELETE FROM public.agent_operation_idempotency
WHERE user_id = @user_id AND tool_name = @tool_name AND client_operation_id = @client_operation_id
	AND status = 'in_progress';

-- name: SweepAgentOperationIdempotency :execrows
DELETE FROM public.agent_operation_idempotency
WHERE (status != 'in_progress' AND completed_at < now() - make_interval(days => @retention_days::int))
	OR (status = 'in_progress' AND created_at < now() - make_interval(days => @retention_days::int));
