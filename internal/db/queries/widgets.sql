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

-- Widget renderer projections (§ sidebar widgets). Every renderer assembled
-- its query from a static base plus conditional AND clauses and, for the
-- sortable ones, a whitelisted ORDER BY fragment. The optional filters
-- encode as disarmable predicates — NULL/empty filter values make the arm
-- inert, row-identical to the omitted clause. The sort fragments encode as
-- per-position CASE arms: arms that do not match the active sort evaluate
-- to a constant NULL, which never participates in ordering, so each active
-- sort reproduces the exact key sequence the fragment carried. Scans that
-- targeted interface{} decoded to time.Time — the generated Timestamptz
-- converts with .Time at the boundary and jsonb scanned as []byte passes
-- through unchanged.

-- name: WidgetLatestContent :many
SELECT c.id, c.title, c.slug, c.author_id, c.space_id, c.content_type,
                 c.view_count, c.comment_count, c.created_at,
                 m.storage_bucket AS cover_storage_bucket,
                 m.storage_path AS cover_storage_path
          FROM contents c
          LEFT JOIN media m ON m.id = COALESCE(c.featured_image_id, c.header_image_id)
            AND m.deleted_at IS NULL
          WHERE c.deleted_at IS NULL
            AND c.status = 'published'
            AND (@space_id::uuid IS NULL OR c.space_id = @space_id)
            AND (@content_type::text = '' OR c.content_type = @content_type)
            AND (NOT @featured::bool OR c.is_pinned = true)
          ORDER BY
            CASE WHEN @sort_key::text = 'popular' THEN c.view_count END DESC,
            CASE WHEN @sort_key::text = 'discussed' THEN c.comment_count END DESC,
            c.created_at DESC
          LIMIT @limit_rows::int;

-- name: WidgetTrendingTags :many
SELECT t.id, t.name, t.slug, COUNT(ct.content_id) AS usage_count
FROM tags t
LEFT JOIN content_tags ct ON ct.tag_id = t.id
GROUP BY t.id, t.name, t.slug
ORDER BY usage_count DESC, t.name ASC
LIMIT @limit_rows::int;

-- name: WidgetSpaceMembers :many
SELECT sm.user_id, sm.joined_at,
       u.username, COALESCE(up.display_name, '') AS display_name
FROM space_members sm
JOIN users u ON u.id = sm.user_id AND u.status = 'active'
LEFT JOIN user_profiles up ON up.user_id = u.id
WHERE sm.space_id = @space_id AND sm.status = 'active'
ORDER BY sm.joined_at DESC
LIMIT @limit_rows::int;

-- name: WidgetUserLeaderboard :many
SELECT u.id, u.username,
       COALESCE(up.display_name, '') AS display_name,
       COALESCE(up.avatar_url, '')  AS avatar_url,
       COALESCE(SUM(wl.amount) FILTER (WHERE wl.amount > 0), 0)::bigint AS points
FROM wallet_ledger wl
JOIN users u ON u.id = wl.user_id
LEFT JOIN user_profiles up ON up.user_id = u.id
WHERE wl.ledger_type = 'points'
  AND u.is_bot = false AND u.status = 'active'
GROUP BY u.id, u.username, up.display_name, up.avatar_url
ORDER BY points DESC
LIMIT @limit_rows::int;

-- name: WidgetUpcomingEvents :many
SELECT id, title, occurs_at, ends_at, status, COALESCE(timezone, 'UTC') AS timezone
FROM calendar_entries
WHERE status IN ('published', 'unverified')
  AND (occurs_at AT TIME ZONE COALESCE(timezone, 'UTC'))::date >= (now() AT TIME ZONE COALESCE(timezone, 'UTC'))::date
  AND deleted_at IS NULL
ORDER BY occurs_at ASC
LIMIT @limit_rows::int;

-- name: WidgetFeaturedSpaces :many
SELECT s.id, s.name, s.slug, s.description,
       m.storage_bucket AS logo_storage_bucket,
       m.storage_path AS logo_storage_path
