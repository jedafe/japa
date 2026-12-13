-- Community digest editions + assembly (§84, ADR-091)

-- name: CreateDigestEdition :one
-- The generation upsert: update-in-place the pending row when the period
-- has not shipped, collapse legacy duplicate pendings, otherwise insert —
-- all atomically inside one CTE chain.
WITH period AS (
	SELECT date_trunc(CASE WHEN CAST(@cadence AS text) = 'monthly' THEN 'month' ELSE 'week' END, now()) AS ts
),
pending AS (
	SELECT d.id FROM digest_editions d
	WHERE d.space_id IS NOT DISTINCT FROM @space_id AND d.cadence = CAST(@cadence AS text)
	  AND d.status IN ('draft', 'review')
	ORDER BY d.created_at DESC LIMIT 1
),
shipped AS (
	SELECT 1 FROM digest_editions d, period p
	WHERE d.space_id IS NOT DISTINCT FROM @space_id AND d.cadence = CAST(@cadence AS text)
	  AND d.status = 'published' AND d.created_at >= p.ts LIMIT 1
),
keep AS (
	SELECT id FROM pending WHERE NOT EXISTS (SELECT 1 FROM shipped)
),
upd AS (
	UPDATE digest_editions d
	SET content = @content, scheduled_for = @scheduled_for, generated_by = @generated_by
	WHERE d.id = (SELECT id FROM keep) AND d.status IN ('draft', 'review')
	RETURNING d.id
),
superseded AS (
	UPDATE digest_editions d
	SET status = 'cancelled'
	WHERE d.space_id IS NOT DISTINCT FROM @space_id AND d.cadence = CAST(@cadence AS text)
	  AND d.status IN ('draft', 'review')
	  AND d.id IS DISTINCT FROM (SELECT id FROM keep)
	RETURNING d.id
),
ins AS (
	INSERT INTO digest_editions (space_id, cadence, status, scheduled_for, content, generated_by)
	SELECT @space_id AS space_id, CAST(@cadence AS text) AS cadence, COALESCE(@status, 'draft') AS status, @scheduled_for AS scheduled_for, @content AS content, @generated_by AS generated_by
	WHERE NOT EXISTS (SELECT 1 FROM upd) AND NOT EXISTS (SELECT 1 FROM shipped)
	RETURNING id
)
SELECT id FROM upd UNION ALL SELECT id FROM ins LIMIT 1;

-- name: GetDigestEdition :one
SELECT de.id, de.space_id, de.cadence, de.status, de.scheduled_for, de.published_at,
       de.content, de.email_sent, de.email_sent_at, de.generated_by, de.reviewed_by, de.created_at,
       COALESCE(sp.name, '') AS space_name, COALESCE(sp.slug, '') AS space_slug,
       COALESCE(rup.display_name, ru.username, '') AS reviewer_name
FROM digest_editions de
LEFT JOIN spaces sp ON sp.id = de.space_id
LEFT JOIN users ru ON ru.id = de.reviewed_by
LEFT JOIN user_profiles rup ON rup.user_id = ru.id
WHERE de.id = @id
LIMIT 1;

-- name: GetLatestPublishedDigestEdition :one
-- §84 scope preference: a Space's own edition always wins over a newer
-- platform-wide one (space_id IS NULL sorts false before true); recency
-- decides within each scope.
SELECT id, space_id, cadence, status, scheduled_for, published_at,
       content, email_sent, email_sent_at, generated_by, reviewed_by, created_at
FROM digest_editions
WHERE status = 'published'
  AND ((@space_id::uuid IS NULL AND space_id IS NULL)
       OR (@space_id::uuid IS NOT NULL AND (space_id = @space_id OR space_id IS NULL)))
ORDER BY space_id IS NULL, published_at DESC LIMIT 1;

-- name: ListDigestEditions :many
SELECT de.id, de.space_id, de.cadence, de.status, de.scheduled_for, de.published_at,
       de.content, de.email_sent, de.email_sent_at, de.generated_by, de.reviewed_by, de.created_at,
       COALESCE(sp.name, '') AS space_name, COALESCE(sp.slug, '') AS space_slug,
       COALESCE(rup.display_name, ru.username, '') AS reviewer_name
