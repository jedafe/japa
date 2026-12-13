-- BYOK providers + user AI keys (§90-series, ADR-088 universal generation)

-- name: ListAIByokProviders :many
SELECT id, provider_type, display_name, signup_url, signup_label, models, enabled, referral_clicks, created_at, updated_at
FROM ai_byok_providers
ORDER BY display_name ASC;

-- name: ListEnabledAIByokProviders :many
SELECT id, provider_type, display_name, signup_url, signup_label, models, enabled, referral_clicks, created_at, updated_at
FROM ai_byok_providers
WHERE enabled = true
ORDER BY display_name ASC;

-- name: GetAIByokProvider :one
SELECT id, provider_type, display_name, signup_url, signup_label, models, enabled, referral_clicks, created_at, updated_at
FROM ai_byok_providers
WHERE id = @id;

-- name: CreateAIByokProvider :one
INSERT INTO ai_byok_providers
    (provider_type, display_name, models, signup_url, signup_label, enabled)
VALUES (@provider_type, @display_name, @models, @signup_url, @signup_label, @enabled)
RETURNING id, provider_type, display_name, signup_url, signup_label, models, enabled, referral_clicks, created_at, updated_at;

-- name: UpdateAIByokProvider :one
-- nil-able inputs ride COALESCE arms; models pre-marshals Go-side as before.
UPDATE ai_byok_providers SET
  updated_at = now(),
  provider_type = COALESCE(sqlc.narg(provider_type), provider_type),
  display_name = COALESCE(sqlc.narg(display_name), display_name),
  models = COALESCE(sqlc.narg(models), models),
  signup_url = COALESCE(sqlc.narg(signup_url), signup_url),
  signup_label = COALESCE(sqlc.narg(signup_label), signup_label),
  enabled = COALESCE(sqlc.narg(enabled), enabled)
WHERE id = @id
RETURNING id, provider_type, display_name, signup_url, signup_label, models, enabled, referral_clicks, created_at, updated_at;

-- name: IncrementByokReferralClicks :exec
UPDATE ai_byok_providers SET referral_clicks = referral_clicks + 1 WHERE id = @id;

-- name: ListUserAIKeys :many
SELECT k.id, k.user_id, k.byok_provider_id, k.label, k.api_key_encrypted,
       k.status, k.last_error, k.created_at, k.updated_at,
       p.id AS provider_id, p.provider_type, p.display_name, p.signup_url, p.signup_label, p.models, p.enabled, p.referral_clicks, p.created_at AS provider_created_at, p.updated_at AS provider_updated_at
FROM user_ai_keys k JOIN ai_byok_providers p ON p.id = k.byok_provider_id
WHERE k.user_id = @user_id
ORDER BY k.created_at DESC;

-- name: GetUserAIKey :one
SELECT k.id, k.user_id, k.byok_provider_id, k.label, k.api_key_encrypted,
       k.status, k.last_error, k.created_at, k.updated_at,
       p.id AS provider_id, p.provider_type, p.display_name, p.signup_url, p.signup_label, p.models, p.enabled, p.referral_clicks, p.created_at AS provider_created_at, p.updated_at AS provider_updated_at
FROM user_ai_keys k JOIN ai_byok_providers p ON p.id = k.byok_provider_id
WHERE k.id = @id AND k.user_id = @user_id;

-- name: GetUserAIKeyOwnerByHash :one
SELECT user_id FROM user_ai_keys WHERE api_key_hash = @api_key_hash LIMIT 1;

-- name: GetUserAIKeyOwnerByHashExcluding :one
SELECT user_id FROM user_ai_keys WHERE api_key_hash = @api_key_hash AND id <> @id LIMIT 1;

-- name: InsertUserAIKey :one
INSERT INTO user_ai_keys
    (user_id, byok_provider_id, label, api_key_encrypted, api_key_hash)
VALUES (@user_id, @byok_provider_id, @label, @api_key_encrypted, @api_key_hash)
RETURNING id;

-- name: UpdateUserAIKey :execrows
-- Rotation arms: key material only writes when rotating (Go gates on
-- non-empty input); status/last_error reset ride the same conditional so
-- a label-only update never clears a valid invalid-flag.
UPDATE user_ai_keys SET
  updated_at = now(),
  label = COALESCE(sqlc.narg(label), label),
  api_key_encrypted = COALESCE(sqlc.narg(api_key_encrypted), api_key_encrypted),
  api_key_hash = COALESCE(sqlc.narg(api_key_hash), api_key_hash),
  status = CASE WHEN sqlc.narg(api_key_hash) IS NOT NULL THEN 'active' ELSE status END,
  last_error = CASE WHEN sqlc.narg(api_key_hash) IS NOT NULL THEN '' ELSE last_error END
WHERE id = @id AND user_id = @user_id;

-- name: DeleteUserAIKey :execrows
DELETE FROM user_ai_keys WHERE id = @id AND user_id = @user_id;

-- name: MarkUserAIKeyStatus :exec
UPDATE user_ai_keys SET status = @status, last_error = @last_error, updated_at = now()
WHERE id = @id;

-- name: InsertByokAuditLog :exec
INSERT INTO audit_logs (action_type, actor_user_id, target_type, target_id, metadata)
VALUES (@action_type, @actor_user_id, 'user_ai_key', @target_id, @metadata::jsonb);

-- name: GetUserAIKeyCredential :one
SELECT api_key_encrypted, api_key_hash FROM user_ai_keys WHERE id = @id;

-- name: BackfillUserAIKeyHash :exec
UPDATE user_ai_keys SET api_key_hash = @api_key_hash WHERE id = @id AND api_key_hash = '';
