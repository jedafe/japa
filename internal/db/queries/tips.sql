-- §125 Donations & Tips queries.
-- Ref: .jeos/sections/125-donations-tips.md

-- name: UpsertTipSettings :one
INSERT INTO tip_settings (owner_type, owner_id, tips_enabled, accept_credits,
    accept_fiat, accept_external, oc_collective_slug, oc_api_token_encrypted,
    min_tip_amount, thank_you_message)
VALUES (@owner_type, @owner_id, @tips_enabled, @accept_credits,
    @accept_fiat, @accept_external, @oc_collective_slug, @oc_api_token_encrypted,
    @min_tip_amount, @thank_you_message)
ON CONFLICT (owner_type, owner_id) DO UPDATE SET
    tips_enabled = @tips_enabled,
    accept_credits = @accept_credits, accept_fiat = @accept_fiat,
    accept_external = @accept_external,
    oc_collective_slug = COALESCE(@oc_collective_slug, tip_settings.oc_collective_slug),
    oc_api_token_encrypted = COALESCE(@oc_api_token_encrypted, tip_settings.oc_api_token_encrypted),
    min_tip_amount = @min_tip_amount, thank_you_message = @thank_you_message,
    updated_at = now()
RETURNING *;

-- name: GetTipSettings :one
SELECT * FROM tip_settings WHERE owner_type = @owner_type AND owner_id = @owner_id;

-- name: GetTipSettingsForUpdate :one
-- §125 persona-tips amendment: row-locks the settings row inside the persona
-- PATCH tx so concurrent persona.manage writers serialize on read-merge-write.
SELECT * FROM tip_settings WHERE owner_type = @owner_type AND owner_id = @owner_id FOR UPDATE;

-- name: ListTipSettingsWithOCToken :many
SELECT * FROM tip_settings WHERE oc_collective_slug IS NOT NULL AND oc_api_token_encrypted IS NOT NULL;

-- name: SetOCCredentials :exec
UPDATE tip_settings SET oc_collective_slug = @oc_collective_slug,
    oc_api_token_encrypted = @oc_api_token_encrypted, oc_webhook_secret = @oc_webhook_secret,
    updated_at = now()
WHERE owner_type = @owner_type AND owner_id = @owner_id;

-- name: ClearOCCredentials :exec
UPDATE tip_settings SET oc_collective_slug = NULL, oc_api_token_encrypted = NULL,
    oc_webhook_secret = NULL, updated_at = now()
WHERE owner_type = @owner_type AND owner_id = @owner_id;

-- name: GetTipSettingsByOCWebhookSecret :one
SELECT * FROM tip_settings WHERE oc_webhook_secret = @oc_webhook_secret;

-- name: CreateTipExternalLink :one
INSERT INTO tip_external_links (tip_settings_id, kind, label, url, position)
VALUES (@tip_settings_id, @kind, @label, @url, @position) RETURNING *;

-- name: UpdateTipExternalLink :one
UPDATE tip_external_links SET kind = @kind, label = @label, url = @url, position = @position
WHERE id = @id AND tip_settings_id = @tip_settings_id RETURNING *;

-- name: DeleteTipExternalLink :exec
DELETE FROM tip_external_links WHERE id = @id AND tip_settings_id = @tip_settings_id;

-- name: ListTipExternalLinks :many
SELECT * FROM tip_external_links WHERE tip_settings_id = @tip_settings_id ORDER BY position, created_at;

-- name: GetTipExternalLinkByID :one
SELECT * FROM tip_external_links WHERE id = @id;

-- name: InsertTipLinkClick :exec
-- §125 click tracking — pre-hashed ip/ua only (no raw PII), recorded async
-- by the tips:record_link_click task.
INSERT INTO tip_external_link_clicks (link_id, ip_hash, user_agent_hash, referrer_url)
VALUES (@link_id, @ip_hash, @user_agent_hash, @referrer_url);

-- name: IncrementTipLinkClickCount :exec
UPDATE tip_external_links SET click_count = click_count + 1 WHERE id = @id;

-- name: InsertTip :one
INSERT INTO tips (sender_user_id, external_sender_name, recipient_type, recipient_user_id,
    recipient_wallet_user_id, recipient_organization_id, recipient_space_id, content_id, method, credits_amount,
    fiat_amount, fiat_currency, fee_amount, net_credits, payment_id, oc_contribution_id,
    message, is_anonymous, status, idempotency_key, settled_via)
VALUES (@sender_user_id, @external_sender_name, @recipient_type, @recipient_user_id,
    @recipient_wallet_user_id, @recipient_organization_id, @recipient_space_id, @content_id, @method, @credits_amount,
    @fiat_amount, @fiat_currency, @fee_amount, @net_credits, @payment_id, @oc_contribution_id,
    @message, @is_anonymous, @status, @idempotency_key, @settled_via)
RETURNING *;

-- name: GetTip :one
SELECT * FROM tips WHERE id = @id;