FROM digest_editions de
LEFT JOIN spaces sp ON sp.id = de.space_id
LEFT JOIN users ru ON ru.id = de.reviewed_by
LEFT JOIN user_profiles rup ON rup.user_id = ru.id
WHERE (@space_id::uuid IS NULL OR de.space_id = @space_id)
  AND (@status::text = '' OR de.status = @status)
  AND (@query::text = '' OR (de.cadence ILIKE '%' || @query || '%' OR de.status ILIKE '%' || @query || '%' OR de.generated_by ILIKE '%' || @query || '%'))
ORDER BY
    CASE WHEN CAST(@sort_key AS text) = 'cadence'       AND CAST(@sort_dir AS text) = 'asc'  THEN de.cadence END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'cadence'       AND CAST(@sort_dir AS text) <> 'asc' THEN de.cadence END DESC,
    CASE WHEN CAST(@sort_key AS text) = 'status'        AND CAST(@sort_dir AS text) = 'asc'  THEN de.status END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'status'        AND CAST(@sort_dir AS text) <> 'asc' THEN de.status END DESC,
    CASE WHEN CAST(@sort_key AS text) = 'email_sent'    AND CAST(@sort_dir AS text) = 'asc'  THEN de.email_sent END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'email_sent'    AND CAST(@sort_dir AS text) <> 'asc' THEN de.email_sent END DESC,
    CASE WHEN CAST(@sort_key AS text) = 'published_at'  AND CAST(@sort_dir AS text) = 'asc'  THEN de.published_at END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'published_at'  AND CAST(@sort_dir AS text) <> 'asc' THEN de.published_at END DESC,
    CASE WHEN CAST(@sort_key AS text) = 'scheduled_for' AND CAST(@sort_dir AS text) = 'asc'  THEN de.scheduled_for END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'scheduled_for' AND CAST(@sort_dir AS text) <> 'asc' THEN de.scheduled_for END DESC,
    CASE WHEN (CAST(@sort_key AS text) = 'created_at' OR CAST(@sort_key AS text) = '' OR @sort_key IS NULL) AND CAST(@sort_dir AS text) = 'asc' THEN de.created_at END ASC,
    CASE WHEN (CAST(@sort_key AS text) = 'created_at' OR CAST(@sort_key AS text) = '' OR @sort_key IS NULL) AND CAST(@sort_dir AS text) <> 'asc' THEN de.created_at END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountDigestEditions :one
SELECT COUNT(*) FROM digest_editions de
WHERE (@space_id::uuid IS NULL OR de.space_id = @space_id)
  AND (@status::text = '' OR de.status = @status)
  AND (@query::text = '' OR (de.cadence ILIKE '%' || @query || '%' OR de.status ILIKE '%' || @query || '%' OR de.generated_by ILIKE '%' || @query || '%'));

-- name: UpdateDigestEdition :one
UPDATE digest_editions
SET space_id = COALESCE(sqlc.narg(space_id), space_id),
    cadence = COALESCE(sqlc.narg(cadence), cadence),
    status = COALESCE(sqlc.narg(status), status),
    scheduled_for = COALESCE(sqlc.narg(scheduled_for), scheduled_for),
    published_at = COALESCE(sqlc.narg(published_at), published_at),
    content = COALESCE(sqlc.narg(content), content),
    email_sent = COALESCE(sqlc.narg(email_sent), email_sent),
    email_sent_at = COALESCE(sqlc.narg(email_sent_at), email_sent_at),
    generated_by = COALESCE(sqlc.narg(generated_by), generated_by),
    reviewed_by = COALESCE(sqlc.narg(reviewed_by), reviewed_by)
WHERE id = @id
  AND (COALESCE(cardinality(@expected_statuses::text[]), 0) = 0 OR status = ANY(@expected_statuses::text[]))
RETURNING id, space_id, cadence, status, scheduled_for, published_at,
       content, email_sent, email_sent_at, generated_by, reviewed_by, created_at;

-- name: DeleteDigestEdition :execrows
DELETE FROM digest_editions
WHERE id = @id;

-- name: GetDigestEditionRow :one
SELECT id, space_id, cadence, status, scheduled_for, published_at,
       content, email_sent, email_sent_at, generated_by, reviewed_by, created_at
FROM digest_editions
WHERE id = @id
LIMIT 1;

