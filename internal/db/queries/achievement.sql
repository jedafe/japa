-- name: CreateAchievementMeta :exec
INSERT INTO achievement_meta (
    content_id, milestone_type, destination_space_id,
    origin_space_id, is_anonymous
) VALUES (@content_id, sqlc.narg(milestone_type), @destination_space_id,
          @origin_space_id, @is_anonymous);

-- name: GetAchievementMeta :one
SELECT id, content_id, milestone_type, destination_space_id,
       origin_space_id, is_anonymous, created_at
FROM achievement_meta
WHERE content_id = @content_id;

-- name: UpdateAchievementMeta :exec
UPDATE achievement_meta
SET milestone_type = sqlc.narg(milestone_type),
    destination_space_id = @destination_space_id,
    origin_space_id = @origin_space_id,
    is_anonymous = @is_anonymous
WHERE content_id = @content_id;

-- name: GetAchievementSpaceLevel :one
SELECT level FROM spaces WHERE id = @id AND deleted_at IS NULL;

-- name: ListAchievements :many
SELECT c.id, c.author_id, c.title, c.slug, c.body, c.body_html,
       c.status, c.visibility, c.view_count, c.comment_count,
       (SELECT COUNT(*) FROM reactions r
        WHERE r.entity_id = c.id
          AND r.entity_type = 'content') AS reaction_count,
       c.published_at, c.created_at, c.updated_at,
       am.milestone_type,
       am.origin_space_id, os.name AS origin_space_name, os.geo_code AS origin_space_code,
       am.destination_space_id, ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       am.is_anonymous,
       u.username AS author_name, up.avatar_url AS author_avatar,
       u.verified AS author_verified, u.verification_type AS author_verification_type,
       c.seo_indexable
FROM contents c
JOIN achievement_meta am ON am.content_id = c.id
LEFT JOIN spaces os ON os.id = am.origin_space_id
JOIN spaces ds ON ds.id = am.destination_space_id
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
WHERE c.content_type = 'achievement'
  AND c.status = CASE WHEN @status::text = '' THEN 'published' ELSE @status END
  AND c.deleted_at IS NULL
  AND (@dest_space_id::uuid IS NULL OR am.destination_space_id = @dest_space_id)
  AND (@milestone_type::text = '' OR am.milestone_type = @milestone_type)
ORDER BY
  CASE WHEN @sort_key::text = 'top' THEN c.view_count END DESC,
  CASE WHEN @sort_key::text = 'top' THEN c.comment_count END DESC,
  CASE WHEN @sort_key::text = 'top' THEN c.published_at END DESC,
  CASE WHEN @sort_key::text <> 'top' THEN c.published_at END DESC NULLS LAST,
  CASE WHEN @sort_key::text <> 'top' THEN c.created_at END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountAchievements :one
SELECT COUNT(*) FROM contents c
JOIN achievement_meta am ON am.content_id = c.id
WHERE c.content_type = 'achievement'
  AND c.status = CASE WHEN @status::text = '' THEN 'published' ELSE @status END
  AND c.deleted_at IS NULL
  AND (@dest_space_id::uuid IS NULL OR am.destination_space_id = @dest_space_id)
  AND (@milestone_type::text = '' OR am.milestone_type = @milestone_type);

-- name: GetAchievementBySlug :one
SELECT c.id, c.author_id, c.title, c.slug, c.body, c.body_html,
       c.status, c.visibility, c.view_count, c.comment_count,
       (SELECT COUNT(*) FROM reactions r
        WHERE r.entity_id = c.id
          AND r.entity_type = 'content') AS reaction_count,
       c.published_at, c.created_at, c.updated_at,
       am.milestone_type,
       am.origin_space_id, os.name AS origin_space_name, os.geo_code AS origin_space_code,
       am.destination_space_id, ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       am.is_anonymous,
       u.username AS author_name, up.avatar_url AS author_avatar,
       u.verified AS author_verified, u.verification_type AS author_verification_type,
       c.seo_indexable
FROM contents c
JOIN achievement_meta am ON am.content_id = c.id
LEFT JOIN spaces os ON os.id = am.origin_space_id
JOIN spaces ds ON ds.id = am.destination_space_id
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
WHERE c.slug = @slug AND c.content_type = 'achievement'
  AND c.deleted_at IS NULL
  AND (c.status = 'published' OR c.author_id = @viewer_id::uuid)
LIMIT 1;

-- name: GetAchievementByID :one
SELECT c.id, c.author_id, c.title, c.slug, c.body, c.body_html,
       c.status, c.visibility, c.view_count, c.comment_count,
       (SELECT COUNT(*) FROM reactions r
        WHERE r.entity_id = c.id
          AND r.entity_type = 'content') AS reaction_count,
       c.published_at, c.created_at, c.updated_at,
       am.milestone_type,
       am.origin_space_id, os.name AS origin_space_name, os.geo_code AS origin_space_code,
       am.destination_space_id, ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       am.is_anonymous,
       u.username AS author_name, up.avatar_url AS author_avatar,
       u.verified AS author_verified, u.verification_type AS author_verification_type,
       c.seo_indexable
