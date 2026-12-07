-- Stablecoin Wallets (Section 128)
-- Non-custodial member smart wallets, onchain activity mirror, Squads
-- service escrow vaults, treasury registry. Chain is truth; these tables
-- are render cache + orchestration state.

-- =====================
-- Member wallets
-- =====================

-- name: InsertStablecoinWallet :one
INSERT INTO stablecoin_wallets (user_id, chain, address, locator, recovery_methods)
VALUES (@user_id, @chain, @address, @locator, @recovery_methods)
RETURNING *;

-- name: GetStablecoinWalletByUser :one
SELECT * FROM stablecoin_wallets
WHERE user_id = @user_id;

-- name: GetStablecoinWalletByID :one
SELECT * FROM stablecoin_wallets WHERE id = @id;

-- name: GetStablecoinWalletByAddress :one
SELECT * FROM stablecoin_wallets
WHERE address = @address;

-- name: SetStablecoinWalletStatus :one
UPDATE stablecoin_wallets
SET status = @status, updated_at = now()
WHERE id = @id
RETURNING *;

-- name: SetStablecoinWalletRecoveryMethods :exec
UPDATE stablecoin_wallets
SET recovery_methods = @recovery_methods, updated_at = now()
WHERE id = @id;

-- name: SetStablecoinWalletDelegatedSigner :exec
UPDATE stablecoin_wallets
SET delegated_signer = @delegated_signer, updated_at = now()
WHERE id = @id;

-- name: ListStablecoinWalletsByStatus :many
SELECT * FROM stablecoin_wallets
WHERE status = @status
ORDER BY created_at ASC
LIMIT @limit_count OFFSET @offset_count;

-- name: ListStablecoinWallets :many
-- Admin wallet registry — optional status filter ('' = all), address/user
-- search substring via sqlc.narg.
SELECT * FROM stablecoin_wallets
WHERE (@status::text = '' OR status = @status::text)
  AND (sqlc.narg(q) IS NULL OR address ILIKE '%' || sqlc.narg(q)::text || '%')
ORDER BY created_at DESC
LIMIT @limit_count OFFSET @offset_count;

-- =====================
-- Activity mirror
-- =====================

-- name: InsertStablecoinActivity :one
-- (wallet_id, tx_signature) UNIQUE makes webhook replays idempotent — on
-- conflict the provider event is a dedupe hit, not a new row. Per-wallet:
-- one member→member tx legitimately mirrors on both wallets.
INSERT INTO stablecoin_activity (wallet_id, direction, kind, asset, amount_minor, credits_amount, counterparty_user_id, tx_signature, slot, status, occurred_at, raw)
VALUES (@wallet_id, @direction, @kind, @asset, @amount_minor, @credits_amount, sqlc.narg(counterparty_user_id), sqlc.narg(tx_signature), sqlc.narg(slot), @status, @occurred_at, sqlc.narg(raw))
ON CONFLICT (wallet_id, tx_signature) DO NOTHING
RETURNING *;

-- name: ListStablecoinActivityByWallet :many
SELECT * FROM stablecoin_activity
WHERE wallet_id = @wallet_id
ORDER BY occurred_at DESC
LIMIT @limit_count OFFSET @offset_count;

-- name: GetStablecoinActivityByTxSignature :one
-- Per-wallet dedupe lookup — a member→member tx shares its signature
-- across both wallets' mirror rows.
SELECT * FROM stablecoin_activity
WHERE wallet_id = @wallet_id AND tx_signature = @tx_signature;

-- name: SetStablecoinActivityStatus :one
UPDATE stablecoin_activity
SET status = @status
WHERE id = @id
RETURNING *;

-- name: ConfirmStablecoinActivity :execrows
-- Terminal transition carrying the confirming event's canonical fields —
-- a pending row inserted from a 'submitted' event is a placeholder: its
-- kind/direction/counterparty are provisional until the real event lands.
-- WHERE status='pending' guards the transition so concurrent terminal
-- deliveries can't double-fire post-confirm hooks (fee, escrow).
UPDATE stablecoin_activity
SET status = @status, kind = @kind, direction = @direction,
    asset = @asset, amount_minor = @amount_minor, credits_amount = @credits_amount,
    counterparty_user_id = sqlc.narg(counterparty_user_id),
    tx_signature = sqlc.narg(tx_signature), slot = sqlc.narg(slot),
    occurred_at = @occurred_at, raw = sqlc.narg(raw)
WHERE id = @id AND status = 'pending';

