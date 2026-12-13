-- Operational tooling queries for the one-off binaries in cmd/ — seeds,
-- backfills, bulk enqueuers, and training-data exports. These are ordinary
-- relational statements that happen to run in manually-invoked tools rather
-- than the server; they live here so no binary carries inline SQL.

-- ─── cmd/approve-queue ───────────────────────────────────────────────────

-- name: ApproveQueueListReviewRecords :many
SELECT id, entity_type FROM intel_records WHERE status = 'review_required';

-- name: ApproveQueueApproveRecord :execrows
UPDATE intel_records SET status = 'approved'
WHERE id = @id AND status = 'review_required';

-- name: ApproveQueueInsertReviewLog :exec
INSERT INTO intel_review_log (intel_record_id, actor_user_id, action, field_changes, note)
VALUES (@intel_record_id, @actor_user_id::uuid, 'approve', '[]'::jsonb, @note);

-- ─── cmd/backfill-feeds ─────────────────────────────────────────────────

-- name: BackfillFeedsListPublishedContent :many
SELECT c.id, c.author_id, COALESCE(c.content_type, 'blog_post')
FROM contents c
WHERE c.status = 'published'
ORDER BY c.created_at;

-- ─── cmd/backfill-source-metadata ───────────────────────────────────────

-- name: BackfillSourcesMissingMetadata :many
SELECT id
FROM intel_sources
WHERE status = 'active'
  AND enabled = true
  AND (description IS NULL OR description = ''
       OR logo_url IS NULL OR logo_url = ''
       OR keywords IS NULL OR keywords = '{}')
ORDER BY created_at;

-- ─── cmd/redrive-intel-extract ──────────────────────────────────────────

-- name: RedriveUnprocessedIntelDocs :many
SELECT d.id, d.channel_id
FROM intel_raw_documents d
WHERE d.source_id = @source_id
  AND (d.content_type IS NULL OR d.content_type <> 'application/x-intel-manifest')
  AND NOT EXISTS (
    SELECT 1 FROM intel_records r
    WHERE r.raw_document_id = d.id
      AND r.extracted <> '{}'::jsonb
  )
ORDER BY d.retrieved_at;

-- ─── cmd/requeue-universities ───────────────────────────────────────────

-- name: RequeueSpacesBySlug :many
SELECT id::text
FROM spaces
WHERE slug = @slug
  AND deleted_at IS NULL;

-- name: RequeueSpacesByTypesMissingMedia :many
SELECT s.id::text
FROM spaces s
JOIN space_types st ON st.id = s.space_type_id
WHERE st.slug = ANY(@type_slugs::text[])
  AND s.deleted_at IS NULL
  AND (s.logo_media_id IS NULL OR s.header_image_id IS NULL);

-- name: RequeueUniversitiesMissingWiki :many
SELECT id::text
FROM spaces
WHERE space_type_id = (SELECT id FROM space_types WHERE slug='university')
  AND deleted_at IS NULL
  AND (wiki_content IS NULL OR wiki_content = '{}'::jsonb);

-- ─── cmd/bulk-enqueue ───────────────────────────────────────────────────

-- name: BulkEnqueueGeoTypeSpaces :many
SELECT s.id::text FROM spaces s
JOIN space_types st ON st.id = s.space_type_id
WHERE s.deleted_at IS NULL
  AND st.slug IN ('country','state','city','education');

-- name: BulkEnqueueCountrySpaces :many
SELECT s.id::text FROM spaces s
JOIN space_types st ON st.id = s.space_type_id
WHERE s.deleted_at IS NULL AND st.slug = 'country';

-- name: BulkEnqueueUniversitiesMissingContent :many
SELECT s.id::text FROM spaces s
JOIN space_types st ON st.id = s.space_type_id
WHERE s.deleted_at IS NULL AND st.slug = 'education'
  AND (s.logo_media_id IS NULL OR s.header_image_id IS NULL
       OR s.wiki_content IS NULL OR s.wiki_content = '{}'::jsonb);

