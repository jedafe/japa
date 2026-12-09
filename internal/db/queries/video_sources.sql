-- Video sources: canonical external video records for imports and uploads.

-- name: CreateOrUpdateVideoSource :one
INSERT INTO video_sources (author_user_id, source_type, source_url, external_id, title, description, category, thumbnail_url, thumbnail_media_id, duration_secs, field_values, status, source_id, slug) VALUES (@author_user_id, @source_type, @source_url, @external_id, @title, @description, @category, @thumbnail_url, @thumbnail_media_id, @duration_secs, COALESCE(@field_values, '{}'::jsonb), COALESCE(@status, 'active'), @source_id, @slug)
ON CONFLICT (source_url) DO UPDATE SET
 author_user_id = EXCLUDED.author_user_id,
 source_type = EXCLUDED.source_type,
 external_id = EXCLUDED.external_id,
 title = EXCLUDED.title,
 description = EXCLUDED.description,
 category = COALESCE(EXCLUDED.category, video_sources.category),
 thumbnail_url = EXCLUDED.thumbnail_url,
 thumbnail_media_id = EXCLUDED.thumbnail_media_id,
 duration_secs = EXCLUDED.duration_secs,
 field_values = EXCLUDED.field_values,
 source_id = COALESCE(EXCLUDED.source_id, video_sources.source_id),
 status = 'active',
 updated_at = now()
RETURNING *;

-- name: GetVideoSourceByID :one
SELECT *
FROM video_sources
WHERE id = @id;

-- name: GetVideoSourceBySlug :one
-- §106 — /video/{slug} resolves bare video sources by slug (UUIDs still
-- resolve via GetVideoSourceByID).
SELECT *
FROM video_sources
WHERE LOWER(slug) = LOWER(@slug);

-- name: GetVideoSourceByURL :one
SELECT *
FROM video_sources
WHERE source_url = @source_url;

-- name: GetVideoSourceByExternalID :one
SELECT *
FROM video_sources
WHERE source_type = @source_type AND external_id = @external_id;

-- name: ListVideoSourcesByAuthor :many
SELECT vs.*
FROM video_sources vs
JOIN users u ON u.id = vs.author_user_id
WHERE (lower(u.username) = lower(@username) OR lower(u.public_username) = lower(@username)
 -- §50 former-username amendment: resolves a former handle to the owner's
 -- current canonical; inert while any live handle claims the name.
 OR u.username = (SELECT u2.username FROM username_redirects ur
                  JOIN users u2 ON u2.id = ur.user_id AND u2.status != 'deleted'
                 WHERE lower(ur.username) = lower(@username)
                   AND NOT EXISTS (SELECT 1 FROM users ux
                                    WHERE lower(ux.username) = lower(@username)
                                       OR lower(ux.public_username) = lower(@username))))
 AND vs.status = 'active'
ORDER BY vs.created_at DESC, vs.id DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: ListVideoSourcesByAuthorUserID :many
SELECT *
FROM video_sources
WHERE author_user_id = @author_user_id
ORDER BY created_at DESC, id DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: ReassignVideoSourcesAuthor :exec
-- Transfer all sources from a synthetic channel user to a real claimant.
UPDATE video_sources
SET author_user_id = @new_author_user_id, updated_at = now()
WHERE author_user_id = @old_author_user_id;

-- name: ListVideoSourcesBySourceID :many
-- Returns active video sources linked to a canonical intel_sources row.
SELECT *
FROM video_sources
WHERE source_id = @source_id AND status = 'active'
ORDER BY created_at DESC, id DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountVideoSourcesBySourceID :one
SELECT COUNT(*)::int AS total
FROM video_sources
WHERE source_id = @source_id AND status = 'active';

-- name: ListVideoSourceItemsBySourceID :many
-- Same scope as ListVideoSourcesBySourceID, plus the author's username and the
-- published content slug (if the video was imported as a post) so /sources
-- item cards can link in-app instead of to the external video URL (§106).
-- The content's engagement counters ride along so the source item feed can
-- sort by them — without them popular/discussed/upvoted were all-zero ties.
SELECT vs.id, vs.title, vs.description, vs.source_url, vs.thumbnail_url,
       vs.duration_secs, vs.created_at, vs.slug AS video_slug,
       COALESCE(u.public_username, u.username, '') AS author_username,
       COALESCE(c.slug, '') AS content_slug,
       COALESCE(c.view_count, 0) AS view_count,
       COALESCE(c.comment_count, 0) AS comment_count,
       COALESCE(c.share_count, 0) AS share_count,
       COALESCE(c.vote_score, 0) AS vote_score
