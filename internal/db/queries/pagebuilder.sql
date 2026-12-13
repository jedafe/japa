-- Page Builder CRUD (§16) — converted from the inline SQL in
-- internal/pagebuilder/store.go. Projections carry verbatim including the
-- COALESCE-armed jsonb columns. The whitelisted "col ASC|DESC" orderBy
-- fragment passes through as a single @sort_key text param and fires exactly
-- one CASE arm per column/direction combination — the same dynamic-sort
-- pattern as achievement.sql; non-firing arms evaluate NULL for every row
-- and are no-ops, so ordering semantics (including NULLS placement) match
-- the interpolated original.

-- name: ListPagebuilderBlocks :many
SELECT id, name, slug, category, component,
       COALESCE(default_config, '{}'::jsonb) AS default_config,
       COALESCE(config_schema, '{}'::jsonb) AS config_schema,
       preview_image, is_system, is_enabled, created_at, updated_at
FROM pagebuilder_blocks
WHERE (@q = '' OR name ILIKE '%' || @q || '%' OR slug ILIKE '%' || @q || '%' OR category ILIKE '%' || @q || '%')
ORDER BY
  CASE WHEN @sort_key::text = 'name ASC' THEN name END ASC,
  CASE WHEN @sort_key::text = 'name DESC' THEN name END DESC,
  CASE WHEN @sort_key::text = 'slug ASC' THEN slug END ASC,
  CASE WHEN @sort_key::text = 'slug DESC' THEN slug END DESC,
  CASE WHEN @sort_key::text = 'category ASC' THEN category END ASC,
  CASE WHEN @sort_key::text = 'category DESC' THEN category END DESC,
  CASE WHEN @sort_key::text = 'component ASC' THEN component END ASC,
  CASE WHEN @sort_key::text = 'component DESC' THEN component END DESC,
  CASE WHEN @sort_key::text = 'is_enabled ASC' THEN is_enabled END ASC,
  CASE WHEN @sort_key::text = 'is_enabled DESC' THEN is_enabled END DESC,
  CASE WHEN @sort_key::text = 'created_at ASC' THEN created_at END ASC,
  CASE WHEN @sort_key::text = 'created_at DESC' THEN created_at END DESC,
  CASE WHEN @sort_key::text = 'updated_at ASC' THEN updated_at END ASC,
  CASE WHEN @sort_key::text = 'updated_at DESC' THEN updated_at END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountPagebuilderBlocks :one
SELECT COUNT(*) FROM pagebuilder_blocks
WHERE (@q = '' OR name ILIKE '%' || @q || '%' OR slug ILIKE '%' || @q || '%' OR category ILIKE '%' || @q || '%');

-- name: GetPagebuilderBlock :one
SELECT id, name, slug, category, component,
       COALESCE(default_config, '{}'::jsonb) AS default_config,
       COALESCE(config_schema, '{}'::jsonb) AS config_schema,
       preview_image, is_system, is_enabled, created_at, updated_at
FROM pagebuilder_blocks
WHERE id = @id;

-- name: InsertPagebuilderBlock :one
INSERT INTO pagebuilder_blocks (name, slug, category, component, default_config, config_schema, preview_image, is_enabled)
VALUES (@name, @slug, @category, @component, @default_config, @config_schema, @preview_image, @is_enabled)
RETURNING id, name, slug, category, component,
          COALESCE(default_config, '{}'::jsonb) AS default_config,
          COALESCE(config_schema, '{}'::jsonb) AS config_schema,
          preview_image, is_system, is_enabled, created_at, updated_at;

-- name: UpdatePagebuilderBlock :one
UPDATE pagebuilder_blocks
SET name = @name, slug = @slug, category = @category, component = @component,
    default_config = @default_config, config_schema = @config_schema, preview_image = @preview_image,
    is_enabled = @is_enabled, updated_at = now()
WHERE id = @id
RETURNING id, name, slug, category, component,
          COALESCE(default_config, '{}'::jsonb) AS default_config,
          COALESCE(config_schema, '{}'::jsonb) AS config_schema,
          preview_image, is_system, is_enabled, created_at, updated_at;

-- name: DeletePagebuilderBlock :execrows
-- System blocks cannot be deleted; zero rows maps to ErrForbidden upstream.
DELETE FROM pagebuilder_blocks
WHERE id = @id AND is_system = false;

-- name: ListPagebuilderTemplates :many
SELECT id, name, slug, description, page_type,
       COALESCE(blocks, '[]'::jsonb) AS blocks,
       is_active, thumbnail_media_id, schema_version, is_system, created_by, created_at, updated_at