-- name: SumOutActivityByAssetSince :one
-- Delegated-signer daily-cap check — confirmed+pending out-volume for one
-- asset since a cutoff (pending counts: racing parallel ops must see the
-- cap too).
SELECT COALESCE(SUM(amount_minor), 0)::bigint FROM stablecoin_activity
WHERE wallet_id = @wallet_id
  AND direction = 'out'
  AND asset = @asset
  AND status != 'failed'
  AND occurred_at >= @since;

-- name: SumBackedCreditsByWallet :one
-- Backed-balance derivation on mirror-cache miss: net confirmed in/out in
-- display credits. Row-by-row summation silently truncates past the page
-- cap — the aggregate never does.
SELECT COALESCE(SUM(CASE WHEN direction = 'in' THEN credits_amount ELSE -credits_amount END), 0)::bigint
FROM stablecoin_activity
WHERE wallet_id = @wallet_id AND status = 'confirmed';

-- name: SumPendingInCreditsByWallet :one
-- Pending inbound credit display — unconfirmed deposits/tips-in only.
SELECT COALESCE(SUM(credits_amount), 0)::bigint
FROM stablecoin_activity
WHERE wallet_id = @wallet_id AND status = 'pending' AND direction = 'in';

-- name: ListPendingStablecoinActivity :many
-- Reconciliation sweep source — pending rows older than a webhook gap.
SELECT * FROM stablecoin_activity
WHERE status = 'pending'
ORDER BY occurred_at ASC
LIMIT @limit_count;

-- =====================
-- Service escrows
-- =====================

-- name: InsertServiceEscrow :one
INSERT INTO service_escrows (booking_id, buyer_wallet_id, seller_wallet_id, vault_address, asset, amount_minor, fee_minor, confirmation_deadline)
VALUES (@booking_id, @buyer_wallet_id, @seller_wallet_id, @vault_address, @asset, @amount_minor, @fee_minor, sqlc.narg(confirmation_deadline))
RETURNING *;

-- name: GetServiceEscrow :one
SELECT * FROM service_escrows
WHERE id = @id;

-- name: GetServiceEscrowByBooking :one
SELECT * FROM service_escrows
WHERE booking_id = @booking_id
ORDER BY created_at DESC
LIMIT 1;

-- name: SetServiceEscrowState :one
-- COALESCE: transitions that don't carry a sig/decision must not wipe
-- what earlier transitions recorded.
UPDATE service_escrows
SET state = @state,
    funded_sig = COALESCE(sqlc.narg(funded_sig), funded_sig),
    release_sig = COALESCE(sqlc.narg(release_sig), release_sig),
    arbiter_decision = COALESCE(sqlc.narg(arbiter_decision), arbiter_decision),
    confirmation_deadline = COALESCE(sqlc.narg(confirmation_deadline), confirmation_deadline),
    updated_at = now()
WHERE id = @id
RETURNING *;

-- name: SetServiceEscrowStateIfCurrent :one
-- Optimistic state-machine transition: the UPDATE itself proves the row is
-- still in one of the expected source states. Application-level read-then-
-- write checks are insufficient when buyer/seller/arbiter/timeout operations
-- race; sqlc.no_rows means the transition lost the race.
UPDATE service_escrows
SET state = @state,
    funded_sig = COALESCE(sqlc.narg(funded_sig), funded_sig),
    release_sig = COALESCE(sqlc.narg(release_sig), release_sig),
    arbiter_decision = COALESCE(sqlc.narg(arbiter_decision), arbiter_decision),
    confirmation_deadline = COALESCE(sqlc.narg(confirmation_deadline), confirmation_deadline),
    updated_at = now()
WHERE id = @id
  AND state = ANY(@expected_states::text[])
RETURNING *;

-- name: ListServiceEscrowsByState :many
-- stablecoin:escrow_timeout sweep source.
SELECT * FROM service_escrows
WHERE state = @state
ORDER BY created_at ASC
LIMIT @limit_count;

-- name: ListExpiredFundedEscrows :many
-- Buyer-ghost timeout: funded vaults past confirmation deadline.
SELECT * FROM service_escrows
WHERE state = 'funded' AND confirmation_deadline < now()
ORDER BY confirmation_deadline ASC
LIMIT @limit_count;

-- =====================
-- Treasury registry
-- =====================