FROM contents c
JOIN achievement_meta am ON am.content_id = c.id
LEFT JOIN spaces os ON os.id = am.origin_space_id
JOIN spaces ds ON ds.id = am.destination_space_id
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
WHERE c.id = @id AND c.content_type = 'achievement'
  AND c.deleted_at IS NULL
  AND (c.status = 'published' OR c.author_id = @viewer_id::uuid)
LIMIT 1;

-- name: GetAchievementByIDAnyStatus :one
SELECT c.id, c.author_id, c.title, c.slug, c.body, c.body_html,
       c.status, c.visibility, c.view_count, c.comment_count,
       (SELECT COUNT(*) FROM reactions r
        WHERE r.entity_id = c.id
          AND r.entity_type = 'content') AS reaction_count,
       c.published_at, c.created_at, c.updated_at,
       am.milestone_type,
       am.origin_space_id, os.name AS origin_space_name, os.geo_code AS origin_space_code,
       am.destination_space_id, ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       am.is_anonymous,
       u.username AS author_name, up.avatar_url AS author_avatar,
       u.verified AS author_verified, u.verification_type AS author_verification_type,
       c.seo_indexable
FROM contents c
JOIN achievement_meta am ON am.content_id = c.id
LEFT JOIN spaces os ON os.id = am.origin_space_id
JOIN spaces ds ON ds.id = am.destination_space_id
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
WHERE c.id = @id AND c.content_type = 'achievement'
  AND c.deleted_at IS NULL
LIMIT 1;

-- name: ListAchievementsBySpace :many
SELECT c.id, c.author_id, c.title, c.slug, c.body, c.body_html,
       c.status, c.visibility, c.view_count, c.comment_count,
       (SELECT COUNT(*) FROM reactions r
        WHERE r.entity_id = c.id
          AND r.entity_type = 'content') AS reaction_count,
       c.published_at, c.created_at, c.updated_at,
       am.milestone_type,
       am.origin_space_id, os.name AS origin_space_name, os.geo_code AS origin_space_code,
       am.destination_space_id, ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       am.is_anonymous,
       u.username AS author_name, up.avatar_url AS author_avatar,
       u.verified AS author_verified, u.verification_type AS author_verification_type,
       c.seo_indexable
FROM contents c
JOIN achievement_meta am ON am.content_id = c.id
LEFT JOIN spaces os ON os.id = am.origin_space_id
JOIN spaces ds ON ds.id = am.destination_space_id
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
WHERE c.content_type = 'achievement'
  AND c.status = 'published' AND c.deleted_at IS NULL
  AND ds.slug = @slug
  AND ds.deleted_at IS NULL AND ds.status = 'active' AND ds.visibility = 'public'
ORDER BY c.published_at DESC NULLS LAST, c.created_at DESC
LIMIT @limit_rows;

-- name: AdminListAchievements :many
SELECT c.id, c.author_id, c.title, c.slug, c.body, c.body_html,
       c.status, c.visibility, c.view_count, c.comment_count,
       (SELECT COUNT(*) FROM reactions r
        WHERE r.entity_id = c.id
          AND r.entity_type = 'content') AS reaction_count,
       c.published_at, c.created_at, c.updated_at,
       am.milestone_type,
       am.origin_space_id, os.name AS origin_space_name, os.geo_code AS origin_space_code,
       am.destination_space_id, ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       am.is_anonymous,
       u.username AS author_name, up.avatar_url AS author_avatar,
       u.verified AS author_verified, u.verification_type AS author_verification_type,
       c.seo_indexable
FROM contents c
JOIN achievement_meta am ON am.content_id = c.id
LEFT JOIN spaces os ON os.id = am.origin_space_id
JOIN spaces ds ON ds.id = am.destination_space_id
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
WHERE c.content_type = 'achievement'
  AND c.deleted_at IS NULL
  AND (@status::text = '' OR c.status = @status)
  AND (@milestone_type::text = '' OR am.milestone_type = @milestone_type)
  AND (@q::text = '' OR c.title ILIKE '%' || @q || '%')
ORDER BY c.created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: AdminCountAchievements :one
SELECT COUNT(*) FROM contents c
JOIN achievement_meta am ON am.content_id = c.id
WHERE c.content_type = 'achievement'
  AND c.deleted_at IS NULL
  AND (@status::text = '' OR c.status = @status)
  AND (@milestone_type::text = '' OR am.milestone_type = @milestone_type)
  AND (@q::text = '' OR c.title ILIKE '%' || @q || '%');
