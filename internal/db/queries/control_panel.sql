-- Control panel application-data queries (§21)

-- name: GetExistingUserGroupSlugs :many
SELECT slug FROM user_groups WHERE slug = ANY(@slugs::text[]);

-- name: GetExistingPermissionKeys :many
SELECT key FROM permissions WHERE key = ANY(@keys::text[]);

-- name: InsertFeatureFlagAuditLog :exec
INSERT INTO audit_logs (actor_user_id, action_type, target_type, metadata, ip_address)
VALUES (@actor_user_id, @action_type, 'feature_flag', @metadata::jsonb, CAST(sqlc.narg(ip_address) AS text)::inet);