-- name: UpsertTreasuryWallet :one
INSERT INTO treasury_wallets (role, chain, address, locator, float_cap_minor)
VALUES (@role, @chain, @address, sqlc.narg(locator), sqlc.narg(float_cap_minor))
ON CONFLICT (chain, role) DO UPDATE SET
    address = EXCLUDED.address,
    locator = EXCLUDED.locator,
    float_cap_minor = EXCLUDED.float_cap_minor
RETURNING *;

-- name: GetTreasuryWallet :one
SELECT * FROM treasury_wallets
WHERE chain = @chain AND role = @role;

-- name: ListTreasuryWallets :many
SELECT * FROM treasury_wallets
ORDER BY role ASC;

-- name: SetServiceEscrowVaultAddress :exec
-- Client derives the Squads PDA off-chain and registers it once the vault
-- exists onchain.
UPDATE service_escrows
SET vault_address = @vault_address, updated_at = now()
WHERE id = @id;

-- name: GetStablecoinWalletByUserStatus :one
SELECT * FROM stablecoin_wallets
WHERE user_id = @user_id AND status = @status;

-- =====================
-- Treasury sweep proposals (§128.7)
-- =====================

-- name: InsertTreasurySweep :one
INSERT INTO treasury_sweeps (chain, asset, amount_minor, hot_wallet_id, cold_address, proposed_by)
VALUES (@chain, @asset, @amount_minor, @hot_wallet_id, @cold_address, @proposed_by)
RETURNING *;

-- name: GetTreasurySweep :one
SELECT * FROM treasury_sweeps
WHERE id = @id;

-- name: ListTreasurySweepsByState :many
SELECT * FROM treasury_sweeps
WHERE state = @state
ORDER BY created_at DESC
LIMIT @limit_count OFFSET @offset_count;

-- name: ExpireStaleTreasurySweeps :execrows
-- Sweep lifecycle: an open proposal (proposed/approved) that outlives its
-- window means the Squads ceremony stalled — expiring it lets the next
-- cron tick propose a fresh sweep instead of blocking the asset forever.
UPDATE treasury_sweeps
SET state = 'expired'
WHERE state IN ('proposed', 'approved') AND created_at < @cutoff;

-- name: DecideTreasurySweep :one
-- Approve or reject — records the treasury.sweep_approve decision.
UPDATE treasury_sweeps
SET state = @state,
    approved_by = sqlc.narg(approved_by),
    squads_proposal_id = sqlc.narg(squads_proposal_id),
    decided_at = now()
WHERE id = @id AND state = 'proposed'
RETURNING *;

-- name: MarkTreasurySweepExecuted :exec
UPDATE treasury_sweeps
SET state = 'executed', executed_sig = @executed_sig, executed_at = now()
WHERE id = @id;

-- name: ListActiveTreasurySweeps :many
-- Reconcile watches proposals awaiting Squads execution.
SELECT * FROM treasury_sweeps
WHERE state IN ('proposed', 'approved')
ORDER BY created_at ASC;

-- name: GetLiveEscrowByWallet :one
-- Mirror-driven completion: find the open escrow touching this wallet —
-- a mirrored escrow_funding/escrow_release event is the authoritative
-- transition proof. Live states only; newest first guards a wallet
-- reuse edge.
SELECT * FROM service_escrows
WHERE (buyer_wallet_id = @wallet_id OR seller_wallet_id = @wallet_id)
  AND state IN ('funding', 'funded', 'release_pending', 'refund_pending', 'disputed')
ORDER BY created_at DESC, id DESC
LIMIT 1;

-- name: ListLiveEscrowsByWallet :many
-- Ambiguity check for the fallback path — the wallet heuristic may only
-- resolve an event when the wallet has exactly ONE live escrow; two or
-- more makes the join unsafe (a wrong escrow must never transition).
SELECT * FROM service_escrows
WHERE (buyer_wallet_id = @wallet_id OR seller_wallet_id = @wallet_id)
  AND state IN ('funding', 'funded', 'release_pending', 'refund_pending', 'disputed')
LIMIT 2;

-- name: GetEscrowByVault :one
-- Precise mirror match: an escrow_funding/escrow_release event's
-- counterparty is the Squads vault — the authoritative join, unlike the
-- live-by-wallet heuristic which is ambiguous on multi-escrow wallets.
SELECT * FROM service_escrows
WHERE vault_address = @vault_address
LIMIT 1;

-- name: GetTreasuryWalletByAddress :one
-- Treasury mirror: resolve a provider event against the treasury registry
-- when no member wallet matches (sweep execution, revenue-leg watch).
SELECT * FROM treasury_wallets
WHERE chain = @chain AND address = @address;

