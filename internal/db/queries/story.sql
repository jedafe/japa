-- Story meta sync queries (§79 Community Story Wall).
-- The contents service keeps story_meta in sync for content_type='story'
-- rows created or updated through the generic contents pipeline (/create
-- composer, AI tools). The dedicated /stories endpoints in internal/story
-- write the same table directly via pgx.

-- name: GetCountrySpaceIDByGeoCode :one
SELECT id
FROM spaces
WHERE level = 'country'
 AND geo_code = @geo_code
 AND status = 'active'
 AND deleted_at IS NULL;

-- name: GetStoryMetaByContent :one
-- Full row so the caller can merge per-field (field_values keys absent from
-- an update keep their existing values instead of being wiped to NULL).
SELECT id, content_id, origin_space_id, destination_space_id,
 relocation_year, visa_category, profession, biggest_challenge,
 most_useful_resource, best_advice, verified,
 ai_generated, ai_model, hitl_reviewed_by, ai_generated_at,
 hitl_reviewed_at, is_japabot_indexed, created_at, updated_at
FROM story_meta
WHERE content_id = @content_id;

-- name: InsertStoryMeta :exec
-- Upsert on the (content_id) unique key — the composer sync and
-- the dedicated /stories service both write this table; a story created
-- through one path and completed through the other must not produce a
-- duplicate row (migration 000620).
INSERT INTO story_meta (content_id, origin_space_id, destination_space_id, relocation_year, visa_category, profession, biggest_challenge, most_useful_resource, best_advice) VALUES (@content_id, sqlc.narg(origin_space_id), @destination_space_id, sqlc.narg(relocation_year), sqlc.narg(visa_category), sqlc.narg(profession), sqlc.narg(biggest_challenge), sqlc.narg(most_useful_resource), sqlc.narg(best_advice))

ON CONFLICT (content_id) DO UPDATE SET
 origin_space_id = COALESCE(EXCLUDED.origin_space_id, story_meta.origin_space_id),
 destination_space_id = EXCLUDED.destination_space_id,
 relocation_year = COALESCE(EXCLUDED.relocation_year, story_meta.relocation_year),
 visa_category = COALESCE(EXCLUDED.visa_category, story_meta.visa_category),
 profession = COALESCE(EXCLUDED.profession, story_meta.profession),
 biggest_challenge = COALESCE(EXCLUDED.biggest_challenge, story_meta.biggest_challenge),
 most_useful_resource = COALESCE(EXCLUDED.most_useful_resource, story_meta.most_useful_resource),
 best_advice = COALESCE(EXCLUDED.best_advice, story_meta.best_advice),
 updated_at = now();

-- name: UpdateStoryMetaByContent :exec
UPDATE story_meta
SET origin_space_id = sqlc.narg(origin_space_id),
 destination_space_id = @destination_space_id,
 relocation_year = sqlc.narg(relocation_year),
 visa_category = sqlc.narg(visa_category),
 profession = sqlc.narg(profession),
 biggest_challenge = sqlc.narg(biggest_challenge),
 most_useful_resource = sqlc.narg(most_useful_resource),
 best_advice = sqlc.narg(best_advice),
 updated_at = now()
WHERE content_id = @content_id;

-- name: UpsertStoryMeta :exec
INSERT INTO story_meta (
    content_id, origin_space_id, destination_space_id,
    relocation_year, visa_category, profession, biggest_challenge,
    most_useful_resource, best_advice, verified,
    ai_generated, ai_model, hitl_reviewed_by, ai_generated_at,
    hitl_reviewed_at, is_japabot_indexed
) VALUES (@content_id, @origin_space_id, @destination_space_id,
          @relocation_year, @visa_category, @profession, @biggest_challenge,
          @most_useful_resource, @best_advice, @verified,
          @ai_generated, @ai_model, @hitl_reviewed_by, @ai_generated_at,
          @hitl_reviewed_at, @is_japabot_indexed)
ON CONFLICT (content_id) DO UPDATE SET
    origin_space_id = EXCLUDED.origin_space_id,
    destination_space_id = EXCLUDED.destination_space_id,
    relocation_year = EXCLUDED.relocation_year,
    visa_category = EXCLUDED.visa_category,
    profession = EXCLUDED.profession,
    biggest_challenge = EXCLUDED.biggest_challenge,
    most_useful_resource = EXCLUDED.most_useful_resource,
    best_advice = EXCLUDED.best_advice,
    verified = EXCLUDED.verified,
    ai_generated = EXCLUDED.ai_generated,
    ai_model = EXCLUDED.ai_model,
    hitl_reviewed_by = EXCLUDED.hitl_reviewed_by,
    ai_generated_at = EXCLUDED.ai_generated_at,
    hitl_reviewed_at = EXCLUDED.hitl_reviewed_at,
    is_japabot_indexed = EXCLUDED.is_japabot_indexed,
    updated_at = now();