-- ─── cmd/backfill-university-geo ────────────────────────────────────────

-- name: BackfillUniGeoUniversities :many
SELECT s.id, s.name, COALESCE(s.geo_code, '')
FROM spaces s
JOIN space_types st ON st.id = s.space_type_id
WHERE st.slug = 'education' AND s.level = 'university' AND s.deleted_at IS NULL
ORDER BY s.id;

-- name: BackfillUniGeoSpaceLevels :many
SELECT id, level FROM spaces WHERE id = ANY(@ids::uuid[]);

-- name: BackfillUniGeoEdges :many
SELECT sps.space_id, sps.parent_space_id
FROM space_parent_spaces sps
JOIN spaces sp ON sp.id = sps.parent_space_id
JOIN spaces su ON su.id = sps.space_id
JOIN space_types st ON st.id = su.space_type_id
WHERE st.slug = 'education' AND su.level = 'university'
  AND su.deleted_at IS NULL AND sp.deleted_at IS NULL
  AND sp.level IN ('country', 'state', 'city');

-- ─── cmd/backfill-university-initials ───────────────────────────────────

-- name: InitialsCustomFieldID :one
-- The literals-only key lookup parameterized — identical behavior.
SELECT id FROM custom_fields WHERE key = @key LIMIT 1;

-- name: InitialsListUniversities :many
SELECT s.id, s.name, COALESCE(cfv.value_text, '') AS website
FROM spaces s
JOIN space_types st ON st.id = s.space_type_id
LEFT JOIN custom_field_values cfv ON cfv.entity_id = s.id
  AND cfv.entity_type = 'space'
  AND cfv.field_id = @field_id
WHERE st.slug = 'university'
ORDER BY s.id;

-- name: InitialsBatchUpsert :execrows
-- The runtime-sized VALUES-list batch encodes as paired unnest arrays —
-- same joined rows, same upsert, one round trip per batch exactly like the
-- concatenated original.
INSERT INTO custom_field_values (field_id, entity_type, entity_id, value_text)
SELECT @field_id::uuid, 'space', s.id, v.initials
FROM spaces s
JOIN (
  SELECT us.space_id, ui.initials
  FROM unnest(@space_ids::uuid[]) WITH ORDINALITY AS us(space_id, rn)
  JOIN unnest(@initials_values::text[]) WITH ORDINALITY AS ui(initials, rn) ON ui.rn = us.rn
) v ON s.id = v.space_id
ON CONFLICT (field_id, entity_type, entity_id) DO UPDATE
SET value_text = EXCLUDED.value_text, updated_at = now();

-- ─── cmd/seed ───────────────────────────────────────────────────────────

-- name: SeedUserByEmail :one
SELECT id FROM users WHERE email = @email;

-- name: SeedInsertUser :one
INSERT INTO users (email, username, password_hash, profile_type, status) VALUES (@email, @username, @password_hash, 'regular', 'active')
RETURNING id;

-- name: SeedInsertUserProfile :exec
INSERT INTO user_profiles (user_id, display_name) VALUES (@user_id, @display_name);

-- name: SeedInsertGroupMembership :exec
INSERT INTO user_group_memberships (user_id, group_id) VALUES (@user_id, @group_id)
ON CONFLICT (user_id, group_id) DO NOTHING;

-- name: SeedInsertCountrySpace :one
INSERT INTO spaces (
	space_type_id, name, slug, description, level,
	visibility, posting_perm, replying_perm, commenting_perm, joining_perm, status
) VALUES (@space_type_id, @name, @slug, @description, 'country',
	'public', 'open', 'open', 'open', 'open', 'active')
ON CONFLICT (slug) WHERE deleted_at IS NULL DO UPDATE SET slug = EXCLUDED.slug
RETURNING id;

