package stablecoin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// ErrKillswitch is returned when the platform-wide delegated-signer halt is
// set (jc:stablecoin:signer_killswitch — §128.10 incident response).
var ErrKillswitch = errors.New("stablecoin: delegated-signer ops halted (killswitch)")

// ErrScopeExceeded marks a transfer that would exceed the onchain scope cap —
// mapped to a user-facing "daily limit reached" rather than a hard error.
var ErrScopeExceeded = errors.New("stablecoin: transfer exceeds delegated-signer scope")

// ErrWalletNotSettleable covers sender wallets missing an active delegated
// signer (provisioned-but-unregistered or suspended).
var ErrWalletNotSettleable = errors.New("stablecoin: sender wallet not settleable")

// ErrWalletSuspended marks ops attempted on a compliance-held wallet.
var ErrWalletSuspended = errors.New("stablecoin: wallet suspended")

// ErrUnknownRecipient rejects a delegated transfer to an address that is
// neither a member wallet nor a platform treasury — the application-level
// allowlist standing in for chain recipients until a dedicated fee signer
// warrants the chain-level scope (docs-confirmed: scope.recipients).
var ErrUnknownRecipient = errors.New("stablecoin: recipient not recognized")

// SettleInput is one in-app stablecoin spend (tip, purchase, creator share).
// The fee leg batches atomically into the same operation (§128.5).
type SettleInput struct {
	FromUserID  pgtype.UUID
	ToAddress   string // recipient member wallet, treasury hot, or escrow vault
	Asset       string
	AmountMinor int64
	FeeMinor    int64
	Idempotency string
	Reference   string
}

// Settle executes a delegated-signer transfer on behalf of a member —
// gated by the killswitch and the scope pre-check (the chain enforces the
// scope regardless; the pre-check exists for a clean UX error).
func (s *Service) Settle(ctx context.Context, in SettleInput) (TransferResult, error) {
	halted, err := s.killswitch(ctx)
	if err != nil {
		return TransferResult{}, fmt.Errorf("stablecoin: killswitch check: %w", err)
	}
	if halted {
		return TransferResult{}, ErrKillswitch
	}

	w, err := s.store.GetWalletByUser(ctx, in.FromUserID)
	if err != nil {
		return TransferResult{}, fmt.Errorf("stablecoin: sender wallet: %w", err)
	}
	if w == nil || w.Status != WalletStatusActive || w.DelegatedSigner == nil {
		return TransferResult{}, ErrWalletNotSettleable
	}

	// Application-level recipient allowlist — delegated ops may only reach
	// member wallets or platform treasury addresses. The delegated signer
	// could theoretically be pointed anywhere (no chain recipients on the
	// ops scope), so our API must never originate an unknown destination.
	if err := s.assertKnownRecipient(ctx, w.Chain, in.ToAddress); err != nil {
		return TransferResult{}, err
	}

	// Scope pre-check: today's settled volume for this asset must stay
	// under the registered daily cap (the chain enforces regardless — this
	// is the clean-UX path, mapped to a limit message not a hard error).
	capMinor := scopeCapFor(w.DelegatedSigner, in.Asset)
	if capMinor > 0 {
		spent, err := s.dailySettledMinor(ctx, w, in.Asset)
		if err != nil {
			return TransferResult{}, fmt.Errorf("stablecoin: scope check: %w", err)
		}
		if spent+in.AmountMinor+in.FeeMinor > capMinor {
			return TransferResult{}, fmt.Errorf("%w: daily cap %d minor", ErrScopeExceeded, capMinor)
		}
	}

	if in.AmountMinor <= 0 {
		return TransferResult{}, fmt.Errorf("stablecoin: settle amount must be positive")
	}

	// The fee leg lands on the hot treasury wallet (§128.5 — batched
	// atomically with the recipient leg).
	feeAddr := ""
	if in.FeeMinor > 0 {
		hot, err := s.store.GetTreasuryWallet(ctx, w.Chain, TreasuryHot)
		if err != nil {
			return TransferResult{}, fmt.Errorf("stablecoin: fee leg treasury: %w", err)
		}
		feeAddr = hot.Address
	}

	return s.provider.Transfer(ctx, w.Locator, TransferInput{
		Asset:         in.Asset,
		RecipientAddr: in.ToAddress,
		AmountMinor:   in.AmountMinor,
		FeeAddr:       feeAddr,
		FeeMinor:      in.FeeMinor,
		Idempotency:   in.Idempotency,
		Reference:     in.Reference,
		Signer:        w.DelegatedSigner.SignerRef,
	})
}

