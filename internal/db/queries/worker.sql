-- Worker sweep + scan queries — converted from the inline SQL in
-- internal/worker. The OAuth prune sweeps and link-check spec tables were
-- compile-time constants dispatched through string-carrying spec structs;
-- they unroll into static per-sweep queries (same shape as the gdpr hitl
-- unroll) with the spec structs now carrying generated-query closures.
-- The two wallet advisory-lock call sites reuse WalletAdvisoryXactLock
-- (wallet.sql) and the system_settings reads reuse GetSystemSettingValueText
-- (affiliates.sql) — byte-identical statements.

-- name: ExpirePendingPaymentFormSubmissions :execrows
UPDATE form_submissions SET status = 'expired'
WHERE status = 'pending_payment'
  AND created_at < now() - make_interval(hours => @hours);

-- name: PruneOAuthAuthorizationCodes :execrows
DELETE FROM oauth_authorization_codes WHERE expires_at < now() - make_interval(days => @days);

-- name: PruneExpiredOAuthTokens :execrows
DELETE FROM oauth_tokens WHERE revoked_at IS NULL AND expires_at < now() - make_interval(days => @days);

-- name: PruneRevokedOAuthTokens :execrows
DELETE FROM oauth_tokens WHERE revoked_at IS NOT NULL AND revoked_at < now() - make_interval(days => @days);

-- name: PruneIdleOAuthClients :execrows
DELETE FROM oauth_clients c
WHERE c.created_at < now() - make_interval(days => @days)
  AND NOT EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.client_id = c.client_id)
  AND NOT EXISTS (SELECT 1 FROM oauth_authorization_codes ac WHERE ac.client_id = c.client_id);

-- name: ListUserIDsForRetentionSweep :many
SELECT id FROM users WHERE deleted_at IS NULL ORDER BY id LIMIT 500 OFFSET @offset_rows;

-- name: ListActiveUserIDsAfter :many
SELECT id FROM users WHERE status = 'active' AND id > @after ORDER BY id LIMIT @limit_rows;

-- name: ListSpaceIDsMissingHeaderImage :many
SELECT id FROM spaces
WHERE geo_code = @geo_code AND level = @level AND header_image_id IS NULL
  AND deleted_at IS NULL AND status = 'active'
ORDER BY created_at LIMIT @limit_rows;

-- name: ListCredentialPathwayLinksForCheck :many
SELECT id, regulatory_body_url
FROM credential_pathways
WHERE is_active = true
  AND regulatory_body_url IS NOT NULL
  AND regulatory_body_url != '';

-- name: MarkCredentialPathwaysLinkChecked :exec
UPDATE credential_pathways
SET source_url_last_checked = now()::date, updated_at = now()
WHERE is_active = true
  AND regulatory_body_url IS NOT NULL
  AND regulatory_body_url != '';

-- name: ListVisaRouteLinksForCheck :many
SELECT id, gov_source_url
FROM visa_routes
WHERE is_active = true
  AND status = 'published'
  AND gov_source_url IS NOT NULL
  AND gov_source_url != '';

-- name: MarkVisaRoutesLinkChecked :exec
UPDATE visa_routes
SET source_url_last_checked = now()::date, updated_at = now()
WHERE is_active = true
  AND status = 'published'
  AND gov_source_url IS NOT NULL
  AND gov_source_url != '';

-- name: ListDigestActiveSpaceIDs :many
-- Spaces with recent published content or forum activity, capped at 100 —
-- the digest per-space fan-out scan (§84).
SELECT DISTINCT active_spaces.space_id FROM (
	SELECT space_id FROM contents
	 WHERE space_id IS NOT NULL AND status = 'published' AND deleted_at IS NULL
	   AND created_at >= now() - make_interval(days => @days)
	UNION
	SELECT space_id FROM forum_threads
	 WHERE space_id IS NOT NULL AND deleted_at IS NULL
	   AND created_at >= now() - make_interval(days => @days)
) active_spaces
JOIN spaces sp ON sp.id = active_spaces.space_id AND sp.deleted_at IS NULL
LIMIT 100;

-- name: GetContentImportSource :one
SELECT source_type, source_url FROM content_imports WHERE id = @id;

-- name: GetFormSubmissionForWorker :one
SELECT user_id, field_values FROM form_submissions WHERE id = @id;

-- name: GetDeviceTokenUser :one
SELECT user_id FROM device_tokens WHERE id = @id;

-- name: GetNotificationTitleBody :one
SELECT title, body FROM notifications WHERE id = @id;
