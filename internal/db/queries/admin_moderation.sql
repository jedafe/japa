-- Admin moderation queries (migrated from inline SQL in admin/moderation.go)

-- =====================
-- Flagged Reviews
-- =====================

-- name: ListFlaggedReviews :many
SELECT r.id, r.body, r.status, r.created_at, r.reviewer_user_id,
 COALESCE(u.username, 'unknown') AS author_username
FROM reviews r
LEFT JOIN users u ON u.id = r.reviewer_user_id
WHERE r.status = 'flagged'
ORDER BY r.created_at DESC
LIMIT $1 OFFSET $2;

-- name: AdminUpdateReviewStatus :exec
UPDATE reviews
SET status = $1, updated_at = now()
WHERE id = $2 AND status = 'flagged';

-- name: AppealReviewToFlagged :execrows
UPDATE reviews
SET status = 'flagged', updated_at = now()
WHERE id = $1 AND status IN ('removed');

-- =====================
-- User Moderation Actions
-- =====================

-- name: CreateUserBan :exec
INSERT INTO user_moderation_actions (user_id, action, reason, expires_at, created_at) VALUES ($1, 'ban', $2, CASE WHEN $3 > 0 THEN now() + ($3 || ' days')::interval ELSE NULL END, now())

ON CONFLICT DO NOTHING;

-- name: SoftDeleteUserBan :exec
UPDATE user_moderation_actions SET deleted_at = now()
WHERE user_id = $1 AND action = 'ban' AND deleted_at IS NULL;

-- name: SoftDeleteUserSuspension :exec
-- Unsuspend path: removes the 'suspension' moderation-action row created by
-- POST /admin/users/{id}/suspend so ban-enforcement stops blocking the user.
UPDATE user_moderation_actions SET deleted_at = now()
WHERE user_id = $1 AND action = 'suspension' AND deleted_at IS NULL;

-- name: CreateUserUnban :exec
INSERT INTO user_moderation_actions (user_id, action, reason, created_at) VALUES ($1, 'unban', 'Admin unbanned', now())
;

-- name: ListActiveUserBans :many
SELECT id, action, reason, expires_at, created_at
FROM user_moderation_actions
WHERE user_id = $1 AND action = 'ban' AND deleted_at IS NULL
 AND (expires_at IS NULL OR expires_at > now())
ORDER BY created_at DESC;

-- name: CheckUserBanExists :one
-- AUDIT-BE-DB-001: replaces raw SQL existence check in ban enforcement middleware.
-- Returns true when an active (non-expired) ban or suspension exists for the user.
SELECT EXISTS(
 SELECT 1 FROM user_moderation_actions
 WHERE user_id = $1 AND action IN ('ban', 'suspension')
 AND deleted_at IS NULL
 AND (expires_at IS NULL OR expires_at > now())
);

-- name: GetUserBanExpiration :one
-- AUDIT-BE-DB-002: replaces raw SQL expiration lookup in ban enforcement middleware.
-- Returns the expires_at of the most recent active ban/suspension (may be NULL = permanent).
SELECT expires_at FROM user_moderation_actions
WHERE user_id = $1 AND action IN ('ban', 'suspension')
AND deleted_at IS NULL
AND (expires_at IS NULL OR expires_at > now())
ORDER BY created_at DESC LIMIT 1;

-- name: CreateUserWarning :exec
INSERT INTO user_moderation_actions (user_id, action, reason, created_at) VALUES ($1, 'warning', $2, now())
;

-- name: ListUserWarnings :many
SELECT id, reason, created_at
FROM user_moderation_actions
WHERE user_id = $1 AND action = 'warning' AND deleted_at IS NULL
ORDER BY created_at DESC;

-- name: SoftDeleteUserWarning :exec
UPDATE user_moderation_actions SET deleted_at = now()
WHERE id = $1 AND action = 'warning' AND deleted_at IS NULL;

-- =====================
-- User Status & Group
-- =====================

-- name: UpdateUserStatus :exec
UPDATE users SET status = $1, updated_at = now() WHERE id = $2;

-- name: AddUserGroupMembership :exec
INSERT INTO user_group_memberships (user_id, group_id) VALUES ($1, $2)

ON CONFLICT (user_id, group_id) DO NOTHING;

-- =====================
-- Organization Verification
-- =====================

-- name: VerifyOrganization :execrows
-- Platform-scoped to prevent cross-platform verification (BUG-002).
-- §7: verification_type is set when supplied and preserved otherwise —
-- §111 package publishing gates on it (business|professional_body).
-- The WHERE clause makes the grant atomic-idempotent: a concurrent or
-- repeated grant with no effective change matches 0 rows and the service
-- skips the owner email/webhook instead of re-notifying. NULLIF
-- normalizes '' to NULL so an empty type can never be written.
UPDATE organizations SET verified = true,
  verification_type = COALESCE(NULLIF(sqlc.narg(verification_type)::text, ''), verification_type),
  updated_at = now()
WHERE id = $1
  AND (verified = false
       OR (NULLIF(sqlc.narg(verification_type)::text, '') IS NOT NULL
           AND NULLIF(sqlc.narg(verification_type)::text, '') IS DISTINCT FROM verification_type));

-- name: UnverifyOrganization :execrows
-- Platform-scoped and clears verification_type (BUG-002, BUG-016).
-- AND verified makes the revoke atomic-idempotent — a concurrent/repeat
-- call matches 0 rows and the service skips organization.unverified.
UPDATE organizations SET verified = false, verification_type = NULL, updated_at = now()
WHERE id = $1 AND verified;

-- =====================
-- Appeals
-- =====================

-- name: ListModerationAppeals :many
SELECT ma.id, ma.user_id, ma.entity_type, ma.entity_id, ma.reason, ma.subject_label, ma.status, ma.created_at,
 ma.ticket_id, ma.resolution_note, t.ticket_number,
 u.username, up.display_name
FROM moderation_appeals ma
LEFT JOIN users u ON u.id = ma.user_id
LEFT JOIN user_profiles up ON up.user_id = ma.user_id
LEFT JOIN tickets t ON t.id = ma.ticket_id
WHERE (sqlc.narg(status)::text IS NULL OR ma.status = sqlc.narg(status)::text)
  AND (sqlc.narg(search)::text IS NULL OR (
 ma.entity_id::text ILIKE '%' || sqlc.narg(search) || '%'
 OR ma.reason ILIKE '%' || sqlc.narg(search) || '%'
 OR ma.entity_type ILIKE '%' || sqlc.narg(search) || '%'
 OR ma.subject_label ILIKE '%' || sqlc.narg(search) || '%'
 OR u.username ILIKE '%' || sqlc.narg(search) || '%'
 OR up.display_name ILIKE '%' || sqlc.narg(search) || '%'
 ))