-- name: UpdateStoryMeta :exec
UPDATE story_meta
SET origin_space_id = @origin_space_id,
    destination_space_id = @destination_space_id,
    relocation_year = @relocation_year,
    visa_category = @visa_category,
    profession = @profession,
    biggest_challenge = @biggest_challenge,
    most_useful_resource = @most_useful_resource,
    best_advice = @best_advice,
    verified = false,
    hitl_reviewed_by = NULL,
    hitl_reviewed_at = NULL,
    updated_at = now()
WHERE content_id = @content_id;

-- name: GetCountrySpaceGeoCode :one
SELECT geo_code FROM spaces WHERE id = @id AND level = 'country' AND deleted_at IS NULL;

-- name: PruneStoryContentSpacesExcept :exec
DELETE FROM content_spaces
WHERE content_spaces.content_id = @content_id AND content_spaces.space_id <> @keep_space_id
  AND content_spaces.content_id IN (SELECT id FROM contents WHERE id = @content_id);

-- name: GetStoryMeta :one
SELECT id, content_id, origin_space_id, destination_space_id,
       relocation_year, visa_category, profession, biggest_challenge,
       most_useful_resource, best_advice, verified,
       ai_generated, ai_model, hitl_reviewed_by, ai_generated_at,
       hitl_reviewed_at, is_japabot_indexed, created_at, updated_at
FROM story_meta
WHERE content_id = @content_id;

-- name: VerifyStoryMeta :execrows
UPDATE story_meta
SET verified = true,
    hitl_reviewed_by = @hitl_reviewed_by,
    hitl_reviewed_at = now(),
    updated_at = now()
WHERE content_id = @content_id;

-- name: UnverifyStoryMeta :execrows
UPDATE story_meta
SET verified = false,
    hitl_reviewed_by = null,
    hitl_reviewed_at = null,
    updated_at = now()
WHERE content_id = @content_id;

-- name: ListStories :many
SELECT c.id, c.author_id, c.title, c.slug, c.body, c.body_html,
       c.status, c.visibility, c.view_count, c.comment_count,
       c.published_at, c.created_at, c.updated_at,
       sm.origin_space_id, os.name AS origin_space_name, os.geo_code AS origin_space_code,
       sm.destination_space_id, ds.name AS dest_space_name, ds.geo_code AS dest_space_code, ds.slug AS dest_space_slug,
       sm.relocation_year, sm.visa_category, sm.profession,
       sm.biggest_challenge, sm.most_useful_resource, sm.best_advice,
       COALESCE(sm.verified, false) AS verified,
       COALESCE(up.display_name, u.public_username, u.username) AS author_name, u.username AS author_username, up.display_name AS author_display_name, up.avatar_url AS author_avatar,
       (SELECT COUNT(*)::int FROM reactions WHERE entity_type = 'content' AND entity_id = c.id) AS reaction_count,
       (SELECT COUNT(*)::int FROM bookmarks WHERE entity_type = 'content' AND entity_id = c.id) AS bookmark_count,
       COALESCE(u.verified, false) AS author_verified, u.verification_type AS author_verification_type