-- name: SeedInsertSpaceMember :exec
INSERT INTO space_members (space_id, user_id, role) VALUES (@space_id, @user_id, 'admin')
ON CONFLICT (space_id, user_id) DO NOTHING;

-- name: SeedInsertUserPreferences :exec
INSERT INTO user_preferences (user_id, dark_mode, language) VALUES (@user_id, 'system', 'en-NG')
ON CONFLICT (user_id) DO NOTHING;

-- ─── cmd/seed-geo-cities ────────────────────────────────────────────────

-- name: SeedGeoCityInsertSpace :exec
INSERT INTO spaces (id, parent_id, space_type_id, name, slug, geo_code, level,
	visibility, posting_perm, replying_perm, commenting_perm, joining_perm, status)
VALUES (@id, @parent_id, @space_type_id, @name, @slug, @geo_code, 'city','public','open','open','open','open','active');

-- name: SeedGeoInsertParentSpace :exec
INSERT INTO space_parent_spaces (space_id, parent_space_id)
VALUES (@space_id, @parent_space_id) ON CONFLICT DO NOTHING;

-- name: SeedGeoListGeoSpaces :many
SELECT id, name, slug, COALESCE(geo_code, ''), level, parent_id
FROM spaces
WHERE level IN ('country','state','city') AND deleted_at IS NULL;

-- name: SeedGeoRetireSpace :exec
UPDATE spaces SET status = 'deleted', deleted_at = now(), updated_at = now() WHERE id = @id;

-- name: SeedGeoReparentSpace :exec
UPDATE spaces SET parent_id = @parent_id, updated_at = now() WHERE id = @id;

-- name: SeedGeoDeleteParentLink :exec
DELETE FROM space_parent_spaces WHERE space_id = @space_id AND parent_space_id = @parent_space_id;

-- name: SeedGeoBackfillGeoCode :exec
UPDATE spaces SET geo_code = @geo_code, updated_at = now() WHERE id = @id AND (geo_code IS NULL OR geo_code = '');

-- name: SeedGeoCityTypeID :one
SELECT id FROM space_types WHERE slug = 'city';

-- name: SeedGeoLiveSlugs :many
SELECT slug FROM spaces WHERE deleted_at IS NULL;

-- ─── cmd/export-traindata ───────────────────────────────────────────────

-- name: ExportTraindataForumThreads :many
SELECT t.title, t.body, r.body
FROM forum_threads t
JOIN LATERAL (
	SELECT body FROM forum_replies
	WHERE thread_id = t.id AND deleted_at IS NULL
	ORDER BY (ama_approved_at IS NOT NULL) DESC, vote_score DESC
	LIMIT 1
) r ON true
WHERE t.solved = true
  AND t.deleted_at IS NULL
  AND t.vote_score >= @min_vote_score
ORDER BY t.vote_score DESC;

-- name: ExportTraindataHousingGuides :many
SELECT ds.name, cs.name, g.accommodation_type,
       g.rent_ranges, g.landlord_requirements,
       g.search_platforms, g.scam_categories, g.tips
FROM housing_guides g
JOIN spaces ds ON ds.id = g.destination_space_id
LEFT JOIN spaces cs ON cs.id = g.city_space_id
WHERE g.status = 'published' AND g.is_active;

-- name: ExportTraindataECAGuides :many
SELECT ds.name, p.name, g.purpose, g.pathway_steps,
       g.fee_estimate, g.currency, g.timeline_estimate,
       g.documents_required, g.official_url
FROM eca_guides g
JOIN spaces ds ON ds.id = g.destination_space_id
JOIN eca_providers p ON p.id = g.provider_id
WHERE g.status = 'published' AND g.is_active;

-- name: ExportTraindataTaxGuides :many
SELECT os.name, ds.name, g.employment_status, g.residency_trigger,
       g.worldwide_income_taxed, g.first_year_obligations, g.action_checklist
