-- name: RecordConsent :one
INSERT INTO consent_records (user_id, consent_type, granted, policy_version, ip_address, user_agent) VALUES (sqlc.narg(user_id), @consent_type, @granted, @policy_version, sqlc.narg(ip_address), sqlc.narg(user_agent))
RETURNING id, user_id, consent_type, granted, policy_version,
 ip_address, user_agent, created_at;

-- name: GetUserConsents :many
SELECT id, user_id, consent_type, granted, policy_version,
 ip_address, user_agent, created_at
FROM consent_records
WHERE user_id = @user_id
 AND (@consent_type = '' OR consent_type = @consent_type)
ORDER BY created_at DESC;

-- name: HasConsent :one
SELECT granted
FROM consent_records
WHERE user_id = @user_id AND consent_type = @consent_type
ORDER BY created_at DESC
LIMIT 1;

-- name: RevokeConsent :exec
INSERT INTO consent_records (user_id, consent_type, granted, policy_version, ip_address, user_agent) VALUES (@user_id, @consent_type, false, @policy_version, sqlc.narg(ip_address), sqlc.narg(user_agent)) ;

-- name: ListConsents :many
SELECT cr.id, cr.user_id, cr.consent_type, cr.granted, cr.policy_version,
 cr.ip_address, cr.user_agent, cr.created_at,
 u.username, up.display_name
FROM consent_records cr
LEFT JOIN users u ON u.id = cr.user_id
LEFT JOIN user_profiles up ON up.user_id = cr.user_id
WHERE (@consent_type::text = '' OR cr.consent_type = @consent_type::text)
 AND (@q::text = '' OR cr.consent_type ILIKE '%' || @q || '%' OR cr.ip_address::text ILIKE '%' || @q || '%')
ORDER BY cr.created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: DeleteConsent :one
DELETE FROM consent_records
WHERE id = @id
RETURNING id, user_id, consent_type, granted, policy_version,
 ip_address, user_agent, created_at;

-- =====================
-- GDPR Data Export Queries
-- =====================

-- name: GdprExportUserContent :many
SELECT id, title, slug, content_type, status, created_at
FROM contents
WHERE author_id = @user_id
ORDER BY created_at DESC;

-- name: GdprExportUserServiceListings :many
-- §98 BUG-008: export the user's service_listing_meta rows joined to
-- their content rows. The base content row is already exported by
-- GdprExportUserContent; this adds the structured service fields.
SELECT c.id AS content_id,
 c.title,
 c.slug,
 c.created_at,
 sm.service_category,
 sm.is_verified,
 sm.verification_type,
 sm.claim_status,
 sm.origin_communities,
 sm.is_remote,
 sm.website_url,
 sm.booking_url,
 sm.price_range
FROM contents c
JOIN service_listing_meta sm ON sm.content_id = c.id
WHERE c.author_id = @user_id
 AND c.content_type = 'service_listing'
 AND c.deleted_at IS NULL
ORDER BY c.created_at DESC;

-- name: GdprExportUserComments :many
SELECT id, content_id, body, parent_id, created_at
FROM comments
WHERE author_user_id = @user_id
ORDER BY created_at DESC;

-- name: GdprExportUserSpaces :many
SELECT s.id, s.name, s.slug, s.status, sm.role, sm.joined_at
FROM space_members sm
JOIN spaces s ON s.id = sm.space_id
WHERE sm.user_id = @user_id
ORDER BY sm.joined_at DESC;

-- name: GdprExportOwnedSpaceParents :many
-- Returns parent space IDs for spaces owned by the user (BUG-004: GDPR
-- export completeness for space_parent_spaces).
SELECT sps.space_id, sps.parent_space_id
FROM space_parent_spaces sps
JOIN space_members sm ON sm.space_id = sps.space_id
WHERE sm.user_id = @user_id AND sm.role = 'owner';

-- name: GdprExportOwnedSpaceRules :many
-- Returns rules for spaces owned by the user (BUG-004: GDPR export
-- completeness for space_rules).
SELECT sr.id, sr.space_id, sr.title, sr.body, sr.position
FROM space_rules sr
JOIN space_members sm ON sm.space_id = sr.space_id
WHERE sm.user_id = @user_id AND sm.role = 'owner'
ORDER BY sr.space_id, sr.position;

-- name: GdprExportUserPayments :many
SELECT id, provider, amount, currency, status, purpose_type, created_at
FROM payments
WHERE user_id = @user_id
ORDER BY created_at DESC;

-- §128: member stablecoin wallet + mirror activity + service escrows.
-- Mirrors are the member-visible copy of chain state — included in the
-- export; erasure cascades via the user_fk (migration 001188).
-- name: GdprExportStablecoinWallet :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT id, address, chain, status, created_at
      FROM stablecoin_wallets WHERE user_id = @user_id) t;

-- name: GdprExportStablecoinActivity :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT a.id, a.direction, a.kind, a.asset, a.amount_minor,
             a.credits_amount, a.tx_signature, a.status, a.occurred_at
      FROM stablecoin_activity a
      JOIN stablecoin_wallets w ON w.id = a.wallet_id
      WHERE w.user_id = @user_id
      ORDER BY a.occurred_at DESC) t;

-- name: GdprExportServiceEscrows :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT e.id, e.booking_id, e.vault_address, e.asset, e.amount_minor,
             e.fee_minor, e.state, e.created_at
      FROM service_escrows e
      JOIN stablecoin_wallets w ON w.id = e.buyer_wallet_id OR w.id = e.seller_wallet_id
      WHERE w.user_id = @user_id
      ORDER BY e.created_at DESC) t;

-- name: GdprExportUserNotifications :many
SELECT id, notification_type, title, body, read_at, created_at
FROM notifications
WHERE recipient_id = @user_id
ORDER BY created_at DESC;

-- =====================
-- Data Export Requests
-- =====================

-- name: CreateDataExportRequest :one
INSERT INTO data_export_requests (user_id, status) VALUES (@user_id, 'pending')
RETURNING id, user_id, status, download_url, expires_at,
 completed_at, created_at;

-- name: GetDataExportRequest :one
SELECT id, user_id, status, download_url, expires_at,
 completed_at, created_at
FROM data_export_requests
WHERE id = @id;

-- name: GetLatestDataExportRequestByUser :one
SELECT id, user_id, status, download_url, expires_at,
 completed_at, created_at
FROM data_export_requests
WHERE user_id = @user_id
ORDER BY created_at DESC
LIMIT 1;

-- name: UpdateDataExportRequestStatus :one
UPDATE data_export_requests
SET status = @status,
 download_url = sqlc.narg(download_url),
 expires_at = sqlc.narg(expires_at),
 completed_at = sqlc.narg(completed_at)
WHERE id = @id
RETURNING id, user_id, status, download_url, expires_at,
 completed_at, created_at;

-- name: ListPendingDataExportRequests :many
-- BUG-GDPR-002: scoped to the caller's platform so an admin in platform A
-- cannot see platform B's pending export requests (§5.3 cross-platform bleed).
SELECT id, user_id, status, download_url, expires_at,
 completed_at, created_at
FROM data_export_requests
WHERE status = 'pending'
ORDER BY created_at ASC
LIMIT @page_limit;

-- =====================
-- Account Deletion Requests
-- =====================

-- name: CreateAccountDeletionRequest :one
INSERT INTO account_deletion_requests (user_id, status, reason) VALUES (@user_id, 'pending', sqlc.narg(reason))
RETURNING id, user_id, status, reason, completed_at, created_at, progress_step;

-- name: GetAccountDeletionRequest :one
SELECT id, user_id, status, reason, completed_at, created_at, progress_step
FROM account_deletion_requests
WHERE id = @id;

-- name: UpdateAccountDeletionRequestStatus :one
UPDATE account_deletion_requests
SET status = @status,
 completed_at = sqlc.narg(completed_at)
WHERE id = @id
RETURNING id, user_id, status, reason, completed_at, created_at, progress_step;

-- name: UpdateAccountDeletionRequestProgress :exec
-- AUDIT-FRESH-GDPR-003: checkpoints the erasure flow so a retried job resumes
-- from the last completed step instead of re-running from the top.
UPDATE account_deletion_requests
SET progress_step = @progress_step
WHERE id = @id;

-- name: ListPendingDeletionRequests :many
-- BUG-GDPR-001: scoped to the caller's platform so an admin in platform A
-- cannot see platform B's pending deletion requests (§5.3 cross-platform bleed).
SELECT adr.id, adr.user_id, adr.status, adr.reason, adr.completed_at, adr.created_at, adr.progress_step,
 u.username, up.display_name
FROM account_deletion_requests adr
LEFT JOIN users u ON u.id = adr.user_id
LEFT JOIN user_profiles up ON up.user_id = adr.user_id
WHERE adr.status = 'pending'
ORDER BY adr.created_at ASC
LIMIT @page_limit;

-- name: AnonymizeUser :exec
-- username uses the same unique-per-user pattern as email — the shared
-- 'Deleted User' display label lives on user_profiles.display_name (which
-- has no uniqueness constraint); a literal here would violate
-- idx_users_username_global on the SECOND erasure. public_username /
-- public_group_id are cleared — the §03 alias is a public handle tied to
-- the erased identity.
UPDATE users
SET username = 'deleted-' || id::text,
 public_username = NULL,
 public_group_id = NULL,
 email = 'deleted-' || id::text,
 password_hash = '',
 profile_type = NULL,
 verified = false,
 verification_type = NULL,
 status = 'deleted',
 updated_at = now()
WHERE id = @user_id;

