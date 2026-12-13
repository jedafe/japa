-- name: ListStockProviders :many
SELECT provider_name, enabled, COALESCE(api_key_encrypted, '') AS api_key_encrypted, created_at, updated_at
FROM stock_providers
ORDER BY provider_name;

-- name: ToggleStockProvider :execrows
UPDATE stock_providers SET enabled = @enabled, updated_at = now()
WHERE provider_name = @name;

-- name: SetStockProviderAPIKey :execrows
UPDATE stock_providers SET api_key_encrypted = @key, updated_at = now()
WHERE provider_name = @name;

-- name: SeedStockProvider :exec
INSERT INTO stock_providers (provider_name)
VALUES (@name)
ON CONFLICT (provider_name) DO NOTHING;

-- name: SeedStockProviderAPIKeyIfEmpty :exec
UPDATE stock_providers
SET api_key_encrypted = @key, updated_at = now()
WHERE provider_name = @name
  AND (api_key_encrypted IS NULL OR api_key_encrypted = '');
