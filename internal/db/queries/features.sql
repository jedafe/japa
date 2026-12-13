-- Feature flag storage (§42, BL-013 gradual rollout)

-- name: GetFeatureFlag :one
SELECT enabled, config FROM feature_flags
WHERE key = @key;

-- name: UpsertFeatureFlagEnabled :one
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

-- name: DeleteFeatureFlag :exec
DELETE FROM feature_flags
WHERE key = @key;

-- name: ListFeatureFlagRows :many
SELECT key, enabled, config, updated_at
FROM feature_flags;

-- name: GetFeatureFlagConfig :one
SELECT config FROM feature_flags
WHERE key = @key;