-- name: GetApprovedSweepForTransfer :one
-- Match a mirrored hot->cold out-transfer to the open approved sweep it
-- executes. Amount may exceed the proposal (batching) but never be below
-- it; newest first guards stacked approvals for the same asset.
SELECT * FROM treasury_sweeps
WHERE chain = @chain
  AND asset = @asset
  AND hot_wallet_id = @hot_wallet_id
  AND state = 'approved'
  AND amount_minor <= @amount_minor
ORDER BY created_at DESC
LIMIT 1;

-- name: ListStalePendingCreditPayments :many
-- Reconcile: credit payments stuck pending while the wallet debit
-- committed (payment row insert -> debit -> status update is not one
-- transaction; a crash between debit and update leaves pending rows).
SELECT * FROM payments
WHERE provider = 'credit'
  AND status = 'pending'
  AND created_at < now() - interval '15 minutes'
ORDER BY created_at ASC
LIMIT @limit_count;

-- name: MarkPaymentStatusByID :exec
UPDATE payments
SET status = @status, updated_at = now()
WHERE id = @id;

-- name: HasCreditDebitForReference :one
-- Reconcile proof for a stale pending credit payment: the paired
-- credits_ledger spend row (reference 'payment:{purpose}:{id}') is the
-- evidence the debit committed.
SELECT EXISTS (
    SELECT 1 FROM credits_ledger
    WHERE user_id = @user_id
      AND operation = 'spend'
      AND reference = @reference
)::bool AS has_debit;

-- =====================
-- Backed recovery (§128.12)
-- =====================

-- name: UpsertStablecoinTipSettlement :one
-- Exact gross/net split for a treasury-backed fiat tip. The row is created
-- before the external send so a retry never re-plans recovery netting.
INSERT INTO stablecoin_tip_settlements (tip_id, recipient_user_id, wallet_id, chain, asset, amount_minor, transfer_minor, recovery_minor)
VALUES (@tip_id, @recipient_user_id, @wallet_id, @chain, @asset, @amount_minor, @transfer_minor, @recovery_minor)
ON CONFLICT (tip_id) DO NOTHING
RETURNING *;

-- name: GetStablecoinTipSettlement :one
SELECT * FROM stablecoin_tip_settlements WHERE tip_id = @tip_id;

-- name: MarkStablecoinTipSettlementSubmitted :one
UPDATE stablecoin_tip_settlements
SET status = 'submitted', tx_signature = sqlc.narg(tx_signature), updated_at = now()
WHERE tip_id = @tip_id
RETURNING *;


-- name: CancelStablecoinTipSettlement :one
-- Refund-before-send cancellation: the plan row exists, but no provider
-- acceptance/tx signature does, so no backed value reached the recipient.
UPDATE stablecoin_tip_settlements
SET status = 'cancelled', updated_at = now()
WHERE tip_id = @tip_id AND status = 'pending_send'
RETURNING *;

-- name: VoidStablecoinRecoveryApplicationsForSettlement :exec
UPDATE stablecoin_recovery_applications
SET status = 'void'
WHERE source_type = @source_type AND source_id = @source_id AND status = 'reserved';

-- name: InsertStablecoinRecoveryCase :one
INSERT INTO stablecoin_recovery_cases (user_id, source_type, source_id, payment_id, chain, asset, amount_minor, reason, metadata)
VALUES (@user_id, @source_type, @source_id, sqlc.narg(payment_id), @chain, @asset, @amount_minor, @reason, @metadata)
ON CONFLICT (source_type, source_id) DO NOTHING
RETURNING *;

-- name: GetStablecoinRecoveryCase :one
SELECT * FROM stablecoin_recovery_cases WHERE id = @id;

-- name: ListOpenStablecoinRecoveryCasesForUserAssetForUpdate :many
-- Netting planner lock — oldest obligations first. Call inside a transaction
-- that also holds the per-user recovery advisory lock.
SELECT * FROM stablecoin_recovery_cases
WHERE user_id = @user_id AND chain = @chain AND asset = @asset AND status = 'open'
ORDER BY created_at ASC
FOR UPDATE;

-- name: HasOpenStablecoinRecoveryCase :one
SELECT EXISTS(SELECT 1 FROM stablecoin_recovery_cases WHERE user_id = @user_id AND status = 'open') AS has_case;

