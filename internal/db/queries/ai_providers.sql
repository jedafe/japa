-- AI provider configuration queries. The update uses nil-means-untouched
-- COALESCE arms — the row lock/merge/validate dance lives in the service,
-- the store writes the merged shape. API-key encryption and category JSON
-- marshalling happen Go-side exactly as before.

-- name: ListAIProviders :many
SELECT id, name, provider_type, api_key_encrypted,
       base_url, model, categories, priority, enabled, created_at, updated_at
FROM ai_providers
ORDER BY priority ASC, name ASC;

-- name: GetAIProvider :one
SELECT id, name, provider_type, api_key_encrypted,
       base_url, model, categories, priority, enabled, created_at, updated_at
FROM ai_providers
WHERE id = @id;

-- name: GetAIProviderForUpdate :one
SELECT id, name, provider_type, api_key_encrypted,
       base_url, model, categories, priority, enabled, created_at, updated_at
FROM ai_providers
WHERE id = @id
FOR UPDATE;

-- name: CreateAIProvider :one
INSERT INTO ai_providers
	(name, provider_type, api_key_encrypted, base_url, model, categories, priority, enabled)
VALUES (@name, @provider_type, @api_key_encrypted, @base_url, @model, @categories, @priority, @enabled)
RETURNING id, name, provider_type, api_key_encrypted,
          base_url, model, categories, priority, enabled, created_at, updated_at;

-- name: UpdateAIProviderMerged :one
UPDATE ai_providers SET
	updated_at = now(),
	name = COALESCE(sqlc.narg(name), name),
	provider_type = COALESCE(sqlc.narg(provider_type), provider_type),
	api_key_encrypted = COALESCE(sqlc.narg(api_key_encrypted), api_key_encrypted),
	base_url = COALESCE(sqlc.narg(base_url), base_url),
	model = COALESCE(sqlc.narg(model), model),
	categories = COALESCE(sqlc.narg(categories), categories),
	priority = COALESCE(sqlc.narg(priority), priority),
	enabled = COALESCE(sqlc.narg(enabled), enabled)
WHERE id = @id
RETURNING id, name, provider_type, api_key_encrypted,
          base_url, model, categories, priority, enabled, created_at, updated_at;

-- name: GetAIProviderAPIKeyEncrypted :one
SELECT api_key_encrypted FROM ai_providers WHERE id = @id;