FROM pagebuilder_templates
WHERE (@q = '' OR name ILIKE '%' || @q || '%' OR slug ILIKE '%' || @q || '%' OR description ILIKE '%' || @q || '%')
  AND (@category = '' OR page_type = @category)
  AND (sqlc.narg(is_system)::boolean IS NULL OR is_system = sqlc.narg(is_system))
ORDER BY
  CASE WHEN @sort_key::text = 'name ASC' THEN name END ASC,
  CASE WHEN @sort_key::text = 'name DESC' THEN name END DESC,
  CASE WHEN @sort_key::text = 'slug ASC' THEN slug END ASC,
  CASE WHEN @sort_key::text = 'slug DESC' THEN slug END DESC,
  CASE WHEN @sort_key::text = 'page_type ASC' THEN page_type END ASC,
  CASE WHEN @sort_key::text = 'page_type DESC' THEN page_type END DESC,
  CASE WHEN @sort_key::text = 'is_system ASC' THEN is_system END ASC,
  CASE WHEN @sort_key::text = 'is_system DESC' THEN is_system END DESC,
  CASE WHEN @sort_key::text = 'is_active ASC' THEN is_active END ASC,
  CASE WHEN @sort_key::text = 'is_active DESC' THEN is_active END DESC,
  CASE WHEN @sort_key::text = 'created_at ASC' THEN created_at END ASC,
  CASE WHEN @sort_key::text = 'created_at DESC' THEN created_at END DESC,
  CASE WHEN @sort_key::text = 'updated_at ASC' THEN updated_at END ASC,
  CASE WHEN @sort_key::text = 'updated_at DESC' THEN updated_at END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountPagebuilderTemplates :one
SELECT COUNT(*) FROM pagebuilder_templates
WHERE (@q = '' OR name ILIKE '%' || @q || '%' OR slug ILIKE '%' || @q || '%' OR description ILIKE '%' || @q || '%')
  AND (@category = '' OR page_type = @category)
  AND (sqlc.narg(is_system)::boolean IS NULL OR is_system = sqlc.narg(is_system));

-- name: GetPagebuilderTemplate :one
SELECT id, name, slug, description, page_type,
       COALESCE(blocks, '[]'::jsonb) AS blocks,
       is_active, thumbnail_media_id, schema_version, is_system, created_by, created_at, updated_at
FROM pagebuilder_templates
WHERE id = @id;

-- name: InsertPagebuilderTemplate :one
INSERT INTO pagebuilder_templates (name, slug, description, page_type, blocks, is_active, thumbnail_media_id, created_by)
VALUES (@name, @slug, @description, @page_type, @blocks, @is_active, @thumbnail_media_id, @created_by)
RETURNING id, name, slug, description, page_type,
          COALESCE(blocks, '[]'::jsonb) AS blocks,
          is_active, thumbnail_media_id, schema_version, is_system, created_by, created_at, updated_at;

-- name: UpdatePagebuilderTemplate :one
UPDATE pagebuilder_templates
SET name = @name, slug = @slug, description = @description, page_type = @page_type,
    blocks = @blocks,
    is_active = COALESCE(sqlc.narg(is_active), is_active),
    thumbnail_media_id = COALESCE(sqlc.narg(thumbnail_media_id), thumbnail_media_id),
    updated_at = now()
WHERE id = @id
RETURNING id, name, slug, description, page_type,
          COALESCE(blocks, '[]'::jsonb) AS blocks,
          is_active, thumbnail_media_id, schema_version, is_system, created_by, created_at, updated_at;

-- name: DeletePagebuilderTemplate :execrows
DELETE FROM pagebuilder_templates
WHERE id = @id AND is_system = false;

-- name: ListPagebuilderThemes :many
SELECT id, name, slug, description,
       COALESCE(colors, '{}'::jsonb) AS colors,
       COALESCE(typography, '{}'::jsonb) AS typography,
       COALESCE(spacing, '{}'::jsonb) AS spacing,
       is_default, created_at, updated_at