ORDER BY
 CASE WHEN @sort::text = 'entity_type' AND @sort_dir::text = 'desc' THEN ma.entity_type END DESC,
 CASE WHEN @sort::text = 'entity_type' AND @sort_dir::text <> 'desc' THEN ma.entity_type END ASC,
 CASE WHEN @sort::text IN ('user', 'display_name', 'username') AND @sort_dir::text = 'desc' THEN COALESCE(up.display_name, u.username, '') END DESC NULLS LAST,
 CASE WHEN @sort::text IN ('user', 'display_name', 'username') AND @sort_dir::text <> 'desc' THEN COALESCE(up.display_name, u.username, '') END ASC NULLS LAST,
 CASE WHEN @sort::text = 'status' AND @sort_dir::text = 'desc' THEN ma.status END DESC,
 CASE WHEN @sort::text = 'status' AND @sort_dir::text <> 'desc' THEN ma.status END ASC,
 CASE WHEN @sort::text = 'created_at' AND @sort_dir::text = 'asc' THEN ma.created_at END ASC,
 CASE WHEN @sort::text NOT IN ('entity_type', 'user', 'display_name', 'username', 'status', 'created_at')
  OR (@sort::text = 'created_at' AND @sort_dir::text <> 'asc') THEN ma.created_at END DESC,
 ma.id DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountModerationAppeals :one
SELECT COUNT(*)
FROM moderation_appeals ma
LEFT JOIN users u ON u.id = ma.user_id
LEFT JOIN user_profiles up ON up.user_id = ma.user_id
WHERE (sqlc.narg(status)::text IS NULL OR ma.status = sqlc.narg(status)::text)
  AND (sqlc.narg(search)::text IS NULL OR (
 ma.entity_id::text ILIKE '%' || sqlc.narg(search) || '%'
 OR ma.reason ILIKE '%' || sqlc.narg(search) || '%'
 OR ma.entity_type ILIKE '%' || sqlc.narg(search) || '%'
 OR ma.subject_label ILIKE '%' || sqlc.narg(search) || '%'
 OR u.username ILIKE '%' || sqlc.narg(search) || '%'
 OR up.display_name ILIKE '%' || sqlc.narg(search) || '%'
 ));

-- name: GetModerationAppeal :one
SELECT ma.id, ma.user_id, ma.entity_type, ma.entity_id, ma.reason, ma.subject_label, ma.status, ma.created_at,
 ma.ticket_id, ma.resolution_note, ma.reviewed_by, ma.resolved_at, ma.updated_at, t.ticket_number,
 u.username, up.display_name
FROM moderation_appeals ma
LEFT JOIN tickets t ON t.id = ma.ticket_id
LEFT JOIN users u ON u.id = ma.user_id
LEFT JOIN user_profiles up ON up.user_id = ma.user_id
WHERE ma.id = $1;

-- name: UpdateAppealStatus :exec
UPDATE moderation_appeals SET status = $1, updated_at = now() WHERE id = $2;

-- =====================
-- Content Reports
-- =====================

-- name: AssignContentReport :execrows
UPDATE content_reports SET reviewed_by = $1, status = 'reviewing', updated_at = now() WHERE id = $2;

-- name: AssignContentReview :execrows
-- Unified-queue assign target — persona/studio content_reviews rows treat
-- reviewer_user_id as the reviewer (set again on approve/reject).
UPDATE content_reviews SET reviewer_user_id = $1, updated_at = now() WHERE id = $2;

-- name: AssignHitlReview :execrows
UPDATE ai_hitl_reviews SET reviewer_id = $1 WHERE id = $2;

-- name: AssignEcaCommunityUpdate :execrows
UPDATE eca_community_updates SET reviewed_by = $1 WHERE id = $2;

-- name: AssignReview :execrows
-- Migration 000988 assigned_to — reviewer_user_id is the author, not assignee.
UPDATE reviews SET assigned_to = $1 WHERE id = $2;

-- name: AssignCrsRuleset :execrows
UPDATE crs_rulesets SET assigned_to = $1 WHERE id = $2;

-- name: AssignPofRequirement :execrows
UPDATE pof_requirements SET assigned_to = $1 WHERE id = $2;

-- name: AssignEcaGuide :execrows
UPDATE eca_guides SET assigned_to = $1 WHERE id = $2;

-- name: AssignSopTemplate :execrows
UPDATE sop_templates SET assigned_to = $1 WHERE id = $2;

-- name: AssignSopSample :execrows
UPDATE sop_samples SET assigned_to = $1 WHERE id = $2;

-- name: ModerateContentReport :exec
-- resolved_at is stamped on terminal transitions — the §22 moderation
-- history keys resolution events off it (was previously left NULL here).
UPDATE content_reports
SET status = $1, reviewed_by = $2, resolution_note = $3,
 resolved_at = CASE WHEN $1 IN ('actioned', 'dismissed') THEN now() ELSE resolved_at END,
 updated_at = now()
WHERE id = $4;

-- =====================
-- Content Moderation
-- =====================

-- name: RemoveContentByAdmin :execrows
-- deleted_at IS NULL keeps the action single-fire: a repeat remove returns
-- 0 rows so the handler can 409 instead of writing a duplicate audit entry.
UPDATE contents SET status = 'archived', auto_hidden = true, deleted_at = now(), updated_at = now(),
 seo_indexable = CASE
  -- §30/§43: JCE comparisons derive the flag — a non-published status is
  -- always non-indexable. Rows without metadata (non-JCE) keep the
  -- editorial flag.
  WHEN content_type = 'comparison' AND EXISTS (
   SELECT 1 FROM comparison_content_metadata m WHERE m.content_id = contents.id)
  THEN false ELSE seo_indexable END
WHERE id = $1 AND deleted_at IS NULL;

-- name: RestoreContentByAdmin :execrows
UPDATE contents SET status = 'draft', auto_hidden = false, deleted_at = NULL, updated_at = now(),
 seo_indexable = CASE
  -- §30/§43: JCE comparisons derive the flag — restored-to-draft is always
  -- non-indexable. Rows without metadata (non-JCE) keep the editorial flag.
  WHEN content_type = 'comparison' AND EXISTS (
   SELECT 1 FROM comparison_content_metadata m WHERE m.content_id = contents.id)
  THEN false ELSE seo_indexable END