-- name: AnonymizeUserProfile :exec
-- Clears PII columns in user_profiles during the GDPR retention window
-- (ADR-014 / ADR-057). Runs immediately after AnonymizeUser so the profile
-- row — display_name, bio, timezone, business info, content_country_preference
-- (which reveals country origin/preference), preferred_currency, avatar/cover
-- URLs — is scrubbed before the hard-delete phase. The row itself is preserved
-- (FK integrity) until HardDeleteUser cascades.
--
-- Also clears the japa_stage* columns (§87, ADR-095): japa_stage,
-- japa_stage_dest_space_id, japa_stage_history (an append-only log of the
-- member's relocation stage + destination over time — PII), and
-- japa_stage_is_public (revoked so no public directory leak survives).
INSERT INTO user_profiles (user_id, display_name) VALUES (@user_id, 'Deleted User')
ON CONFLICT (user_id) DO UPDATE
SET display_name = 'Deleted User',
 avatar_url = NULL,
 cover_url = NULL,
 bio = NULL,
 timezone = NULL,
 business_name = NULL,
 registration_number = NULL,
 operating_hours = NULL,
 content_country_preference = NULL,
 preferred_currency = NULL,
 japa_stage = NULL,
 japa_stage_dest_space_id = NULL,
 japa_stage_history = '[]'::jsonb,
 japa_stage_is_public = false,
 japa_stage_updated_at = NULL,
 -- §102 Mentorship Matching (ADR-110): clear mentor PII — mentor_bio is
 -- personal text, mentor_embedding is derived PII, mentor_areas reveals
 -- expertise/destination knowledge, is_mentor reveals opt-in status.
 -- mentor_listing_content_id (000824) points at the mentor's shadow
 -- service listing; severing it keeps an erased mentor's profile from
 -- referencing the listing row during the retention window.
 is_mentor = false,
 mentor_capacity = NULL,
 active_mentee_count = NULL,
 mentor_areas = NULL,
 mentor_bio = NULL,
 mentor_since = NULL,
 mentor_embedding = NULL,
 mentor_listing_content_id = NULL,
 updated_at = now();

-- name: AnonymizeUserJourneys :exec
-- Scrubs PII from user_journeys rows (ADR-136): the member-supplied label,
-- destination, per-journey stage history, and visibility flag are erased
-- and every row is soft-deleted so nothing renders during the retention
-- window. Rows hard-delete with the user (user_id ON DELETE CASCADE) in
-- the later phase. Best-effort: a failure logs a warning but does not
-- abort the erasure.
UPDATE user_journeys
SET label = NULL,
    destination_space_id = NULL,
    history = '[]'::jsonb,
    is_public = false,
    deleted_at = now(),
    updated_at = now()
WHERE user_id = @user_id
  AND deleted_at IS NULL;

-- name: AnonymizeAffiliateLinkEvents :exec
-- Scrubs PII (ip_hash, user_agent_hash) from affiliate_link_events owned by
-- the deleted user's affiliate links during the GDPR retention window
-- (Section 56, ADR-014). The events themselves are retained for commission
-- audit; only the tracking hashes are cleared. Best-effort: a failure logs a
-- warning but does not abort the erasure.
UPDATE affiliate_link_events
SET ip_hash = NULL, user_agent_hash = NULL
WHERE link_id IN (
 SELECT ual.id FROM user_affiliate_links ual
 WHERE ual.user_id = @user_id
);


-- name: DeleteSlugHistoryForUser :exec
-- §19 redirect cleanup: slug_history rows are redirects, not content, but
-- their old/new slugs can preserve a personal identifier after the visible
-- entity has been anonymized or reassigned. Remove user-owned redirect
-- history before AnonymizeUser, mirroring username_redirects cleanup.
DELETE FROM slug_history sh
WHERE (sh.entity_type = 'content' AND EXISTS (
	SELECT 1 FROM contents c WHERE c.id = sh.entity_id AND c.author_id = @user_id
)) OR (sh.entity_type = 'blog_series' AND EXISTS (
	SELECT 1 FROM blog_series bs WHERE bs.id = sh.entity_id AND bs.author_user_id = @user_id
)) OR (sh.entity_type = 'space' AND EXISTS (
	SELECT 1 FROM spaces sp WHERE sp.id = sh.entity_id AND sp.creator_user_id = @user_id
)) OR (sh.entity_type = 'video_source' AND EXISTS (
	SELECT 1 FROM video_sources vs WHERE vs.id = sh.entity_id AND vs.author_user_id = @user_id
)) OR (sh.entity_type = 'wiki_page' AND EXISTS (
	SELECT 1 FROM wiki_pages wp WHERE wp.id = sh.entity_id AND wp.created_by = @user_id
)) OR (sh.entity_type = 'doc_page' AND EXISTS (
	SELECT 1 FROM doc_pages dp WHERE dp.id = sh.entity_id AND dp.created_by = @user_id
)) OR (sh.entity_type = 'organization' AND EXISTS (
	SELECT 1 FROM organizations o WHERE o.id = sh.entity_id AND o.owner_user_id = @user_id
)) OR (sh.entity_type = 'academy_track' AND EXISTS (
	SELECT 1 FROM academy_tracks at WHERE at.id = sh.entity_id AND at.instructor_id = @user_id
)) OR (sh.entity_type = 'academy_module' AND EXISTS (
	SELECT 1 FROM academy_modules am
	JOIN academy_tracks at ON at.id = am.track_id
	WHERE am.id = sh.entity_id AND at.instructor_id = @user_id
)) OR (sh.entity_type = 'academy_lesson' AND EXISTS (
	SELECT 1 FROM academy_lessons al
	JOIN academy_modules am ON am.id = al.module_id
	JOIN academy_tracks at ON at.id = am.track_id
	WHERE al.id = sh.entity_id AND at.instructor_id = @user_id
));

-- name: AnonymizeAffiliateProviderClicks :exec
-- Scrubs the erased user's product-provider click attribution and pseudonymous
-- tracking hashes during the GDPR retention window. Rows survive for aggregate
-- product/provider analytics; author linkage, ip hash, and user-agent hash do not.
UPDATE affiliate_provider_clicks
SET author_user_id = NULL, ip_hash = NULL, user_agent_hash = NULL
WHERE author_user_id = @user_id;

-- name: AnonymizeCouponEvents :exec
-- Scrubs user_id PII from coupon_events recorded by the deleted user during
-- the GDPR retention window (Section 55, ADR-014). The events themselves are
-- retained for aggregate click/copy analytics; only the user association is
-- cleared. Best-effort: a failure logs a warning but does not abort the erasure.
UPDATE coupon_events
SET user_id = NULL
WHERE user_id = @user_id;

-- name: AnonymizeMentorshipShadowListings :exec
-- 000824: a mentor's shadow listing is a contents row (title =
-- '<name> — Mentorship', body = mentor_bio, slug = 'mentor-<username>')
-- backed by a listing_kind='mentorship' service_listing_meta row.
-- AnonymizeUserProfile severs user_profiles.mentor_listing_content_id but
-- leaves the shadow row itself live — published, discoverable, and
-- bookable with the mentor's name/bio intact — and ReassignContentAuthor
-- would later carry that PII to the placeholder user. This retires the
-- row (soft-delete per Rule 11 + status='archived' so it drops out of
-- discovery and booking probes) and blanks every PII-bearing column.
-- Already-tombstoned shadows are scrubbed too: SoftDeleteMentorshipShadow
-- (the opt-out path) only sets deleted_at and leaves title/body/slug
-- intact, so an opt-out-then-erased mentor would otherwise keep a
-- permanent PII tombstone. COALESCE preserves an existing deleted_at so
-- the scrub does not rewrite opt-out history.
-- slug is re-keyed to a deterministic per-row value so a restored or
-- re-created shadow can mint 'mentor-*' slugs without colliding on
-- idx_contents_slug; content_hash gets a per-row sha256 sentinel for the
-- same reason (idx_contents_content_hash is a partial unique over live
-- rows — an empty hash would collide across scrubbed rows if one were
-- ever un-deleted).
-- Must run in the anonymize phase, before the hard-delete reassignment;
-- hardDeleteUser also calls it inside its tx for the admin hard-delete
-- path that bypasses the anonymize pipeline.
UPDATE contents c
SET deleted_at = COALESCE(c.deleted_at, now()),
    status = 'archived',
    title = '',
    body = '',
    body_html = '',
    slug = 'mentor-deleted-' || c.id::text,
    content_hash = encode(sha256(convert_to('mentor-deleted:' || c.id::text, 'UTF8')), 'hex'),
    updated_at = now()
WHERE c.author_id = @user_id
  AND c.content_type = 'service_listing'
  AND EXISTS (
      SELECT 1 FROM service_listing_meta m
      WHERE m.content_id = c.id AND m.listing_kind = 'mentorship'
  );

-- name: ListMentorshipShadowMediaFields :many
-- Companion to AnonymizeMentorshipShadowListings: returns the id and
-- surviving media-bearing columns of every shadow row the anonymize
-- scrubs, so the caller can re-derive content_media_fields in the same
-- pass (body refs are wiped; field_values and og_image_url survive).
-- Same WHERE scope: already-tombstoned rows included.
SELECT c.id, c.field_values, c.og_image_url
FROM contents c
WHERE c.author_id = @user_id
  AND c.content_type = 'service_listing'
  AND EXISTS (
      SELECT 1 FROM service_listing_meta m
      WHERE m.content_id = c.id AND m.listing_kind = 'mentorship'
  );

-- name: DeleteUserTokens :exec
UPDATE refresh_tokens
SET revoked_at = now(), updated_at = now()
WHERE user_id = @user_id AND revoked_at IS NULL;

-- =====================
-- Auth PII Scrub (AUDIT-AUTH-008)
-- These auth-related tables contain sensitive PII (encrypted TOTP secrets,
-- OAuth provider user IDs, email addresses, password hashes, reset tokens)
-- that must be scrubbed during the GDPR anonymization phase — not just at
-- hard delete. Without this, an admin querying these tables during the
-- retention window can see the deleted user's OAuth identities, TOTP
-- secrets, and email addresses. Ref: sections/02-authentication-sessions.md,
-- ADR-014.
-- =====================

-- name: DeleteUserTOTPCredentials :exec
-- totp_credentials.secret_encrypted and backup_codes are PII. Delete the
-- rows during anonymization so 2FA secrets are not recoverable during the
-- retention window. The table has ON DELETE CASCADE from users(id), so this
-- is redundant at hard-delete but necessary for the anonymization phase.
DELETE FROM totp_credentials WHERE user_id = @user_id;

-- name: DeleteUserOAuthAccounts :exec
-- oauth_accounts.provider_user_id is PII (the user's identity at the OAuth
-- provider). Delete the rows during anonymization so the user's social
-- identities are not recoverable during the retention window.
DELETE FROM oauth_accounts WHERE user_id = @user_id;

-- name: DeleteUserPasswordResetTokens :exec
-- password_reset_tokens.token_hash is a security credential. Delete the
-- rows during anonymization so no reset tokens remain usable.
DELETE FROM password_reset_tokens WHERE user_id = @user_id;

-- name: DeleteUserEmailVerifications :exec
-- email_verifications.email and token_hash are PII and security credentials.
-- Delete the rows during anonymization so the user's email and verification
-- tokens are not recoverable during the retention window.
DELETE FROM email_verifications WHERE user_id = @user_id;

-- name: DeleteUserPasswordHistory :exec
-- password_history.password_hash is PII (bcrypt hashes of previous
-- passwords). Delete the rows during anonymization so old password hashes
-- are not recoverable during the retention window.
DELETE FROM password_history WHERE user_id = @user_id;

-- name: HardDeleteUser :exec
-- Physically deletes the anonymized user row. ON DELETE CASCADE handles most
-- child tables; callers must SET NULL or reassign non-CASCADE FK references
-- before calling this.
DELETE FROM users
WHERE id = @user_id AND status = 'deleted';

-- name: ReassignContentAuthor :exec
-- Reassigns content authorship before user deletion to preserve thread continuity.
UPDATE contents SET author_id = @target_user_id
WHERE author_id = @user_id;

-- name: ReassignBlogSeriesAuthor :exec
-- C7: reassign blog_series authorship before user deletion to preserve
-- curated multi-part series (ADR-014 soft-delete-and-anonymize). Without
-- this, ON DELETE CASCADE on blog_series.author_user_id destroys all
-- user-authored series and cascades to blog_series_posts.
UPDATE blog_series SET author_user_id = @target_user_id
WHERE author_user_id = @user_id;

-- name: ReassignContentReviewReviewer :exec
-- C7: reassign content_reviews reviewer before user deletion to preserve
-- editorial audit history (ADR-014). Without this, ON DELETE CASCADE on
-- content_reviews.reviewer_user_id destroys all review records.
UPDATE content_reviews SET reviewer_user_id = @target_user_id
WHERE reviewer_user_id = @user_id;

-- name: ReassignMediaUploader :exec
-- BUG-009: reassign media uploader before user deletion so the user's
-- uploaded media survives the hard delete (Rule 11 — soft-delete only for
-- user content; only account:deletion_cleanup may hard-delete). Without
-- this, ON DELETE CASCADE on media.uploader_user_id physically deletes the
-- user's media rows, breaking featured/header images on posts whose
-- authorship was reassigned to the placeholder. The placeholder UUID is
-- resolved by hardDeleteUser (gdpr.deleted_user_placeholder_uuid setting).
-- Ref: japaconnect-engineering/sections/34-media-system.md, ADR-014.
UPDATE media SET uploader_user_id = @target_user_id
WHERE uploader_user_id = @user_id;

-- name: NullifyPaymentUserRefs :exec
-- Nulls payment-related user references for financial audit trail preservation.
UPDATE payments SET user_id = NULL
WHERE user_id = @user_id;

-- name: ListBillableSubscriptionsForErasure :many
-- GDPR erasure pre-step: live subscriptions whose provider sub must be
-- canceled BEFORE the user row disappears — an erased member must never
-- keep being billed. provider_sub_id is the provider cancel handle.
SELECT id, provider, provider_sub_id FROM subscriptions
WHERE user_id = @user_id
  AND status IN ('active', 'trialing', 'past_due')
  AND provider_sub_id IS NOT NULL;

-- name: EndSubscriptionsForErasure :exec
-- Runs inside the erasure tx after provider-side cancel: ends live rows
-- so late-arriving provider webhooks short-circuit on the ended-status
-- guards instead of resurrecting or billing a nulled user.
UPDATE subscriptions
SET status = 'canceled',
    cancel_at_period_end = false,
    cancelled_at = now(),
    updated_at = now()
WHERE user_id = @user_id
  AND status IN ('active', 'trialing', 'past_due');

-- name: NullifySubscriptionUserRefs :exec
-- Nulls subscription user references for GDPR erasure (BUG-020).
-- Preserves subscription history for financial audit while removing PII.
UPDATE subscriptions SET user_id = NULL
WHERE user_id = @user_id;

-- name: NullifyDiscountCodeCreatorRefs :exec
-- Nulls discount code created_by references for GDPR erasure (BUG-020).
UPDATE discount_codes SET created_by = NULL
WHERE created_by = @user_id;

-- name: NullifyDiscountCodeUseUserRefs :exec
-- Nulls discount code use user_id references for GDPR erasure (BUG-020).
-- The PRIMARY KEY (code_id, user_id) requires setting user_id to a sentinel
-- UUID rather than NULL. We use the all-zeros UUID as the sentinel.
UPDATE discount_code_uses SET user_id = '00000000-0000-0000-0000-000000000000'::uuid
WHERE user_id = @user_id;

