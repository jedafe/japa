-- AI tool registry + usage stats (§20)

-- name: ListAITools :many
SELECT id, name, description, category, config, is_enabled,
       required_permission, created_at, updated_at
FROM ai_tools
ORDER BY category, name;

-- name: GetAITool :one
SELECT id, name, description, category, config, is_enabled,
       required_permission, created_at, updated_at
FROM ai_tools
WHERE id = @id;

-- name: GetAIToolByName :one
SELECT id, name, description, category, config, is_enabled,
       required_permission, created_at, updated_at
FROM ai_tools
WHERE name = @name;

-- name: UpdateAITool :one
-- Values resolve Go-side with read-merge semantics (nil means keep the
-- pre-read current value) — identical outcomes to the pre-conversion
-- merge-then-write.
UPDATE ai_tools
SET description = @description, config = @config, is_enabled = @is_enabled, required_permission = @required_permission, updated_at = now()
WHERE id = @id
RETURNING id, name, description, category, config, is_enabled,
          required_permission, created_at, updated_at;

-- name: DeleteAITool :execrows
DELETE FROM ai_tools
WHERE id = @id;

-- name: GetAIToolUsageStats :one
SELECT
    COALESCE(SUM(tokens_used), 0)::bigint AS total_tokens,
    COALESCE(SUM(cost_cents), 0)::bigint AS total_cost_cents,
    COUNT(*)::bigint AS total_calls,
    COUNT(DISTINCT user_id)::bigint AS unique_users
FROM ai_tool_usage
WHERE tool_id = @tool_id AND created_at >= @since;

-- name: ListAIToolUsage :many
SELECT id, tool_id, user_id, tokens_used, cost_cents, created_at
FROM ai_tool_usage
WHERE tool_id = @tool_id
ORDER BY created_at DESC
LIMIT @lim OFFSET @off;

-- name: GetAllAIToolUsageStats :many
SELECT
    t.id::text AS tool_id,
    t.name,
    COUNT(u.*)::bigint AS invocations,
    COALESCE(SUM(u.tokens_used), 0)::bigint AS tokens_used,
    COALESCE(SUM(u.cost_cents), 0)::bigint AS total_cost_cents
FROM ai_tools t
LEFT JOIN ai_tool_usage u ON u.tool_id = t.id AND u.created_at >= @since
GROUP BY t.id, t.name
ORDER BY invocations DESC;

-- name: InsertAIToolUsageReturning :one
INSERT INTO ai_tool_usage (tool_id, user_id, tokens_used, cost_cents)
VALUES (@tool_id, @user_id, @tokens_used, @cost_cents)
RETURNING id;

-- name: EnsureAITool :one
INSERT INTO ai_tools (name, description, category, config, is_enabled, required_permission)
VALUES (@name, @description, @category, @config, @is_enabled, @required_permission)
ON CONFLICT (name) DO UPDATE
SET description = EXCLUDED.description,
    category = EXCLUDED.category,
    updated_at = now()
RETURNING id;