FROM spaces s
LEFT JOIN media m ON m.id = s.logo_media_id AND m.deleted_at IS NULL
WHERE s.deleted_at IS NULL
ORDER BY s.created_at DESC
LIMIT @limit_rows::int;

-- name: WidgetFeaturedContent :many
SELECT c.id, c.title, c.slug, c.author_id, c.space_id, c.content_type,
                 c.view_count, c.comment_count, c.published_at,
                 cf.featured_order, cf.featured_until,
                 m.storage_bucket AS cover_storage_bucket,
                 m.storage_path AS cover_storage_path
          FROM content_featured cf
          JOIN contents c ON c.id = cf.content_id
          LEFT JOIN media m ON m.id = COALESCE(c.featured_image_id, c.header_image_id)
            AND m.deleted_at IS NULL
          WHERE c.deleted_at IS NULL
            AND c.status = 'published'
            AND (cf.featured_until IS NULL OR cf.featured_until > now())
            AND (@space_id::uuid IS NULL OR c.space_id = @space_id)
            AND (@content_type::text = '' OR c.content_type = @content_type)
          ORDER BY
            CASE WHEN @sort_key::text = 'popular' THEN c.view_count END DESC,
            CASE WHEN @sort_key::text = 'discussed' THEN c.comment_count END DESC,
            CASE WHEN @sort_key::text = 'recent' THEN c.published_at END DESC,
            cf.featured_order ASC,
            c.published_at DESC
          LIMIT @limit_rows::int;

-- name: WidgetBlogPosts :many
SELECT c.id, c.title, c.slug, c.author_id, c.space_id,
                 c.view_count, c.comment_count, c.published_at,
                 u.username AS author_username,
                 m.storage_bucket AS featured_storage_bucket,
                 m.storage_path AS featured_storage_path
          FROM contents c
          LEFT JOIN users u ON u.id = c.author_id
          LEFT JOIN media m ON m.id = c.featured_image_id AND m.deleted_at IS NULL
          WHERE c.deleted_at IS NULL
            AND c.status = 'published' AND c.content_type = 'blog_post'
            AND (@space_id::uuid IS NULL OR c.space_id = @space_id)
          ORDER BY
            CASE WHEN @sort_key::text = 'popular' THEN c.view_count END DESC,
            CASE WHEN @sort_key::text = 'discussed' THEN c.comment_count END DESC,
            c.published_at DESC
          LIMIT @limit_rows::int;

-- name: WidgetForumThreads :many
SELECT ft.id, ft.title, ft.slug, ft.author_user_id, ft.space_id,
                 ft.solved, ft.vote_score, ft.reply_count, ft.view_count,
                 ft.created_at
          FROM forum_threads ft
          WHERE ft.deleted_at IS NULL
            AND (@sort_key::text <> 'unanswered' OR (ft.solved = false AND ft.reply_count = 0))
            AND (@space_id::uuid IS NULL OR ft.space_id = @space_id)
          ORDER BY
            CASE WHEN @sort_key::text NOT IN ('recent', 'unanswered') THEN ft.vote_score END DESC,
            ft.created_at DESC
          LIMIT @limit_rows::int;

-- name: WidgetJobListings :many
SELECT c.id, c.title, c.slug, c.author_id, c.space_id,
                 c.field_values, c.published_at,
                 m.storage_bucket AS cover_storage_bucket,
                 m.storage_path AS cover_storage_path
          FROM contents c
          LEFT JOIN media m ON m.id = COALESCE(c.featured_image_id, c.header_image_id)
            AND m.deleted_at IS NULL
          WHERE c.deleted_at IS NULL
            AND c.status = 'published' AND c.content_type = 'job_listing'
            AND (@space_id::uuid IS NULL OR c.space_id = @space_id)
          ORDER BY c.published_at DESC
          LIMIT @limit_rows::int;

