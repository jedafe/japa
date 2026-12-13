-- name: GetContentSEOByID :one
-- Admin SEO validation (Section 26): fetches a single content row by id with
-- render-time resolution including the engagement counts the validate
-- preview scores against.
SELECT c.id, c.title, c.slug, c.content_type, c.body, c.visibility, c.seo_indexable,
       c.status, c.comment_count, c.share_count,
       (SELECT COUNT(*)::int FROM reactions WHERE entity_type = 'content' AND entity_id = c.id) AS reaction_count,
       COALESCE(c.meta_title, '') AS meta_title,
       COALESCE(c.meta_description, '') AS meta_description,
       COALESCE(c.og_image_url, '') AS og_image_url,
       COALESCE(c.canonical_url, '') AS canonical_url,
       COALESCE(c.meta_title, c.title) AS og_title,
       COALESCE(c.meta_description, '') AS og_description,
       COALESCE(jt.template, '{}'::jsonb) AS jsonld_template
FROM contents c
LEFT JOIN content_type_jsonld_templates jt
       ON jt.content_type = c.content_type
      AND jt.is_active = true
WHERE c.id = @content_id;

-- name: GetLatestActiveSpaceUpdatedAt :one
SELECT updated_at FROM spaces WHERE status = 'active' AND deleted_at IS NULL ORDER BY updated_at DESC LIMIT 1;

-- name: GetLatestIndexableUserUpdatedAt :one
-- Only users in no group or in a search-indexable group count (§43).
SELECT u.updated_at FROM users u
WHERE u.status = 'active'
  AND (NOT EXISTS (SELECT 1 FROM user_group_memberships ugm WHERE ugm.user_id = u.id)
    OR EXISTS (SELECT 1 FROM user_group_memberships ugm
               JOIN user_groups ug ON ug.id = ugm.group_id
               WHERE ugm.user_id = u.id AND ug.allow_search_indexing))
ORDER BY u.updated_at DESC LIMIT 1;

-- name: GetLatestImageContentUpdatedAt :one
SELECT c.updated_at FROM contents c
WHERE c.status = 'published'
  AND c.visibility = 'public' AND c.seo_indexable = true
  AND c.featured_image_id IS NOT NULL
ORDER BY c.updated_at DESC LIMIT 1;

-- name: GetLatestLiveCouponUpdatedAt :one
SELECT updated_at FROM coupons
WHERE status = 'active' AND (expires_at IS NULL OR expires_at > now())
ORDER BY updated_at DESC LIMIT 1;

-- name: ListExpiredJobListingSlugs :many
-- application_deadline in the past — value_date or a parseable ISO
-- value_text (regex-guarded). Mirrors ExpireJobListingsPastDeadline (§63).
SELECT c.slug
FROM contents c
JOIN custom_field_values cfv ON cfv.entity_id = c.id AND cfv.entity_type = 'content'
JOIN custom_fields cf ON cf.id = cfv.field_id
WHERE c.content_type = 'job_listing'
  AND cf.key = 'application_deadline'
  AND (cfv.value_date < now()
       OR (cfv.value_text ~ '^\d{4}-\d{2}-\d{2}'
           AND pg_input_is_valid('timestamptz', cfv.value_text)
           AND cfv.value_text::timestamptz < now()));

-- name: ListWikiEntityTypeConfigs :many
SELECT st.slug, wtc.entity_kind, wtc.entity_discriminator
FROM wiki_type_configs wtc
JOIN space_types st ON st.id = wtc.space_type_id
WHERE wtc.entity_kind IS NOT NULL AND wtc.enabled = true
ORDER BY wtc.position, st.slug;

-- name: ListWikiEntityPagesForSitemap :many
SELECT wp.entity_type, wp.entity_id::text AS entity_id, wp.slug, wp.updated_at,
       COALESCE(rev.content, '{}'::jsonb) AS content
FROM wiki_pages wp
JOIN LATERAL (
    SELECT wr.content FROM wiki_revisions wr
    WHERE wr.wiki_page_id = wp.id AND wr.status = 'approved'
      AND wr.kind <> 'fields' AND wr.deleted_at IS NULL
    ORDER BY wr.created_at DESC, wr.id DESC LIMIT 1
) rev ON true
WHERE wp.entity_id IS NOT NULL AND wp.is_active = true AND wp.deleted_at IS NULL
ORDER BY wp.updated_at DESC
LIMIT 50000;