FROM pagebuilder_themes
WHERE (@q = '' OR name ILIKE '%' || @q || '%' OR slug ILIKE '%' || @q || '%' OR description ILIKE '%' || @q || '%')
ORDER BY
  CASE WHEN @sort_key::text = 'name ASC' THEN name END ASC,
  CASE WHEN @sort_key::text = 'name DESC' THEN name END DESC,
  CASE WHEN @sort_key::text = 'slug ASC' THEN slug END ASC,
  CASE WHEN @sort_key::text = 'slug DESC' THEN slug END DESC,
  CASE WHEN @sort_key::text = 'is_default ASC' THEN is_default END ASC,
  CASE WHEN @sort_key::text = 'is_default DESC' THEN is_default END DESC,
  CASE WHEN @sort_key::text = 'created_at ASC' THEN created_at END ASC,
  CASE WHEN @sort_key::text = 'created_at DESC' THEN created_at END DESC,
  CASE WHEN @sort_key::text = 'updated_at ASC' THEN updated_at END ASC,
  CASE WHEN @sort_key::text = 'updated_at DESC' THEN updated_at END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountPagebuilderThemes :one
SELECT COUNT(*) FROM pagebuilder_themes
WHERE (@q = '' OR name ILIKE '%' || @q || '%' OR slug ILIKE '%' || @q || '%' OR description ILIKE '%' || @q || '%');

-- name: GetPagebuilderTheme :one
SELECT id, name, slug, description,
       COALESCE(colors, '{}'::jsonb) AS colors,
       COALESCE(typography, '{}'::jsonb) AS typography,
       COALESCE(spacing, '{}'::jsonb) AS spacing,
       is_default, created_at, updated_at
FROM pagebuilder_themes
WHERE id = @id;

-- name: InsertPagebuilderTheme :one
INSERT INTO pagebuilder_themes (name, slug, description, colors, typography, spacing, is_default)
VALUES (@name, @slug, @description, @colors, @typography, @spacing, @is_default)
RETURNING id, name, slug, description,
          COALESCE(colors, '{}'::jsonb) AS colors,
          COALESCE(typography, '{}'::jsonb) AS typography,
          COALESCE(spacing, '{}'::jsonb) AS spacing,
          is_default, created_at, updated_at;

-- name: UpdatePagebuilderTheme :one
UPDATE pagebuilder_themes
SET name = @name, slug = @slug, description = @description, colors = @colors,
    typography = @typography, spacing = @spacing, is_default = @is_default, updated_at = now()
WHERE id = @id
RETURNING id, name, slug, description,
          COALESCE(colors, '{}'::jsonb) AS colors,
          COALESCE(typography, '{}'::jsonb) AS typography,
          COALESCE(spacing, '{}'::jsonb) AS spacing,
          is_default, created_at, updated_at;

-- name: DeletePagebuilderTheme :execrows
DELETE FROM pagebuilder_themes
WHERE id = @id;

-- name: ClearPagebuilderDefaultThemes :exec
UPDATE pagebuilder_themes SET is_default = false;

-- name: SetPagebuilderDefaultTheme :execrows
UPDATE pagebuilder_themes SET is_default = true, updated_at = now()
WHERE id = @id;

-- name: ListPages :many
SELECT id, title, slug, description, template_id, theme_id,
       COALESCE(blocks, '[]'::jsonb) AS blocks,
       COALESCE(meta, '{}'::jsonb) AS meta,
       status, page_type, published_at, created_by, created_at, updated_at
FROM pages
WHERE (@q = '' OR title ILIKE '%' || @q || '%' OR slug ILIKE '%' || @q || '%' OR description ILIKE '%' || @q || '%')
  AND (@page_type_filter = '' OR page_type = @page_type_filter)
  AND (@slug_filter = '' OR slug = @slug_filter)
  AND (@status_filter = '' OR status = @status_filter)
ORDER BY
  CASE WHEN @sort_key::text = 'title ASC' THEN title END ASC,
  CASE WHEN @sort_key::text = 'title DESC' THEN title END DESC,
  CASE WHEN @sort_key::text = 'slug ASC' THEN slug END ASC,
  CASE WHEN @sort_key::text = 'slug DESC' THEN slug END DESC,
  CASE WHEN @sort_key::text = 'status ASC' THEN status END ASC,
  CASE WHEN @sort_key::text = 'status DESC' THEN status END DESC,
  CASE WHEN @sort_key::text = 'page_type ASC' THEN page_type END ASC,
  CASE WHEN @sort_key::text = 'page_type DESC' THEN page_type END DESC,
  CASE WHEN @sort_key::text = 'created_at ASC' THEN created_at END ASC,
  CASE WHEN @sort_key::text = 'created_at DESC' THEN created_at END DESC,
  CASE WHEN @sort_key::text = 'updated_at ASC' THEN updated_at END ASC,
  CASE WHEN @sort_key::text = 'updated_at DESC' THEN updated_at END DESC,
  CASE WHEN @sort_key::text = 'published_at ASC' THEN published_at END ASC,
  CASE WHEN @sort_key::text = 'published_at DESC' THEN published_at END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountPages :one
