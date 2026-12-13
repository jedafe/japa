-- Control panel application-data queries (§21)

-- name: GetExistingUserGroupSlugs :many
SELECT slug FROM user_groups WHERE slug = ANY(@slugs::text[]);

-- name: GetExistingPermissionKeys :many
SELECT key FROM permissions WHERE key = ANY(@keys::text[]);

-- name: InsertFeatureFlagAuditLog :exec
INSERT INTO audit_logs (actor_user_id, action_type, target_type, metadata, ip_address)
VALUES (@actor_user_id, @action_type, 'feature_flag', @metadata::jsonb, CAST(sqlc.narg(ip_address) AS text)::inet);

-- Control panel application-table queries. These are ordinary relational
-- reads and writes that shared a file with the pg-catalog probes — the
-- probes stay raw (sqlc's catalog is migrations-only and cannot resolve
-- pg_stat_*/pg_indexes/pg_tables), but nothing about them blocks the
-- relational half.

-- name: ListSystemSettingsAll :many
SELECT id, key, value, is_public, created_at, updated_at FROM system_settings ORDER BY key;

-- name: UpsertSystemSettingValue :exec
-- Bulk catalog sync — is_public derives from the catalog, never the input.
INSERT INTO system_settings (key, value, is_public, updated_at) VALUES (@key, @value, @is_public, NOW())
ON CONFLICT (key) DO UPDATE SET value = @value, updated_at = NOW();

-- name: UpsertSystemSettingFull :exec
INSERT INTO system_settings (key, value, is_public, updated_at) VALUES (@key, @value, @is_public, NOW())
ON CONFLICT (key) DO UPDATE SET value = @value, is_public = @is_public, updated_at = NOW();

-- name: UpsertSystemSettingPlain :exec
INSERT INTO system_settings (key, value, updated_at) VALUES (@key, @value, NOW())
ON CONFLICT (key) DO UPDATE SET value = @value, updated_at = NOW();

-- name: DeleteSystemSettingByKey :execrows
DELETE FROM system_settings WHERE key = @key;

-- Security scan list/count reuse the analytics.sql superset queries
-- (ListSecurityScanResults / CountSecurityScanResults) — their extra
-- resolved/date/sort params disarm to exactly the control panel's fixed
-- newest-first severity-filtered shapes.

-- name: CountControlAuditLogs :one
-- The audit filter set as disarmable predicates — inert exactly when the
-- concatenated clause would have been omitted. from/to arrive as raw query
-- strings exactly as before; NULLIF keeps the timestamptz cast from ever
-- seeing the disarming empty string.
SELECT count(*) FROM audit_logs al
LEFT JOIN users u ON u.id = al.actor_user_id
WHERE (@actor::text = '' OR al.actor_user_id::text = @actor OR u.username ILIKE '%' || @actor || '%')
  AND (@action_type::text = '' OR al.action_type = @action_type)
  AND (@entity_type::text = '' OR al.target_type = @entity_type)
  AND (@from_ts::text = '' OR al.created_at >= NULLIF(@from_ts, '')::timestamptz)
  AND (@to_ts::text = '' OR al.created_at <= NULLIF(@to_ts, '')::timestamptz)
  AND (NOT @impersonation_only::bool OR al.impersonated_user_id IS NOT NULL);

-- name: ListControlAuditLogs :many
-- Sort key carries one of four whitelisted fragments — per-position CASE
-- arms reproduce it, everything else falls through to created_at DESC.
-- The raw query cast target_id/ip_address/impersonated_user_id to text in
-- SQL because the scan layer needed text forms; sqlc cannot express a
-- nullable cast, so the columns select raw and the Go layer reproduces
-- byte-identical text — canonical lowercase uuids, bare-host inet for
-- full-width masks — exactly as the server output them.
SELECT al.id, al.created_at, al.actor_user_id, u.username,
	al.action_type, al.target_type, al.target_id, al.ip_address, al.impersonated_user_id, al.metadata
FROM audit_logs al
LEFT JOIN users u ON u.id = al.actor_user_id
WHERE (@actor::text = '' OR al.actor_user_id::text = @actor OR u.username ILIKE '%' || @actor || '%')
  AND (@action_type::text = '' OR al.action_type = @action_type)
  AND (@entity_type::text = '' OR al.target_type = @entity_type)
  AND (@from_ts::text = '' OR al.created_at >= NULLIF(@from_ts, '')::timestamptz)
  AND (@to_ts::text = '' OR al.created_at <= NULLIF(@to_ts, '')::timestamptz)
  AND (NOT @impersonation_only::bool OR al.impersonated_user_id IS NOT NULL)
ORDER BY
  CASE WHEN @sort_key::text = 'created_at ASC' THEN al.created_at END ASC,
  CASE WHEN @sort_key::text = 'action_type ASC' THEN al.action_type END ASC,
  CASE WHEN @sort_key::text = 'action_type DESC' THEN al.action_type END DESC,
  CASE WHEN @sort_key::text <> 'created_at ASC' AND @sort_key::text <> 'action_type ASC' AND @sort_key::text <> 'action_type DESC' THEN al.created_at END DESC,
  al.created_at DESC
LIMIT @result_limit OFFSET @result_offset;

-- name: DistinctAuditActionTypes :many
SELECT DISTINCT action_type FROM audit_logs ORDER BY action_type;

-- name: DistinctAuditTargetTypes :many
SELECT DISTINCT target_type FROM audit_logs WHERE target_type IS NOT NULL ORDER BY target_type;

-- name: DeleteAuditLogByID :exec
DELETE FROM audit_logs WHERE id = @id;

-- name: ClearAuditLogs :execrows
-- The scoped purge concatenated WHERE fragments per input combination.
-- Disarmable predicates cover the full matrix: before-only, action-only,
-- both, retention-cutoff (passed as before), and the confirm-gated full
-- clear — NULL before plus empty action type degenerates to unconditional,
-- exactly the missing WHERE clause.
DELETE FROM audit_logs
WHERE (@before::timestamptz IS NULL OR created_at < @before)
  AND (@action_type::text = '' OR action_type = @action_type);