-- name: GetIndexableContentOGMeta :one
-- §26 OG-image gate — drafts, non-public, and non-indexable rows must not
-- surface a content-specific card (brand fallback instead).
SELECT title, content_type
FROM contents WHERE id = @id
  AND status = 'published' AND deleted_at IS NULL
  AND visibility = 'public' AND seo_indexable = true;

-- name: GetLatestUniversitySpaceUpdatedAt :one
SELECT s.updated_at
FROM spaces s
JOIN space_types st ON st.id = s.space_type_id AND s.level = 'university'
WHERE s.status = 'active' AND s.deleted_at IS NULL AND s.visibility = 'public'
ORDER BY s.updated_at DESC LIMIT 1;

-- name: GetLatestCourseOfferingUpdatedAt :one
SELECT o.updated_at
FROM university_course_offerings o
JOIN university_course_catalog c ON c.id = o.course_id AND c.deleted_at IS NULL
WHERE o.deleted_at IS NULL AND o.is_published = true AND c.is_published = true
ORDER BY o.updated_at DESC LIMIT 1;

-- name: GetLatestScholarshipGuideUpdatedAt :one
SELECT c.updated_at
FROM scholarships s
JOIN contents c ON c.id = s.guide_id
WHERE c.status = 'published' AND c.deleted_at IS NULL
  AND c.visibility = 'public' AND c.seo_indexable = true
  AND c.guide_category = 'scholarship'
ORDER BY c.updated_at DESC LIMIT 1;

-- name: GetLatestWikiPageUpdatedAt :one
SELECT wp.updated_at
FROM wiki_pages wp
WHERE wp.is_active = true AND wp.deleted_at IS NULL
ORDER BY wp.updated_at DESC LIMIT 1;

-- name: GetLatestCalendarEntryUpdatedAt :one
SELECT updated_at
FROM calendar_entries
WHERE status = 'published' AND deleted_at IS NULL
ORDER BY updated_at DESC LIMIT 1;

-- name: GetLatestScamReportUpdatedAt :one
SELECT updated_at
FROM scam_reports
WHERE status = 'confirmed' AND deleted_at IS NULL
ORDER BY updated_at DESC LIMIT 1;

-- Per-kind wiki entity slug resolution for the sitemap. Mirrors the
-- whitelist map these replace — a kind absent here drops out with a warn.
-- ids are passed as text because entity_id travels as text through the
-- sitemap aggregation maps (the pre-conversion SQL relied on the same
-- id::text comparison).

-- name: ListVisaRouteSitemapEntities :many
SELECT id::text, slug, COALESCE(visa_category, '') AS disc FROM visa_routes WHERE id::text = ANY(@ids::text[]) AND is_active = true AND slug <> '';

-- name: ListOrganizationSitemapEntities :many
SELECT id::text, slug, COALESCE(org_type, '') AS disc FROM organizations WHERE id::text = ANY(@ids::text[]) AND deleted_at IS NULL AND status = 'active' AND slug <> '';

-- name: ListBankSitemapEntities :many
SELECT id::text, slug, '' AS disc FROM banks WHERE id::text = ANY(@ids::text[]) AND is_active = true AND slug <> '';

-- name: ListEmbassySitemapEntities :many
SELECT id::text, slug, '' AS disc FROM embassies WHERE id::text = ANY(@ids::text[]) AND is_active = true AND slug <> '';

-- name: ListCourseOfferingSitemapEntities :many
SELECT id::text, slug, '' AS disc FROM university_course_offerings WHERE id::text = ANY(@ids::text[]) AND deleted_at IS NULL AND is_published = true AND slug <> '';

-- name: ListProgramSitemapEntities :many
SELECT id::text, slug, '' AS disc FROM university_course_catalog WHERE id::text = ANY(@ids::text[]) AND deleted_at IS NULL AND is_published = true AND slug <> '';

-- name: ListScholarshipSitemapEntities :many
SELECT id::text, slug, '' AS disc FROM scholarships WHERE id::text = ANY(@ids::text[]) AND slug <> '';

-- name: GetLatestTagUpdatedAt :one
SELECT updated_at FROM tags ORDER BY updated_at DESC LIMIT 1;