-- name: NullifyTicketSubmitter :exec
-- Nulls ticket submitter reference.
UPDATE tickets SET submitter_user_id = NULL
WHERE submitter_user_id = @user_id;

-- name: ScrubAppealTicketDescriptions :exec
-- §22 appeal tickets quote the appellant's free-text reason verbatim in the
-- description (see createAppealTicket). Erasure anonymizes
-- moderation_appeals.reason, so the ticket copy must be scrubbed in the same
-- pass or the personal data survives anonymization. The subject line is
-- staff-facing metadata derived from the moderated entity, not appellant
-- free text, so it is kept.
UPDATE tickets SET description = '[erased]', updated_at = now()
WHERE id IN (SELECT ticket_id FROM moderation_appeals
             WHERE user_id = @user_id AND ticket_id IS NOT NULL);

-- =====================
-- Audit Logs
-- =====================

-- name: CreateAuditLog :one
INSERT INTO audit_logs (actor_user_id, impersonated_user_id, action_type, target_type, target_id, metadata, ip_address) VALUES (sqlc.narg(actor_user_id), sqlc.narg(impersonated_user_id), @action_type, sqlc.narg(target_type), sqlc.narg(target_id), @metadata, sqlc.narg(ip_address))
RETURNING id, actor_user_id, impersonated_user_id, action_type,
 target_type, target_id, metadata, ip_address, created_at;

-- name: ListAuditLogs :many
SELECT id, actor_user_id, impersonated_user_id, action_type,
 target_type, target_id, metadata, ip_address, created_at
FROM audit_logs
WHERE (@actor_user_id = '00000000-0000-0000-0000-000000000000'::uuid OR actor_user_id = @actor_user_id)
 AND (@action_type = '' OR action_type = @action_type)
 AND (sqlc.narg('target_type')::text IS NULL OR target_type = sqlc.narg('target_type')::text)
 AND (sqlc.narg('start_date')::timestamptz IS NULL OR created_at >= sqlc.narg('start_date')::timestamptz)
 AND (sqlc.narg('end_date')::timestamptz IS NULL OR created_at <= sqlc.narg('end_date')::timestamptz)
 AND (sqlc.narg('q')::text = '' OR action_type ILIKE '%' || sqlc.narg('q') || '%' OR target_type ILIKE '%' || sqlc.narg('q') || '%' OR target_id::text ILIKE '%' || sqlc.narg('q') || '%' OR actor_user_id::text ILIKE '%' || sqlc.narg('q') || '%')
ORDER BY created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: ListStalePendingDeletionRequests :many
SELECT id, user_id
FROM account_deletion_requests
WHERE status = 'pending'
 AND created_at < now() - interval '30 minutes'
ORDER BY created_at ASC
LIMIT 50;

-- name: ListStalePendingDataExportRequests :many
-- GAP-GDPR-B: re-enqueue stale pending data export requests whose original
-- enqueue may have been lost (e.g. RequestDataExport's enqueuer.Enqueue
-- failed and only logged). Mirrors ListStalePendingDeletionRequests.
-- Platform-scoped at the call site; the sweep iterates all platforms.
SELECT id, user_id
FROM data_export_requests
WHERE status = 'pending'
 AND created_at < now() - interval '30 minutes'
ORDER BY created_at ASC
LIMIT 50;

-- name: ListRetentionWaitElapsed :many
-- BUG-GDPR-002 fix: COALESCE default must be '0' (immediate), not '30'.
-- ADR-057 and system-settings-catalog specify gdpr.retention_days
-- defaults to 0 (no waiting period). The previous '30' fallback caused
-- platforms without the explicit setting to wait 30 days instead of 0.
SELECT r.id
FROM account_deletion_requests r
LEFT JOIN system_settings s ON s.key = 'gdpr.retention_days'
WHERE r.status = 'retention_wait'
 AND r.created_at + ((COALESCE(s.value->>0, '0'))::int || ' days')::interval <= now()
ORDER BY r.created_at ASC
LIMIT 100;

-- name: ListExpiredDataExports :many
-- BUG-GDPR-005: find completed data export requests whose ExpiresAt has
-- passed so the sweep can delete the file from storage and null out the
-- download URL. Section 19 requires time-limited download links.
SELECT id
FROM data_export_requests
WHERE status = 'completed'
 AND expires_at IS NOT NULL
 AND expires_at < now()
 AND download_url IS NOT NULL
ORDER BY expires_at ASC
LIMIT 100;

-- name: ExpireDataExport :exec
-- BUG-GDPR-005: null out the download URL and set status to 'expired' so
-- the download handler returns 404 and the file is not re-cleaned.
UPDATE data_export_requests
SET download_url = NULL,
 status = 'expired'
WHERE id = $1;

-- name: PruneAuditLogs :exec
-- Global retention via system_settings 'audit.log_retention_days'
-- (default 365 days).
DELETE FROM audit_logs a
USING (
 SELECT (COALESCE((SELECT s.value->>0
 FROM system_settings s
 WHERE s.key = 'audit.log_retention_days'),
 '365')::int || ' days')::interval AS retention
) cfg
WHERE a.created_at < now() - cfg.retention;

-- =====================
-- Hard-Delete Erasure — Non-CASCADE FK Cleanup (AUDIT-FRESH-GDPR-001)
-- These tables reference users(id) without ON DELETE CASCADE/SET NULL, so the
-- final HardDeleteUser would block on a residual FK. Each query is run inside
-- the hardDeleteUser transaction before the physical DELETE.
-- =====================

-- name: DeleteContentRevisionsByEditor :exec
-- content_revisions.edited_by has no CASCADE; drop the user's edit history so the FK clears.
DELETE FROM content_revisions WHERE edited_by = @user_id;

-- name: DeleteSpacePinnedPostsByUser :exec
-- space_pinned_posts.pinned_by has no CASCADE; remove pins made by the user.
DELETE FROM space_pinned_posts WHERE pinned_by = @user_id;

-- name: DeleteSpaceInvitesByUser :exec
-- space_invites.inviter_id and .invitee_id both reference users(id) with
-- NO ON DELETE action — without this the final HardDeleteUser blocks on
-- the residual FK, and pending invite rows would keep the erased user's
-- id through the retention window. Ref: Section 05 (space_invites),
-- GDPR erasure coverage.
DELETE FROM space_invites WHERE inviter_id = @user_id OR invitee_id = @user_id;

-- name: NullifyForumTagModerator :exec
-- forum_tags.moderator_user_id is nullable; clear it so the tag survives without the user.
UPDATE forum_tags SET moderator_user_id = NULL
WHERE moderator_user_id = @user_id;

-- name: DeleteTagModeratorsByUser :exec
-- tag_moderators.user_id has ON DELETE CASCADE but we delete explicitly to document
-- the erasure path and ensure the user's moderation history is cleared before the
-- final HardDeleteUser. Ref: Section 08/49, GDPR erasure coverage.
DELETE FROM tag_moderators WHERE user_id = @user_id;

-- name: DeleteTicketCommentsByUser :exec
-- ticket_comments.user_id has no CASCADE; delete the user's ticket comments.
DELETE FROM ticket_comments WHERE user_id = @user_id;

-- name: AnonymizeCommentsByAuthor :exec
-- GDPR-001: anonymize comments authored by the erased user. The
-- comments.author_user_id FK has ON DELETE SET NULL, so HardDeleteUser
-- will null it — but the comment body (TipTap JSON, potentially containing
-- PII and @mentions) must be cleared before the user is hard-deleted.
-- Sets body to a '[deleted]' JSON string and marks the comment as
-- soft-deleted so it is excluded from public queries. Ref: Section 15, ADR-014.
UPDATE comments
SET body = '"[deleted]"'::jsonb,
 deleted_at = now(),
 updated_at = now()
WHERE author_user_id = @user_id AND deleted_at IS NULL;

-- name: NullifyTicketEventsUser :exec
-- ticket_events.user_id is nullable and is an audit trail; nullify the actor, keep the event.
UPDATE ticket_events SET user_id = NULL WHERE user_id = @user_id;

-- name: DeleteUserPreferences :exec
-- user_preferences is user-owned config; remove it explicitly (CASCADE is redundant but explicit).
DELETE FROM user_preferences WHERE user_id = @user_id;

-- name: ReassignOrganizationOwner :exec
-- organizations.owner_user_id is NOT NULL; reassign to the deleted-user placeholder to preserve the org for remaining members.
UPDATE organizations SET owner_user_id = @target_user_id
WHERE owner_user_id = @user_id;

-- name: NullifyOrganizationInvitationInviter :exec
-- organization_invitations.invited_by is nullable; clear inviter reference.
UPDATE organization_invitations SET invited_by = NULL WHERE invited_by = @user_id;

-- name: DeleteOwnershipClaimsByClaimant :exec
-- ownership_claims.claimant_user_id is NOT NULL; delete the user's submitted claims.
DELETE FROM ownership_claims WHERE claimant_user_id = @user_id;

-- name: NullifyOwnershipClaimReviewer :exec
-- ownership_claims.reviewed_by is nullable; clear reviewer reference when an admin is erased.
UPDATE ownership_claims SET reviewed_by = NULL WHERE reviewed_by = @user_id;

-- name: DeleteVerificationRequestsByRequester :exec
-- verification_requests.requester_user_id is NOT NULL; delete the user's submitted
-- requests so the pending/resolved review trail cannot re-identify them. The
-- evidence payload itself lives on form_submissions and is anonymized separately
-- (AnonymizeFormSubmissionsByUser).
DELETE FROM verification_requests WHERE requester_user_id = @user_id;

-- name: NullifyVerificationRequestReviewer :exec
-- verification_requests.reviewed_by is nullable; clear reviewer reference when an admin is erased.
UPDATE verification_requests SET reviewed_by = NULL WHERE reviewed_by = @user_id;

-- name: DeleteOrganizationMembersByUser :exec
-- organization_members.user_id is NOT NULL; remove the erased user's memberships to
-- prevent re-identification via the member roster. member_count on the org row is
-- decremented for each removed row.
DELETE FROM organization_members WHERE user_id = @user_id;

-- name: NullifyConsentRecordUser :exec
-- consent_records.user_id is nullable; preserve the compliance record, detach the user reference.
UPDATE consent_records SET user_id = NULL WHERE user_id = @user_id;

-- name: ReassignDataExportRequestUser :exec
-- data_export_requests.user_id is NOT NULL; reassign to placeholder to preserve the export audit trail.
UPDATE data_export_requests SET user_id = @target_user_id
WHERE user_id = @user_id;

-- name: ReassignAccountDeletionRequestUser :exec
-- account_deletion_requests.user_id is NOT NULL; reassign to placeholder so the in-flight request row survives the delete.
UPDATE account_deletion_requests SET user_id = @target_user_id
WHERE user_id = @user_id;

-- name: GetUserIsBot :one
-- Returns the is_bot flag for a user. Used by RequestAccountDeletion to
-- reject erasure of AI persona backing accounts (ADR-068 compliance:
-- "Persona backing accounts are system accounts, not data subjects, so
-- user-erasure/export flows do not apply to them").
SELECT is_bot FROM users WHERE id = @user_id;

-- name: ReassignAIPersonaCreatedBy :exec
-- ai_personas.created_by is NOT NULL and references users(id). When an admin
-- who created personas is GDPR-erased, reassign created_by to the placeholder
-- so the persona config rows survive (BUG-016, ADR-068 compliance).
UPDATE ai_personas SET created_by = @target_user_id
WHERE created_by = @user_id;

-- name: AnonymizeAuditLogActor :exec
-- audit_logs must be preserved for compliance; repoint actor/impersonated refs to the placeholder "Deleted User" label.
UPDATE audit_logs
SET actor_user_id = @target_user_id,
 impersonated_user_id = CASE WHEN impersonated_user_id = @user_id THEN @target_user_id ELSE impersonated_user_id END
WHERE (actor_user_id = @user_id OR impersonated_user_id = @user_id);

-- =====================
-- GDPR Data Export — Additional User-Owned Tables (AUDIT-FRESH-GDPR-002)
-- Each query returns the user's rows as a JSON array so the service can attach
-- them to the export without per-table column mapping.
-- =====================

-- name: GdprExportUserProfiles :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM user_profiles WHERE user_id = @user_id) t;

-- name: GdprExportUserReactions :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM reactions WHERE user_id = @user_id) t;

-- name: GdprExportUserBookmarks :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM bookmarks WHERE user_id = @user_id) t;