SELECT COUNT(*) FROM pages
WHERE (@q = '' OR title ILIKE '%' || @q || '%' OR slug ILIKE '%' || @q || '%' OR description ILIKE '%' || @q || '%')
  AND (@page_type_filter = '' OR page_type = @page_type_filter)
  AND (@slug_filter = '' OR slug = @slug_filter)
  AND (@status_filter = '' OR status = @status_filter);

-- name: ListPublishedPages :many
SELECT id, title, slug, description, template_id, theme_id,
       COALESCE(blocks, '[]'::jsonb) AS blocks,
       COALESCE(meta, '{}'::jsonb) AS meta,
       status, page_type, published_at, created_by, created_at, updated_at
FROM pages
WHERE status = 'published' AND page_type IN ('page', 'landing', 'about', 'service', 'event', 'custom')
ORDER BY created_at DESC;

-- name: GetPage :one
SELECT id, title, slug, description, template_id, theme_id,
       COALESCE(blocks, '[]'::jsonb) AS blocks,
       COALESCE(meta, '{}'::jsonb) AS meta,
       status, page_type, published_at, created_by, created_at, updated_at
FROM pages
WHERE id = @id;

-- name: GetPublishedPageBySlug :one
SELECT id, title, slug, description, template_id, theme_id,
       COALESCE(blocks, '[]'::jsonb) AS blocks,
       COALESCE(meta, '{}'::jsonb) AS meta,
       status, page_type, published_at, created_by, created_at, updated_at
FROM pages
WHERE slug = @slug AND status = 'published' AND page_type IN ('page', 'landing', 'about', 'service', 'event', 'custom');

-- name: PageSlugExists :one
SELECT EXISTS(SELECT 1 FROM pages WHERE slug = @slug);

-- name: InsertPage :one
INSERT INTO pages (title, slug, description, template_id, theme_id, blocks, meta, status, page_type, created_by)
VALUES (@title, @slug, @description, @template_id, @theme_id, @blocks, @meta, @status, @page_type, @created_by)
RETURNING id, title, slug, description, template_id, theme_id,
          COALESCE(blocks, '[]'::jsonb) AS blocks,
          COALESCE(meta, '{}'::jsonb) AS meta,
          status, page_type, published_at, created_by, created_at, updated_at;

-- name: UpdatePage :one
-- COALESCE-armed patch semantics (§16; §1.3 data-loss fix): NULL params keep
-- the existing column value, empty strings on the key fields do too.
UPDATE pages
SET title = COALESCE(NULLIF(@title, ''), title),
    slug = COALESCE(NULLIF(@slug, ''), slug),
    description = COALESCE(sqlc.narg(description), description),
    template_id = COALESCE(sqlc.narg(template_id), template_id),
    theme_id = COALESCE(sqlc.narg(theme_id), theme_id),
    blocks = COALESCE(sqlc.narg(blocks)::jsonb, blocks),
    meta = COALESCE(sqlc.narg(meta)::jsonb, meta),
    status = COALESCE(NULLIF(@status, ''), status),
    page_type = COALESCE(NULLIF(@page_type, ''), page_type),
    updated_at = now()
WHERE id = @id
RETURNING id, title, slug, description, template_id, theme_id,
          COALESCE(blocks, '[]'::jsonb) AS blocks,
          COALESCE(meta, '{}'::jsonb) AS meta,
          status, page_type, published_at, created_by, created_at, updated_at;

-- name: DeletePage :execrows
DELETE FROM pages WHERE id = @id;

-- name: PublishPage :one
UPDATE pages
SET status = 'published', published_at = now(), updated_at = now()
WHERE id = @id
RETURNING id, title, slug, description, template_id, theme_id,
          COALESCE(blocks, '[]'::jsonb) AS blocks,
          COALESCE(meta, '{}'::jsonb) AS meta,
          status, page_type, published_at, created_by, created_at, updated_at;

-- name: ArchivePage :one
UPDATE pages
SET status = 'archived', published_at = NULL, updated_at = now()
WHERE id = @id
RETURNING id, title, slug, description, template_id, theme_id,
          COALESCE(blocks, '[]'::jsonb) AS blocks,
          COALESCE(meta, '{}'::jsonb) AS meta,
          status, page_type, published_at, created_by, created_at, updated_at;