FROM tax_obligation_guides g
JOIN spaces os ON os.id = g.origin_space_id
JOIN spaces ds ON ds.id = g.destination_space_id
WHERE g.status = 'published' AND g.is_active;

-- name: ExportTraindataArrivalChecklists :many
SELECT g.id, ds.name, g.visa_category, i.phase, i.title, i.description, i.official_link
FROM arrival_checklist_guides g
JOIN spaces ds ON ds.id = g.destination_space_id
JOIN arrival_checklist_items i ON i.guide_id = g.id
WHERE g.status = 'published' AND g.is_active AND NOT i.is_flagged
ORDER BY g.id, i.sort_order;

-- name: ExportTraindataScamReports :many
SELECT r.scam_type, s.name, count(*) AS n,
       array_agg(LEFT(r.description, 300) ORDER BY r.created_at DESC)::text[]
FROM scam_reports r
JOIN spaces s ON s.id = r.destination_space_id
WHERE r.status = 'confirmed' AND r.deleted_at IS NULL
GROUP BY r.scam_type, s.name
HAVING count(*) >= 1;

-- name: ExportTraindataWikiPages :many
SELECT p.title, r.content, s.name
FROM wiki_pages p
JOIN spaces s ON s.id = p.space_id
JOIN LATERAL (
	SELECT content FROM wiki_revisions
	WHERE wiki_page_id = p.id AND status = 'approved'
	ORDER BY created_at DESC LIMIT 1
) r ON true
WHERE p.is_active AND NOT p.is_locked;

-- name: ExportTraindataAcademyLessons :many
SELECT l.title, l.content, t.title
FROM academy_lessons l
JOIN academy_modules m ON m.id = l.module_id
JOIN academy_tracks t ON t.id = m.track_id
WHERE l.is_published AND t.is_published AND l.lesson_type = 'article';

-- name: ExportTraindataContents :many
SELECT title, body FROM contents
WHERE status = 'published' AND visibility = 'public'
  AND content_type IN ('guide', 'article')
  AND NOT auto_hidden
  AND length(body) > 500;

-- name: ExportTraindataSessionsNoStaff :many
-- The compile-time-constant staff filter unrolls — this is the filtered
-- variant, ExportTraindataSessionsIncludeStaff the unfiltered one, selected
-- at the same branch the concatenation happened.
SELECT s.prompt, s.result_summary
FROM ai_agent_sessions s
WHERE s.status = 'completed'
  AND s.error_message IS NULL
  AND s.result_summary IS NOT NULL
  AND length(s.prompt) >= 20
  AND length(s.result_summary) >= 40
  AND NOT EXISTS (
    SELECT 1
    FROM user_group_memberships m
    JOIN group_roles gr ON gr.group_id = m.group_id
    JOIN user_roles r ON r.id = gr.role_id
    WHERE m.user_id = s.user_id
      AND r.slug = ANY ('{super_admin,super_admin_role,admin-group-role,admin,staff,moderator}'::text[])
  )
  AND NOT EXISTS (SELECT 1 FROM ai_personas ap WHERE ap.user_id = s.user_id)
ORDER BY EXISTS (
    SELECT 1 FROM ai_agent_tool_calls t
    WHERE t.session_id = s.id AND t.status = 'success'
) DESC, s.created_at DESC;

-- name: ExportTraindataSessionsIncludeStaff :many
SELECT s.prompt, s.result_summary
FROM ai_agent_sessions s
WHERE s.status = 'completed'
  AND s.error_message IS NULL
  AND s.result_summary IS NOT NULL
  AND length(s.prompt) >= 20
  AND length(s.result_summary) >= 40
ORDER BY EXISTS (
    SELECT 1 FROM ai_agent_tool_calls t
    WHERE t.session_id = s.id AND t.status = 'success'
) DESC, s.created_at DESC;