-- name: GdprExportUserBookmarkFolders :one
-- Exports bookmark_folders for GDPR data export (BL-005).
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM bookmark_folders WHERE user_id = @user_id) t;

-- name: GdprExportUserContentShares :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM content_shares WHERE user_id = @user_id) t;

-- name: GdprExportUserContentViews :one
-- Exports user_content_views rows for GDPR data export (Section 14).
-- user_content_views contains user_id PII and must be included in the
-- right-to-access response and anonymized on erasure.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT content_id, session_id, country_code, viewed_at
 FROM user_content_views WHERE user_id = @user_id) t;

-- name: GdprDeleteUserContentViews :exec
-- Deletes user_content_views rows for the user being erased (Section 14,
-- ADR-014). The table has no the id column — deletion is by user_id
-- only, which is safe because user_ids are globally unique.
DELETE FROM user_content_views WHERE user_id = @user_id;

-- name: GdprDeleteAdEventsByUser :exec
-- Deletes ad_events (impression/click tracking) for the user being erased.
-- ad_events.user_id has ON DELETE CASCADE, but we delete explicitly to
-- document the erasure path and remove the user's ad-interaction PII
-- before the final HardDeleteUser. Ref: Section 25/61, GDPR erasure.
DELETE FROM ad_events WHERE user_id = @user_id;

-- name: GdprDeleteReactionsByUser :exec
-- Deletes reaction rows authored by the user. reactions.user_id has
-- ON DELETE CASCADE, but we delete explicitly so the erasure path is
-- self-documenting and survives future schema changes. Ref: BUG-011.
DELETE FROM reactions WHERE user_id = @user_id;

-- name: GdprDeleteCommentVotesByUser :exec
-- E-009: deletes comment_votes rows authored by the user — same
-- self-documenting erasure rationale as reactions/forum_votes (BUG-011).
DELETE FROM comment_votes WHERE user_id = @user_id;

-- name: GdprDeleteCommentViewsByUser :exec
-- Comment view history (§49) is a user-keyed behavioral record — same
-- self-documenting erasure rationale as comment_votes.
DELETE FROM comment_views WHERE user_id = @user_id;

-- name: GdprDeleteDocPageVotesByUser :exec
-- E-009: deletes doc_page_votes rows (§44 helpful votes).
DELETE FROM doc_page_votes WHERE user_id = @user_id;

-- name: GdprDeleteWikiPageFeedbackByUser :exec
-- E-009: deletes wiki_page_feedback rows (§80 helpful votes).
DELETE FROM wiki_page_feedback WHERE user_id = @user_id;

-- name: GdprDeleteContentSharesByUser :exec
-- Deletes content_shares rows authored by the user. content_shares.user_id
-- has ON DELETE CASCADE, but we delete explicitly so the erasure path is
-- self-documenting and survives future schema changes. Ref: BUG-011.
DELETE FROM content_shares WHERE user_id = @user_id;

-- name: GdprDeleteBookmarksByUser :exec
-- Deletes bookmark rows for the user. bookmarks.user_id has ON DELETE
-- CASCADE, but we delete explicitly so the erasure path is self-documenting
-- and survives future schema changes. Ref: BUG-011.
DELETE FROM bookmarks WHERE user_id = @user_id;

-- name: GdprDeleteBookmarkFoldersByUser :exec
-- Deletes custom bookmark folders for the user. bookmark_folders.user_id
-- has ON DELETE CASCADE, but we delete explicitly so the erasure path is
-- self-documenting and survives future schema changes. Ref: BUG-011.
DELETE FROM bookmark_folders WHERE user_id = @user_id;

-- name: GdprDeleteForumBookmarksByUser :exec
-- Deletes legacy forum bookmark rows for the user. forum_bookmarks.user_id has
-- ON DELETE CASCADE, but we delete explicitly so the erasure path is
-- self-documenting and survives future schema changes. Ref: BUG-011.
DELETE FROM forum_bookmarks WHERE user_id = @user_id;

-- name: GdprDeleteUnifiedForumBookmarksByUser :exec
-- Deletes consolidated forum bookmark rows from the unified bookmarks table.
-- Ref: §08 (forum bookmarks consolidated into bookmarks).
DELETE FROM bookmarks
WHERE user_id = @user_id AND entity_type IN ('forum_thread', 'forum_reply');

-- name: GdprNullifyAdCampaignCreator :exec
-- Nullifies ad_campaigns.created_by for campaigns created by the erased
-- user. The FK has no CASCADE/SET NULL, so without this step the final
-- HardDeleteUser would block on the residual foreign key. The campaign
-- row is preserved (it may belong to an organization). Ref: Section 25/61.
UPDATE ad_campaigns SET created_by = NULL WHERE created_by = @user_id;

-- name: GdprNullifyStudioJobCreator :exec
-- Nullifies studio_jobs.created_by for jobs created by the erased user. The
-- FK has no CASCADE/SET NULL, so without this step the final HardDeleteUser
-- would block on the residual foreign key. The job row is preserved (it may
-- have generated content in the review queue). Ref: Section 75, GDPR erasure.
UPDATE studio_jobs SET created_by = NULL WHERE created_by = @user_id;

-- name: GdprNullifyStudioBatchCreator :exec
-- Nullifies studio_batches.created_by for batches created by the erased user.
-- Same rationale as GdprNullifyStudioJobCreator. Ref: Section 75, GDPR erasure.
UPDATE studio_batches SET created_by = NULL WHERE created_by = @user_id;

-- name: GdprExportUserFollows :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM follows WHERE follower_id = @user_id) t;

-- name: GdprExportUserForumThreads :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM forum_threads WHERE author_user_id = @user_id) t;

-- name: GdprExportUserForumReplies :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM forum_replies WHERE author_user_id = @user_id) t;

-- name: GdprExportUserForumVotes :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM forum_votes WHERE user_id = @user_id) t;

-- name: GdprExportUserCommentVotes :one
-- E-009: comment_votes belong in the right-to-access export alongside
-- reactions/forum_votes.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM comment_votes WHERE user_id = @user_id) t;

-- name: GdprExportUserCommentViews :one
-- comment_views belong in the right-to-access export alongside comment_votes.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM comment_views WHERE user_id = @user_id) t;

-- name: GdprExportUserDocPageVotes :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM doc_page_votes WHERE user_id = @user_id) t;

-- name: GdprExportUserWikiPageFeedback :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM wiki_page_feedback WHERE user_id = @user_id) t;

-- name: GdprExportUserForumBookmarks :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT user_id, entity_type, entity_id, folder, folder_id, created_at
 FROM bookmarks
 WHERE user_id = @user_id
 AND entity_type IN ('forum_thread', 'forum_reply')
) t;

-- name: GdprExportUserForumPollVotes :one
-- BUG-022: forum_poll_votes has no the id column.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM forum_poll_votes WHERE user_id = @user_id) t;

-- name: GdprExportUserReplyViews :one
-- BUG-022: reply_views has no the id column.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM reply_views WHERE user_id = @user_id) t;

-- name: GdprExportUserForumThreadTags :one
-- BUG-022: junction rows for threads authored by the user.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT ftt.* FROM forum_thread_tags ftt JOIN forum_threads ft ON ft.id = ftt.thread_id WHERE ft.author_user_id = @user_id) t;

-- name: DeleteForumThreadTagsByAuthor :exec
-- BUG-022: delete junction rows for threads authored by the user during
-- GDPR erasure, so the final hard-delete doesn't leave orphaned rows.
DELETE FROM forum_thread_tags
WHERE thread_id IN (SELECT id FROM forum_threads WHERE author_user_id = @user_id);

-- name: GdprExportUserContentTags :one
-- Universal tag attachments on content authored by the user (Section 08/14 —
-- forum threads, blog posts, and every other content_type share content_tags).
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT ct.* FROM content_tags ct JOIN contents c ON c.id = ct.content_id WHERE c.author_id = @user_id) t;

-- name: DeleteContentTagsByAuthor :exec
-- Remove universal tag junction rows on the user's content during GDPR
-- erasure, matching the forum_thread_tags treatment above. The content_id FK
-- has ON DELETE CASCADE but contents may be retained soft-deleted.
DELETE FROM content_tags
WHERE content_id IN (SELECT id FROM contents WHERE author_id = @user_id);

-- name: GdprExportUserMedia :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM media WHERE uploader_user_id = @user_id) t;

-- name: GdprExportUserReviews :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM reviews WHERE reviewer_user_id = @user_id) t;

-- name: GdprExportUserSpaceMembers :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM space_members WHERE user_id = @user_id) t;

-- name: GdprExportUserSpaceModerators :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM space_moderators WHERE user_id = @user_id) t;

-- name: GdprExportUserTagModerators :one
-- Tag moderation history (Section 08/49). tag_moderators.user_id has ON DELETE CASCADE
-- so the final HardDeleteUser will remove these rows; this export captures them first.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM tag_moderators WHERE user_id = @user_id) t;

-- name: GdprExportUserConsentRecords :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM consent_records WHERE user_id = @user_id) t;

-- name: GdprExportUserWalletLedger :one
-- Post-split ledger export unions both tables (points in wallet_ledger,
-- credits in credits_ledger); mirrored historical credits rows are
-- deduplicated by id.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT w.id, w.user_id, w.ledger_type, w.operation, w.amount, w.resulting_balance, w.source, w.actor_user_id, w.reference, w.idempotency_key, w.reason, w.created_at
 FROM wallet_ledger w
 WHERE w.user_id = @user_id
   AND (w.ledger_type = 'points'
        OR NOT EXISTS (SELECT 1 FROM credits_ledger m WHERE m.id = w.id))
 UNION ALL
 SELECT c.id, c.user_id, 'credits'::text, c.operation, c.amount, c.resulting_balance, c.source, c.actor_user_id, c.reference, c.idempotency_key, c.reason, c.created_at
 FROM credits_ledger c
 WHERE c.user_id = @user_id
) t;

-- name: GdprExportUserActivityEvents :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM activity_events WHERE user_id = @user_id) t;

-- name: GdprExportUserLessonProgress :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM academy_lesson_progress WHERE user_id = @user_id) t;

-- name: GdprExportUserEnrollments :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM academy_enrollments WHERE user_id = @user_id) t;

-- name: GdprExportUserQuizAttempts :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM academy_quiz_attempts WHERE user_id = @user_id) t;

-- name: GdprExportUserAcademyCertificates :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM academy_certificates WHERE user_id = @user_id) t;

-- name: GdprExportUserMentorshipConnections :one
-- 000824: mentorship_connections is dropped — connection state now lives in
-- service_bookings rows anchored to the mentor's listing_kind='mentorship'
-- shadow listing (provider_user_id = mentor, booker_user_id = mentee). The
-- export keeps the legacy field name + column vocabulary: booking status
-- maps back (confirmed→active, fulfilled→completed), goals reads
-- meta->>'goals' with the note column as fallback (migrated rows only carry
-- note), and responded_at comes from meta (DeclineServiceBooking / the
-- 000824 backfill) falling back to confirmed_at.
SELECT coalesce(json_agg(t ORDER BY t.created_at DESC), '[]'::json) AS data
FROM (
    SELECT sb.id,
           sb.provider_user_id AS mentor_id,
           sb.booker_user_id AS mentee_id,
           CASE sb.status
               WHEN 'confirmed' THEN 'active'
               WHEN 'fulfilled' THEN 'completed'
               ELSE sb.status
           END AS status,
           COALESCE(sb.meta->>'goals', sb.note) AS goals,
           sb.destination_space_id,
           COALESCE((sb.meta->>'responded_at')::timestamptz,
                    sb.confirmed_at) AS responded_at,
           sb.fulfilled_at AS completed_at,
           sb.cancelled_at,
           sb.cancel_reason,
           sb.created_at,
           sb.updated_at
    FROM service_bookings sb
    JOIN service_listing_meta sm ON sm.id = sb.listing_meta_id
    WHERE sm.listing_kind = 'mentorship'
      AND (sb.booker_user_id = @user_id OR sb.provider_user_id = @user_id)
) t;

-- name: GdprExportUserMentorProfiles :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM mentorship_profiles WHERE user_id = @user_id) t;

-- name: GdprExportUserMentorSessions :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM mentor_sessions WHERE mentee_id = @user_id) t;

-- name: GdprExportUserMentorReviews :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM mentor_reviews WHERE reviewer_id = @user_id) t;

-- name: GdprExportUserOrganizations :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM organizations WHERE owner_user_id = @user_id) t;