FROM video_sources vs
JOIN users u ON u.id = vs.author_user_id
LEFT JOIN LATERAL (
    SELECT c1.slug, c1.view_count, c1.comment_count, c1.share_count,
           (SELECT COUNT(*)::int FROM reactions r
            WHERE r.entity_id = c1.id AND r.entity_type = 'content') AS vote_score
    FROM contents c1
    WHERE c1.video_source_id = vs.id
      AND c1.deleted_at IS NULL
      AND c1.status = 'published'
    ORDER BY c1.published_at DESC NULLS LAST, c1.created_at DESC
    LIMIT 1
) c ON TRUE
WHERE vs.source_id = @source_id AND vs.status = 'active'
ORDER BY
 CASE
 WHEN @sort_mode::text = 'popular' THEN COALESCE(c.view_count, 0)
 WHEN @sort_mode::text = 'discussed' THEN COALESCE(c.comment_count, 0)
 WHEN @sort_mode::text = 'upvoted' THEN COALESCE(c.vote_score, 0)
 END DESC NULLS LAST,
 vs.created_at DESC, vs.id DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: LinkVideoSourcesToChannel :exec
-- Backfill: when a channel intel source is registered, link that channel's
-- previously-imported videos to it. video_sources.author_user_id is the
-- synthetic channel user (§106) — every non-upload video under it belongs
-- to the channel source. Only fills NULLs so explicit links are kept.
UPDATE video_sources
SET source_id = @source_id, updated_at = now()
WHERE author_user_id = @author_user_id
  AND source_id IS NULL
  AND source_type != 'upload';

-- name: SetVideoSourceIntelSource :exec
-- Force-stamps the canonical intel_sources link on a video source. Used by
-- the channel sync poller when the channel row it polled differs from the
-- row CreateAutoForVideo matched (different URL shape for the same channel).
UPDATE video_sources
SET source_id = @source_id, updated_at = now()
WHERE id = @id;

-- name: GetVideoChannelUsernameBySourceID :one
-- The channel account username behind a video_channel intel source — every
-- non-upload video under the source shares the synthetic channel author.
SELECT COALESCE(u.public_username, u.username, '') AS username
FROM video_sources vs
JOIN users u ON u.id = vs.author_user_id
WHERE vs.source_id = @source_id AND vs.source_type != 'upload'
ORDER BY vs.created_at ASC
LIMIT 1;

-- name: UpdateVideoSourceStatus :one
-- Used by the takedown approval flow to hide a specific video.
UPDATE video_sources
SET status = @status, updated_at = now()
WHERE id = @id
RETURNING *;

-- name: ListVideoSourcesForAdmin :many
-- Admin queue with optional status/source_type filters, text search, and sorting.
SELECT
 vs.id, vs.author_user_id, vs.source_type, vs.source_url, vs.external_id,
 vs.title, vs.description, vs.category, vs.thumbnail_url, vs.thumbnail_media_id,
 vs.duration_secs, vs.status, vs.field_values, vs.source_id, vs.created_at, vs.updated_at,
 u.username AS author_username
FROM video_sources vs
JOIN users u ON u.id = vs.author_user_id
WHERE (@status::text = '' OR vs.status = @status)
 AND (@source_type::text = '' OR vs.source_type = @source_type)
 AND (@q::text = '' OR vs.title ILIKE '%' || @q || '%' OR vs.source_url ILIKE '%' || @q || '%' OR u.username ILIKE '%' || @q || '%')
ORDER BY
 CASE WHEN @sort = 'title' AND @dir = 'asc' THEN vs.title END ASC NULLS LAST,
 CASE WHEN @sort = 'title' AND @dir = 'desc' THEN vs.title END DESC NULLS FIRST,
 CASE WHEN @sort = 'source_type' AND @dir = 'asc' THEN vs.source_type END ASC NULLS LAST,
 CASE WHEN @sort = 'source_type' AND @dir = 'desc' THEN vs.source_type END DESC NULLS FIRST,
 CASE WHEN @sort = 'status' AND @dir = 'asc' THEN vs.status END ASC NULLS LAST,
 CASE WHEN @sort = 'status' AND @dir = 'desc' THEN vs.status END DESC NULLS FIRST,
 CASE WHEN @sort = 'created_at' AND @dir = 'asc' THEN vs.created_at END ASC NULLS LAST,
 CASE WHEN @sort = 'created_at' AND @dir = 'desc' THEN vs.created_at END DESC NULLS FIRST,
 vs.created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountVideoSourcesForAdmin :one
-- Total for admin video sources list (same filters as ListVideoSourcesForAdmin).
SELECT COUNT(*)::int AS total
FROM video_sources vs
JOIN users u ON u.id = vs.author_user_id
WHERE (@status::text = '' OR vs.status = @status)
 AND (@source_type::text = '' OR vs.source_type = @source_type)
 AND (@q::text = '' OR vs.title ILIKE '%' || @q || '%' OR vs.source_url ILIKE '%' || @q || '%' OR u.username ILIKE '%' || @q || '%');