-- name: InsertStablecoinRecoveryApplication :execrows
INSERT INTO stablecoin_recovery_applications (case_id, source_type, source_id, amount_minor)
VALUES (@case_id, @source_type, @source_id, @amount_minor)
ON CONFLICT (case_id, source_type, source_id) DO NOTHING;

-- name: GetStablecoinRecoveryApplicationsForSettlement :many
SELECT * FROM stablecoin_recovery_applications
WHERE source_type = @source_type AND source_id = @source_id;

-- name: ClaimStablecoinRecoveryApplications :many
-- Finalize a reservation exactly once: only rows transitioned here may be
-- counted toward their cases, so finalize retries cannot double-apply.
UPDATE stablecoin_recovery_applications
SET status = 'applied', applied_at = now()
WHERE source_type = @source_type AND source_id = @source_id AND status = 'reserved'
RETURNING *;

-- name: IncrementStablecoinRecoveryCaseRecovered :one
UPDATE stablecoin_recovery_cases
SET recovered_minor = recovered_minor + @amount_minor,
    status = CASE WHEN recovered_minor + @amount_minor >= amount_minor THEN 'resolved' ELSE status END,
    resolved_at = CASE WHEN recovered_minor + @amount_minor >= amount_minor THEN now() ELSE resolved_at END,
    updated_at = now()
WHERE id = @id AND status = 'open' AND recovered_minor + @amount_minor <= amount_minor
RETURNING *;

-- name: ResolveStablecoinRecoveryCase :one
UPDATE stablecoin_recovery_cases
SET status = @status, resolved_by = sqlc.narg(resolved_by), resolved_at = now(), resolution_note = sqlc.narg(resolution_note), updated_at = now()
WHERE id = @id AND status = 'open'
RETURNING *;

-- name: ListStablecoinRecoveryCases :many
SELECT c.*, u.username, u.email
FROM stablecoin_recovery_cases c
JOIN users u ON u.id = c.user_id
WHERE (sqlc.narg(status)::text IS NULL OR c.status = sqlc.narg(status))
  AND (sqlc.narg(q)::text IS NULL OR u.username ILIKE '%' || sqlc.narg(q) || '%' OR u.email ILIKE '%' || sqlc.narg(q) || '%' OR c.reason ILIKE '%' || sqlc.narg(q) || '%' OR c.source_id::text = sqlc.narg(q))
ORDER BY
 CASE WHEN @sort = 'created_at:asc' THEN c.created_at END ASC NULLS LAST,
 CASE WHEN @sort = 'created_at:desc' THEN c.created_at END DESC NULLS LAST,
 CASE WHEN @sort = 'amount_minor:asc' THEN c.amount_minor END ASC NULLS LAST,
 CASE WHEN @sort = 'amount_minor:desc' THEN c.amount_minor END DESC NULLS LAST,
 CASE WHEN @sort = 'status:asc' THEN c.status END ASC NULLS LAST,
 CASE WHEN @sort = 'status:desc' THEN c.status END DESC NULLS LAST,
 CASE WHEN @sort = 'username:asc' THEN u.username END ASC NULLS LAST,
 CASE WHEN @sort = 'username:desc' THEN u.username END DESC NULLS LAST,
 c.created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountStablecoinRecoveryCases :one
SELECT COUNT(*) FROM stablecoin_recovery_cases c
JOIN users u ON u.id = c.user_id
WHERE (sqlc.narg(status)::text IS NULL OR c.status = sqlc.narg(status))
  AND (sqlc.narg(q)::text IS NULL OR u.username ILIKE '%' || sqlc.narg(q) || '%' OR u.email ILIKE '%' || sqlc.narg(q) || '%' OR c.reason ILIKE '%' || sqlc.narg(q) || '%' OR c.source_id::text = sqlc.narg(q));

-- name: ListStablecoinRecoveryApplicationsByCase :many
SELECT * FROM stablecoin_recovery_applications
WHERE case_id = @case_id
ORDER BY created_at ASC;

-- name: GetStablecoinRecoveryCaseForUpdate :one
SELECT * FROM stablecoin_recovery_cases WHERE id = @id FOR UPDATE;

-- name: CountReservedStablecoinRecoveryApplicationsByCase :one
SELECT COUNT(*) FROM stablecoin_recovery_applications
WHERE case_id = @case_id AND status = 'reserved';

-- name: SumReservedStablecoinRecoveryApplicationsByCase :one
SELECT COALESCE(SUM(amount_minor), 0)::bigint FROM stablecoin_recovery_applications
WHERE case_id = @case_id AND status = 'reserved';