-- name: GdprExportUserApiKeys :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM api_keys WHERE user_id = @user_id) t;

-- name: GdprExportUserPreferences :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM user_preferences WHERE user_id = @user_id) t;

-- name: GdprExportUserMutes :one
-- BUG-008: export both muter and muted directions for GDPR portability.
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM user_mutes WHERE (user_id = @user_id OR muted_user_id = @user_id)) t;

-- name: GdprExportUserSpaceMutes :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM space_mutes WHERE user_id = @user_id) t;

-- name: GdprExportUserTicketComments :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM ticket_comments WHERE user_id = @user_id) t;

-- =====================================================================
-- Comparison GDPR export (BUG-004)
-- comparison_items/dimensions/values are linked to content authored by the
-- user. The parent content rows are exported by GdprExportUserContent; these
-- queries export the linked comparison data so the user receives the full
-- data set they authored, per GDPR right to data portability.
-- =====================================================================

-- name: GdprExportUserComparisonItems :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT ci.id, ci.content_id, ci.title, ci.description, ci.position, ci.created_at
 FROM comparison_items ci
 JOIN contents c ON c.id = ci.content_id
 WHERE c.author_id = @user_id
 ORDER BY ci.created_at DESC
) t;

-- name: GdprExportUserComparisonDimensions :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT cd.id, cd.content_id, cd.label, cd.dimension_type, cd.position, cd.created_at
 FROM comparison_dimensions cd
 JOIN contents c ON c.id = cd.content_id
 WHERE c.author_id = @user_id
 ORDER BY cd.created_at DESC
) t;

-- name: GdprExportUserComparisonValues :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT cv.dimension_id, cv.item_id, cv.value, cv.value_rating, cv.value_boolean, cv.created_at
 FROM comparison_values cv
 JOIN comparison_items ci ON ci.id = cv.item_id
 JOIN contents c ON c.id = ci.content_id
 WHERE c.author_id = @user_id
 ORDER BY cv.created_at DESC
) t;

-- =====================================================================
-- Japa Academy GDPR cascade (ADR-063 / audit C2)
-- revenue_splits and academy_instructor_payouts are financial audit records:
-- anonymize the instructor reference (SET NULL), never delete the row.
-- academy_instructor_profiles.payout_method is sensitive jsonb — clear it before
-- the profile is cascade-deleted via users(id) ON DELETE CASCADE.
-- =====================================================================

-- name: ClearInstructorPayoutMethod :execrows
-- Clears the sensitive payout_method jsonb on the user's instructor
-- profile(s) before the user row is physically deleted. The profile row
-- itself is removed by the users(id) ON DELETE CASCADE FK.
UPDATE academy_instructor_profiles
SET payout_method = NULL,
 updated_at = now()
WHERE user_id = @user_id;

-- name: AnonymizeRevenueSplitsForInstructor :execrows
-- Severs the instructor reference on all revenue_split rows owned by
-- this user's instructor profile(s). The split rows survive for
-- regulatory retention; only the instructor link is anonymized.
UPDATE revenue_splits rs
SET instructor_id = NULL
WHERE rs.instructor_id IN (
 SELECT ip.id FROM academy_instructor_profiles ip
 WHERE ip.user_id = @user_id
 );

-- name: AnonymizeInstructorPayoutsForInstructor :execrows
-- Severs the instructor reference on all instructor_payout rows owned by
-- this user's instructor profile(s). The payout rows survive for
-- regulatory retention; only the instructor link is anonymized.
UPDATE academy_instructor_payouts ipo
SET instructor_id = NULL
WHERE ipo.instructor_id IN (
 SELECT ip.id FROM academy_instructor_profiles ip
 WHERE ip.user_id = @user_id
 );

-- =====================================================================
-- Japa Academy GDPR data export (ADR-063 / audit C2)
-- =====================================================================

-- name: GdprExportInstructorProfiles :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT id, display_name, headline, bio, social_links,
 tier, status, kyc_status, application_note, created_at, updated_at
 FROM academy_instructor_profiles
 WHERE user_id = @user_id
) t;

-- name: GdprExportRevenueSplits :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT rs.id, rs.track_id, rs.enrollment_id, rs.payment_id,
 rs.payout_id, rs.source, rs.gross_kobo, rs.creator_pct,
 rs.platform_pct, rs.creator_kobo, rs.platform_kobo,
 rs.currency, rs.created_at
 FROM revenue_splits rs
 JOIN academy_instructor_profiles ip ON ip.id = rs.instructor_id
 WHERE ip.user_id = @user_id
) t;

-- name: GdprExportInstructorPayouts :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT ipo.id, ipo.period_start, ipo.period_end,
 ipo.gross_kobo, ipo.platform_commission_kobo, ipo.net_kobo,
 ipo.currency, ipo.status, ipo.payout_reference,
 ipo.processed_at, ipo.created_at
 FROM academy_instructor_payouts ipo
 JOIN academy_instructor_profiles ip ON ip.id = ipo.instructor_id
 WHERE ip.user_id = @user_id
) t;

-- name: AnonymizeComparisonItemsByAuthor :execrows
-- BUG-029: anonymize comparison_items.title/description for content authored by
-- the deleted user, so soft-deleted contents don't re-identify the user via
-- comparison item text. Runs before HardDeleteUser.
UPDATE comparison_items ci
SET title = '[anonymized]',
 description = NULL,
 image_id = NULL
FROM contents c
WHERE ci.content_id = c.id
 AND c.author_id = @user_id
 AND ci.deleted_at IS NULL;

-- name: AnonymizeComparisonDimensionsByAuthor :execrows
-- BUG-003: anonymize comparison_dimensions.label for content authored by the
-- deleted user. The label is user-authored free text and can re-identify a
-- deleted user via their comparison content. Runs before HardDeleteUser.
UPDATE comparison_dimensions cd
SET label = '[anonymized]'
FROM contents c
WHERE cd.content_id = c.id
 AND c.author_id = @user_id
 AND cd.deleted_at IS NULL;

-- name: AnonymizeComparisonValuesByAuthor :execrows
-- BUG-003: anonymize comparison_values.value for content authored by the
-- deleted user. The value column is user-authored free text and can
-- re-identify a deleted user via their comparison content. Runs before
-- HardDeleteUser.
UPDATE comparison_values cv
SET value = '[anonymized]',
 value_rating = NULL,
 value_boolean = NULL
FROM comparison_items ci
JOIN contents c ON c.id = ci.content_id
WHERE cv.item_id = ci.id
 AND c.author_id = @user_id;

-- name: GdprExportUserComparisonDataIngestionJobs :one
-- JCE Sub-spec 4: export ingestion jobs for user-authored comparison content.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT j.id, j.content_id, j.status, j.source_kind,
 j.refreshed_count, j.error, j.started_at, j.completed_at,
 j.created_at, j.updated_at
 FROM comparison_data_ingestion_jobs j
 JOIN contents c ON c.id = j.content_id
 WHERE c.author_id = @user_id
 ORDER BY j.created_at
) t;

-- name: GdprExportUserComparisonDataSources :one
-- JCE Sub-spec 4: export user-owned data sources. This is empty until the
-- platform allows non-admin users to create data sources and populate
-- created_by_user_id.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT ds.id, ds.entity_type, ds.entity_id, ds.dimension_slug,
 ds.source_name, ds.source_url, ds.source_kind, ds.trust_level,
 ds.freshness_score, ds.last_verified_at, ds.config,
 ds.created_at, ds.updated_at
 FROM comparison_data_sources ds
 WHERE ds.created_by_user_id = @user_id
 ORDER BY ds.created_at
) t;

-- name: DeleteComparisonDataIngestionJobsByUser :exec
-- JCE Sub-spec 4: delete ingestion jobs tied to user-authored content during
-- GDPR erasure. comparison_data_ingestion_jobs.content_id is FK to contents
-- with ON DELETE CASCADE; we delete explicitly so the erasure path is
-- documented and survives future schema changes.
DELETE FROM comparison_data_ingestion_jobs j
USING contents c
WHERE j.content_id = c.id
 AND c.author_id = @user_id;

-- name: DeleteComparisonDataSourcesByUser :exec
-- JCE Sub-spec 4: delete user-owned data sources when the column is populated
-- (future non-admin data-source creation). Admin-created sources leave
-- created_by_user_id NULL and are therefore not removed on a member erasure.
DELETE FROM comparison_data_sources
WHERE created_by_user_id = @user_id;

-- name: DeleteCustomFieldValuesByEntity :execrows
-- BUG-018: delete custom_field_values for the user's profile entity so PII
-- stored in custom fields (e.g. Japa Status, phone, address) does not survive
-- account deletion. The custom_field_values table is polymorphic on
-- (entity_type, entity_id); we delete rows where entity_type='user_profile'
-- and entity_id is the user's ID. Also covers entity_type='user' if used.
DELETE FROM custom_field_values
WHERE entity_type IN ('user_profile', 'user') AND entity_id = @user_id;

-- name: AnonymizeFormSubmissionsByUser :execrows
-- BUG-019: anonymize form_submissions authored by the deleted user. The
-- submission row is preserved for analytics/audit (form submission counts,
-- trigger audit trail), but the user_id reference is severed and the PII
-- fields (ip_address, field_values jsonb) are scrubbed.
UPDATE form_submissions
SET user_id = NULL,
 ip_address = NULL,
 field_values = '{}'::jsonb
WHERE user_id = @user_id;

-- name: GdprExportCustomFieldValues :one
-- BUG-020: export custom_field_values for the user's profile entity so the
-- GDPR data export includes PII stored in custom fields (Japa Status, phone,
-- address, etc.). The custom_field_values table is polymorphic on
-- (entity_type, entity_id); we export rows where entity_type is
-- 'user_profile' or 'user' and entity_id is the user's ID.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT cfv.field_id, cfv.entity_type, cfv.entity_id,
 cfv.value_text, cfv.value_number, cfv.value_bool,
 cfv.value_date, cfv.value_json, cfv.created_at, cfv.updated_at,
 cf.key AS field_key, cf.label AS field_label
 FROM custom_field_values cfv
 LEFT JOIN custom_fields cf ON cfv.field_id = cf.id
 WHERE cfv.entity_type IN ('user_profile', 'user') AND cfv.entity_id = @user_id
 ORDER BY cfv.created_at
) t;

-- name: GdprExportPushTokens :one
-- BUG-014: export push_tokens for the user so the GDPR data export includes
-- device push notification tokens (PII-adjacent device identifiers).
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT id, platform, token, device_name, created_at, last_used_at
 FROM push_tokens
 WHERE user_id = @user_id
 ORDER BY created_at
) t;

-- name: GdprExportUserDMConversations :one
-- BUG-022: export dm_conversations where the user is a participant so the
-- GDPR data export includes DM conversation metadata.
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT id, participant_1_id, participant_2_id,
 last_message_at, last_message_preview,
 p1_unread_count, p2_unread_count, created_at, updated_at
 FROM dm_conversations
 WHERE (participant_1_id = @user_id OR participant_2_id = @user_id)
 ORDER BY created_at
) t;

-- name: GdprExportUserDMMessages :one
-- BUG-022: export dm_messages authored by the user so the GDPR data export
-- includes DM message content (PII: message bodies).
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT dm.id, dm.conversation_id, dm.sender_id, dm.body, dm.created_at, dm.read_at, dm.edited_at, dm.deleted_at
 FROM dm_messages dm
 WHERE dm.sender_id = @user_id
 ORDER BY dm.created_at
) t;

-- name: GdprExportUserDMRequests :one
-- BUG-022: export dm_requests where the user is requester or recipient so
-- the GDPR data export includes DM request metadata and preview messages.
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT id, requester_id, recipient_id, conversation_id,
 preview_message, status, created_at, updated_at, resolved_at
 FROM dm_requests
 WHERE (requester_id = @user_id OR recipient_id = @user_id)
 ORDER BY created_at
) t;

-- name: GdprExportUserDMSettings :one
-- BUG-022: export user_dm_settings for the user so the GDPR data export
-- includes DM privacy preferences.
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT user_id, dm_privacy, updated_at
 FROM user_dm_settings
 WHERE user_id = @user_id
) t;

-- name: GdprExportUserBlocks :one
-- BUG-022: export user_blocks where the user is blocker or blocked so the
-- GDPR data export includes block relationships (PII-adjacent).
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT blocker_id, blocked_id, created_at
 FROM user_blocks
 WHERE blocker_id = @user_id OR blocked_id = @user_id
 ORDER BY created_at
) t;