WHERE id = $1 AND deleted_at IS NOT NULL;

-- name: ListDeletedContents :many
SELECT c.id, c.author_id, c.title, c.content_type, c.status,
 c.deleted_at, c.updated_at, c.created_at,
 u.username, up.display_name
FROM contents c
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
WHERE c.deleted_at IS NOT NULL
ORDER BY c.deleted_at DESC NULLS LAST, c.updated_at DESC
LIMIT $1;

-- Admin list with soft-delete view selection: '' = live only (default),
-- 'only' = deleted only, 'all' = both. Powers the /admin/content page's
-- Deleted filter; kept separate from the public ListContents query so the
-- deleted view can never leak to unauthenticated callers.
-- §22 adds author_id/space_id filters, reports_count (open reports per
-- §51), and ?sort/?sort_dir ordering over a whitelisted column set
-- (EntityPage column keys). Unknown/empty sort falls back to newest-first;
-- sort_dir is 'asc'/'desc' (validated in the handler).
-- name: AdminListContents :many
SELECT * FROM (
 SELECT c.id, c.author_id, c.space_id, c.content_type, c.title, c.slug, c.body,
  c.status, c.visibility, c.view_count, c.comment_count, c.published_at,
  c.created_at, c.updated_at, c.deleted_at,
  EXISTS(SELECT 1 FROM content_featured cf WHERE cf.content_id = c.id
  AND (cf.featured_until IS NULL OR cf.featured_until > now())) AS is_featured,
  u.username AS author_username, up.display_name AS author_display_name,
  s.name AS space_name,
  (SELECT COUNT(*)::int FROM content_reports cr
   WHERE cr.entity_type = 'content' AND cr.entity_id = c.id
   AND cr.status IN ('pending', 'reviewing')) AS reports_count
 FROM contents c
 LEFT JOIN users u ON u.id = c.author_id
 LEFT JOIN user_profiles up ON up.user_id = c.author_id
 LEFT JOIN spaces s ON s.id = c.space_id
 WHERE (
  CASE @deleted::text
  WHEN 'only' THEN c.deleted_at IS NOT NULL
  WHEN 'all' THEN TRUE
  ELSE c.deleted_at IS NULL
  END
  )
  AND (@content_type::text = '' OR c.content_type = @content_type)
  AND (@status::text = '' OR c.status = @status)
  AND (@q::text = '' OR c.title ILIKE '%' || @q || '%' OR c.slug ILIKE '%' || @q || '%' OR c.body ILIKE '%' || @q || '%')
  AND (sqlc.narg(author_id)::uuid IS NULL OR c.author_id = sqlc.narg(author_id))
  AND (sqlc.narg(space_id)::uuid IS NULL OR c.space_id = sqlc.narg(space_id))
) sub
ORDER BY
 CASE WHEN @sort::text = 'title' AND @sort_dir::text = 'desc' THEN sub.title END DESC,
 CASE WHEN @sort::text = 'title' AND @sort_dir::text <> 'desc' THEN sub.title END ASC,
 CASE WHEN @sort::text IN ('author', 'author_display_name') AND @sort_dir::text = 'desc' THEN sub.author_display_name END DESC NULLS LAST,
 CASE WHEN @sort::text IN ('author', 'author_display_name') AND @sort_dir::text <> 'desc' THEN sub.author_display_name END ASC NULLS LAST,
 CASE WHEN @sort::text = 'content_type' AND @sort_dir::text = 'desc' THEN sub.content_type END DESC,
 CASE WHEN @sort::text = 'content_type' AND @sort_dir::text <> 'desc' THEN sub.content_type END ASC,
 CASE WHEN @sort::text = 'space_name' AND @sort_dir::text = 'desc' THEN sub.space_name END DESC NULLS LAST,
 CASE WHEN @sort::text = 'space_name' AND @sort_dir::text <> 'desc' THEN sub.space_name END ASC NULLS LAST,
 CASE WHEN @sort::text = 'status' AND @sort_dir::text = 'desc' THEN sub.status END DESC,
 CASE WHEN @sort::text = 'status' AND @sort_dir::text <> 'desc' THEN sub.status END ASC,
 CASE WHEN @sort::text = 'view_count' AND @sort_dir::text = 'asc' THEN sub.view_count END ASC,
 CASE WHEN @sort::text = 'view_count' AND @sort_dir::text <> 'asc' THEN sub.view_count END DESC,
 CASE WHEN @sort::text = 'reports_count' AND @sort_dir::text = 'asc' THEN sub.reports_count END ASC,
 CASE WHEN @sort::text = 'reports_count' AND @sort_dir::text <> 'asc' THEN sub.reports_count END DESC,
 CASE WHEN @sort::text = 'created_at' AND @sort_dir::text = 'asc' THEN sub.created_at END ASC,
 CASE WHEN @sort::text NOT IN ('title', 'author', 'author_display_name', 'content_type', 'space_name', 'status', 'view_count', 'reports_count', 'created_at')
  OR (@sort::text = 'created_at' AND @sort_dir::text <> 'asc') THEN sub.created_at END DESC,
 sub.id DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: AdminGetContent :one
-- Admin single-content detail — same joined shape as AdminListContents plus
-- the full contents row (c.* keeps the response a strict superset of the
-- legacy bare-row payload). Includes soft-deleted rows so the view modal
-- works on removed content; report count covers open reports (§22, §51).
SELECT c.*,
 EXISTS(SELECT 1 FROM content_featured cf WHERE cf.content_id = c.id
 AND (cf.featured_until IS NULL OR cf.featured_until > now())) AS is_featured,
 u.username AS author_username, up.display_name AS author_display_name,
 s.name AS space_name,
 (SELECT COUNT(*)::int FROM content_reports cr
  WHERE cr.entity_type = 'content' AND cr.entity_id = c.id
  AND cr.status IN ('pending', 'reviewing')) AS reports_count
FROM contents c
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
LEFT JOIN spaces s ON s.id = c.space_id
WHERE c.id = @id;