-- name: WidgetAchievements :many
SELECT c.id, c.title, c.slug, c.author_id, c.published_at,
                 am.milestone_type, am.destination_space_id, am.is_anonymous,
                 m.storage_bucket AS cover_storage_bucket,
                 m.storage_path AS cover_storage_path
          FROM contents c
          JOIN achievement_meta am ON am.content_id = c.id
          LEFT JOIN media m ON m.id = COALESCE(c.featured_image_id, c.header_image_id)
            AND m.deleted_at IS NULL
          WHERE c.deleted_at IS NULL
            AND c.status = 'published' AND c.content_type = 'achievement'
            AND (@milestone_type::text = '' OR am.milestone_type = @milestone_type)
          ORDER BY c.published_at DESC
          LIMIT @limit_rows::int;

-- name: WidgetAcademyTracks :many
SELECT lt.id, lt.title, lt.slug, lt.description, lt.difficulty, lt.cover_media_id,
                 lt.sort_order,
                 m.storage_bucket AS cover_storage_bucket,
                 m.storage_path AS cover_storage_path
          FROM academy_tracks lt
          LEFT JOIN media m ON m.id = lt.cover_media_id AND m.deleted_at IS NULL
          WHERE lt.is_published = true
            AND (@difficulty::text = '' OR lt.difficulty = @difficulty)
          ORDER BY lt.sort_order ASC, lt.created_at DESC
          LIMIT @limit_rows::int;

-- name: WidgetCommunityDigest :many
-- Mirror GET /digest/latest semantics (§84): prefer the space's own edition,
-- fall back to the platform-wide one (audit BUG-010).
SELECT id, space_id, cadence, published_at
          FROM digest_editions
          WHERE status = 'published'
            AND (@space_id::uuid IS NULL OR space_id = @space_id OR space_id IS NULL)
          ORDER BY space_id IS NULL, published_at DESC
          LIMIT @limit_rows::int;

-- name: WidgetReviews :many
SELECT r.id, r.entity_type, r.entity_id, r.reviewer_user_id,
                 r.rating, r.title, r.body, r.created_at,
                 u.username AS reviewer_username
          FROM reviews r
          LEFT JOIN users u ON u.id = r.reviewer_user_id
          WHERE r.status = 'published'
            AND (@entity_type::text = '' OR r.entity_type = @entity_type)
          ORDER BY r.created_at DESC
          LIMIT @limit_rows::int;

-- name: WidgetComparisons :many
SELECT c.id, c.title, c.slug, c.published_at, cm.depth,
       u.username AS author_username,
       m.storage_bucket AS cover_storage_bucket,
       m.storage_path AS cover_storage_path
FROM contents c
JOIN comparison_content_metadata cm ON cm.content_id = c.id
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN media m ON m.id = COALESCE(c.featured_image_id, c.header_image_id)
  AND m.deleted_at IS NULL
WHERE c.deleted_at IS NULL
  AND c.status = 'published'
  AND c.content_type = 'comparison'
  AND c.visibility = 'public'
ORDER BY c.published_at DESC
LIMIT @limit_rows::int;

-- name: WidgetCommunityOrganisations :many
SELECT id, name, slug, org_type, origin_community,
                 destination_space_id, city_space_id, address,
                 website_url, is_verified, is_active
          FROM community_organisations
          WHERE is_active = true AND deleted_at IS NULL
            AND (@org_type::text = '' OR org_type = @org_type)
            AND (@origin_community::text = '' OR origin_community = @origin_community)
          ORDER BY is_verified DESC, name ASC
          LIMIT @limit_rows::int;

-- name: WidgetMentorSpotlight :many
SELECT mp.id, mp.user_id, mp.bio, mp.skills, mp.goals,
       mp.rating_avg, mp.session_count,
       u.username, COALESCE(up.display_name, '') AS display_name
FROM mentorship_profiles mp
JOIN users u ON u.id = mp.user_id AND u.status = 'active'
LEFT JOIN user_profiles up ON up.user_id = u.id
WHERE mp.is_mentor = true
  AND mp.is_available = true
ORDER BY mp.rating_avg DESC, mp.session_count DESC
LIMIT @limit_rows::int;
