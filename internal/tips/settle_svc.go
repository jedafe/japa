// settle_svc.go — §125 post-payment settlement and refund/clawback service
// paths, invoked by the worker tasks tips:settle_fiat and tips:clawback plus
// the admin refund route.
package tips

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"

	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/wallet"

	"github.com/jackc/pgx/v5/pgtype"
)

type recoveryResolutionKey struct{}

// WithRecoveryResolutionDisabled marks operator-driven retries. The wallet
// recovery service then owns the resolve+audit write atomically instead of
// this lower-level clawback path closing the case first.
func WithRecoveryResolutionDisabled(ctx context.Context) context.Context {
	return context.WithValue(ctx, recoveryResolutionKey{}, true)
}

func recoveryResolutionDisabled(ctx context.Context) bool {
	v, _ := ctx.Value(recoveryResolutionKey{}).(bool)
	return v
}

// NotificationCreator dispatches tip.received notifications — satisfied by
// *notifications.Service.
type NotificationCreator interface {
	CreateNotification(ctx context.Context, recipientID pgtype.UUID, nType, actorType string, actorID pgtype.UUID, subjectType string, subjectID pgtype.UUID, title, body, actionURL string) error
}

// SettleFiatTip converts a succeeded donation payment into recipient credits:
// gross = fiat_amount / 10^exp × credits_per_unit; net = gross − fee.
// Idempotent — the store no-ops on an already-completed tip. paymentID is the
// §17 payment that triggered settlement; it repairs tip.payment_id when the
// create-time attach raced/failed.
func (s *Service) SettleFiatTip(ctx context.Context, tipID, paymentID pgtype.UUID) error {
	tip, err := s.store.getTip(ctx, tipID)
	if err != nil {
		return err
	}
	if tip.Status == StatusCompleted {
		return nil
	}
	// 'failed' is revive-allowed: the sweep fails pending tips past the
	// checkout TTL, but a payment can still succeed afterwards (manual
	// transfer confirmed days late, provider webhook replay). The payment
	// succeeded — the donor paid — so the tip must settle, not strand as
	// failed with money taken and no credits issued. 'settling' is the
	// claim state a retried task re-enters through.
	if tip.Status == StatusRefunded {
		return nil // refund won the settlement hold; delayed task is cancelled
	}
	if tip.Status != StatusPending && tip.Status != StatusFailed && tip.Status != StatusSettling {
		return ErrInvalidStatus
	}

	// The triggering payment must be this tip's own §17 row — the
	// payment's purpose_id names the tip, the tip's payment_id is the
	// authoritative back-reference. Refuse cross-rail or mismatched links
	// (defense-in-depth: donation payments are only minted by
	// createFiatTip, which owns the link).
	if !fiatMethods[tip.Method] {
		return ErrInvalidStatus
	}
	if tip.PaymentID.Valid && paymentID.Valid && tip.PaymentID != paymentID {
		return ErrInvalidStatus
	}

	walletOwner, err := s.walletOwnerFor(ctx, tip)
	if err != nil {
		return err
	}

	// Net was quoted at create — settle exactly what the sender was promised.
	// Rows predating quote-at-create (net=0, e.g. legacy pending tips) fall
	// back to the live rate so they still settle.
	net := tip.NetCredits
	if net == 0 && tip.FiatAmount != nil && tip.FiatCurrency != nil {
		cur, err := s.store.getCurrencyByCode(ctx, *tip.FiatCurrency)
		if err != nil {
			return fmt.Errorf("resolving currency %s: %w", *tip.FiatCurrency, err)
		}
		exp := currencyExponent(*tip.FiatCurrency)
		div := int64(1)
		for i := 0; i < exp; i++ {
			div *= 10
		}
		gross := int64(math.Round(float64(*tip.FiatAmount) * cur.CreditsPerUnit / float64(div)))
		fee := gross * int64(s.feePercent(ctx)) / 100
		net = gross - fee
		if net < 1 {
			// Legacy rows only reach here when the stored quote is 0 —
			// the donor paid real money, so settle the 1-credit floor
			// rather than a zero-credit tip.
			net = 1
		}
	}

	// Claim last, immediately before the settle route: pending/failed →
	// 'settling' atomically excludes racing refunds/sweeps (they only touch
	// 'pending') while the onchain leg runs outside any DB tx. Resolvable
	// failures above (owner lookup, rate resolution) keep the tip 'pending'
	// for the TTL sweep rather than parking it in 'settling'. A terminal
	// state (completed/refunded) means a prior attempt already finished —
	// idempotent no-op.
	claimed, err := s.store.claimTipSettle(ctx, tipID)
	if err != nil {
		return fmt.Errorf("claiming tip: %w", err)
	}
	if !claimed {
		return nil
	}

	// §128: when the stablecoin rail is live a fiat tip settles to the
	// recipient's backed wallet — real money never mints bonus credits.
	// The settler auto-provisions an absent wallet (counterfactual,
	// costs nothing dormant); done=false only means there is no member
	// wallet at all (platform recipient / zero-value row), where the
	// bookkeeping settle just marks the tip complete. A backed-path
	// error is retryable (killswitch, suspended, provider transient) —
	// never fall back or the tip could settle twice.
	if s.backedSettler != nil && s.features != nil && s.features.IsEnabled(ctx, "feature.stablecoin_wallet") {
		done, err := s.backedSettler.SettleTipBacked(ctx, tipID, walletOwner, net)
		if err != nil {
			return err
		}
		if done {
			if err := s.store.settleTip(ctx, tipID, net, "backed"); err != nil {
				return err
			}
			if !tip.PaymentID.Valid && paymentID.Valid {
				if err := s.store.attachTipPayment(ctx, tipID, paymentID, ""); err != nil {
					slog.Warn("tips: failed to repair payment link", "tip_id", tipID.String(), "error", err)
				}
			}
			s.emitActivity(ctx, tip.SenderUserID, wallet.ActivityKeyTipSent, "tip:"+tipID.String())
			s.notifyReceived(ctx, tipID)
			return nil
		}
	}

	if err := s.store.settleFiatTip(ctx, tipID, net, walletOwner); err != nil {
		return err
	}
	if !tip.PaymentID.Valid && paymentID.Valid {
		if err := s.store.attachTipPayment(ctx, tipID, paymentID, ""); err != nil {
			slog.Warn("tips: failed to repair payment link", "tip_id", tipID.String(), "error", err)
		}
	}
	// ADR-136: the sender earns tip.sent points for settling a fiat tip.
	s.emitActivity(ctx, tip.SenderUserID, wallet.ActivityKeyTipSent, "tip:"+tipID.String())

	s.notifyReceived(ctx, tipID)
	return nil
}