-- name: AdminCountContents :one
SELECT COUNT(*)::int AS count
FROM contents c
WHERE (
 CASE @deleted::text
 WHEN 'only' THEN c.deleted_at IS NOT NULL
 WHEN 'all' THEN TRUE
 ELSE c.deleted_at IS NULL
 END
 )
 AND (@content_type::text = '' OR c.content_type = @content_type)
 AND (@status::text = '' OR c.status = @status)
 AND (@q::text = '' OR c.title ILIKE '%' || @q || '%' OR c.slug ILIKE '%' || @q || '%' OR c.body ILIKE '%' || @q || '%')
 AND (sqlc.narg(author_id)::uuid IS NULL OR c.author_id = sqlc.narg(author_id))
 AND (sqlc.narg(space_id)::uuid IS NULL OR c.space_id = sqlc.narg(space_id));

-- name: AdminListContentModerationHistory :many
-- §22 moderation-history projection for GET /admin/content/{id}: a unified,
-- newest-first timeline merging user reports and their resolutions (§51),
-- admin audit actions targeting the content, moderation appeals and their
-- resolutions, editorial/persona content reviews, AI HITL flags, and the
-- system auto-hide event. Each row is one event; actor_name resolves to the
-- actor's display name or username when the actor is a user.
SELECT * FROM (
 -- 1. Reports filed against the content (§51).
 SELECT 'report'::text AS kind,
        'report_filed'::text AS event,
        cr.status,
        (cr.reason || COALESCE(' — ' || cr.notes, '')) AS note,
        cr.reporter_user_id AS actor_id,
        COALESCE(up.display_name, u.username, '') AS actor_name,
        cr.created_at
 FROM content_reports cr
 LEFT JOIN users u ON u.id = cr.reporter_user_id
 LEFT JOIN user_profiles up ON up.user_id = cr.reporter_user_id
 WHERE cr.entity_type = 'content' AND cr.entity_id = @id

 UNION ALL

 -- 2. Report resolutions — actor is the reviewer. Keyed on resolved_at
 -- (not status) so a resolution survives a resolved report being flipped
 -- back to 'reviewing' by a later assignment; COALESCE covers legacy rows
 -- resolved before resolved_at was stamped.
 SELECT 'report'::text,
        ('report_' || cr.status)::text,
        cr.status,
        COALESCE(cr.resolution_note, ''),
        cr.reviewed_by,
        COALESCE(rup.display_name, ru.username, ''),
        COALESCE(cr.resolved_at, cr.updated_at)
 FROM content_reports cr
 LEFT JOIN users ru ON ru.id = cr.reviewed_by
 LEFT JOIN user_profiles rup ON rup.user_id = cr.reviewed_by
 WHERE cr.entity_type = 'content' AND cr.entity_id = @id
   AND cr.resolved_at IS NOT NULL

 UNION ALL

 -- 2b. A report a moderator has claimed/assigned — work in progress, still
 -- part of the timeline so reviewers see who picked it up and when.
 SELECT 'report'::text,
        'report_reviewing'::text,
        cr.status,
        ''::text,
        cr.reviewed_by,
        COALESCE(iup.display_name, iu.username, ''),
        cr.updated_at
 FROM content_reports cr
 LEFT JOIN users iu ON iu.id = cr.reviewed_by
 LEFT JOIN user_profiles iup ON iup.user_id = cr.reviewed_by
 WHERE cr.entity_type = 'content' AND cr.entity_id = @id
   AND cr.status = 'reviewing'

 UNION ALL

 -- 2c. Reopened reports — an appeal overturn flips a dismissed report back
 -- to pending (ReopenContentReportOnAppeal clears resolution fields), so
 -- updated_at > created_at is the only durable signal it happened.
 SELECT 'report'::text,
        'report_reopened'::text,
        cr.status,
        ''::text,
        cr.reviewed_by,
        COALESCE(iup.display_name, iu.username, ''),
        cr.updated_at
 FROM content_reports cr
 LEFT JOIN users iu ON iu.id = cr.reviewed_by
 LEFT JOIN user_profiles iup ON iup.user_id = cr.reviewed_by
 WHERE cr.entity_type = 'content' AND cr.entity_id = @id
   AND cr.status = 'pending' AND cr.updated_at > cr.created_at

 UNION ALL

 -- 3. Admin audit actions targeting the content (remove/restore/etc.).
 SELECT 'audit'::text,
        al.action_type,
        ''::text,
        COALESCE(al.metadata->>'reason', al.metadata->>'resolution_note', al.metadata->>'note', ''),
        al.actor_user_id,
        COALESCE(aup.display_name, au.username, ''),
        al.created_at
 FROM audit_logs al
 LEFT JOIN users au ON au.id = al.actor_user_id
 LEFT JOIN user_profiles aup ON aup.user_id = al.actor_user_id
 WHERE al.target_type = 'content' AND al.target_id = @id

 UNION ALL

 -- 4. Appeals filed against moderation decisions on the content.
 SELECT 'appeal'::text,
        'appeal_filed'::text,
        ma.status,
        ma.reason,
        ma.user_id,
        COALESCE(pup.display_name, pu.username, ''),
        ma.created_at
 FROM moderation_appeals ma
 LEFT JOIN users pu ON pu.id = ma.user_id
 LEFT JOIN user_profiles pup ON pup.user_id = ma.user_id
 WHERE ma.entity_type IN ('content', 'content_removal') AND ma.entity_id = @id

 UNION ALL

 -- 5. Appeal resolutions — actor is the reviewer. The §22 vocabulary
 -- (migration 000818) is upheld/overturn/dismissed, not approved/rejected.
 SELECT 'appeal'::text,
        ('appeal_' || ma.status)::text,
        ma.status,
        COALESCE(ma.resolution_note, ''),
        ma.reviewed_by,
        COALESCE(mrup.display_name, mru.username, ''),
        ma.resolved_at
 FROM moderation_appeals ma
 LEFT JOIN users mru ON mru.id = ma.reviewed_by
 LEFT JOIN user_profiles mrup ON mrup.user_id = ma.reviewed_by
 WHERE ma.entity_type IN ('content', 'content_removal') AND ma.entity_id = @id
   AND ma.status IN ('upheld', 'overturn', 'dismissed') AND ma.resolved_at IS NOT NULL

 UNION ALL

 -- 6. Editorial / persona review decisions on the content. persona_action
 -- rows are AI-persona review actions — the event name is distinct so the
 -- UI can label them differently from human editorial decisions.
 SELECT 'review'::text,
        ((CASE WHEN crv.source = 'persona_action' THEN 'persona_review_' ELSE 'review_' END) || crv.status)::text,
        crv.status,
        COALESCE(crv.feedback, ''),
        crv.reviewer_user_id,
        COALESCE(vup.display_name, vu.username, ''),
        crv.updated_at
 FROM content_reviews crv
 LEFT JOIN users vu ON vu.id = crv.reviewer_user_id
 LEFT JOIN user_profiles vup ON vup.user_id = crv.reviewer_user_id
 WHERE crv.content_id = @id AND crv.deleted_at IS NULL

 UNION ALL

 -- 7. AI HITL flags/reviews raised against the content.
 SELECT 'ai_review'::text,
        ('hitl_' || hr.status)::text,
        hr.status,
        COALESCE(hr.reason, ''),
        hr.reviewer_id,
        COALESCE(hup.display_name, hu.username, ''),
        COALESCE(hr.reviewed_at, hr.created_at)
 FROM ai_hitl_reviews hr
 LEFT JOIN users hu ON hu.id = hr.reviewer_id
 LEFT JOIN user_profiles hup ON hup.user_id = hr.reviewer_id
 WHERE hr.content_id = @id AND hr.target_table = 'contents'

 UNION ALL

 -- 8. System auto-hide event — the moderation:auto_hide worker flips
 -- auto_hidden when open reports cross moderation.auto_hide_report_count;
 -- contents.auto_hidden_at is the only record of when it fired.
 SELECT 'system'::text,
        'auto_hidden'::text,
        ''::text,
        ''::text,
        NULL::uuid,
        ''::text,
        c.auto_hidden_at
 FROM contents c
 WHERE c.id = @id AND c.auto_hidden AND c.auto_hidden_at IS NOT NULL

 UNION ALL

 -- 9. Edit revisions — the §22 "audit trail" half of the contract. Every
 -- save writes a content_revisions row stamped with edited_by.
 SELECT 'revision'::text,
        'edited'::text,
        ''::text,
        ''::text,
        rv.edited_by,
        COALESCE(eup.display_name, eu.username, ''),
        rv.created_at
 FROM content_revisions rv
 LEFT JOIN users eu ON eu.id = rv.edited_by
 LEFT JOIN user_profiles eup ON eup.user_id = rv.edited_by
 WHERE rv.content_id = @id
) hist
ORDER BY hist.created_at DESC, hist.kind, hist.event
LIMIT 200;

