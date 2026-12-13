-- Email provider registry — the providerColumns const expands inline.
-- The update carries COALESCE-armed nil-means-unchanged patches; the
-- secret arm's three-way semantics (nil untouched / empty clears /
-- value re-encrypts) resolve Go-side before binding, so SQL sees a
-- plain nullable string.

-- name: ListEmailProvidersOrdered :many
SELECT id, name, provider_type, api_key_encrypted,
       base_url, config, categories, priority, enabled, created_at, updated_at
FROM email_providers
ORDER BY priority ASC, name ASC;

-- name: GetEmailProvider :one
SELECT id, name, provider_type, api_key_encrypted,
       base_url, config, categories, priority, enabled, created_at, updated_at
FROM email_providers
WHERE id = @id;

-- name: GetEmailProviderForUpdate :one
SELECT id, name, provider_type, api_key_encrypted,
       base_url, config, categories, priority, enabled, created_at, updated_at
FROM email_providers
WHERE id = @id
FOR UPDATE;

-- name: InsertEmailProvider :one
INSERT INTO email_providers
	(name, provider_type, api_key_encrypted, base_url, config, categories, priority, enabled)
VALUES (@name, @provider_type, @api_key_encrypted, @base_url, @config::jsonb, @categories::jsonb, @priority, @enabled)
RETURNING id, name, provider_type, api_key_encrypted,
       base_url, config, categories, priority, enabled, created_at, updated_at;

-- name: UpdateEmailProvider :one
UPDATE email_providers SET
       updated_at = now(),
       name = COALESCE(sqlc.narg(name)::text, name),
       provider_type = COALESCE(sqlc.narg(provider_type)::text, provider_type),
       api_key_encrypted = COALESCE(sqlc.narg(api_key_encrypted)::text, api_key_encrypted),
       base_url = COALESCE(sqlc.narg(base_url)::text, base_url),
       config = COALESCE(sqlc.narg(config)::jsonb, config),
       categories = COALESCE(sqlc.narg(categories)::jsonb, categories),
       priority = COALESCE(sqlc.narg(priority)::int, priority),
       enabled = COALESCE(sqlc.narg(enabled)::boolean, enabled)
WHERE id = @id
RETURNING id, name, provider_type, api_key_encrypted,
       base_url, config, categories, priority, enabled, created_at, updated_at;

-- name: GetEmailProviderEncryptedKey :one
SELECT api_key_encrypted
FROM email_providers
WHERE id = @id;