// assertKnownRecipient enforces the app-level destination allowlist:
// a member wallet address or a platform treasury wallet on this chain.
func (s *Service) assertKnownRecipient(ctx context.Context, chain, addr string) error {
	if !s.isKnownAddress(ctx, chain, addr) {
		return ErrUnknownRecipient
	}
	return nil
}

// isKnownAddress reports whether addr resolves to a receivable member
// wallet or a platform treasury wallet on this chain.
func (s *Service) isKnownAddress(ctx context.Context, chain, addr string) bool {
	if addr == "" {
		return false
	}
	// Member wallet — must be able to receive: active is fine, and a
	// provisioned (counterfactual) address can receive on Solana (deploy is
	// lazy); suspended is compliance-held and must reject.
	if w, err := s.store.GetWalletByAddress(ctx, addr); err == nil && w != nil &&
		(w.Status == WalletStatusActive || w.Status == WalletStatusProvisioned) {
		return true
	}
	for _, role := range []string{TreasuryHot, TreasuryCold} {
		if t, err := s.store.GetTreasuryWallet(ctx, chain, role); err == nil && t != nil && t.Address == addr {
			return true
		}
	}
	return false
}

// scopeCapFor returns the registered daily cap for an asset (0 = no scope).
func scopeCapFor(ds *DelegatedSigner, asset string) int64 {
	for _, sc := range ds.Scopes {
		if sc.Asset == asset {
			return sc.DailyCapMinor
		}
	}
	return 0
}

// dailySettledMinor sums today's out-volume for the asset via SQL
// aggregate — tips/purchases/withdrawals all count toward the scope
// window. UTC-day truncation matches the provider's 24h spending-limit
// interval closely enough for the UX pre-check (the chain enforces its
// own window regardless).
func (s *Service) dailySettledMinor(ctx context.Context, w *Wallet, asset string) (int64, error) {
	wid, err := pgUUID(w.ID)
	if err != nil {
		return 0, err
	}
	return s.store.SumOutByAssetSince(ctx, wid, asset, time.Now().UTC().Truncate(24*time.Hour))
}

// BuildMemberWithdrawal returns the signable op for
// POST /me/stablecoin-wallet/withdrawals. Japa.to cannot execute member
// withdrawals — the member's passkey signs; we only build and relay.
// The platform fee is collected post-confirmation by collectWithdrawalFee —
// a member-signed send can't carry a second delegated leg (§128.6).
func (s *Service) BuildMemberWithdrawal(ctx context.Context, userID pgtype.UUID, in WithdrawalInput) (SignableOp, error) {
	w, err := s.store.GetWalletByUser(ctx, userID)
	if err != nil {
		return SignableOp{}, fmt.Errorf("stablecoin: wallet: %w", err)
	}
	if w == nil || w.Status != WalletStatusActive {
		return SignableOp{}, ErrWalletNotSettleable
	}
	// §128.12: open backed-recovery obligations restrict only platform-mediated
	// settlement paths. They never freeze or debit existing self-custody funds;
	// the member can always move those externally with their passkey.
	if rs := s.recovery(); rs != nil {
		open, err := rs.HasOpenRecoveryCase(ctx, userID)
		if err != nil {
			return SignableOp{}, fmt.Errorf("stablecoin: recovery gate: %w", err)
		}
		if open {
			return SignableOp{}, ErrBackedRecoveryOpen
		}
	}

	// Withdrawal fee — gross-up is wrong here (member controls the send);
	// the fee leg is carved out of the signed amount (§128.6).
	bps := s.settings.GetIntOr(ctx, "stablecoin.withdrawal_fee_bps", 100)
	if in.FeeMinor == 0 && bps > 0 {
		in.FeeMinor = in.AmountMinor * int64(bps) / 10_000
	}
	return s.provider.BuildWithdrawal(ctx, w.Locator, in)
}