-- =====================
-- Broadcasts
-- =====================

-- name: ListAdminBroadcasts :many
-- BUG-013: ?status=draft|scheduled|sent filter + offset pagination (§35 L132).
-- Includes target/scheduled_at/status so the admin table can render and
-- gate the Send action. Rows are ordered newest-first by whichever
-- timestamp exists.
SELECT id, title, body, sent_by, sent_at, recipient_count, scheduled_at, target, target_id,
 CASE WHEN sent_at IS NOT NULL THEN 'sent'
      WHEN scheduled_at IS NOT NULL THEN 'scheduled'
      ELSE 'draft' END AS status
FROM admin_broadcasts
WHERE (@status::text = '' OR
       (@status::text = 'sent' AND sent_at IS NOT NULL) OR
       (@status::text = 'scheduled' AND sent_at IS NULL AND scheduled_at IS NOT NULL) OR
       (@status::text = 'draft' AND sent_at IS NULL AND scheduled_at IS NULL))
ORDER BY COALESCE(sent_at, scheduled_at) DESC NULLS LAST, id DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountAdminBroadcasts :one
SELECT COUNT(*)::int AS count
FROM admin_broadcasts
WHERE (@status::text = '' OR
       (@status::text = 'sent' AND sent_at IS NOT NULL) OR
       (@status::text = 'scheduled' AND sent_at IS NULL AND scheduled_at IS NOT NULL) OR
       (@status::text = 'draft' AND sent_at IS NULL AND scheduled_at IS NULL));

-- name: GetAdminBroadcastByID :one
-- BUG-010: POST /admin/broadcasts/{id}/send must load the stored draft —
-- subject/body/target come from the row, not the request body.
SELECT id, title, body, sent_by, sent_at, recipient_count, scheduled_at, target, target_id
FROM admin_broadcasts
WHERE id = $1;

-- name: DeleteAdminBroadcast :execrows
-- BUG-020: spec §35 is "delete draft broadcast" — a sent record is history,
-- not a draft; refuse to delete it (0 rows → 404). Also refuses to delete a
-- broadcast claimed mid-dispatch.
DELETE FROM admin_broadcasts WHERE id = $1 AND sent_at IS NULL AND claimed_at IS NULL;

-- =====================
-- Broadcast Helpers
-- =====================

-- name: ListActiveUserIDs :many
SELECT id FROM users WHERE status = 'active';

-- name: ListActiveUserIDsByGeoSpace :many
SELECT u.id FROM users u
JOIN space_members sm ON sm.user_id = u.id
WHERE u.status = 'active' AND sm.space_id = $1;

-- name: ListActiveUserIDsByGroup :many
SELECT u.id FROM users u
JOIN user_group_memberships gm ON gm.user_id = u.id
WHERE u.status = 'active' AND gm.group_id = $1;

-- name: ListSystemAdminIDs :many
-- Returns active user IDs in the system super_admin group.
-- Used by the notify_admin form trigger (Section 06) to fan out admin
-- notifications via the notification service.
SELECT u.id FROM users u
JOIN user_group_memberships gm ON gm.user_id = u.id
JOIN user_groups ug ON ug.id = gm.group_id
WHERE u.status = 'active' AND ug.slug = 'super_admin' AND ug.is_system = true;

-- name: CreateBroadcastNotifications :many
-- BUG-001: the previous version mapped the SENDER into recipient_id,
-- unnested recipient UUIDs into notification_type, put 'system' into the
-- uuid actor_id, and inserted into a nonexistent updated_at column — every
-- broadcast INSERT failed at runtime. Correct shape: one row per recipient,
-- 'broadcast' type (seeded §35 catalog), system actor (NULL actor_id —
-- actor_id is uuid and 'system' is not a valid uuid).
-- BUG-027: honor the §35 channel contract — insert only for recipients
-- whose effective in-app preference is on (user override wins over the
-- notification_types default) while the 'broadcast' type itself is
-- enabled. RETURNING gives the caller the true delivered set (plus the
-- notification ids the mobile-push fan-out keys on).
INSERT INTO notifications (recipient_id, notification_type, actor_type, title, body, created_at)
SELECT r.user_id, 'broadcast', 'system', $2, $3, $4
FROM unnest($1::uuid[]) AS r(user_id)
JOIN notification_types nt ON nt.key = 'broadcast' AND nt.enabled
LEFT JOIN notification_preferences np
       ON np.user_id = r.user_id AND np.notification_type = nt.key