-- name: GetTipForUpdate :one
-- Row lock for settlement/clawback txs: a concurrent refund's UPDATE blocks
-- until this tx commits, so a stale 'pending' read can never let a ledger
-- insert commit alongside a 'refunded' status flip.
SELECT * FROM tips WHERE id = @id FOR UPDATE;

-- name: RefundPendingTip :execrows
-- Conditional pending→refunded flip: a refund that raced a settlement and
-- saw stale 'pending' must not overwrite 'completed' — 0 rows means the tip
-- moved and the caller re-dispatches on the real status.
UPDATE tips SET status = 'refunded', updated_at = now()
WHERE id = @id AND status = 'pending';

-- name: GetTipByOCContributionID :one
SELECT * FROM tips WHERE oc_contribution_id = @oc_contribution_id;

-- name: GetTipByIdempotencyKey :one
SELECT * FROM tips WHERE sender_user_id = @sender_user_id AND idempotency_key = @idempotency_key;

-- name: UpdateTipStatus :exec
UPDATE tips SET status = @status, updated_at = now()
WHERE id = @id;

-- name: AttachTipPayment :exec
UPDATE tips SET payment_id = @payment_id, checkout_url = @checkout_url, updated_at = now()
WHERE id = @id;

-- name: ClaimTipSettle :execrows
-- Atomic pending/failed → 'settling' claim before money moves. 0 rows =
-- the tip already reached a terminal state (completed/refunded) — the
-- caller must NOT send. 'settling' re-claims are allowed so a retried
-- task recovers a claimed-but-unfinished settle.
UPDATE tips SET status = 'settling', updated_at = now()
WHERE id = @id AND status IN ('pending', 'failed', 'settling');

-- name: SettleTip :exec
-- Conditional on claim-held/revivable states: a settle racing a refund
-- still can't resurrect (refunded is excluded), but a swept-failed tip
-- revives when its payment genuinely succeeds (manual_transfer, provider
-- replay).
UPDATE tips SET status = 'completed', net_credits = @net_credits, settled_via = @settled_via, updated_at = now()
WHERE id = @id AND status IN ('pending', 'failed', 'settling');

-- name: ListTipsSent :many
SELECT * FROM tips WHERE sender_user_id = @sender_user_id
ORDER BY created_at DESC LIMIT @page_limit OFFSET @page_offset;

-- name: CountTipsSent :one
SELECT count(*)::int FROM tips WHERE sender_user_id = @sender_user_id;

-- name: ListTipsReceived :many
-- recipient_wallet_user_id snapshots the wallet a tip settled into for every
-- recipient kind — org and space tips land on the owner's wallet too, so the
-- received ledger must match on either column (org tips keep
-- recipient_user_id NULL by CHECK). The IS NULL-guarded org-owner fallback
-- covers rows written before the snapshot column existed.
SELECT * FROM tips
WHERE status = 'completed'
   AND (recipient_user_id = @wallet_user_id
        OR recipient_wallet_user_id = @wallet_user_id
        OR (recipient_wallet_user_id IS NULL
            AND recipient_organization_id IN
                (SELECT id FROM organizations WHERE owner_user_id = @wallet_user_id)))
ORDER BY created_at DESC LIMIT @page_limit OFFSET @page_offset;

-- name: CountTipsReceived :one
SELECT count(*)::int FROM tips
WHERE status = 'completed'
   AND (recipient_user_id = @wallet_user_id
        OR recipient_wallet_user_id = @wallet_user_id
        OR (recipient_wallet_user_id IS NULL
            AND recipient_organization_id IN
                (SELECT id FROM organizations WHERE owner_user_id = @wallet_user_id)));

-- name: ContentTipSummary :one
SELECT count(*)::int AS tip_count,
       COALESCE(sum(net_credits),0)::bigint AS credits_total
FROM tips WHERE content_id = @content_id AND status = 'completed';

-- name: AdminListTips :many
SELECT t.* FROM tips t
WHERE (@status::text = '' OR t.status = @status)
  AND (@method::text = '' OR t.method = @method)
  AND (@recipient_type::text = '' OR t.recipient_type = @recipient_type)
  AND (@q::text = '' OR t.external_sender_name ILIKE '%' || @q || '%'
       OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.sender_user_id AND u.username ILIKE '%' || @q || '%')
       OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.recipient_user_id AND u.username ILIKE '%' || @q || '%'))
ORDER BY t.created_at DESC LIMIT @page_limit OFFSET @page_offset;

-- name: AdminCountTips :one
SELECT count(*)::int FROM tips t
WHERE (@status::text = '' OR t.status = @status)
  AND (@method::text = '' OR t.method = @method)
  AND (@recipient_type::text = '' OR t.recipient_type = @recipient_type)
  AND (@q::text = '' OR t.external_sender_name ILIKE '%' || @q || '%'
       OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.sender_user_id AND u.username ILIKE '%' || @q || '%')
       OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.recipient_user_id AND u.username ILIKE '%' || @q || '%'));