// collectWithdrawalFee settles the platform fee on a confirmed member
// withdrawal. The member-signed send can't carry a second leg (only the
// member signs), so the fee is collected via the delegated signer once the
// withdrawal lands — scope-capped, counted toward the same daily cap.
// Called by MirrorActivity on confirmed withdrawal rows.
func (s *Service) collectWithdrawalFee(ctx context.Context, w *Wallet, amountMinor int64, asset, txSig, counterAddr string) {
	// Only truly external sends incur the withdrawal fee. A counterparty
	// that resolves to a member wallet or treasury is a delegated op's leg
	// — it already paid (batched settle fee), and taxing the fee leg itself
	// would recursively charge a fee on the fee.
	if s.isKnownAddress(ctx, w.Chain, counterAddr) {
		return
	}
	bps := s.settings.GetIntOr(ctx, "stablecoin.withdrawal_fee_bps", 100)
	fee := amountMinor * int64(bps) / 10_000
	if fee <= 0 || w.DelegatedSigner == nil {
		return
	}
	// The killswitch gates every delegated-signer op — a direct provider
	// call here would bypass the incident-response halt. A deferred fee
	// is unrecovered (no retry queue) — error-level for alerting.
	if halted, err := s.killswitch(ctx); err != nil || halted {
		slog.Error("stablecoin: withdrawal fee deferred (killswitch/error) — uncollected",
			"sig", txSig, "fee", fee, "idempotency", txSig+":withdrawal_fee")
		return
	}
	hot, err := s.store.GetTreasuryWallet(ctx, w.Chain, TreasuryHot)
	if err != nil {
		slog.Warn("stablecoin: withdrawal fee — no hot treasury", "sig", txSig, "error", err)
		return
	}
	if _, err := s.provider.Transfer(ctx, w.Locator, TransferInput{
		Asset:         asset,
		RecipientAddr: hot.Address,
		AmountMinor:   fee,
		Idempotency:   txSig + ":withdrawal_fee",
		Reference:     "withdrawal_fee",
		Signer:        w.DelegatedSigner.SignerRef,
	}); err != nil {
		// Non-fatal but unrecovered: the member's send already landed, and
		// no retry exists — the idempotency key makes manual recovery
		// replay-safe. Error-level for alerting; ops replays per sig.
		slog.Error("stablecoin: withdrawal fee collection failed — uncollected fee",
			"sig", txSig, "fee", fee, "idempotency", txSig+":withdrawal_fee", "error", err)
	}
}

// RotateSignerScopes replaces an expiring delegated signer — scopes are
// immutable (§128.2), so renewal means registering a fresh scoped signer
// and dropping the old reference locally. Member-initiated only: both
// removal and registration carry the member's recovery-approval proof, so
// the caller must be the member ceremony (ActivateSigner) — never a cron.
// The prior registration is removed first (the signer ref is config-stable
// across rotations — removing after re-registration would delete the new
// scopes). A mid-rotation failure leaves delegation unregistered, which
// the member can always repair by re-running ActivateSigner.
func (s *Service) RotateSignerScopes(ctx context.Context, w *Wallet, memberAuth string) error {
	if w == nil {
		return fmt.Errorf("stablecoin: nil wallet")
	}
	if w.DelegatedSigner != nil && w.DelegatedSigner.SignerRef != "" {
		if err := s.provider.RemoveDelegatedSigner(ctx, w.Locator, w.DelegatedSigner.SignerRef); err != nil {
			return fmt.Errorf("stablecoin: remove prior signer: %w", err)
		}
	}
	return s.registerDelegatedSigner(ctx, w, memberAuth)
}