WHERE COALESCE(np.in_app, nt.default_in_app)
RETURNING id, recipient_id;

-- name: ListBroadcastChannelRecipients :many
-- BUG-027: resolves the effective email/push channels for a broadcast
-- recipient set so the caller can fan out email:send / push:deliver per
-- user — the seeded 'broadcast' type carries default_email=true but the
-- old bulk insert never delivered any channel besides in-app.
SELECT r.user_id::uuid AS user_id, u.email,
       COALESCE(np.email, nt.default_email) AS wants_email,
       COALESCE(np.push,  nt.default_push)  AS wants_push
FROM unnest($1::uuid[]) AS r(user_id)
JOIN users u ON u.id = r.user_id
JOIN notification_types nt ON nt.key = 'broadcast' AND nt.enabled
LEFT JOIN notification_preferences np
       ON np.user_id = r.user_id AND np.notification_type = nt.key;

-- name: ListBroadcastPushTargets :many
-- BUG-027: §77 mobile fan-out for broadcasts — one row per targeted
-- user whose effective push preference is on and who has ≥1 active
-- device_tokens row; DISTINCT ON picks a single token per user because
-- PushAdapter fans out to all of the user's devices itself.
SELECT DISTINCT ON (r.user_id) r.user_id::uuid AS user_id, dt.id AS device_token_id
FROM unnest($1::uuid[]) AS r(user_id)
JOIN device_tokens dt ON dt.user_id = r.user_id AND dt.is_active
JOIN notification_types nt ON nt.key = 'broadcast' AND nt.enabled
LEFT JOIN notification_preferences np
       ON np.user_id = r.user_id AND np.notification_type = nt.key
WHERE COALESCE(np.push, nt.default_push)
ORDER BY r.user_id, dt.last_used_at DESC NULLS LAST;

-- §35 scheduled broadcasts (000870)
-- name: CreateScheduledBroadcast :one
INSERT INTO admin_broadcasts (title, body, sent_by, scheduled_at, target, target_id)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: ListDueScheduledBroadcasts :many
SELECT * FROM admin_broadcasts
WHERE scheduled_at IS NOT NULL AND sent_at IS NULL AND scheduled_at <= now()
 AND (claimed_at IS NULL OR claimed_at < now() - interval '10 minutes')
ORDER BY scheduled_at
LIMIT 50;

-- name: ClaimBroadcast :execrows
-- Send-vs-sweep race: a claimant stamps claimed_at atomically — only one
-- claimant can win (0 rows → already claimed/in-flight or sent).
UPDATE admin_broadcasts
SET claimed_at = now()
WHERE id = $1 AND sent_at IS NULL
 AND (claimed_at IS NULL OR claimed_at < now() - interval '10 minutes');

-- name: UnclaimBroadcast :exec
-- Roll back a claim when dispatch fails so the row can be retried.
UPDATE admin_broadcasts
SET claimed_at = NULL
WHERE id = $1 AND sent_at IS NULL;

-- name: MakeBroadcastDue :execrows
-- Manual "send now" (POST /admin/broadcasts/:id/send and the immediate
-- POST /admin/broadcast path): mark the stored row due so the
-- broadcast:dispatch_scheduled worker delivers it — Rule 8 keeps the
-- per-recipient fan-out off the request path. Mirrors the ClaimBroadcast
-- lease predicate: a row already sent or claimed mid-dispatch can't be
-- re-due'd (0 rows → caller returns a conflict).
UPDATE admin_broadcasts
SET scheduled_at = now()
WHERE id = $1 AND sent_at IS NULL
 AND (claimed_at IS NULL OR claimed_at < now() - interval '10 minutes');

-- name: ResetBroadcastToDraft :exec
-- Permanent dispatch failure (an unrecognized stored target — reachable
-- only via direct DB writes since the API whitelists targets): revert
-- the pending row to draft so the every-minute sweep stops retrying it
-- and it surfaces in the admin Drafts tab for an operator to fix/delete.
UPDATE admin_broadcasts
SET scheduled_at = NULL, claimed_at = NULL
WHERE id = $1 AND sent_at IS NULL;

-- name: MarkBroadcastSent :exec
UPDATE admin_broadcasts
SET sent_at = now(), recipient_count = $2, claimed_at = NULL
WHERE id = $1;

-- =====================
-- Persona-action & studio review moderation (migrated from inline SQL)
-- =====================

-- name: GetPersonaActionReviewCarrier :one
-- The persona_payload is returned as its text form cast to bytea so the
-- handler can unmarshal the dispatch payload verbatim (BUG-001: it must
-- never be overwritten by the review reason).
SELECT source, status, content_id, COALESCE(persona_payload::text, '{}')::bytea AS persona_payload
FROM content_reviews
WHERE id = @id AND deleted_at IS NULL;

-- name: SetPersonaActionReviewStatus :exec
UPDATE content_reviews
SET status = @status, reviewer_user_id = @reviewer_user_id, updated_at = now()
WHERE id = @id AND source = 'persona_action';

-- name: RestorePersonaActionReviewPending :exec
-- Revert to pending when the dispatch-task enqueue fails so the action
-- is not stranded in 'approved' with nothing behind it.
UPDATE content_reviews SET status = 'pending', updated_at = now()
WHERE id = @id AND source = 'persona_action';

-- name: SoftDeletePersonaCarrierContent :exec
UPDATE contents SET deleted_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: GetAIHITLReviewForModeration :one
SELECT source, status, content_id, target_table
FROM ai_hitl_reviews
WHERE id = @id;

-- name: GetContentReviewSourceStatus :one
SELECT source, status
FROM content_reviews
WHERE id = @id AND deleted_at IS NULL;

-- name: SetStudioReviewStatus :exec
UPDATE content_reviews
SET status = @status, reviewer_user_id = @reviewer_user_id, updated_at = now()
WHERE id = @id AND source = 'studio';

-- name: SetStudioAIHITLReviewStatus :exec
UPDATE ai_hitl_reviews
SET status = @status, reviewer_id = @reviewer_id, reviewed_at = now(), reason = @reason
WHERE id = @id AND source = 'studio' AND status = 'pending';