-- name: AnonymizeDMMessagesBySender :exec
-- BUG-024: anonymize dm_messages authored by the user during GDPR erasure.
-- The message body is cleared and the sender_id is reassigned to the
-- placeholder so the row survives HardDeleteUser for the other participant.
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md, ADR-014
UPDATE dm_messages
SET body = '', sender_id = @target_user_id
WHERE sender_id = @user_id;

-- name: ReassignDMConversationParticipant1 :exec
-- BUG-024: reassign dm_conversations.participant_1_id to the placeholder
-- during GDPR erasure so the conversation survives for the other participant.
UPDATE dm_conversations
SET participant_1_id = @target_user_id
WHERE participant_1_id = @user_id;

-- name: ReassignDMConversationParticipant2 :exec
-- BUG-024: reassign dm_conversations.participant_2_id to the placeholder
-- during GDPR erasure so the conversation survives for the other participant.
UPDATE dm_conversations
SET participant_2_id = @target_user_id
WHERE participant_2_id = @user_id;

-- name: AnonymizeDMRequestsByUser :exec
-- BUG-024: anonymize dm_requests where the user is requester or recipient
-- during GDPR erasure. The preview_message is cleared and the user_id
-- fields are reassigned to the placeholder.
UPDATE dm_requests
SET preview_message = '',
 requester_id = CASE WHEN requester_id = @user_id THEN @target_user_id ELSE requester_id END,
 recipient_id = CASE WHEN recipient_id = @user_id THEN @target_user_id ELSE recipient_id END
WHERE (requester_id = @user_id OR recipient_id = @user_id);

-- name: DeleteUserDMSettingsByUser :exec
-- BUG-024: delete user_dm_settings for the user during GDPR erasure.
-- dm_privacy is user-owned config with no PII in the row itself.
DELETE FROM user_dm_settings WHERE user_id = @user_id;

-- name: DeleteUserBlocksByUser :exec
-- BUG-024: delete user_blocks where the user is blocker or blocked during
-- GDPR erasure. Block relationships are user-owned config.
DELETE FROM user_blocks
WHERE blocker_id = @user_id OR blocked_id = @user_id;

-- name: DeleteUserMutesByUser :exec
-- BE-2: delete user_mutes where the user is the muter or the muted party
-- during GDPR erasure. Mute relationships are user-owned config and must not
-- survive anonymization (the muted/muter UUID would reference an anonymized
-- user). Ref: Section 52, Section 15.
DELETE FROM user_mutes
WHERE user_id = @user_id OR muted_user_id = @user_id;

-- name: DeleteSpaceMutesByUser :exec
-- BE-2: delete space_mutes for the user during GDPR erasure. Space mutes are
-- user-owned feed-filter config. Ref: Section 52, Section 15.
DELETE FROM space_mutes
WHERE user_id = @user_id;

-- name: DeleteNotificationsByUser :exec
-- BUG-M006: delete notifications addressed to the erased user during GDPR
-- erasure (Section 19). Notification rows contain recipient_id and may
-- reference actor_user_id; the recipient's notifications are user-owned
-- data and must be removed. Actor references in other users' notifications
-- are anonymized separately if needed.
DELETE FROM notifications
WHERE recipient_id = @user_id;

-- name: DeleteNotificationPreferencesByUser :exec
-- BUG-011: delete notification_preferences for the erased user during GDPR
-- erasure (Section 35). Preferences are user-owned config with no audit
-- requirement; safe to hard-delete (not user content per Rule 11).
DELETE FROM notification_preferences WHERE user_id = @user_id;

-- name: DeleteNotificationBatchWindowsByUser :exec
-- BUG-012: delete notification_batch_windows for the erased user during GDPR
-- erasure (Section 35). Orphaned batch windows would dispatch notifications
-- to a deleted user; removing them prevents that.
DELETE FROM notification_batch_windows WHERE recipient_id = @user_id;

-- name: DeletePushSubscriptionsByUser :exec
-- BUG-010: delete push_subscriptions for the erased user during GDPR erasure
-- (Section 35). The endpoint URL and p256dh/auth keys are device-identifying
-- PII and must be removed.
DELETE FROM push_subscriptions WHERE user_id = @user_id;

-- name: GdprExportAttestationCommunityUpdates :one
-- §97: export attestation_community_updates authored by the user.
-- The table has no the id column; platform scoping is via the parent
-- pathway's the id.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT u.id, u.pathway_id, u.step_index, u.fee_estimate,
 u.turnaround_days, u.note, u.status, u.reviewed_by, u.created_at
 FROM attestation_community_updates u
 JOIN attestation_pathways p ON p.id = u.pathway_id
 WHERE u.user_id = @user_id AND u.deleted_at IS NULL
) t;

-- name: SoftDeleteAttestationCommunityUpdatesByUser :exec
-- §97: soft-delete attestation_community_updates authored by the user
-- during GDPR erasure. Sets deleted_at = now() to preserve audit trail
-- while removing the user's PII association.
UPDATE attestation_community_updates
SET deleted_at = now()
WHERE user_id = @user_id AND deleted_at IS NULL;

-- name: SoftDeleteCredentialCommunityNotesByUser :exec
-- §94: soft-delete credential_community_notes authored by the user
-- during GDPR erasure. Sets deleted_at = now() to preserve the note
-- text while removing the user's PII association.
UPDATE credential_community_notes
SET deleted_at = now()
WHERE user_id = @user_id AND deleted_at IS NULL;

-- name: GdprExportUserCalendarEntries :one
-- §86: export calendar_entries submitted by the user (BUG-025).
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT e.id, e.title, e.description, e.category,
 e.destination_space_id, e.origin_space_id,
 e.occurs_at, e.ends_at, e.timezone, e.is_recurring, e.recurrence_pattern,
 e.source_url, e.status, e.created_at
 FROM calendar_entries e
 WHERE e.submitted_by = @user_id AND e.deleted_at IS NULL
) t;

-- name: GdprExportUserCalendarSaves :one
-- §86: export calendar_saves for the user (BUG-025).
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT s.entry_id, s.saved_at
 FROM calendar_saves s
 WHERE s.user_id = @user_id
) t;

-- name: GdprExportUserCalendarSubscriptions :one
-- §86: export calendar_subscriptions for the user (BUG-025).
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT sub.destination_space_id, sub.category, sub.created_at
 FROM calendar_subscriptions sub
 WHERE sub.user_id = @user_id
) t;

-- name: GdprReassignCalendarEntriesSubmittedBy :exec
-- §86: reassign calendar_entries.submitted_by to placeholder during GDPR
-- erasure (BUG-025). The entries are community content, not user PII.
UPDATE calendar_entries
SET submitted_by = @target_user_id
WHERE submitted_by = @user_id;

-- name: GdprReassignCalendarEntriesReviewedBy :exec
-- §86: reassign calendar_entries.reviewed_by to placeholder during GDPR
-- erasure (BUG-025).
UPDATE calendar_entries
SET reviewed_by = @target_user_id
WHERE reviewed_by = @user_id;

-- name: GdprDeleteCalendarSavesByUser :exec
-- §86: delete calendar_saves for the user during GDPR erasure (BUG-025).
DELETE FROM calendar_saves
WHERE user_id = @user_id;

-- name: GdprDeleteCalendarSubscriptionsByUser :exec
-- §86: delete calendar_subscriptions for the user during GDPR erasure (BUG-025).
DELETE FROM calendar_subscriptions
WHERE user_id = @user_id;

-- name: GdprExportReferralCodes :one
-- BUG-013: export referral_codes owned by the user so the GDPR data export
-- includes the user's referral code and click count.
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md, §60
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT id, code, click_count, created_at
 FROM referral_codes
 WHERE user_id = @user_id
 ORDER BY created_at
) t;

-- name: GdprExportReferralsAsReferrer :one
-- BUG-013: export referrals where the user is the referrer so the GDPR data
-- export includes referral history (status, reward, dates). Referee PII is
-- NOT included — only the referral_code, status, and timestamps.
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md, §60
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT id, referral_code, status, reward_amount, flagged_reason,
 qualified_at, credited_at, created_at
 FROM referrals
 WHERE referrer_id = @user_id
 ORDER BY created_at
) t;

-- name: GdprExportReferralsAsReferee :one
-- BUG-013: export the referral row where the user is the referee (the user
-- was referred). Includes the referral_code and status only — referrer PII
-- is excluded per §60 "Referral history exposes status/count, not referee PII"
-- (symmetric: referee export excludes referrer PII).
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md, §60
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT id, referral_code, status, reward_amount, qualified_at, credited_at, created_at
 FROM referrals
 WHERE referee_id = @user_id
 ORDER BY created_at
) t;

-- name: GdprExportAIUsageLog :one
-- BUG-012: export the user's AI usage log entries for GDPR data export.
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md, §20
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT id, provider, model, task_type, prompt_tokens, completion_tokens, total_tokens, cost_usd, request_ref, created_at
 FROM ai_usage_log
 WHERE user_id = @user_id
 ORDER BY created_at DESC
) t;

-- name: GdprExportAIAgentSessions :one
-- BUG-012: export the user's AI agent sessions for GDPR data export.
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md, §103
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT id, prompt, geo_space_id, presearch_level, status, tool_call_count, result_summary, error_message, total_tokens, estimated_cost, started_at, completed_at, created_at
 FROM ai_agent_sessions
 WHERE user_id = @user_id
 ORDER BY created_at DESC
) t;

-- name: GdprExportAIAgentToolCalls :one
-- BUG-012: export AI agent tool calls for sessions owned by the user.
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md, §103
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT atc.id, atc.session_id, atc.tool_name, atc.arguments, atc.result, atc.status, atc.error_message, atc.latency_ms, atc.rbac_checked, atc.privacy_checked, atc.hitl_review_id, atc.created_at
 FROM ai_agent_tool_calls atc
 JOIN ai_agent_sessions s ON s.id = atc.session_id
 WHERE s.user_id = @user_id
 ORDER BY atc.created_at DESC
) t;

-- name: GdprExportAIHITLReviews :one
-- BUG-012: export HITL reviews where the user is the reviewer or the review
-- targets content authored by the user. This first cut uses reviewer_id.
-- Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md, §20
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT id, content_id, content_type, ai_output, human_feedback, status, reason, reviewed_at, created_at, source, target_table
 FROM ai_hitl_reviews
 WHERE reviewer_id = @user_id
 ORDER BY created_at DESC
) t;

-- name: GdprExportModerationAppeals :one
-- §22 appeals carry the appellant's free-text reason and resolution metadata;
-- portability export must include them even though erasure anonymizes the text.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (
 SELECT id, user_id, entity_type, entity_id, reason, subject_label, status,
        ticket_id, reviewed_by, resolution_note, created_at, updated_at, resolved_at
 FROM moderation_appeals
 WHERE user_id = @user_id
 ORDER BY created_at DESC
) t;

-- name: AnonymizeModerationAppeals :exec
UPDATE moderation_appeals
SET reason = '[erased]', resolution_note = NULL, updated_at = now()
WHERE user_id = $1;

-- §125 tips: retain the financial ledger rows but pseudonymize the sender
-- side — sender_user_id + external_sender_name cleared. The recipient side
-- keeps pointing at the (separately anonymized) users row, matching §19's
-- wallet/payment handling.
-- name: AnonymizeTipsForUser :exec
UPDATE tips SET sender_user_id = NULL, external_sender_name = NULL
WHERE sender_user_id = $1;

-- name: DeleteTipSettingsForUser :exec
DELETE FROM tip_settings WHERE owner_type = 'user' AND owner_id = $1;

-- name: GdprExportTipsSent :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM tips WHERE sender_user_id = @user_id ORDER BY created_at DESC) t;

-- name: GdprExportTipsReceived :one
-- Mirrors ListTipsReceived: wallet snapshot + NULL-guarded legacy org-owner
-- fallback so the export covers everything the received ledger shows.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM tips WHERE recipient_user_id = @user_id
         OR recipient_wallet_user_id = @user_id
         OR (recipient_wallet_user_id IS NULL
             AND recipient_organization_id IN
                 (SELECT id FROM organizations WHERE owner_user_id = @user_id))
      ORDER BY created_at DESC) t;

-- name: ReassignTipsRecipientToPlaceholder :exec
-- tips.recipient_user_id has a NO ACTION FK to users — received tips would
-- block the hard-delete. Reassign to the deleted-user placeholder so the
-- financial record survives pseudonymized (§19 retention).
UPDATE tips SET recipient_user_id = @target_user_id
WHERE recipient_user_id = @user_id;

