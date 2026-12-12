-- infra_probes.sql — infrastructure probes and enforcement lookups
-- converted from inline SQL during the raw-SQL migration.

-- name: GetDatabaseVersion :one
SELECT version();

-- name: GetDatabaseSize :one
SELECT pg_database_size(current_database());

-- name: CountOAuthClients :one
SELECT COUNT(*) FROM oauth_clients;

-- name: IsUserBannedOrSuspended :one
-- Ban-enforcement fallback probe (BE-035): active ban/suspension rows.
-- user_id arrives as text from the middleware callback — cast at the DB
-- layer so a malformed UUID errors exactly as the raw positional version
-- did (treated as not-banned by the caller).
SELECT EXISTS(
  SELECT 1 FROM user_moderation_actions
  WHERE user_id = @user_id::uuid AND action IN ('ban', 'suspension')
  AND deleted_at IS NULL
  AND (expires_at IS NULL OR expires_at > now())
);

-- name: GetActiveBanExpiry :one
SELECT expires_at FROM user_moderation_actions
WHERE user_id = @user_id::uuid AND action IN ('ban', 'suspension')
AND deleted_at IS NULL
AND (expires_at IS NULL OR expires_at > now())
ORDER BY created_at DESC LIMIT 1;

-- name: IsOperationBanned :one
SELECT EXISTS(
  SELECT 1 FROM user_operation_bans
  WHERE user_id = @user_id::uuid AND operation = @operation AND deleted_at IS NULL
  AND (expires_at IS NULL OR expires_at > now())
);

-- name: GetOperationBanExpiry :one
SELECT expires_at FROM user_operation_bans
WHERE user_id = @user_id::uuid AND operation = @operation AND deleted_at IS NULL
AND (expires_at IS NULL OR expires_at > now())
ORDER BY created_at DESC LIMIT 1;

-- name: AcquireAdvisoryLock2408 :exec
-- Session-level advisory lock keyed on the content id — the caller holds
-- a dedicated connection for the lock/unlock pair.
SELECT pg_advisory_lock(hashtextextended(@id::text, 2408));

-- name: ReleaseAdvisoryLock2408 :exec
SELECT pg_advisory_unlock(hashtextextended(@id::text, 2408));

-- name: RevokeCourseAccessGrantForPayment :exec
UPDATE academy_course_access_grants SET revoked_at = now()
WHERE payment_id = @payment_id AND revoked_at IS NULL;

-- name: ExpireOrgBoost :exec
-- §17 refund handling: a refunded org-boost payment expires the boost row
-- immediately. The boost links campaigns, not payments — the payment's
-- purpose_id IS the boost row it purchased. (The pre-conversion SQL
-- referenced payment_id/ends_at columns that never existed on this table
-- — the path could only have errored had it ever executed.)
UPDATE organization_boosts SET status = 'expired', end_date = now()
WHERE id = @id AND status = 'active';

-- name: RevertNewsletterCampaignSend :exec
-- Guarded by status + send_id — only undoes the caller's own send claim.
UPDATE newsletter_campaigns SET status = 'draft'
WHERE id = @id AND status = 'sending' AND send_id = @send_id;