-- name: GetLatestProductUpdatedAt :one
SELECT updated_at FROM products ORDER BY updated_at DESC LIMIT 1;

-- Sitemap row projections — converted from the inline SQL in
-- internal/seo/sitemap.go and sitemap_extended.go. Quality gates that were
-- conditional string concatenation encode as disarmable predicates:
-- a gate value <= 0 disables the constraint exactly like the omitted clause.
-- updated_at scans land in pgtype.Timestamptz and convert to time.Time at
-- the boundary — the same instant the direct scan decoded.

-- name: ListSpacesForSitemap :many
SELECT s.slug, s.updated_at, s.member_count, s.post_count,
        COALESCE(fc.forum_count, 0) AS forum_count, COALESCE(qc.question_count, 0) AS question_count
 FROM spaces s
 LEFT JOIN (
     SELECT c.space_id, count(*) AS forum_count
     FROM contents c JOIN forum_threads ft ON ft.content_id = c.id
     WHERE c.status = 'published' AND c.deleted_at IS NULL AND c.visibility = 'public'
     GROUP BY c.space_id
 ) fc ON fc.space_id = s.id
 LEFT JOIN (
     SELECT c.space_id, count(*) AS question_count
     FROM contents c JOIN forum_threads ft ON ft.content_id = c.id
     WHERE c.status = 'published' AND c.deleted_at IS NULL AND c.visibility = 'public'
       AND ft.solved = true
     GROUP BY c.space_id
 ) qc ON qc.space_id = s.id
 WHERE s.status = 'active' AND s.deleted_at IS NULL AND s.visibility = 'public'
 ORDER BY s.updated_at DESC
 LIMIT 50000;

-- name: ListTagsForSitemap :many
-- Live count, not the denormalized tags.content_count — that counter
-- includes draft/non-public/deleted content, so a tag could pass the gate
-- with zero indexable items. min_content <= 0 disables the gate.
SELECT t.slug FROM tags t
 WHERE (@min_content::int <= 0 OR (SELECT count(*) FROM content_tags ct
        JOIN contents c ON c.id = ct.content_id
        WHERE ct.tag_id = t.id AND c.status = 'published'
          AND c.visibility = 'public' AND c.deleted_at IS NULL
          AND c.seo_indexable = true) >= @min_content)
 ORDER BY t.name LIMIT 50000;

-- name: ListLiveDealsForSitemap :many
SELECT c.slug, COALESCE(ap.slug, 'japaconnect') AS provider_slug, c.updated_at
 FROM coupons c
 LEFT JOIN affiliate_providers ap ON ap.id = c.provider_id
 WHERE c.status = 'active' AND (c.expires_at IS NULL OR c.expires_at > now())
   AND (ap.id IS NULL OR ap.is_active)
 ORDER BY c.updated_at DESC
 LIMIT 50000;

-- name: ListDealProviderLandingsForSitemap :many
SELECT ap.slug, cast(MAX(c.updated_at) AS timestamptz) AS updated_at
 FROM affiliate_providers ap
 JOIN coupons c ON c.provider_id = ap.id
  AND c.status = 'active' AND (c.expires_at IS NULL OR c.expires_at > now())
 WHERE ap.is_active
 GROUP BY ap.slug;

-- name: ListProductsForSitemap :many
SELECT slug, updated_at
 FROM products
 WHERE deleted_at IS NULL AND slug <> ''
 ORDER BY updated_at DESC
 LIMIT 50000;

-- name: ListIndexableUsersForSitemap :many
-- §26 gate: indexable when no group or at least one indexing-allowed group;
-- profile_visibility enforced per §19/§50 — 'members'/'followers' profiles
-- 403 for anonymous crawlers and must not be advertised. min_posts <= 0
-- disables the posts gate.
SELECT u.username, u.updated_at FROM users u
 LEFT JOIN user_privacy_settings ups ON ups.user_id = u.id
 WHERE u.status = 'active'
   AND COALESCE(ups.profile_visibility, 'public') = 'public'
   AND (NOT EXISTS (SELECT 1 FROM user_group_memberships ugm WHERE ugm.user_id = u.id)
     OR EXISTS (SELECT 1 FROM user_group_memberships ugm
                JOIN user_groups ug ON ug.id = ugm.group_id
                WHERE ugm.user_id = u.id AND ug.allow_search_indexing))
   AND (@min_posts::int <= 0 OR (SELECT count(*) FROM contents c
        WHERE c.author_id = u.id AND c.status = 'published'
          AND c.visibility = 'public' AND c.deleted_at IS NULL) >= @min_posts)
 ORDER BY u.updated_at DESC
 LIMIT 50000;