// FailTip marks a pending tip failed — the payment-failed/expired branch of
// the fiat lifecycle. Idempotent: only pending rows transition. The failing
// payment must be the tip's own §17 row (payment_id back-reference) and the
// tip must be a fiat-method row — onchain tips settle through
// tips:settle_stablecoin and are owned by the TTL sweep, never by payment
// webhooks.
func (s *Service) FailTip(ctx context.Context, tipID, paymentID pgtype.UUID) error {
	tip, err := s.store.getTip(ctx, tipID)
	if err != nil {
		return err
	}
	if !fiatMethods[tip.Method] || (tip.PaymentID.Valid && tip.PaymentID != paymentID) {
		return ErrInvalidStatus
	}
	return s.store.failTip(ctx, tipID)
}

// MarkStablecoinSettled closes an onchain-settled tip — called by the
// stablecoin worker after tips:settle_stablecoin lands the delegated-signer
// transfer. Reuses the conditional settleTip update (pending/failed/
// settling → completed) so a refund racing the settle can't be
// resurrected. txSig is
// the executed signature — kept in the seam for a future settlement-trail
// column; the stablecoin mirror already records it onchain-side.
func (s *Service) MarkStablecoinSettled(ctx context.Context, tipID pgtype.UUID, _ string) error {
	tip, err := s.store.getTip(ctx, tipID)
	if err != nil {
		return err
	}
	if tip.Status == StatusCompleted {
		return nil // replay — already closed
	}
	if err := s.store.settleTip(ctx, tipID, tip.NetCredits, "backed"); err != nil {
		return err
	}
	// The recipient's money actually arrived — same tip.sent points +
	// tip.received notify the credits/fiat settle paths emit
	// (fire-and-forget).
	s.emitActivity(ctx, tip.SenderUserID, wallet.ActivityKeyTipSent, "tip:"+tipID.String())
	s.notifyReceived(ctx, tipID)
	return nil
}