-- =====================
-- Escrow read/party projections (§128.5 end-to-end surfaces)
-- =====================

-- name: GetServiceBookingEscrowParties :one
-- Resolve the settlement parties for a booking. Mentorship/user-provider
-- rows use provider_user_id directly; org-owned rows use the organization
-- owner as the seller settlement signer until org-level wallets exist.
SELECT sb.id,
       sb.booker_user_id,
       COALESCE(sb.provider_user_id, o.owner_user_id) AS seller_user_id,
       sb.total_price,
       sb.fee_amount,
       sb.fee_currency,
       sb.status,
       sb.intent,
       sb.purchase_mode
FROM service_bookings sb
JOIN service_listing_meta sm ON sm.id = sb.listing_meta_id
LEFT JOIN organizations o ON o.id = sb.org_id
WHERE sb.id = @id;

-- name: ListServiceEscrowsForMember :many
-- Party-scoped member escrow reads. Optional booking filter powers the
-- booking-detail panel; state filter powers member/history views.
SELECT e.*, bw.user_id AS buyer_user_id, sw.user_id AS seller_user_id
FROM service_escrows e
LEFT JOIN stablecoin_wallets bw ON bw.id = e.buyer_wallet_id
LEFT JOIN stablecoin_wallets sw ON sw.id = e.seller_wallet_id
WHERE (bw.user_id = @user_id OR sw.user_id = @user_id)
  AND (sqlc.narg(booking_id)::uuid IS NULL OR e.booking_id = sqlc.narg(booking_id)::uuid)
  AND (sqlc.narg(state)::text IS NULL OR e.state = sqlc.narg(state)::text)
ORDER BY e.created_at DESC
LIMIT @limit_count OFFSET @offset_count;

-- name: GetServiceEscrowForMember :one
-- Single-row party-scoped read: no row is returned for a foreign escrow,
-- avoiding an existence oracle.
SELECT e.*, bw.user_id AS buyer_user_id, sw.user_id AS seller_user_id
FROM service_escrows e
LEFT JOIN stablecoin_wallets bw ON bw.id = e.buyer_wallet_id
LEFT JOIN stablecoin_wallets sw ON sw.id = e.seller_wallet_id
WHERE e.id = @id
  AND (bw.user_id = @user_id OR sw.user_id = @user_id);

-- name: ListServiceEscrowsAdmin :many
-- Admin arbitration/ops queue with optional state filter.
SELECT e.*, bw.user_id AS buyer_user_id, sw.user_id AS seller_user_id,
       sb.status AS booking_status, sb.intent AS booking_intent,
       c.title AS service_title, COALESCE(o.name, '') AS organization_name
FROM service_escrows e
LEFT JOIN stablecoin_wallets bw ON bw.id = e.buyer_wallet_id
LEFT JOIN stablecoin_wallets sw ON sw.id = e.seller_wallet_id
JOIN service_bookings sb ON sb.id = e.booking_id
JOIN service_listing_meta sm ON sm.id = sb.listing_meta_id
JOIN contents c ON c.id = sm.content_id
LEFT JOIN organizations o ON o.id = sb.org_id
WHERE (sqlc.narg(state)::text IS NULL OR e.state = sqlc.narg(state)::text)
ORDER BY CASE WHEN e.state = 'disputed' THEN 0 ELSE 1 END, e.created_at DESC
LIMIT @limit_count OFFSET @offset_count;

-- name: CountServiceEscrowsAdmin :one
SELECT COUNT(*) FROM service_escrows e
WHERE (sqlc.narg(state)::text IS NULL OR e.state = sqlc.narg(state)::text);

-- name: GetServiceEscrowAdmin :one
SELECT e.*, bw.user_id AS buyer_user_id, sw.user_id AS seller_user_id,
       sb.status AS booking_status, sb.intent AS booking_intent,
       c.title AS service_title, COALESCE(o.name, '') AS organization_name
FROM service_escrows e
LEFT JOIN stablecoin_wallets bw ON bw.id = e.buyer_wallet_id
LEFT JOIN stablecoin_wallets sw ON sw.id = e.seller_wallet_id
JOIN service_bookings sb ON sb.id = e.booking_id
JOIN service_listing_meta sm ON sm.id = sb.listing_meta_id
JOIN contents c ON c.id = sm.content_id
LEFT JOIN organizations o ON o.id = sb.org_id
WHERE e.id = @id;
