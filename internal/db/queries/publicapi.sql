-- Public API key management + public content projections (§47) — converted
-- from the inline SQL in internal/publicapi/service.go. Four operations
-- (create, find-by-hash, list-by-user, increment-usage) reuse the identical
-- pre-existing queries in auth.sql; everything else lives here. The inet
-- params force a ::text param cast before ::inet so the Go boundary keeps
-- the original string shape — the double cast validates identically.
-- UpdateAPIKeyFields stays dynamic in Go: its strict column allowlist
-- interpolation is a deliberate SEC-002/LAYER-003 design, not drift.

-- name: ListAllAPIKeys :many
SELECT id, user_id, name, key_prefix, scopes, rate_limit_tier, status, last_used_at, request_count, expires_at, created_at, updated_at
FROM api_keys
ORDER BY created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: SetAPIKeyStatus :exec
UPDATE api_keys SET status = @status, updated_at = now()
WHERE id = @id;

-- name: RevokeAPIKeyAudited :exec
-- Records the revocation audit trail (revoked_at + revoked_by) that plain
-- status flips omit (BUG-006 fix).
UPDATE api_keys
SET status = 'revoked', revoked_at = now(), revoked_by = @revoked_by, updated_at = now()
WHERE id = @id;

-- name: CountActiveAPIKeysByUser :one
SELECT count(*) FROM api_keys WHERE user_id = @user_id AND status = 'active';

-- name: CountActiveUnexpiredAPIKeysByUser :one
SELECT count(*) FROM api_keys
WHERE user_id = @user_id AND status = 'active'
  AND (expires_at IS NULL OR expires_at > now());

-- name: GetAPIKeyOwnerID :one
SELECT user_id FROM api_keys WHERE id = @id;

-- name: GetAPIKeyByID :one
SELECT id, user_id, name, key_prefix, scopes, rate_limit_tier, status, last_used_at, request_count, expires_at, created_at, updated_at
FROM api_keys
WHERE id = @id;

-- name: DeleteAPIKeyByID :execrows
DELETE FROM api_keys WHERE id = @id;

-- name: DeleteAPIKeysByIDs :exec
DELETE FROM api_keys WHERE id = ANY(@ids::uuid[]);

-- name: ExpireAPIKey :exec
UPDATE api_keys
SET expires_at = @expires_at, updated_at = now()
WHERE id = @id;

-- name: GetAPIKeyAnalyticsTotals :one
SELECT
	count(*) FILTER (WHERE status = 'active') AS active_keys,
	count(*) FILTER (WHERE status = 'suspended') AS suspended_keys,
	count(*) FILTER (WHERE status = 'revoked') AS revoked_keys,
	coalesce(sum(request_count), 0)::bigint AS total_requests
FROM api_keys;

-- name: ListTopAPIKeysByVolume :many
SELECT id, name, key_prefix, request_count, status
FROM api_keys
WHERE request_count > 0
ORDER BY request_count DESC
LIMIT 10;

-- name: ListZeroUsageAPIKeys :many
SELECT id, name, key_prefix, request_count, status
FROM api_keys
WHERE request_count = 0 AND status = 'active'
ORDER BY created_at DESC
LIMIT 10;

-- name: ListRecentAPIKeyActivity :many
SELECT key_prefix, last_used_at, request_count
FROM api_keys
WHERE last_used_at IS NOT NULL
  AND last_used_at > now() - interval '7 days'
ORDER BY last_used_at DESC
LIMIT 20;

-- name: InsertAPIKeyIPAllowlistEntry :one
INSERT INTO api_key_ip_allowlist (api_key_id, cidr, description)
VALUES (@api_key_id, cast(cast(@cidr AS text) AS inet), @description)
RETURNING id;

-- name: DeleteAPIKeyIPAllowlistEntry :execrows
DELETE FROM api_key_ip_allowlist
WHERE id = @id AND api_key_id = @api_key_id;

-- name: ListAPIKeyIPAllowlist :many
SELECT id, api_key_id, cidr::text AS cidr, coalesce(description, '') AS description, created_at
FROM api_key_ip_allowlist
WHERE api_key_id = @api_key_id
ORDER BY created_at ASC;

-- name: CountAPIKeyIPAllowlistEntries :one
SELECT count(*) FROM api_key_ip_allowlist WHERE api_key_id = @api_key_id;

-- name: CountAPIKeyIPAllowlistMatches :one
SELECT count(*) FROM api_key_ip_allowlist
WHERE api_key_id = @api_key_id AND cast(cast(@client_ip AS text) AS inet) <<= cidr;

-- name: GetAPIKeyForOwner :one
SELECT id, name, key_prefix, scopes, status, created_at, last_used_at
FROM api_keys WHERE id = @id AND user_id = @user_id;

-- name: UpdateAPIKeyNameForOwner :execrows
-- Scope changes are deliberately not available here (PUB-001 — admin approval
-- required per §47).
UPDATE api_keys SET name = @name, updated_at = now()
WHERE id = @id AND user_id = @user_id;

-- name: SearchPublishedPublicContentByTitle :many
-- The ILIKE pattern arrives pre-escaped with backslash escapes (PUB-012) —
-- the ESCAPE clause must match the service-layer escaping exactly.
SELECT id, title, slug, content_type, status, created_at
FROM contents
WHERE status = 'published' AND visibility = 'public' AND deleted_at IS NULL AND title ILIKE @pattern::text ESCAPE '\'
ORDER BY created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: ListPublishedPublicContent :many
SELECT c.id, c.title, c.slug, c.content_type, c.author_id, c.space_id,
       c.view_count, c.comment_count, c.read_time_minutes,
       c.published_at, c.created_at,
       u.username AS author_username,
       s.name AS space_name
FROM contents c
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN spaces s ON s.id = c.space_id
WHERE c.status = 'published'
  AND c.visibility = 'public'
  AND c.deleted_at IS NULL
  AND c.auto_hidden = false
ORDER BY c.published_at DESC NULLS LAST, c.created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: UpdateAPIKeyFields :execrows
-- The partial key update concatenated SET clauses per present field under
-- a strict column allowlist. Presence now encodes as nullable parameters
-- with COALESCE disarms — text fields arrive NULL when empty (empty was
-- never written), scopes NULL when the pointer was absent (a non-nil
-- pointer replaces the list even when empty). updated_at stamps
-- unconditionally exactly like the always-present initial clause.
UPDATE api_keys
SET name = COALESCE(sqlc.narg('name')::text, name),
    status = COALESCE(sqlc.narg('status')::text, status),
    rate_limit_tier = COALESCE(sqlc.narg('rate_limit_tier')::text, rate_limit_tier),
    notes = COALESCE(sqlc.narg('notes')::text, notes),
    scopes = COALESCE(sqlc.narg('scopes')::text[], scopes),
    updated_at = now()
WHERE id = @id;