-- name: GetLegacyTipPoints :many
-- ADR-136: historical point-tip amounts live in tips_points_legacy for audit.
SELECT id, points_amount FROM tips_points_legacy WHERE id = ANY(@ids::uuid[]);

-- name: AdminTipStats :one
SELECT count(*)::int AS total,
       COALESCE(sum(net_credits) FILTER (WHERE status='completed'),0)::bigint AS credits_settled,
       COALESCE(sum(fiat_amount) FILTER (WHERE status='completed'),0)::bigint AS fiat_minor_settled,
       count(*) FILTER (WHERE method='opencollective')::int AS oc_count
FROM tips WHERE created_at >= @since;

-- name: GetUserDisplayNames :many
SELECT u.id, u.username, up.display_name
FROM users u LEFT JOIN user_profiles up ON up.user_id = u.id
WHERE u.id = ANY(@ids::uuid[]);

-- name: GetOrgDisplayNames :many
SELECT o.id, o.name FROM organizations o WHERE o.id = ANY(@ids::uuid[]);

-- name: IsMentorProfile :one
SELECT COALESCE(is_mentor, false) FROM user_profiles WHERE user_id = @user_id;

-- name: FailTip :exec
-- Marks a pending tip failed and releases the idempotency key so the same
-- Idempotency-Key can retry a fresh attempt (the unique partial index
-- would otherwise trap the key on the dead row).
UPDATE tips SET status = 'failed', idempotency_key = NULL, updated_at = now()
WHERE id = @id AND status = 'pending';

-- name: GetContentTitle :one
-- Title lookup for tip.received notifications on content-anchored tips.
SELECT title FROM contents WHERE id = @id;

-- name: ListStalePendingTips :many
-- Janitor input: pending tips past the TTL whose payment can no longer
-- charge the donor (missing, or any non-succeeded status).
SELECT t.id FROM tips t
LEFT JOIN payments p ON p.id = t.payment_id
WHERE t.status = 'pending'
  AND t.created_at < now() - make_interval(hours => @hours)
  AND (t.payment_id IS NULL OR p.status != 'succeeded')
LIMIT @lim;

-- name: AdminTipStatsByCurrency :many
SELECT fiat_currency, COALESCE(sum(fiat_amount),0)::bigint AS minor
FROM tips WHERE status = 'completed' AND fiat_currency IS NOT NULL
  AND created_at >= @since GROUP BY fiat_currency;

-- name: ListTipsBySpace :many
-- §05 space tips ledger — newest first.
SELECT * FROM tips WHERE recipient_space_id = @space_id
ORDER BY created_at DESC LIMIT @page_limit OFFSET @page_offset;

-- name: CountTipsBySpace :one
SELECT COUNT(*) FROM tips WHERE recipient_space_id = @space_id;

-- name: GetSpaceOwnerUserID :one
-- Approved owner row → settlement wallet for space tips.
SELECT user_id FROM space_members
WHERE space_id = @space_id AND role = 'owner' AND status = 'approved'
ORDER BY joined_at ASC LIMIT 1;

-- name: GetSpaceTipEligibility :one
-- §05 space tips: eligibility + settlement fields in one lookup — member-
-- created custom spaces only (level='custom' + creator + active + not
-- wiki_only + not deleted).
SELECT s.id, s.level, s.status, s.creator_user_id, s.deleted_at, s.visibility, s.joining_perm,
 st.wiki_only
FROM spaces s
JOIN space_types st ON st.id = s.space_type_id
WHERE s.id = @id;

-- name: GetTipSettingsByKofiWebhookSecret :one
SELECT * FROM tip_settings WHERE kofi_webhook_secret = @kofi_webhook_secret;

-- name: SetKofiCredentials :exec
UPDATE tip_settings SET kofi_webhook_secret = @kofi_webhook_secret, updated_at = now()
WHERE owner_type = @owner_type AND owner_id = @owner_id;

-- name: ClearKofiCredentials :exec
UPDATE tip_settings SET kofi_webhook_secret = NULL, updated_at = now()
WHERE owner_type = @owner_type AND owner_id = @owner_id;

-- name: SetBMCCredentials :exec
UPDATE tip_settings SET bmc_page_slug = @bmc_page_slug,
    bmc_api_token_encrypted = @bmc_api_token_encrypted, updated_at = now()
WHERE owner_type = @owner_type AND owner_id = @owner_id;

-- name: ClearBMCCredentials :exec
UPDATE tip_settings SET bmc_page_slug = NULL, bmc_api_token_encrypted = NULL, updated_at = now()
WHERE owner_type = @owner_type AND owner_id = @owner_id;

-- name: ListTipSettingsWithBMCToken :many
SELECT * FROM tip_settings WHERE bmc_api_token_encrypted IS NOT NULL;

-- name: MarkTipRefundedForRecoveryWriteoff :exec
-- Operator write-off of a blocked clawback: the refund decision stands, but
-- the unrecovered recipient credits are accepted as a platform loss.
UPDATE tips SET status = 'refunded', updated_at = now()
WHERE id = @id AND status = 'completed';