-- name: PublishDigestEdition :execrows
UPDATE digest_editions
SET status = 'published', published_at = now(), reviewed_by = @reviewed_by
WHERE id = @id AND status IN ('draft', 'review');

-- name: AutoPublishDueDigestEditions :many
UPDATE digest_editions
SET status = 'published', published_at = now()
WHERE status IN ('draft', 'review') AND scheduled_for <= now()
RETURNING id, space_id;

-- name: MarkDigestEmailSent :execrows
UPDATE digest_editions
SET email_sent = true, email_sent_at = now()
WHERE id = @id AND status = 'published';

-- name: DigestTopThreads :many
SELECT ft.title, ft.slug, ft.vote_score, ft.reply_count
FROM forum_threads ft
LEFT JOIN spaces ft_sp ON ft_sp.id = ft.space_id
WHERE ft.deleted_at IS NULL
  AND (ft.space_id IS NULL OR ft_sp.deleted_at IS NULL)
  AND ft.created_at >= now() - CAST(@recent AS text)::interval
  AND (@space_id::uuid IS NULL OR ft.space_id = @space_id)
ORDER BY (ft.vote_score * 3 + ft.reply_count * 5) DESC LIMIT @limit_rows;

-- name: DigestNewMembers :many
SELECT u.username, COALESCE(up.display_name, '') AS display_name, u.verified, COALESCE(u.verification_type, '') AS verification_type
FROM users u
JOIN onboarding_state os ON os.user_id = u.id
LEFT JOIN user_profiles up ON up.user_id = u.id
LEFT JOIN user_privacy_settings ups ON ups.user_id = u.id
LEFT JOIN spaces u_sp ON u_sp.id = u.current_geo_space_id
WHERE u.created_at >= now() - CAST(@recent AS text)::interval
  AND os.completed = true
  AND u.status = 'active'
  AND COALESCE(ups.profile_visibility, 'public') = 'public'
  AND (u.current_geo_space_id IS NULL OR u_sp.deleted_at IS NULL)
  AND (@space_id::uuid IS NULL OR u.current_geo_space_id = @space_id)
ORDER BY u.created_at DESC LIMIT @limit_rows;

-- name: DigestUpcomingEvents :many
SELECT c.title, c.slug, c.publish_at
FROM contents c
LEFT JOIN spaces c_sp ON c_sp.id = c.space_id
WHERE c.content_type = 'event'
  AND c.status = 'published'
  AND c.publish_at IS NOT NULL
  AND c.publish_at >= now()
  AND (c.space_id IS NULL OR c_sp.deleted_at IS NULL)
  AND (@space_id::uuid IS NULL OR c.space_id = @space_id)
ORDER BY c.publish_at ASC LIMIT @limit_rows;

-- name: DigestFeaturedStory :one
SELECT c.title, c.slug
FROM contents c
LEFT JOIN spaces c_sp ON c_sp.id = c.space_id
WHERE c.content_type = 'story'
  AND c.status = 'published'
  AND (c.space_id IS NULL OR c_sp.deleted_at IS NULL)
  AND c.created_at >= now() - CAST(@story_window AS text)::interval
  AND (@space_id::uuid IS NULL OR c.space_id = @space_id)
ORDER BY (c.comment_count + c.share_count + c.reshare_count) DESC LIMIT 1;

-- name: DigestTopPoll :one
SELECT p.question, ft.slug
FROM forum_polls p
JOIN forum_threads ft ON ft.id = p.thread_id
LEFT JOIN forum_poll_votes v ON v.poll_id = p.id
LEFT JOIN spaces ft_sp ON ft_sp.id = ft.space_id
WHERE ft.deleted_at IS NULL
  AND (ft.space_id IS NULL OR ft_sp.deleted_at IS NULL)
  AND (p.close_at IS NULL OR p.close_at > now())
  AND p.created_at >= now() - CAST(@recent AS text)::interval
  AND (@space_id::uuid IS NULL OR ft.space_id = @space_id)
GROUP BY p.id, p.question, ft.slug
ORDER BY COUNT(v.id) DESC, p.created_at DESC
LIMIT 1;

-- name: DigestSpaceExists :one
SELECT EXISTS(SELECT 1 FROM spaces WHERE id = @id AND deleted_at IS NULL);