// ClaimTipSettle exposes the pending/failed → settling claim to other
// modules (the stablecoin settle task claims through tipReader) — false
// means the tip already reached a terminal state and must not be sent.
func (s *Service) ClaimTipSettle(ctx context.Context, tipID pgtype.UUID) (bool, error) {
	return s.store.claimTipSettle(ctx, tipID)
}

// ClawbackTip reverses a settled tip's recipient credits and marks it
// refunded — the §125 refund path (payment refunded upstream or admin).
// A valid paymentID marks the webhook path: the refunded payment must be
// the tip's own §17 row (payment_id back-reference) and the tip a
// fiat-method row, so a stray refunded payment can't debit an unrelated
// recipient. The admin refund path passes the tip's stored payment_id —
// invalid for credits/stablecoin rows — and skips the gate.
func (s *Service) ClawbackTip(ctx context.Context, tipID, paymentID pgtype.UUID) error {
	tip, err := s.store.getTip(ctx, tipID)
	if err != nil {
		return err
	}
	if paymentID.Valid && (!fiatMethods[tip.Method] || (tip.PaymentID.Valid && tip.PaymentID != paymentID)) {
		return ErrInvalidStatus
	}
	if tip.Status == StatusRefunded {
		return nil
	}
	if tip.Status == StatusPending {
		// Refund arrived before settlement — nothing to claw back, just
		// mark refunded so the refund webhook doesn't retry forever. The
		// flip is conditional on 'pending': if a settlement committed
		// between our read and this UPDATE the row is 'completed' and must
		// take the clawback path below, not a status overwrite that would
		// strand the recipient credit.
		n, err := s.store.refundPendingTip(ctx, tipID)
		if err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
		tip, err = s.store.getTip(ctx, tipID)
		if err != nil {
			return err
		}
		if tip.Status == StatusRefunded {
			return nil
		}
	}
	if tip.Status != StatusCompleted {
		return ErrInvalidStatus
	}
	walletOwner, err := s.walletOwnerFor(ctx, tip)
	if err != nil {
		return err
	}
	// A fiat-backed tip already moved real USD-token value from treasury to
	// the recipient wallet. There is no credits ledger entry to claw back;
	// the refund instead opens a durable backed-recovery obligation that is
	// satisfied by netting future platform-controlled inflows. Recording it
	// before the status flip keeps the webhook retryable if persistence fails.
	if tip.SettledVia == "backed" && fiatMethods[tip.Method] && tip.NetCredits > 0 {
		if s.backedRecovery == nil {
			return errors.New("tips: backed recovery seam not configured")
		}
		if err := s.backedRecovery.RecordBackedTipRefund(ctx, tipID, paymentID); err != nil {
			return fmt.Errorf("recording backed tip recovery: %w", err)
		}
	}
	if err := s.store.clawbackTip(ctx, tipID, walletOwner); err != nil {
		// A blocked clawback must remain visible after the Asynq retry budget is
		// exhausted. Persist/refresh the operator recovery case outside the
		// rolled-back ledger transaction, keyed by the tip.
		if walletOwner.Valid && tip.NetCredits > 0 && errors.Is(err, errpkg.ErrInsufficientBalance) && s.recovery != nil {
			_ = s.recovery.RecordWalletRecoveryCase(ctx, walletOwner, "tip_clawback", tipID, tip.NetCredits,
				"tip clawback exceeds recipient credit balance", map[string]any{"payment_id": paymentID.String(), "tip_id": tipID.String()})
		}
		return err
	}
	// A successful automatic retry closes any previously opened operator case.
	if !recoveryResolutionDisabled(ctx) && s.recovery != nil {
		_ = s.recovery.ResolveWalletRecoveryCaseBySource(ctx, "tip_clawback", tipID, pgtype.UUID{}, "reversal completed")
	}
	// The recipient's wallet was debited — they must know why, especially
	// when the clawback reverses credits they may already have spent.
	s.notifyClawback(ctx, tip, walletOwner)
	return nil
}

