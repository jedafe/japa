-- features.sql — Feature Flags queries (global scope).

-- name: GetFeatureFlag :one
SELECT key, enabled, config, updated_at, updated_by
FROM feature_flags
WHERE key = $1;

-- name: ListFeatureFlags :many
SELECT key, enabled, config, updated_at, updated_by
FROM feature_flags
ORDER BY key;

-- name: UpsertFeatureFlagEnabled :exec
INSERT INTO feature_flags (key, enabled, updated_by) VALUES ($1, $2, $3)

ON CONFLICT (key)
DO UPDATE SET enabled = $2, updated_by = $3, updated_at = now();

-- name: UpsertFeatureFlagWithConfig :exec
INSERT INTO feature_flags (key, enabled, config, updated_by) VALUES ($1, $2, $3, $4)

ON CONFLICT (key)
DO UPDATE SET enabled = $2, config = $3, updated_by = $4, updated_at = now();

-- name: DeleteFeatureFlag :exec
DELETE FROM feature_flags
WHERE key = $1;

-- name: UpsertFeatureFlagEnabledReturning :one
-- Same upsert as UpsertFeatureFlagEnabled but returns the post-write config
-- blob so the checker can fire change listeners without a re-read.
INSERT INTO feature_flags (key, enabled, updated_by)
VALUES (@key, @enabled, @updated_by)
ON CONFLICT (key)
DO UPDATE SET enabled = @enabled, updated_by = @updated_by, updated_at = now()
RETURNING config;

-- name: PatchFeatureFlag :one
-- The insert arm seeds either the patched value or the registry default;
-- the update arm preserves the stored enabled state when the patch does
-- not carry one and deep-merges the config blob.
INSERT INTO feature_flags (key, enabled, config, updated_by)
VALUES (@key, COALESCE(@enabled, @default_enabled), @config::jsonb, @updated_by)
ON CONFLICT (key) DO UPDATE SET
    enabled    = COALESCE(@enabled, feature_flags.enabled),
    config     = COALESCE(feature_flags.config, '{}'::jsonb) || @config::jsonb,
    updated_by = @updated_by,
    updated_at = now()
RETURNING enabled, config;

-- name: GetFeatureFlagConfig :one
SELECT config FROM feature_flags
WHERE key = @key;
