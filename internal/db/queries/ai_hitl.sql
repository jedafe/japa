-- AI HITL reviews + usage logging (§09, §20, §75)

-- name: CreateHITLReview :one
INSERT INTO ai_hitl_reviews
    (content_id, content_type, ai_output, status, source, target_table)
VALUES (@content_id, @content_type, @ai_output, @status, @source, @target_table)
RETURNING id, content_id, content_type, ai_output, status, source, target_table, created_at;

-- name: ApproveHITLReview :execrows
UPDATE ai_hitl_reviews
SET status = 'approved', reviewer_id = @reviewer_id, reviewed_at = now()
WHERE id = @id AND status = 'pending';

-- name: RejectHITLReview :execrows
UPDATE ai_hitl_reviews
SET status = 'rejected', reviewer_id = @reviewer_id, reviewed_at = now(), reason = @reason
WHERE id = @id AND status = 'pending';

-- name: ListPendingHITLReviews :many
SELECT id, content_id, content_type, ai_output, status, source, target_table, created_at
FROM ai_hitl_reviews
WHERE status = 'pending'
  AND (@source_filter::text = '' OR source = @source_filter)
ORDER BY created_at DESC
LIMIT @lim OFFSET @off;

-- name: GetHITLReview :one
SELECT id, content_id, content_type, ai_output, status, source, target_table, created_at
FROM ai_hitl_reviews
WHERE id = @id;

-- name: CountPendingHITLReviews :one
SELECT COUNT(*) FROM ai_hitl_reviews
WHERE status = 'pending'
  AND (@source_filter::text = '' OR source = @source_filter);

-- name: GetAIUsageTotals :one
-- The pre-conversion dynamic SQL rebound provider to $1 (the timestamp) —
-- a latent type-conflict bug on the filtered path. The static form binds
-- correctly.
SELECT COALESCE(SUM(total_tokens), 0)::bigint AS tokens_used,
       COALESCE(SUM(cost_usd), 0)::float8 AS total_cost_usd,
       COUNT(*)::bigint AS calls
FROM ai_usage_log
WHERE created_at >= @since
  AND (@provider::text = '' OR provider = @provider);

-- name: GetAIUsageByTaskType :many
SELECT task_type,
       COALESCE(SUM(total_tokens), 0)::bigint AS tokens_used,
       COALESCE(SUM(cost_usd), 0)::float8   AS total_cost_usd,
       COUNT(*)::bigint                     AS calls
FROM ai_usage_log
WHERE created_at >= @since
GROUP BY task_type
ORDER BY total_cost_usd DESC;

-- name: GetAIUsageByProvider :many
SELECT provider,
       COALESCE(SUM(total_tokens), 0)::bigint AS tokens_used,
       COALESCE(SUM(cost_usd), 0)::float8   AS total_cost_usd,
       COUNT(*)::bigint                     AS calls
FROM ai_usage_log
WHERE created_at >= @since
GROUP BY provider
ORDER BY total_cost_usd DESC;

-- name: InsertAIUsageLog :exec
INSERT INTO ai_usage_log
    (user_id, provider, model, task_type,
     prompt_tokens, completion_tokens, total_tokens, cost_usd, request_ref, meta)
VALUES (@user_id, @provider, @model, @task_type,
     @prompt_tokens, @completion_tokens, @total_tokens, CAST(@cost_usd AS float8), @request_ref,
     COALESCE(@meta, '{}'::jsonb));

-- name: InsertAIToolUsage :exec
INSERT INTO ai_tool_usage (tool_id, user_id, tokens_used, cost_cents)
VALUES (@tool_id, @user_id, @tokens_used, @cost_cents);

-- name: UserExistsByID :one
SELECT EXISTS(SELECT 1 FROM users WHERE id = @id);