-- name: ExportTraindataTracesNoStaff :many
SELECT s.id, s.prompt, s.result_summary,
       t.tool_name, t.arguments, t.result, t.status, t.error_message
FROM ai_agent_sessions s
JOIN ai_agent_tool_calls t ON t.session_id = s.id
WHERE s.status = 'completed'
  AND s.error_message IS NULL
  AND s.result_summary IS NOT NULL
  AND length(s.prompt) >= 20
  AND length(s.result_summary) >= 40
  AND NOT EXISTS (
    SELECT 1
    FROM user_group_memberships m
    JOIN group_roles gr ON gr.group_id = m.group_id
    JOIN user_roles r ON r.id = gr.role_id
    WHERE m.user_id = s.user_id
      AND r.slug = ANY ('{super_admin,super_admin_role,admin-group-role,admin,staff,moderator}'::text[])
  )
  AND NOT EXISTS (SELECT 1 FROM ai_personas ap WHERE ap.user_id = s.user_id)
ORDER BY s.id, t.created_at ASC;

-- name: ExportTraindataTracesIncludeStaff :many
SELECT s.id, s.prompt, s.result_summary,
       t.tool_name, t.arguments, t.result, t.status, t.error_message
FROM ai_agent_sessions s
JOIN ai_agent_tool_calls t ON t.session_id = s.id
WHERE s.status = 'completed'
  AND s.error_message IS NULL
  AND s.result_summary IS NOT NULL
  AND length(s.prompt) >= 20
  AND length(s.result_summary) >= 40
ORDER BY s.id, t.created_at ASC;

-- ─── cmd/export-traindata (distill) ─────────────────────────────────────

-- name: DistillContents :many
SELECT content_type, title, body FROM contents
WHERE status = 'published' AND visibility = 'public'
  AND content_type IN ('guide', 'article')
  AND NOT auto_hidden AND length(body) > 500
ORDER BY view_count DESC NULLS LAST, published_at DESC
LIMIT @limit_rows;

-- name: DistillWikiPages :many
SELECT p.title, r.content, s.name
FROM wiki_pages p
JOIN spaces s ON s.id = p.space_id
JOIN LATERAL (
	SELECT content FROM wiki_revisions
	WHERE wiki_page_id = p.id AND status = 'approved'
	ORDER BY created_at DESC LIMIT 1
) r ON true
WHERE p.is_active AND NOT p.is_locked
ORDER BY p.updated_at DESC;

-- name: DistillAcademyLessons :many
SELECT l.title, l.content, t.title
FROM academy_lessons l
JOIN academy_modules m ON m.id = l.module_id
JOIN academy_tracks t ON t.id = m.track_id
WHERE l.is_published AND t.is_published AND l.lesson_type = 'article'
  AND length(l.content) > 500;

-- name: ExportDistillContentsSeeds :many
SELECT content_type, title, body FROM contents
WHERE status = 'published' AND visibility = 'public'
  AND content_type IN ('guide', 'article')
  AND NOT auto_hidden AND length(body) > 500
ORDER BY view_count DESC NULLS LAST, published_at DESC
LIMIT $1;

-- name: ExportDistillWikiSeeds :many
SELECT p.title, r.content, s.name
FROM wiki_pages p
JOIN spaces s ON s.id = p.space_id
JOIN LATERAL (
	SELECT content FROM wiki_revisions
	WHERE wiki_page_id = p.id AND status = 'approved'
	ORDER BY created_at DESC LIMIT 1
) r ON true
WHERE p.is_active AND NOT p.is_locked
ORDER BY p.updated_at DESC;

-- name: ExportDistillLessonSeeds :many
SELECT l.title, l.content, t.title
FROM academy_lessons l
JOIN academy_modules m ON m.id = l.module_id
JOIN academy_tracks t ON t.id = m.track_id
WHERE l.is_published AND t.is_published AND l.lesson_type = 'article'
  AND length(l.content) > 500;