-- name: ListImageContentForSitemap :many
SELECT c.slug, c.content_type, c.updated_at, c.title,
        m.storage_bucket, m.storage_path, COALESCE(m.alt_text, c.title) AS alt_text
 FROM contents c
 JOIN media m ON c.featured_image_id = m.id
 WHERE c.status = 'published'
   AND c.deleted_at IS NULL
   AND c.visibility = 'public' AND c.seo_indexable = true
   AND c.featured_image_id IS NOT NULL
   AND m.deleted_at IS NULL AND m.confirmed = true
 ORDER BY c.updated_at DESC
 LIMIT 50000;

-- name: ListUniversitiesForSitemap :many
-- min_content <= 0 disables the gate (list all active universities).
SELECT s.slug, s.updated_at
 FROM spaces s
 JOIN space_types st ON st.id = s.space_type_id AND s.level = 'university'
 WHERE s.status = 'active' AND s.deleted_at IS NULL AND s.visibility = 'public'
   AND (@min_content::int <= 0 OR s.post_count + (
       SELECT count(*) FROM contents c JOIN forum_threads ft ON ft.content_id = c.id
       WHERE c.space_id = s.id AND c.status = 'published'
         AND c.deleted_at IS NULL AND c.visibility = 'public'
   ) >= @min_content)
 ORDER BY s.updated_at DESC
 LIMIT 50000;

-- name: ListUniversityCoursesForSitemap :many
SELECT s.slug, o.slug, o.updated_at
 FROM university_course_offerings o
 JOIN spaces s ON s.id = o.university_id AND s.deleted_at IS NULL
 JOIN university_course_catalog c ON c.id = o.course_id AND c.deleted_at IS NULL
 WHERE o.deleted_at IS NULL AND o.is_published = true AND c.is_published = true
 ORDER BY o.updated_at DESC
 LIMIT 50000;

-- name: ListScholarshipsForSitemap :many
SELECT s.slug, cast(GREATEST(s.updated_at, COALESCE(c.updated_at, s.updated_at)) AS timestamptz) AS updated_at
 FROM scholarships s
 LEFT JOIN contents c ON c.id = s.guide_id
 WHERE s.slug <> ''
   AND (c.id IS NULL OR (c.status = 'published' AND c.deleted_at IS NULL
       AND c.visibility = 'public' AND c.seo_indexable = true
       AND c.guide_category = 'scholarship'))
 ORDER BY GREATEST(s.updated_at, COALESCE(c.updated_at, s.updated_at)) DESC
 LIMIT 50000;

-- name: ListWikiPagesForSitemap :many
-- Only pages with an approved prose revision are indexable — stubs carry no
-- content. kind='fields' revisions hold field ops only, never prose (§80).
SELECT sp.slug AS space_slug, wp.slug, wp.updated_at,
        COALESCE(rev.content, '{}'::jsonb) AS rev_content
 FROM wiki_pages wp
 JOIN spaces sp ON sp.id = wp.space_id AND sp.deleted_at IS NULL
 JOIN LATERAL (
     SELECT wr.content FROM wiki_revisions wr
     WHERE wr.wiki_page_id = wp.id AND wr.status = 'approved'
       AND wr.kind <> 'fields' AND wr.deleted_at IS NULL
     ORDER BY wr.created_at DESC, wr.id DESC LIMIT 1
 ) rev ON true
 WHERE wp.is_active = true AND wp.deleted_at IS NULL
 ORDER BY wp.updated_at DESC
 LIMIT 50000;

-- name: ListCalendarEntriesForSitemap :many
SELECT id, updated_at
 FROM calendar_entries
 WHERE status = 'published' AND deleted_at IS NULL
 ORDER BY updated_at DESC
 LIMIT 50000;

-- name: ListScamReportsForSitemap :many
SELECT id, updated_at
 FROM scam_reports
 WHERE status = 'confirmed' AND deleted_at IS NULL
 ORDER BY updated_at DESC
 LIMIT 50000;
