-- OG-image title resolvers (§26). Each query mirrors its public page's
-- indexability gate exactly — a failed lookup falls back to the brand
-- image rather than leaking the title of a non-indexable page.

-- name: GetOGForumSpaceName :one
SELECT s.name FROM spaces s
WHERE s.slug = @slug AND s.status = 'active' AND s.deleted_at IS NULL
  AND s.visibility = 'public'
  AND s.member_count >= CAST(@min_members AS bigint)
  AND s.post_count >= CAST(@min_posts AS bigint)
  AND (SELECT count(*) FROM contents c JOIN forum_threads ft ON ft.content_id = c.id
       WHERE c.space_id = s.id AND c.status = 'published' AND c.deleted_at IS NULL
         AND c.visibility = 'public') >= CAST(@min_forums AS bigint)
  AND (SELECT count(*) FROM contents c JOIN forum_threads ft ON ft.content_id = c.id
       WHERE c.space_id = s.id AND c.status = 'published' AND c.deleted_at IS NULL
         AND c.visibility = 'public' AND ft.solved = true) >= CAST(@min_questions AS bigint);

-- name: GetOGUniversitySpaceName :one
SELECT s.name FROM spaces s
WHERE s.slug = @slug AND s.status = 'active' AND s.deleted_at IS NULL
  AND s.visibility = 'public' AND s.level = 'university'
  AND (CAST(@min_posts AS bigint) <= 0 OR (s.post_count + (SELECT count(*) FROM contents c
       JOIN forum_threads ft ON ft.content_id = c.id
       WHERE c.space_id = s.id AND c.status = 'published'
         AND c.deleted_at IS NULL AND c.visibility = 'public')) >= CAST(@min_posts AS bigint));

-- name: GetOGWikiSpaceName :one
SELECT s.name FROM spaces s
WHERE s.slug = @slug AND s.status = 'active' AND s.deleted_at IS NULL
  AND s.visibility = 'public'
  AND EXISTS (SELECT 1 FROM wiki_pages wp
              JOIN wiki_revisions wr ON wr.wiki_page_id = wp.id
               AND wr.status = 'approved' AND wr.kind <> 'fields'
               AND wr.deleted_at IS NULL
              WHERE wp.space_id = s.id AND wp.is_active AND wp.deleted_at IS NULL
                AND wiki_revision_word_count(wr.content) >= CAST(@min_words AS bigint));

-- name: GetOGProfileNames :one
SELECT u.username, COALESCE(up.display_name, '') AS display_name
FROM users u
LEFT JOIN user_profiles up ON up.user_id = u.id
LEFT JOIN user_privacy_settings ups ON ups.user_id = u.id
WHERE u.username = COALESCE(
  -- §50 former-username amendment: a live username always wins;
  -- only on a miss does the redirect map to the current handle.
  (SELECT @raw_username::text WHERE EXISTS (SELECT 1 FROM users ux WHERE ux.username = @raw_username)),
  (SELECT u2.username FROM username_redirects ur
   JOIN users u2 ON u2.id = ur.user_id AND u2.status != 'deleted'
   WHERE ur.username = @raw_username)
)
  AND u.status = 'active'
  AND COALESCE(ups.profile_visibility, 'public') = 'public'
  AND (NOT EXISTS (SELECT 1 FROM user_group_memberships ugm WHERE ugm.user_id = u.id)
    OR EXISTS (SELECT 1 FROM user_group_memberships ugm
               JOIN user_groups ug ON ug.id = ugm.group_id
               WHERE ugm.user_id = u.id AND ug.allow_search_indexing))
  AND (CAST(@min_posts AS bigint) <= 0 OR (SELECT count(*) FROM contents c
       WHERE c.author_id = u.id AND c.status = 'published'
         AND c.visibility = 'public' AND c.deleted_at IS NULL) >= CAST(@min_posts AS bigint));

-- name: GetOGScamAlertType :one
SELECT scam_type FROM scam_reports WHERE id::text = CAST(@id_text AS text) AND status = 'confirmed' AND deleted_at IS NULL;

-- name: GetOGProductName :one
SELECT name FROM products WHERE slug = @slug AND deleted_at IS NULL;

-- name: GetOGTagName :one
SELECT name FROM tags WHERE slug = @slug;

-- name: GetOGSourceName :one
SELECT name FROM intel_sources WHERE slug = @slug AND status = 'active';

-- name: GetOGOrganizationName :one
SELECT o.name FROM organizations o
WHERE o.slug = @slug AND o.status = 'active' AND o.deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM contents c WHERE c.organization_id = o.id
              AND c.status = 'published' AND c.visibility = 'public'
              AND c.deleted_at IS NULL);

-- name: GetOGScholarshipTitle :one
SELECT s.title FROM scholarships s
JOIN contents c ON c.id = s.guide_id
WHERE (s.slug = @param OR c.slug = @param OR s.guide_id::text = @param)
  AND c.status = 'published' AND c.deleted_at IS NULL
  AND c.visibility = 'public' AND c.seo_indexable = true
  AND c.guide_category = 'scholarship';

-- name: GetOGEventTitle :one
SELECT title FROM calendar_entries WHERE id::text = CAST(@id_text AS text) AND status = 'published' AND deleted_at IS NULL;

-- name: GetOGAMATitle :one
SELECT ft.title FROM forum_threads ft
JOIN contents c ON c.id = ft.content_id
WHERE ft.id::text = CAST(@id_text AS text) AND ft.deleted_at IS NULL AND ft.ama_config IS NOT NULL
  AND c.status = 'published' AND c.deleted_at IS NULL
  AND c.visibility = 'public' AND c.seo_indexable = true;

-- name: GetOGWikiPageTitle :one
SELECT title FROM wiki_pages wp
WHERE wp.id = @page_id AND wp.is_active = true AND wp.deleted_at IS NULL
  AND EXISTS (
      SELECT 1 FROM wiki_revisions wr
      WHERE wr.wiki_page_id = wp.id AND wr.status = 'approved'
        AND wr.kind <> 'fields' AND wr.deleted_at IS NULL
  );