// notifyClawback tells the wallet owner their tip was refunded/clawed back.
// Synchronous single insert is fine — this path runs from a worker task or
// an admin action, not a latency-sensitive send.
func (s *Service) notifyClawback(ctx context.Context, tip gen.Tip, walletOwner pgtype.UUID) {
	if s.clawNotifier == nil || !walletOwner.Valid {
		return
	}
	if err := s.clawNotifier.CreateNotification(ctx, walletOwner,
		"tip.refunded", "system", pgtype.UUID{},
		"tip", tip.ID,
		"Tip refunded",
		"A tip you received was refunded and the credits were removed from your wallet.",
		"/me/tips"); err != nil {
		slog.Warn("tips: clawback notification failed", "tip_id", tip.ID.String(), "error", err)
	}
}

// AdminRefundTip is the admin moderation path — tips.moderate is enforced at
// the route layer. For fiat tips the donor's payment is refunded provider-side
// first (§17 CreateRefund, which marks the payment refunded and enqueues the
// webhook reversal — the clawback here is the idempotent immediate version of
// that hook); for wallet/OC tips only the ledger clawback runs. Every call
// writes an audit_logs row.
func (s *Service) AdminRefundTip(ctx context.Context, tipID, adminID pgtype.UUID) error {
	tip, err := s.store.getTip(ctx, tipID)
	if err != nil {
		return err
	}
	// Provider-side refund first: without it the donor loses the fiat AND the
	// recipient's credits are clawed back — the platform would keep both.
	// Pending tips get a best-effort attempt too: a payment may have succeeded
	// before the settle task ran (it DLQs harmlessly once the tip is refunded).
	// A failed attempt on a pending tip means the payment was never
	// chargeable — the clawback below is still the right local action.
	if IsFiatMethod(tip.Method) && tip.PaymentID.Valid && tip.Status != StatusRefunded && s.refunder == nil {
		// Belt-and-suspenders: an un-wired refunder must not silently
		// reproduce the clawback-without-donor-refund asymmetry.
		if tip.Status == StatusCompleted {
			return errors.New("tips: payment refunder seam not configured")
		}
		slog.Warn("tips: refund without provider refund — refunder seam not wired", "tip_id", tipID.String())
	}
	if IsFiatMethod(tip.Method) && tip.PaymentID.Valid && tip.Status != StatusRefunded && s.refunder != nil {
		amount := int64(0)
		if tip.FiatAmount != nil {
			amount = *tip.FiatAmount
		}
		if err := s.refunder.RefundPayment(ctx, tip.PaymentID.String(), amount, "admin tip refund"); err != nil {
			if tip.Status == StatusCompleted {
				return fmt.Errorf("provider refund for tip %s: %w", tipID.String(), err)
			}
			slog.Warn("tips: provider refund skipped for pending tip", "tip_id", tipID.String(), "error", err)
		}
	}
	if err := s.ClawbackTip(ctx, tipID, tip.PaymentID); err != nil {
		return err
	}
	if err := s.store.insertAuditLog(ctx, adminID, "tips.admin_refund", "tip", tipID.String(),
		fmt.Sprintf(`{"tip_id":%q,"method":%q,"status":%q}`, tipID.String(), tip.Method, tip.Status)); err != nil {
		slog.Warn("tips: refund audit log failed", "tip_id", tipID.String(), "error", err)
	}
	return nil
}

// walletOwnerFor resolves which user's credits wallet receives a settlement —
// the recipient user, or the org's current owner. Platform tips have no wallet.
func (s *Service) walletOwnerFor(ctx context.Context, tip gen.Tip) (pgtype.UUID, error) {
	switch tip.RecipientType {
	case RecipientUser:
		return tip.RecipientUserID, nil
	case RecipientOrganization:
		// recipient_wallet_user_id snapshots the owner who received the
		// credits — clawback must debit that wallet, not whoever owns the
		// org now. Fall back to live resolution for rows written before
		// the snapshot column existed.
		if tip.RecipientWalletUserID.Valid {
			return tip.RecipientWalletUserID, nil
		}
		return s.store.getOrgOwnerID(ctx, tip.RecipientOrganizationID)
	case RecipientSpace:
		// recipient_user_id snapshots the space owner who received the
		// credits — clawback must debit the same wallet, not whoever owns
		// the space now. Fall back to live resolution for robustness.
		if tip.RecipientUserID.Valid {
			return tip.RecipientUserID, nil
		}
		return s.store.getSpaceTipOwner(ctx, tip.RecipientSpaceID)
	case RecipientPlatform:
		return pgtype.UUID{}, nil
	default:
		return pgtype.UUID{}, errors.New("unknown recipient type")
	}
}