-- name: ReassignTipsWalletOwnerToPlaceholder :exec
-- recipient_wallet_user_id carries the same NO ACTION FK — org/space tips
-- keep recipient_user_id NULL while the wallet owner is the erased user.
UPDATE tips SET recipient_wallet_user_id = @target_user_id
WHERE recipient_wallet_user_id = @user_id;

-- name: GdprDeleteSpaceMembersByUser :exec
-- BUG-033: membership rows reference the erased user; delete on erasure.
DELETE FROM space_members WHERE user_id = @user_id;

-- name: GdprDeleteSpaceModeratorsByUser :exec
-- BUG-033: moderator assignments reference the erased user; delete on erasure.
DELETE FROM space_moderators WHERE user_id = @user_id OR assigned_by_user_id = @user_id;

-- name: GdprSoftDeleteSoleOwnedSpacesByUser :exec
-- BUG-033: a space whose only approved owner is being erased would be
-- permanently orphaned (sole owner cannot leave; only the owner can delete).
-- Soft-delete it alongside the user so moderation cannot stall forever.
UPDATE spaces SET deleted_at = now()
WHERE deleted_at IS NULL
  AND id IN (
    SELECT sm.space_id FROM space_members sm
    WHERE sm.user_id = @user_id AND sm.role = 'owner' AND sm.status = 'approved'
      AND NOT EXISTS (
        SELECT 1 FROM space_members o
        WHERE o.space_id = sm.space_id AND o.role = 'owner'
          AND o.status = 'approved' AND o.user_id != @user_id
      )
  );

-- name: ReassignMutualAidPostsToPlaceholder :exec
-- BUG-005 (§85, ADR-093): posts survive erasure under the placeholder.
UPDATE mutual_aid_posts SET user_id = @placeholder, updated_at = now()
WHERE user_id = @user_id AND deleted_at IS NULL;

-- name: ReassignLanguageScoreStoriesToPlaceholder :exec
-- §99 (ADR-107): score stories survive erasure under the placeholder.
UPDATE language_score_stories SET user_id = @placeholder
WHERE user_id = @user_id AND deleted_at IS NULL;

-- name: GdprExportUserBadges :one
-- §64: badges the user earned (user_badges).
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM user_badges WHERE user_id = @user_id) t;

-- name: GdprExportUserChallengeProgress :one
-- §64: challenge progress rows for the user.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM user_challenge_progress WHERE user_id = @user_id) t;

-- name: GdprExportBadgeProgress :one
-- §64 v2: locked-badge progress tracking rows for the user.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM badge_progress WHERE user_id = @user_id) t;

-- name: GdprExportBadgeAwardEvents :one
-- §64 v2: award-audit rows where the user is the recipient.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM badge_award_events WHERE user_id = @user_id) t;

-- name: ClearCommentsCreatedBy :exec
-- Delegated-authorship spec: drop the operator linkage from persona-attributed
-- comments on erasure. Tombstone/ownership flows never surface the operator id.
UPDATE comments SET created_by_user_id = NULL
WHERE created_by_user_id = @user_id;

-- name: ClearContentsCreatedBy :exec
-- Delegated-authorship operator attribution (§68). Internal ownership only —
-- nulling severs the link without touching the persona's authored content.
UPDATE contents SET created_by_user_id = NULL
WHERE created_by_user_id = @user_id;

-- name: ClearForumThreadsCreatedBy :exec
UPDATE forum_threads SET created_by_user_id = NULL
WHERE created_by_user_id = @user_id;

-- name: ClearForumRepliesCreatedBy :exec
-- Delegated-authorship spec: same operator-linkage erasure for forum replies.
UPDATE forum_replies SET created_by_user_id = NULL
WHERE created_by_user_id = @user_id;

-- name: AnonymizeMentorApplications :exec
-- §102 2026-11-28: scrub the member-supplied application PII — motivation
-- text, proposed areas, and the decline reason — during the retention
-- window. status + linkage survive for the audit trail; the row itself
-- hard-deletes with the user (ON DELETE CASCADE) like user_journeys.
-- Best-effort: a failure logs a warning but does not abort the erasure.
UPDATE mentor_applications
SET motivation = '',
    mentor_areas = '{}',
    decline_reason = NULL,
    updated_at = now()
WHERE user_id = @user_id;

-- ===========================================================================
-- Erasure pipeline execs — converted from inline SQL in the gdpr service.
-- The statements carry verbatim; two-uuid reassignments use the file's
-- @user_id/@target_user_id convention. Dynamic table-name loops (HITL
-- reviewer reassignment, digest-edition section keys, follower recounts)
-- unroll into one static query per table — the loop keys were already a
-- fixed constant set, so the generated coverage is identical.
-- ===========================================================================

-- name: GdprRevokeAPIKeys :exec
-- BUG-008: revoke all of the user's API keys during the anonymization phase
-- so they cannot authenticate during the retention_wait window.
UPDATE api_keys
SET status = 'revoked', revoked_at = now(), revoked_by = user_id, updated_at = now()
WHERE user_id = @user_id AND status = 'active';

-- name: GdprScrubSavedScholarshipNotes :exec
-- Section 73/ADR-073: clear free-text application notes so they are not
-- recoverable during the retention window.
UPDATE saved_scholarships
SET notes = NULL
WHERE user_id = @user_id AND notes IS NOT NULL;

-- name: GdprScrubContentImportSourceURL :exec
-- Section 65/ADR-083: source_url may embed the user's external identity
-- (e.g. medium.com/@username); clear it ahead of the retention window.
UPDATE content_imports
SET source_url = NULL
WHERE user_id = @user_id AND source_url IS NOT NULL;

-- name: GdprScrubChecklistProgressNotes :exec
-- Section 70/§92: clear free-text checklist notes (visa + arrival).
UPDATE checklist_progress
SET notes = NULL
WHERE user_id = @user_id AND notes IS NOT NULL;

-- name: GdprDeleteRemittanceRateAlerts :exec
-- Section 74/ADR-075: rate alert subscriptions reveal financial interests
-- and could fire notifications to a deleted account mid-retention.
DELETE FROM remittance_rate_alerts
WHERE user_id = @user_id;

-- name: GdprDeleteRoadmapVotesByUser :exec
-- §113: votes stay keyed to the erased account through the retention window
-- unless deleted at anonymize — the CASCADE only fires at hard-delete.
DELETE FROM roadmap_votes
WHERE user_id = @user_id;

-- name: GdprNullifyRoadmapSubmitter :exec
UPDATE roadmap_items
SET submitted_by = NULL WHERE submitted_by = @user_id;

-- name: GdprNullifyRoadmapApprover :exec
UPDATE roadmap_items
SET approved_by = NULL WHERE approved_by = @user_id;

-- name: GdprSoftDeleteAppointmentAlerts :exec
-- Section 91/ADR-099: user content — soft-delete per Rule 11; the nightly
-- embassy:expire_checks sweep already transitions soft-deleted rows.
UPDATE appointment_alerts
SET deleted_at = now(), updated_at = now(), status = 'expired'
WHERE user_id = @user_id AND deleted_at IS NULL;

-- name: GdprNullifySearchAnalyticsUser :exec
-- BUG-010: sever the PII link while the aggregate analytics survive.
UPDATE search_analytics SET user_id = NULL
WHERE user_id = @user_id;

-- name: GdprNullifyFeatureFlagUpdater :exec
-- feature_flags.updated_by has no ON DELETE clause — without nullification
-- the user-row DELETE fails for any admin who toggled a flag (ADR-057/§42).
UPDATE feature_flags SET updated_by = NULL
WHERE updated_by = @user_id;

-- name: GdprNullifyDocPageUserRefs :exec
-- doc_pages.last_reviewed_by/created_by have no ON DELETE clause; the pages
-- are platform content and survive (§44, ADR-014).
UPDATE doc_pages SET last_reviewed_by = NULL, created_by = NULL
WHERE last_reviewed_by = @user_id OR created_by = @user_id;

-- name: GdprNullifyPageCreator :exec
-- Page Builder pages are platform CMS content, not user PII (§16/§15).
UPDATE pages SET created_by = NULL
WHERE created_by = @user_id;

-- name: GdprDeleteUserTrendingSnapshots :exec
-- BUG-011: polymorphic entity_id has no FK — delete the user's trending
-- presence explicitly.
DELETE FROM trending_snapshots
WHERE entity_type = 'user' AND entity_id = @user_id;

-- name: GdprDeleteWebhookDeliveriesWithUserPII :exec
-- BUG-018: delivery payloads may embed the user's UUID; delete any row
-- whose payload text contains it (§12, §15). Positional $1 — the ::text
-- cast expression shape is one sqlc's named-parameter rewrite corrupts.
DELETE FROM webhook_deliveries
WHERE payload::text LIKE '%' || $1::text || '%';

-- name: GdprReassignScamReportReporter :exec
-- §81/ADR-089: confirmed reports survive with a stable deleted-user
-- attribution rather than an anonymous NULL.
UPDATE scam_reports
SET reporter_id = @target_user_id, updated_at = now()
WHERE reporter_id = @user_id;

-- name: GdprDeleteScamAlertSubscriptions :exec
DELETE FROM scam_alert_subscriptions
WHERE user_id = @user_id;

-- name: GdprAnonymizeSharedVisaTimelines :exec
-- §83/ADR-091: shared timelines feed the anonymised visa_processing_stats
-- aggregate and survive with user_id nullified + anonymised_at stamped.
UPDATE visa_timelines
SET user_id = NULL, anonymised_at = now(), updated_at = now()
WHERE user_id = @user_id AND is_shared = TRUE AND deleted_at IS NULL;

-- name: GdprSoftDeletePrivateVisaTimelines :exec
UPDATE visa_timelines
SET deleted_at = now(), updated_at = now()
WHERE user_id = @user_id AND is_shared = FALSE AND deleted_at IS NULL;

-- name: GdprReassignCommunityOrgSubmitter :exec
-- §101/ADR-109 BUG-016: community-submitted org entries survive erasure
-- under the placeholder.
UPDATE community_organisations
SET submitted_by = @target_user_id
WHERE submitted_by = @user_id;

-- name: GdprReassignCommunityOrgReviewer :exec
UPDATE community_organisations
SET reviewed_by = @target_user_id
WHERE reviewed_by = @user_id;

-- name: GdprReassignCommunityOrgHitlReviewer :exec
UPDATE community_organisations
SET hitl_reviewed_by = @target_user_id
WHERE hitl_reviewed_by = @user_id;

-- name: GdprReassignHousingGuideHitlReviewer :exec
-- §96/ADR-104: stable deleted-user attribution on the HITL audit trail.
UPDATE housing_guides
SET hitl_reviewed_by = @target_user_id
WHERE hitl_reviewed_by = @user_id;

-- name: GdprReassignTaxGuideHitlReviewer :exec
-- §100/ADR-108.
UPDATE tax_obligation_guides
SET hitl_reviewed_by = @target_user_id
WHERE hitl_reviewed_by = @user_id;

-- name: GdprReassignVisaRouteHitlReviewer :exec
-- §90/ADR-098.
UPDATE visa_routes
SET hitl_reviewed_by = @target_user_id
WHERE hitl_reviewed_by = @user_id;