-- name: SetAIHITLReviewStatus :exec
UPDATE ai_hitl_reviews
SET status = @status, reviewer_id = @reviewer_id, reviewed_at = now(), reason = @reason
WHERE id = @id AND status = 'pending';

-- name: ListDistinctReviewEntityTypes :many
SELECT DISTINCT entity_type FROM reviews WHERE entity_type <> '';

-- name: ListDistinctStudioHITLContentTypes :many
SELECT DISTINCT content_type FROM ai_hitl_reviews WHERE content_type <> '' AND source = 'studio';


-- name: ListUnifiedModerationQueue :many
-- Unified moderation queue (§29 reviews + §76 persona actions + §75 studio
-- HITL + §§107-110 tool entities). Empty-string filter params disable their
-- predicate — the pre-sqlc positional-placeholder semantics preserved exactly.
SELECT id, body, status, entity_type, created_at, reviewer_user_id, author_username, queue_source, grounding_severity, content_id, grounding_verdict
FROM (
    SELECT r.id,
           r.body,
           r.status,
           r.entity_type,
           r.created_at,
           r.reviewer_user_id,
           COALESCE(u.username, 'unknown') AS author_username,
           'review' AS queue_source,
           NULL::text AS grounding_severity,
           NULL::uuid AS content_id,
           NULL::text AS grounding_verdict
    FROM reviews r
    LEFT JOIN users u ON u.id = r.reviewer_user_id
    WHERE (@status_filter::text = '' OR r.status = @status_filter)
      AND (@type_filter::text = '' OR r.entity_type = @type_filter)
      AND (@search_filter::text = '%' OR (r.body ILIKE @search_filter OR r.title ILIKE @search_filter))
    UNION ALL
    SELECT cr.id,
           cr.feedback AS body,
           cr.status,
           cr.source AS entity_type,
           cr.created_at,
           cr.reviewer_user_id,
           COALESCE(u.username, 'unknown') AS author_username,
           'content_review' AS queue_source,
           NULL::text AS grounding_severity,
           NULL::uuid AS content_id,
           NULL::text AS grounding_verdict
    FROM content_reviews cr
    LEFT JOIN users u ON u.id = cr.reviewer_user_id
    WHERE cr.source = 'persona_action'
      AND (@status_filter::text = '' OR cr.status = @status_filter)
      AND (@type_filter::text = '' OR cr.source = @type_filter)
      AND (@search_filter::text = '%' OR cr.feedback ILIKE @search_filter)
    UNION ALL
    SELECT ah.id,
           COALESCE(ah.human_feedback::text,
                    CASE WHEN c.id IS NOT NULL
                         THEN c.title || E'\n\n' || CASE WHEN length(c.body) > 2000 THEN LEFT(c.body, 2000) || '…' ELSE c.body END
                         ELSE NULL END,
                    ah.ai_output::text) AS body,
           ah.status,
           ah.content_type AS entity_type,
           ah.created_at,
           ah.reviewer_id AS reviewer_user_id,
           COALESCE(u.username, 'unknown') AS author_username,
           'ai_hitl' AS queue_source,
           CASE WHEN ah.ai_output -> '_grounding' ->> 'schema_version' = 'content.grounding_verification/v1'
                THEN ah.ai_output -> '_grounding' ->> 'severity'
                ELSE NULL END AS grounding_severity,
           ah.content_id,
           CASE WHEN ah.ai_output -> '_grounding' ->> 'schema_version' = 'content.grounding_verification/v1'
                THEN (ah.ai_output -> '_grounding')::text
                ELSE NULL END AS grounding_verdict
    FROM ai_hitl_reviews ah
    LEFT JOIN users u ON u.id = ah.reviewer_id
    LEFT JOIN contents c ON c.id = ah.content_id
    WHERE (ah.source IN ('studio', 'agent_draft_request')
           OR (ah.source = 'agent_tool' AND ah.content_id IS NOT NULL))
      AND (@status_filter::text = '' OR ah.status = @status_filter)
      AND (@type_filter::text = '' OR ah.content_type = @type_filter)
      AND (@search_filter::text = '%' OR (ah.human_feedback::text ILIKE @search_filter OR ah.ai_output::text ILIKE @search_filter))
    UNION ALL
    SELECT cr.id, cr.version_label, cr.status, 'crs_ruleset', cr.created_at,
           NULL::uuid, 'admin', 'tool', NULL::text, NULL::uuid, NULL::text
    FROM crs_rulesets cr
    WHERE cr.status IN ('draft','ai_draft','pending')
      AND (@status_filter::text = '' OR cr.status = @status_filter)
      AND (@type_filter::text = '' OR 'crs_ruleset' = @type_filter)
      AND (@search_filter::text = '%' OR cr.version_label ILIKE @search_filter)
    UNION ALL
    SELECT p.id, p.program_label || ' (' || p.visa_type || ')', p.status, 'pof_requirement',
           p.created_at, NULL::uuid, 'admin', 'tool', NULL::text, NULL::uuid, NULL::text
    FROM pof_requirements p
    WHERE p.status IN ('draft','ai_draft','pending')
      AND (@status_filter::text = '' OR p.status = @status_filter)
      AND (@type_filter::text = '' OR 'pof_requirement' = @type_filter)
      AND (@search_filter::text = '%' OR (p.program_label ILIKE @search_filter OR p.visa_type ILIKE @search_filter))
    UNION ALL
    SELECT g.id, g.purpose || ' guide — ' || COALESCE(ep.name,''), g.status, 'eca_guide',
           g.created_at, NULL::uuid, 'admin', 'tool', NULL::text, NULL::uuid, NULL::text
    FROM eca_guides g
    LEFT JOIN eca_providers ep ON ep.id = g.provider_id
    WHERE g.status IN ('draft','ai_draft','pending')
      AND (@status_filter::text = '' OR g.status = @status_filter)
      AND (@type_filter::text = '' OR 'eca_guide' = @type_filter)
      AND (@search_filter::text = '%' OR g.purpose ILIKE @search_filter)
    UNION ALL
    SELECT cu.id, COALESCE(cu.note, cu.fee_estimate, ''), cu.status, 'eca_update',
           cu.created_at, cu.user_id, COALESCE(up.display_name, 'member'), 'tool', NULL::text, NULL::uuid, NULL::text
    FROM eca_community_updates cu
    LEFT JOIN user_profiles up ON up.user_id = cu.user_id
    WHERE cu.status = 'pending' AND cu.deleted_at IS NULL
      AND (@status_filter::text = '' OR cu.status = @status_filter)
      AND (@type_filter::text = '' OR 'eca_update' = @type_filter)
      AND (@search_filter::text = '%' OR COALESCE(cu.note,'') ILIKE @search_filter)
    UNION ALL
    SELECT st.id, st.title, st.status, 'sop_template', st.created_at,
           NULL::uuid, 'admin', 'tool', NULL::text, NULL::uuid, NULL::text
    FROM sop_templates st
    WHERE st.status IN ('draft','ai_draft','pending')
      AND (@status_filter::text = '' OR st.status = @status_filter)
      AND (@type_filter::text = '' OR 'sop_template' = @type_filter)
      AND (@search_filter::text = '%' OR st.title ILIKE @search_filter)
    UNION ALL
    SELECT ss.id, ss.title, ss.status, 'sop_sample', ss.created_at,
           NULL::uuid, 'admin', 'tool', NULL::text, NULL::uuid, NULL::text
    FROM sop_samples ss
    WHERE ss.status IN ('draft','ai_draft','pending')
      AND (@status_filter::text = '' OR ss.status = @status_filter)
      AND (@type_filter::text = '' OR 'sop_sample' = @type_filter)
      AND (@search_filter::text = '%' OR ss.title ILIKE @search_filter)
) combined
ORDER BY created_at DESC
LIMIT @lim OFFSET @off;