// currencyExponent maps ISO-4217 minor-unit exponents (default 2). The
// exponent-0 and exponent-3 lists cover every active ISO currency whose
// minor unit differs from ×100 — a missing entry would convert 10–100× off.
// currencyExponent delegates to the shared ISO-4217 table in wallet —
// single source for minor-unit exponents across wallet + tips conversion.
func currencyExponent(code string) int {
	return wallet.CurrencyExponent(code)
}

// NotifyTipReceived is the tips:notify_received task handler — dispatches the
// billing-category tip.received notification to the recipient (or org owner).
func (s *Service) NotifyTipReceived(ctx context.Context, tipID pgtype.UUID, notify NotificationCreator) error {
	tip, err := s.store.getTip(ctx, tipID)
	if err != nil {
		return err
	}
	recipient, err := s.walletOwnerFor(ctx, tip)
	if err != nil {
		return err
	}
	if !recipient.Valid || notify == nil {
		return nil
	}
	amount := tipDisplayAmount(tip)
	sender := senderName(tip)
	if sender == "" {
		sender = "A member"
	}
	title := fmt.Sprintf("%s tipped you %s", sender, amount)
	// The body continues the title as a readable caption in both the bell
	// and the email card: post context first, then the sender's note in
	// quotes so it is clear whose words they are.
	var bodyParts []string
	// §125 payload — content title when the tip is content-anchored.
	if tip.ContentID.Valid {
		if ct, err := s.store.getContentTitle(ctx, tip.ContentID); err == nil && ct != "" {
			bodyParts = append(bodyParts, fmt.Sprintf("For your post %q", ct))
		}
	}

	if tip.Message != nil && *tip.Message != "" {
		bodyParts = append(bodyParts, fmt.Sprintf("%q", *tip.Message))
	}

	body := strings.Join(bodyParts, " — ")
	actionURL := "/me/tips"

	// Anonymous tips keep the sender identity out of the notification actor —
	// the actor field is exposed to notification renderers and would leak it.
	var actorID pgtype.UUID
	if !tip.IsAnonymous {
		actorID = tip.SenderUserID
	}
	return notify.CreateNotification(ctx, recipient, "tip.received", "user", actorID, "tip", tip.ID, title, body, actionURL)
}

// tipDisplayAmount renders a human amount for notifications — minor units
// are converted with the ISO-4217 exponent (JPY has no cents).
func tipDisplayAmount(tip gen.Tip) string {
	switch {
	case tip.Method == MethodCredits || tip.Method == MethodStablecoin:
		// The onchain rail is credits-denominated — same display unit.
		return fmt.Sprintf("%d credits", tip.CreditsAmount)
	case tip.FiatAmount != nil && tip.FiatCurrency != nil:
		exp := currencyExponent(*tip.FiatCurrency)
		return fmt.Sprintf("%.*f %s", exp, float64(*tip.FiatAmount)/math.Pow(10, float64(exp)), *tip.FiatCurrency)
	default:
		return "a tip"
	}
}

// SweepStalePending fails pending tips past tips.pending_ttl_hours whose
// payment can no longer charge the donor — the TTL janitor for abandoned
// checkouts (default 48h; provider sessions die well before that).
func (s *Service) SweepStalePending(ctx context.Context) error {
	hours := int32(48)
	if s.settings != nil {
		if h := s.settings.GetIntOr(ctx, "tips.pending_ttl_hours", 48); h > 0 {
			h = min(h, math.MaxInt32)
			hours = int32(h) // #nosec G115 -- clamped to MaxInt32 above
		}
	}
	ids, err := s.store.listStalePendingTips(ctx, hours, 500)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.store.failTip(ctx, id); err != nil {
			slog.Warn("tips: stale sweep failTip", "tip_id", id.String(), "error", err)
		}
	}
	return nil
}