-- name: GdprScrubCVFormatSessions :exec
-- BUG-017/§95/ADR-103: input_text (the user's full CV) and output_text must
-- not be recoverable during the retention window.
UPDATE cv_format_sessions
SET input_text = '[scrubbed]',
    output_text = NULL
WHERE user_id = @user_id;

-- name: GdprScrubSopDrafts :exec
-- §110/ADR-121.
UPDATE sop_drafts
SET inputs = '{}'::jsonb, generated_text = NULL, updated_at = now()
WHERE user_id = @user_id;

-- name: GdprScrubCRSScoreHistory :exec
-- §107/ADR-118.
UPDATE crs_score_history
SET inputs = '{}'::jsonb, breakdown = '[]'::jsonb
WHERE user_id = @user_id;

-- name: GdprReassignECACommunityUpdateUser :exec
-- §109/ADR-120: approved updates are community content — they survive
-- anonymised under the placeholder.
UPDATE eca_community_updates
SET user_id = @target_user_id
WHERE user_id = @user_id AND deleted_at IS NULL;

-- name: GdprReassignCRSRulesetHitlReviewer :exec
UPDATE crs_rulesets SET hitl_reviewed_by = @target_user_id WHERE hitl_reviewed_by = @user_id;

-- name: GdprReassignPOFRequirementHitlReviewer :exec
UPDATE pof_requirements SET hitl_reviewed_by = @target_user_id WHERE hitl_reviewed_by = @user_id;

-- name: GdprReassignECAGuideHitlReviewer :exec
UPDATE eca_guides SET hitl_reviewed_by = @target_user_id WHERE hitl_reviewed_by = @user_id;

-- name: GdprReassignSOPSampleHitlReviewer :exec
UPDATE sop_samples SET hitl_reviewed_by = @target_user_id WHERE hitl_reviewed_by = @user_id;

-- name: GdprReassignCredentialPathwayHitlReviewer :exec
UPDATE credential_pathways SET hitl_reviewed_by = @target_user_id WHERE hitl_reviewed_by = @user_id;

-- name: GdprReassignECACommunityUpdateReviewer :exec
UPDATE eca_community_updates
SET reviewed_by = @target_user_id
WHERE reviewed_by = @user_id;

-- name: GdprGetUserEmailForErasure :one
-- Newsletter subscriber PII matching keys on the email as well as user_id —
-- guest-subscribed rows never had user_id linked.
SELECT email FROM users WHERE id = @user_id;

-- name: GdprDeleteNewsletterSubscriberPII :exec
-- BUG-015: the email match also covers guest-subscribed rows whose user_id
-- stayed NULL and rows linked to a recycled account.
DELETE FROM newsletter_subscribers
WHERE user_id = @user_id OR lower(email) = lower(@email);

-- name: GdprGetUserDigestNames :one
-- BUG-DIGEST-001: digest editions snapshot username + display_name into
-- content.new_members — erasure must scrub both spellings of the key.
SELECT u.username, COALESCE(up.display_name, '') AS display_name
FROM users u
LEFT JOIN user_profiles up ON up.user_id = u.id
WHERE u.id = @user_id;

-- name: GdprDeleteJobApplications :exec
-- BUG-JOBS-013/§63: employer_notes may carry applicant PII; the rows
-- cascade at hard-delete but must be gone before the retention window.
DELETE FROM job_applications
WHERE applicant_id = @user_id;

-- name: GdprDeleteAIAgentSessions :exec
-- BUG-006/BUG-007 §103/ADR-111: prompts + tool-call payloads are personal
-- data; ai_agent_tool_calls cascades on session_id.
DELETE FROM ai_agent_sessions
WHERE user_id = @user_id;

-- name: GdprDeleteAIConversations :exec
-- ADR-130 unified transcripts; ai_messages cascades on conversation_id.
DELETE FROM ai_conversations
WHERE user_id = @user_id;

-- name: GdprDeleteAIProjects :exec
DELETE FROM ai_projects
WHERE user_id = @user_id;

-- name: GdprDeleteUserAIKeys :exec
-- BYOK key store — a live key chain must not survive erasure.
DELETE FROM user_ai_keys
WHERE user_id = @user_id;

-- name: GdprDeleteOAuthAuthorizationCodes :exec
DELETE FROM oauth_authorization_codes
WHERE user_id = @user_id;

-- name: GdprDeleteOAuthTokensByUser :exec
-- §120: a live refresh-token chain would keep minting access tokens for an
-- erased account through the retention window.
DELETE FROM oauth_tokens
WHERE user_id = @user_id;

-- name: GdprNullifyAIHITLReviewer :exec
-- BUG-008: reviewer_id has no ON DELETE clause; the review rows survive
-- for audit with attribution + human_feedback PII cleared.
UPDATE ai_hitl_reviews
SET reviewer_id = NULL,
    human_feedback = NULL
WHERE reviewer_id = @user_id;

-- name: GdprPurgeEmbeddingsForDeletedContent :exec
-- BUG-003 §69: embeddings of the user's soft-deleted content are orphaned
-- PII — content_embeddings is polymorphic, no cascade fires.
DELETE FROM content_embeddings
WHERE entity_type = 'content'
  AND entity_id IN (
      SELECT id FROM contents
      WHERE contents.author_id = @user_id AND deleted_at IS NOT NULL
  );

-- name: GdprPurgeEmbeddingsForUserThreads :exec
-- BUG-003 (rag-audit): forum-thread embeddings carry the user's words.
DELETE FROM content_embeddings
WHERE entity_type = 'forum_thread'
  AND entity_id IN (
      SELECT id FROM forum_threads
      WHERE author_user_id = @user_id
  );

-- name: GdprReassignWikiPageCreator :exec
-- §80/ADR-088 BUG-006/BUG-022: wiki content is collaborative — it survives
-- with a stable deleted-user attribution rather than an anonymous NULL.
UPDATE wiki_pages
SET created_by = @target_user_id, updated_at = now()
WHERE created_by = @user_id;

-- name: GdprReassignWikiRevisionSubmitter :exec
UPDATE wiki_revisions
SET submitted_by = @target_user_id
WHERE submitted_by = @user_id;

-- name: GdprReassignWikiRevisionReviewer :exec
UPDATE wiki_revisions
SET reviewed_by = @target_user_id
WHERE reviewed_by = @user_id;

-- name: GdprReassignWikiRevisionHitlReviewer :exec
UPDATE wiki_revisions
SET hitl_reviewed_by = @target_user_id
WHERE hitl_reviewed_by = @user_id;

-- name: GdprEnableLedgerErasure :exec
-- Bypass the ledger-immutability trigger for the erasure transaction only:
-- the user-row DELETE cascades wallet_ledger/credits_ledger rows and SET
-- NULLs actor_user_id, both of which migration 000996's trigger rejects.
-- Erasure is the one legitimate mutation path (migration 000997).
SET LOCAL wallet.allow_ledger_mutation = 'on';

-- name: GdprListFollowTargets :many
-- scrubFollowsForErasure step 1: collect the targets of the user's outgoing
-- follows so their denormalized follower_count can be repaired.
SELECT entity_type, entity_id FROM follows WHERE follower_id = @user_id;

-- name: GdprRecountUserFollowerCounts :exec
-- Authoritative recount per affected entity — self-heals prior drift.
-- sqlc.slice emits ANY($1) verbatim with a []pgtype.UUID param — one
-- static query per entity table, unrolled from the fixed five-entry
-- entityTables map.
UPDATE users e SET follower_count = (
	SELECT COUNT(*) FROM follows f
	WHERE f.entity_type = 'user' AND f.entity_id = e.id
) WHERE e.id = ANY(sqlc.slice('ids'));

-- name: GdprRecountSpaceFollowerCounts :exec
UPDATE spaces e SET follower_count = (
	SELECT COUNT(*) FROM follows f
	WHERE f.entity_type = 'space' AND f.entity_id = e.id
) WHERE e.id = ANY(sqlc.slice('ids'));

-- name: GdprRecountTagFollowerCounts :exec
UPDATE tags e SET follower_count = (
	SELECT COUNT(*) FROM follows f
	WHERE f.entity_type = 'tag' AND f.entity_id = e.id
) WHERE e.id = ANY(sqlc.slice('ids'));

-- name: GdprRecountOrganizationFollowerCounts :exec
UPDATE organizations e SET follower_count = (
	SELECT COUNT(*) FROM follows f
	WHERE f.entity_type = 'organization' AND f.entity_id = e.id
) WHERE e.id = ANY(sqlc.slice('ids'));

-- name: GdprRecountIntelSourceFollowerCounts :exec
UPDATE intel_sources e SET follower_count = (
	SELECT COUNT(*) FROM follows f
	WHERE f.entity_type = 'source' AND f.entity_id = e.id
) WHERE e.id = ANY(sqlc.slice('ids'));

-- ===========================================================================
-- Export projections — converted from inline dynamic-scan SQL in the gdpr
-- service to the file's established json_agg pattern. Row keys remain the
-- column names (row_to_json), ordering clauses carry verbatim into the
-- derived table, and ai_projects.default_tools now embeds as a JSON array
-- instead of the base64 blob pgx's dynamic scan produced — the portability
-- document's contract is embedded objects everywhere else.
-- ===========================================================================

-- name: GdprExportRoadmapVotes :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT item_id, created_at FROM roadmap_votes WHERE user_id = @user_id) t;

-- name: GdprExportRoadmapSubmissions :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT id, title, slug, summary, status, created_at FROM roadmap_items WHERE submitted_by = @user_id) t;

-- name: GdprExportMutualAidPosts :one
-- §85 BUG-005.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT id, post_type, category, title, description,
             destination_space_id, city_space_id, status, is_fulfilled,
             expires_at, created_at, updated_at
      FROM mutual_aid_posts
      WHERE user_id = @user_id AND deleted_at IS NULL
      ORDER BY created_at DESC) t;

-- name: GdprExportLanguageScoreStories :one
-- §99 BUG-004.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT id, test_id, starting_level, final_score,
             destination_space_id, prep_duration_weeks, resources_used,
             advice, status, created_at
      FROM language_score_stories
      WHERE user_id = @user_id AND deleted_at IS NULL
      ORDER BY created_at DESC) t;

-- name: GdprExportScamReports :one
-- §81.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT id, scam_type, destination_space_id, origin_space_id,
             origin_community, platform_used, approximate_date, amount_range,
             description, reported_to_authorities, status, moderator_note,
             is_pinned, pinned_space_id, reviewed_by, reviewed_at,
             created_at, updated_at
      FROM scam_reports
      WHERE reporter_id = @user_id
      ORDER BY created_at DESC) t;

-- name: GdprExportScamAlertSubscriptions :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT user_id, destination_space_id, created_at
      FROM scam_alert_subscriptions
      WHERE user_id = @user_id
      ORDER BY created_at DESC) t;

-- name: GdprExportCommunityOrganisations :one
-- §101 BUG-016.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT id, name, slug, org_type, origin_community,
             destination_space_id, status, claim_status, is_verified,
             is_community_submitted, submitted_by, created_at, updated_at
      FROM community_organisations
      WHERE submitted_by = @user_id AND deleted_at IS NULL) t;

-- name: GdprExportCVFormatSessions :one
-- §95 BUG-014.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT id, user_id, origin_space_id, destination_space_id,
             input_text, output_text, output_format, status, ai_model,
             tokens_used, created_at, expires_at
      FROM cv_format_sessions
      WHERE user_id = @user_id) t;

-- name: GdprExportSopDrafts :one
-- §110 (ADR-121).
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT id, purpose, program, institution, title, inputs,
             generated_text, status, ai_model, version, created_at
      FROM sop_drafts
      WHERE user_id = @user_id) t;

-- name: GdprExportCRSScoreHistory :one
-- §107 (ADR-118).
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT id, score, inputs, breakdown, created_at
      FROM crs_score_history
      WHERE user_id = @user_id) t;

-- name: GdprExportRemittanceRateAlerts :one
-- §74/ADR-075.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT id, send_currency, receive_currency, target_rate, direction,
             is_active, last_triggered_at, created_at
      FROM remittance_rate_alerts
      WHERE user_id = @user_id
      ORDER BY created_at DESC) t;

-- name: GdprExportWikiPages :one
-- §80 BUG-022.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT id, space_id, slug, title, category,
             is_active, is_featured, is_locked, created_at, updated_at
      FROM wiki_pages
      WHERE created_by = @user_id
      ORDER BY created_at DESC) t;

-- name: GdprExportWikiRevisions :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT id, wiki_page_id, summary, status,
             ai_generated, ai_model, created_at
      FROM wiki_revisions
      WHERE (submitted_by = @user_id OR reviewed_by = @user_id OR hitl_reviewed_by = @user_id)
      ORDER BY created_at DESC) t;

-- name: GdprExportAIConversations :one
-- BUG-AI-001 (ADR-130): SELECT * carries verbatim — the export tracks the
-- schema rather than pinning a column list.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM ai_conversations WHERE user_id = @user_id) t;

-- name: GdprExportAIMessages :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT m.* FROM ai_messages m
      JOIN ai_conversations c ON c.id = m.conversation_id
      WHERE c.user_id = @user_id) t;

-- name: GdprExportAIProjects :one
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT * FROM ai_projects WHERE user_id = @user_id) t;

-- name: GdprExportOAuthGrants :one
-- BUG-MCP-001: grant metadata only — token hashes are credential material,
-- not portable data.
SELECT coalesce(json_agg(t), '[]'::json) AS data
FROM (SELECT client_id, scope, token_type, expires_at, revoked_at, created_at
      FROM oauth_tokens WHERE user_id = @user_id) t;

-- name: GetImpersonationTargetProfile :one
-- The id casts to text in SQL so the string scan target receives the same
-- canonical bytes the raw query's ::text cast produced.
SELECT id::text, username, email FROM users WHERE id = @user_id;
