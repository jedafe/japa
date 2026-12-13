-- Widget configuration CRUD — the COALESCE-armed patch semantics and
-- tri-state active filter carry over verbatim.

-- name: ListWidgetConfigurations :many
SELECT id, name, widget_type,
       COALESCE(config, '{}'::jsonb) AS config,
       cache_ttl_secs, is_active, created_at, updated_at
FROM widget_configurations
WHERE (@q = '' OR name ILIKE '%' || @q || '%' OR widget_type ILIKE '%' || @q || '%')
  AND (sqlc.narg(is_active)::boolean IS NULL OR is_active = sqlc.narg(is_active))
ORDER BY created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountWidgetConfigurations :one
SELECT COUNT(*) FROM widget_configurations
WHERE (@q = '' OR name ILIKE '%' || @q || '%' OR widget_type ILIKE '%' || @q || '%')
  AND (sqlc.narg(is_active)::boolean IS NULL OR is_active = sqlc.narg(is_active));

-- name: GetWidgetConfiguration :one
SELECT id, name, widget_type,
       COALESCE(config, '{}'::jsonb) AS config,
       cache_ttl_secs, is_active, created_at, updated_at
FROM widget_configurations
WHERE id = @id;

-- name: GetPublicWidgetConfiguration :one
SELECT id, name, widget_type,
       COALESCE(config, '{}'::jsonb) AS config,
       cache_ttl_secs, is_active, created_at, updated_at
FROM widget_configurations
WHERE id = @id AND is_active = true;

-- name: InsertWidgetConfiguration :one
INSERT INTO widget_configurations (name, widget_type, config, cache_ttl_secs, is_active) VALUES (@name, @widget_type, @config, @cache_ttl_secs, @is_active)
RETURNING id, name, widget_type,
          COALESCE(config, '{}'::jsonb) AS config,
          cache_ttl_secs, is_active, created_at, updated_at;

-- name: UpdateWidgetConfiguration :one
UPDATE widget_configurations
SET name = COALESCE(sqlc.narg(name), name),
    widget_type = COALESCE(sqlc.narg(widget_type), widget_type),
    config = COALESCE(sqlc.narg(config)::jsonb, config),
    cache_ttl_secs = COALESCE(sqlc.narg(cache_ttl_secs), cache_ttl_secs),
    is_active = COALESCE(sqlc.narg(is_active), is_active),
    updated_at = now()
WHERE id = @id
RETURNING id, name, widget_type,
          COALESCE(config, '{}'::jsonb) AS config,
          cache_ttl_secs, is_active, created_at, updated_at;