FROM contents c
JOIN story_meta sm ON sm.content_id = c.id
LEFT JOIN spaces os ON os.id = sm.origin_space_id
JOIN spaces ds ON ds.id = sm.destination_space_id
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
WHERE c.content_type = 'story'
  AND c.status = CASE WHEN @status::text = '' THEN 'published' ELSE @status END
  AND c.deleted_at IS NULL
  AND (@origin_space_id::uuid IS NULL OR sm.origin_space_id = @origin_space_id)
  AND (@dest_space_id::uuid IS NULL OR sm.destination_space_id = @dest_space_id)
  AND (@visa_category::text = '' OR sm.visa_category = @visa_category)
  AND (@profession::text = '' OR sm.profession ILIKE @profession ESCAPE '\')
  AND (
    c.visibility = 'public'
    OR (c.author_id = @requester_id AND c.author_id IS NOT NULL)
    OR (c.visibility = 'members' AND @can_see_members::boolean)
    OR (c.visibility = 'private' AND @can_see_private::boolean)
  )
ORDER BY
  CASE WHEN @sort_key::text = 'top' THEN c.view_count END DESC,
  CASE WHEN @sort_key::text = 'top' THEN c.comment_count END DESC,
  CASE WHEN @sort_key::text = 'top' THEN c.published_at END DESC,
  CASE WHEN @sort_key::text <> 'top' THEN c.published_at END DESC NULLS LAST,
  CASE WHEN @sort_key::text <> 'top' THEN c.created_at END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountStories :one
SELECT COUNT(*) FROM contents c
JOIN story_meta sm ON sm.content_id = c.id
WHERE c.content_type = 'story'
  AND c.status = CASE WHEN @status::text = '' THEN 'published' ELSE @status END
  AND c.deleted_at IS NULL
  AND (@origin_space_id::uuid IS NULL OR sm.origin_space_id = @origin_space_id)
  AND (@dest_space_id::uuid IS NULL OR sm.destination_space_id = @dest_space_id)
  AND (@visa_category::text = '' OR sm.visa_category = @visa_category)
  AND (@profession::text = '' OR sm.profession ILIKE @profession ESCAPE '\')
  AND (
    c.visibility = 'public'
    OR (c.author_id = @requester_id AND c.author_id IS NOT NULL)
    OR (c.visibility = 'members' AND @can_see_members::boolean)
    OR (c.visibility = 'private' AND @can_see_private::boolean)
  );

-- name: GetStoryBySlug :one
SELECT c.id, c.author_id, c.title, c.slug, c.body, c.body_html,
       c.status, c.visibility, c.view_count, c.comment_count,
       c.published_at, c.created_at, c.updated_at,
       sm.origin_space_id, os.name AS origin_space_name, os.geo_code AS origin_space_code,
       sm.destination_space_id, ds.name AS dest_space_name, ds.geo_code AS dest_space_code, ds.slug AS dest_space_slug,
       sm.relocation_year, sm.visa_category, sm.profession,
       sm.biggest_challenge, sm.most_useful_resource, sm.best_advice,
       COALESCE(sm.verified, false) AS verified,
       COALESCE(up.display_name, u.public_username, u.username) AS author_name, u.username AS author_username, up.display_name AS author_display_name, up.avatar_url AS author_avatar,
       (SELECT COUNT(*)::int FROM reactions WHERE entity_type = 'content' AND entity_id = c.id) AS reaction_count,
       (SELECT COUNT(*)::int FROM bookmarks WHERE entity_type = 'content' AND entity_id = c.id) AS bookmark_count,
       COALESCE(u.verified, false) AS author_verified, u.verification_type AS author_verification_type,
       bs.id AS series_id, bs.title AS series_title, bs.slug AS series_slug,
       bsp.position AS series_part,
       (SELECT COUNT(*) FROM blog_series_posts WHERE series_id = bs.id) AS series_total,
       c.featured_image_id, fm.storage_bucket AS featured_storage_bucket, fm.storage_path AS featured_storage_path,
       c.header_image_id, hm.storage_bucket AS header_storage_bucket, hm.storage_path AS header_storage_path,
       c.seo_indexable
FROM contents c
LEFT JOIN story_meta sm ON sm.content_id = c.id
LEFT JOIN spaces os ON os.id = sm.origin_space_id
LEFT JOIN spaces ds ON ds.id = sm.destination_space_id
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
LEFT JOIN blog_series_posts bsp ON bsp.content_id = c.id
LEFT JOIN blog_series bs ON bs.id = bsp.series_id AND bs.deleted_at IS NULL
LEFT JOIN media fm ON fm.id = c.featured_image_id AND fm.deleted_at IS NULL
LEFT JOIN media hm ON hm.id = c.header_image_id AND hm.deleted_at IS NULL
WHERE c.slug = @slug AND c.content_type = 'story'
  AND c.deleted_at IS NULL
LIMIT 1;

-- name: GetStoryByID :one
SELECT c.id, c.author_id, c.title, c.slug, c.body, c.body_html,
       c.status, c.visibility, c.view_count, c.comment_count,
       c.published_at, c.created_at, c.updated_at,
       sm.origin_space_id, os.name AS origin_space_name, os.geo_code AS origin_space_code,
       sm.destination_space_id, ds.name AS dest_space_name, ds.geo_code AS dest_space_code, ds.slug AS dest_space_slug,
       sm.relocation_year, sm.visa_category, sm.profession,
       sm.biggest_challenge, sm.most_useful_resource, sm.best_advice,
       COALESCE(sm.verified, false) AS verified,
       COALESCE(up.display_name, u.public_username, u.username) AS author_name, u.username AS author_username, up.display_name AS author_display_name, up.avatar_url AS author_avatar,
       (SELECT COUNT(*)::int FROM reactions WHERE entity_type = 'content' AND entity_id = c.id) AS reaction_count,
       (SELECT COUNT(*)::int FROM bookmarks WHERE entity_type = 'content' AND entity_id = c.id) AS bookmark_count,
       COALESCE(u.verified, false) AS author_verified, u.verification_type AS author_verification_type,
       bs.id AS series_id, bs.title AS series_title, bs.slug AS series_slug,
       bsp.position AS series_part,
       (SELECT COUNT(*) FROM blog_series_posts WHERE series_id = bs.id) AS series_total,
       c.featured_image_id, fm.storage_bucket AS featured_storage_bucket, fm.storage_path AS featured_storage_path,
       c.header_image_id, hm.storage_bucket AS header_storage_bucket, hm.storage_path AS header_storage_path,
       c.seo_indexable
FROM contents c
LEFT JOIN story_meta sm ON sm.content_id = c.id
LEFT JOIN spaces os ON os.id = sm.origin_space_id
LEFT JOIN spaces ds ON ds.id = sm.destination_space_id
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
LEFT JOIN blog_series_posts bsp ON bsp.content_id = c.id
LEFT JOIN blog_series bs ON bs.id = bsp.series_id AND bs.deleted_at IS NULL
LEFT JOIN media fm ON fm.id = c.featured_image_id AND fm.deleted_at IS NULL
LEFT JOIN media hm ON hm.id = c.header_image_id AND hm.deleted_at IS NULL
WHERE c.id = @id AND c.content_type = 'story'
  AND c.deleted_at IS NULL
LIMIT 1;

-- name: AdminListStories :many
SELECT c.id, c.author_id, c.title, c.slug, c.body, c.body_html,
       c.status, c.visibility, c.view_count, c.comment_count,
       c.published_at, c.created_at, c.updated_at,
       sm.origin_space_id, os.name AS origin_space_name, os.geo_code AS origin_space_code,
       sm.destination_space_id, ds.name AS dest_space_name, ds.geo_code AS dest_space_code, ds.slug AS dest_space_slug,
       sm.relocation_year, sm.visa_category, sm.profession,
       sm.biggest_challenge, sm.most_useful_resource, sm.best_advice,
       COALESCE(sm.verified, false) AS verified,
       COALESCE(up.display_name, u.public_username, u.username) AS author_name, u.username AS author_username, up.display_name AS author_display_name, up.avatar_url AS author_avatar,
       (SELECT COUNT(*)::int FROM reactions WHERE entity_type = 'content' AND entity_id = c.id) AS reaction_count,
       (SELECT COUNT(*)::int FROM bookmarks WHERE entity_type = 'content' AND entity_id = c.id) AS bookmark_count,
       COALESCE(u.verified, false) AS author_verified, u.verification_type AS author_verification_type
FROM contents c
JOIN story_meta sm ON sm.content_id = c.id
LEFT JOIN spaces os ON os.id = sm.origin_space_id
JOIN spaces ds ON ds.id = sm.destination_space_id
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
WHERE c.content_type = 'story'
  AND (@deleted::text = 'only' AND c.deleted_at IS NOT NULL
       OR @deleted::text = 'all'
       OR (@deleted::text <> 'only' AND @deleted::text <> 'all' AND c.deleted_at IS NULL))
  AND (@status::text = '' OR c.status = @status)
  AND (sqlc.narg(verified)::boolean IS NULL OR sm.verified = sqlc.narg(verified))
  AND (@q::text = '' OR c.title ILIKE '%' || @q || '%')
  AND (@dest_space_id::uuid IS NULL OR sm.destination_space_id = @dest_space_id)
ORDER BY
  CASE WHEN @sort_key::text = 'oldest' THEN c.created_at END ASC,
  CASE WHEN @sort_key::text = 'title' THEN c.title END ASC,
  CASE WHEN @sort_key::text <> 'oldest' AND @sort_key::text <> 'title' THEN c.created_at END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: AdminCountStories :one
SELECT COUNT(*) FROM contents c
JOIN story_meta sm ON sm.content_id = c.id
WHERE c.content_type = 'story'
  AND (@deleted::text = 'only' AND c.deleted_at IS NOT NULL
       OR @deleted::text = 'all'
       OR (@deleted::text <> 'only' AND @deleted::text <> 'all' AND c.deleted_at IS NULL))
  AND (@status::text = '' OR c.status = @status)
  AND (sqlc.narg(verified)::boolean IS NULL OR sm.verified = sqlc.narg(verified))
  AND (@q::text = '' OR c.title ILIKE '%' || @q || '%')
  AND (@dest_space_id::uuid IS NULL OR sm.destination_space_id = @dest_space_id);