-- name: CountUnifiedModerationQueue :one
-- Count over the same branches (no LIMIT/OFFSET).
SELECT COALESCE(SUM(cnt), 0)::int FROM (
    SELECT COUNT(*) AS cnt
    FROM reviews r
    WHERE (@status_filter::text = '' OR r.status = @status_filter)
      AND (@type_filter::text = '' OR r.entity_type = @type_filter)
      AND (@search_filter::text = '%' OR (r.body ILIKE @search_filter OR r.title ILIKE @search_filter))
    UNION ALL
    SELECT COUNT(*)
    FROM content_reviews cr
    WHERE cr.source = 'persona_action'
      AND (@status_filter::text = '' OR cr.status = @status_filter)
      AND (@type_filter::text = '' OR cr.source = @type_filter)
      AND (@search_filter::text = '%' OR cr.feedback ILIKE @search_filter)
    UNION ALL
    SELECT COUNT(*)
    FROM ai_hitl_reviews ah
    WHERE (ah.source IN ('studio', 'agent_draft_request')
           OR (ah.source = 'agent_tool' AND ah.content_id IS NOT NULL))
      AND (@status_filter::text = '' OR ah.status = @status_filter)
      AND (@type_filter::text = '' OR ah.content_type = @type_filter)
      AND (@search_filter::text = '%' OR (ah.human_feedback::text ILIKE @search_filter OR ah.ai_output::text ILIKE @search_filter))
    UNION ALL
    SELECT COUNT(*) FROM crs_rulesets cr
    WHERE cr.status IN ('draft','ai_draft','pending')
      AND (@status_filter::text = '' OR cr.status = @status_filter)
      AND (@type_filter::text = '' OR 'crs_ruleset' = @type_filter)
      AND (@search_filter::text = '%' OR cr.version_label ILIKE @search_filter)
    UNION ALL
    SELECT COUNT(*) FROM pof_requirements p
    WHERE p.status IN ('draft','ai_draft','pending')
      AND (@status_filter::text = '' OR p.status = @status_filter)
      AND (@type_filter::text = '' OR 'pof_requirement' = @type_filter)
      AND (@search_filter::text = '%' OR (p.program_label ILIKE @search_filter OR p.visa_type ILIKE @search_filter))
    UNION ALL
    SELECT COUNT(*) FROM eca_guides g
    WHERE g.status IN ('draft','ai_draft','pending')
      AND (@status_filter::text = '' OR g.status = @status_filter)
      AND (@type_filter::text = '' OR 'eca_guide' = @type_filter)
      AND (@search_filter::text = '%' OR g.purpose ILIKE @search_filter)
    UNION ALL
    SELECT COUNT(*) FROM eca_community_updates cu
    WHERE cu.status = 'pending' AND cu.deleted_at IS NULL
      AND (@status_filter::text = '' OR cu.status = @status_filter)
      AND (@type_filter::text = '' OR 'eca_update' = @type_filter)
      AND (@search_filter::text = '%' OR COALESCE(cu.note,'') ILIKE @search_filter)
    UNION ALL
    SELECT COUNT(*) FROM sop_templates st
    WHERE st.status IN ('draft','ai_draft','pending')
      AND (@status_filter::text = '' OR st.status = @status_filter)
      AND (@type_filter::text = '' OR 'sop_template' = @type_filter)
      AND (@search_filter::text = '%' OR st.title ILIKE @search_filter)
    UNION ALL
    SELECT COUNT(*) FROM sop_samples ss
    WHERE ss.status IN ('draft','ai_draft','pending')
      AND (@status_filter::text = '' OR ss.status = @status_filter)
      AND (@type_filter::text = '' OR 'sop_sample' = @type_filter)
      AND (@search_filter::text = '%' OR ss.title ILIKE @search_filter)
) t;

-- name: ListAdCampaignModerationQueue :many
-- §61 ad-campaign review lane: pending_review campaigns are the queue
-- entries (content_reviews has a hard FK to contents, so campaigns cannot
-- live there). Empty search filter disables the ILIKE — the pre-sqlc
-- dynamic-WHERE semantics preserved exactly.
SELECT ac.id, ac.name, ac.status, ac.content, ac.created_at,
       ac.created_by, COALESCE(u.username, 'unknown') AS creator_username,
       ac.organization_id
FROM ad_campaigns ac
LEFT JOIN users u ON u.id = ac.created_by
WHERE ac.organization_id IS NOT NULL
  AND ac.status = @status_filter
  AND (@search_filter::text = '' OR ac.name ILIKE @search_filter)
ORDER BY ac.created_at DESC
LIMIT @lim OFFSET @off;

-- name: CountAdCampaignModerationQueue :one
SELECT COUNT(*)::int FROM ad_campaigns ac
WHERE ac.organization_id IS NOT NULL
  AND ac.status = @status_filter
  AND (@search_filter::text = '' OR ac.name ILIKE @search_filter);
