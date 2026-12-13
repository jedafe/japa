-- MCP OAuth 2.1 authorization server storage (§120, ADR-126)

-- name: InsertOAuthClient :exec
INSERT INTO oauth_clients (client_id, client_name, redirect_uris, grant_types, scopes, token_endpoint_auth_method)
VALUES (@client_id, @client_name, @redirect_uris, @grant_types, @scopes, @token_endpoint_auth_method);

-- name: GetOAuthClientByClientID :one
SELECT id, client_id, client_name, redirect_uris, grant_types, scopes, token_endpoint_auth_method, created_at
FROM oauth_clients WHERE client_id = @client_id;

-- name: InsertOAuthAuthorizationCode :exec
INSERT INTO oauth_authorization_codes
    (code_hash, client_id, user_id, redirect_uri, scope, code_challenge, code_challenge_method, expires_at)
VALUES (@code_hash, @client_id, @user_id, @redirect_uri, @scope, @code_challenge, @code_challenge_method, @expires_at);

-- name: ConsumeOAuthAuthorizationCode :one
-- Atomic single-use consume: the conditional UPDATE…RETURNING is the only
-- correct shape — a select-then-update would race two parallel redemptions.
UPDATE oauth_authorization_codes
SET used_at = now()
WHERE code_hash = @code_hash AND client_id = @client_id AND used_at IS NULL AND expires_at > now()
RETURNING id, client_id, user_id, redirect_uri, scope, code_challenge, code_challenge_method, expires_at;

-- name: InsertOAuthToken :exec
INSERT INTO oauth_tokens (token_hash, client_id, user_id, scope, token_type, expires_at)
VALUES (@token_hash, @client_id, @user_id, @scope, @token_type, @expires_at);

-- name: InsertOAuthTokenReturningID :one
INSERT INTO oauth_tokens (token_hash, client_id, user_id, scope, token_type, expires_at)
VALUES (@token_hash, @client_id, @user_id, @scope, @token_type, @expires_at)
RETURNING id;

-- name: GetOAuthTokenByHash :one
SELECT id, client_id, user_id, scope, token_type, expires_at, revoked_at
FROM oauth_tokens
WHERE token_hash = @token_hash AND token_type = @token_type;

-- name: ConsumeOAuthRefreshToken :one
UPDATE oauth_tokens
SET revoked_at = now()
WHERE token_hash = @token_hash AND token_type = 'refresh' AND revoked_at IS NULL
RETURNING id, client_id, user_id, scope, token_type, expires_at, revoked_at;

-- name: RevokeOAuthTokenByHash :exec
UPDATE oauth_tokens SET revoked_at = now() WHERE token_hash = @token_hash AND revoked_at IS NULL;

-- name: RevokeOAuthTokenFamily :exec
UPDATE oauth_tokens SET revoked_at = now()
WHERE client_id = @client_id AND user_id = @user_id AND revoked_at IS NULL;

-- name: ListOAuthUserGrants :many
SELECT t.client_id, c.client_name,
       array_agg(t.scope)::text[] AS scope_rows,
       min(t.created_at)::timestamptz AS first_granted_at,
       max(t.created_at)::timestamptz AS last_granted_at
FROM oauth_tokens t
JOIN oauth_clients c ON c.client_id = t.client_id
WHERE t.user_id = @user_id AND t.revoked_at IS NULL AND t.expires_at > now()
GROUP BY t.client_id, c.client_name
ORDER BY last_granted_at DESC;

-- name: MarkOAuthTokenReplaced :exec
UPDATE oauth_tokens SET replaced_by = @replaced_by WHERE id = @id;

-- name: InsertOAuthAuditLog :exec
INSERT INTO audit_logs (actor_user_id, action_type, target_type, metadata, ip_address)
VALUES (@actor_user_id, @action_type, 'oauth', @metadata::jsonb, CAST(sqlc.narg(ip_address) AS text)::inet);

-- name: GetOAuthUserIdentity :one
SELECT u.id, u.email, u.username, u.email_verified_at, up.display_name, up.avatar_url
FROM users u
LEFT JOIN user_profiles up ON up.user_id = u.id
WHERE u.id = @id;
