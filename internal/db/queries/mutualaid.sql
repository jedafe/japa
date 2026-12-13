-- name: CreateMutualAidPost :one
INSERT INTO mutual_aid_posts (
    user_id, post_type, category, title, description,
    destination_space_id, city_space_id, expires_at, is_fulfilled, status
) VALUES (@user_id, @post_type, sqlc.narg(category), @title, sqlc.narg(description),
          @destination_space_id, @city_space_id, @expires_at, false, 'active')
RETURNING id, user_id, post_type, category, title, description,
          destination_space_id, city_space_id, expires_at, is_fulfilled,
          status, created_at, updated_at, deleted_at;

-- name: GetMutualAidPost :one
SELECT m.id, m.user_id, m.post_type, m.category, m.title,
       m.description, m.destination_space_id, m.city_space_id, m.expires_at,
       m.is_fulfilled, m.status, m.created_at, m.updated_at, m.deleted_at,
       u.username AS author_name, up.avatar_url AS author_avatar,
       u.verified AS author_verified, u.verification_type AS author_verification_type,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       cs.name AS city_space_name, cs.geo_code AS city_space_code
FROM mutual_aid_posts m
LEFT JOIN users u ON u.id = m.user_id
LEFT JOIN user_profiles up ON up.user_id = m.user_id
LEFT JOIN spaces ds ON ds.id = m.destination_space_id
LEFT JOIN spaces cs ON cs.id = m.city_space_id
WHERE m.id = @id AND m.deleted_at IS NULL
  AND m.status <> 'removed'
LIMIT 1;

-- name: GetMutualAidPostForViewer :one
SELECT m.id, m.user_id, m.post_type, m.category, m.title,
       m.description, m.destination_space_id, m.city_space_id, m.expires_at,
       m.is_fulfilled, m.status, m.created_at, m.updated_at, m.deleted_at,
       u.username AS author_name, up.avatar_url AS author_avatar,
       u.verified AS author_verified, u.verification_type AS author_verification_type,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       cs.name AS city_space_name, cs.geo_code AS city_space_code
FROM mutual_aid_posts m
LEFT JOIN users u ON u.id = m.user_id
LEFT JOIN user_profiles up ON up.user_id = m.user_id
LEFT JOIN spaces ds ON ds.id = m.destination_space_id
LEFT JOIN spaces cs ON cs.id = m.city_space_id
WHERE m.id = @id AND m.deleted_at IS NULL
  AND (m.status <> 'removed' OR m.user_id = @viewer_id)
LIMIT 1;

-- name: ListMutualAidPosts :many
SELECT m.id, m.user_id, m.post_type, m.category, m.title,
       m.description, m.destination_space_id, m.city_space_id, m.expires_at,
       m.is_fulfilled, m.status, m.created_at, m.updated_at, m.deleted_at,
       u.username AS author_name, up.avatar_url AS author_avatar,
       u.verified AS author_verified, u.verification_type AS author_verification_type,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       cs.name AS city_space_name, cs.geo_code AS city_space_code
FROM mutual_aid_posts m
LEFT JOIN users u ON u.id = m.user_id
LEFT JOIN user_profiles up ON up.user_id = m.user_id
LEFT JOIN spaces ds ON ds.id = m.destination_space_id
LEFT JOIN spaces cs ON cs.id = m.city_space_id
WHERE m.deleted_at IS NULL
  AND m.status = 'active'
  AND m.is_fulfilled = false
  AND (@post_type::text = '' OR m.post_type = @post_type)
  AND (@category::text = '' OR m.category = @category)
  AND (@destination_space_id::uuid IS NULL OR m.destination_space_id = @destination_space_id)
  AND (@city_space_id::uuid IS NULL OR m.city_space_id = @city_space_id)
ORDER BY m.created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountMutualAidPosts :one
SELECT COUNT(*) FROM mutual_aid_posts m
WHERE m.deleted_at IS NULL
  AND m.status = 'active'
  AND m.is_fulfilled = false
  AND (@post_type::text = '' OR m.post_type = @post_type)
  AND (@category::text = '' OR m.category = @category)
  AND (@destination_space_id::uuid IS NULL OR m.destination_space_id = @destination_space_id)
  AND (@city_space_id::uuid IS NULL OR m.city_space_id = @city_space_id);

-- name: UpdateMutualAidPost :execrows
UPDATE mutual_aid_posts
SET category = sqlc.narg(category),
    title = sqlc.narg(title),
    description = sqlc.narg(description),
    updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: SoftDeleteMutualAidPost :execrows
UPDATE mutual_aid_posts
SET deleted_at = now(), updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: MarkMutualAidPostFulfilled :execrows
UPDATE mutual_aid_posts
SET is_fulfilled = true, status = 'fulfilled', updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: RenewMutualAidPost :execrows
UPDATE mutual_aid_posts
SET expires_at = @expires_at, status = 'active', updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: AdminListMutualAidPosts :many
SELECT m.id, m.user_id, m.post_type, m.category, m.title,
       m.description, m.destination_space_id, m.city_space_id, m.expires_at,
       m.is_fulfilled, m.status, m.created_at, m.updated_at, m.deleted_at,
       u.username AS author_name, up.avatar_url AS author_avatar,
       u.verified AS author_verified, u.verification_type AS author_verification_type,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       cs.name AS city_space_name, cs.geo_code AS city_space_code
FROM mutual_aid_posts m
LEFT JOIN users u ON u.id = m.user_id
LEFT JOIN user_profiles up ON up.user_id = m.user_id
LEFT JOIN spaces ds ON ds.id = m.destination_space_id
LEFT JOIN spaces cs ON cs.id = m.city_space_id
WHERE m.deleted_at IS NULL
  AND (@post_type::text = '' OR m.post_type = @post_type)
  AND (@status::text = '' OR m.status = @status)
  AND (@destination_space_id::uuid IS NULL OR m.destination_space_id = @destination_space_id)
  AND (@city_space_id::uuid IS NULL OR m.city_space_id = @city_space_id)
  AND (@q::text = '' OR m.title ILIKE '%' || @q || '%')
ORDER BY m.created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: AdminCountMutualAidPosts :one
SELECT COUNT(*) FROM mutual_aid_posts m
WHERE m.deleted_at IS NULL
  AND (@post_type::text = '' OR m.post_type = @post_type)
  AND (@status::text = '' OR m.status = @status)
  AND (@destination_space_id::uuid IS NULL OR m.destination_space_id = @destination_space_id)
  AND (@city_space_id::uuid IS NULL OR m.city_space_id = @city_space_id)
  AND (@q::text = '' OR m.title ILIKE '%' || @q || '%');

-- name: AdminUpdateMutualAidPostStatus :execrows
UPDATE mutual_aid_posts
SET status = @status, updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: ExpireMutualAidPosts :many
UPDATE mutual_aid_posts
SET status = 'expired', updated_at = now()
WHERE status = 'active' AND expires_at < now() AND deleted_at IS NULL
RETURNING id;

-- name: MutualAidPostsExpiringSoon :many
SELECT id, user_id, title, expires_at
FROM mutual_aid_posts
WHERE status = 'active'
  AND deleted_at IS NULL
  AND expires_at BETWEEN now() AND now() + (@within_hours::text || ' hours')::interval
ORDER BY expires_at ASC;
