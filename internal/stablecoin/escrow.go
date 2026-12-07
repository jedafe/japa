package stablecoin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// Escrow orchestration for §111/§114 service bookings — per-order Squads
// 2-of-3 multisig vault (buyer, seller, platform-arbiter; threshold 2).
// Deferred capture and treasury-held escrow are rejected (ADR-140).
//
// State machine: funding → funded → release_pending/refund_pending →
// released/refunded, with disputed branching to arbiter resolution. Pending
// states mean authorization exists but no executed chain signature has been
// proven; released/refunded are terminal proof states. Ghosted buyers: seller + arbiter release after
// stablecoin.escrow_confirm_hours (stablecoin:escrow_timeout).

// ErrEscrowState marks transitions that violate the state machine.
var ErrEscrowState = errors.New("stablecoin: invalid escrow state transition")

// ErrEscrowParty marks a caller who is not buyer/seller on the escrow.
var ErrEscrowParty = errors.New("stablecoin: caller is not a party to this escrow")

// ErrEscrowProof marks a state claim whose chain proof is not visible to the
// provider yet (or does not match the escrow vault/amount). Callers may retry
// after provider indexing catches up; the registry must not advance on trust.
var ErrEscrowProof = errors.New("stablecoin: chain proof unavailable")

// EscrowSetup is what the client needs to create the Squads vault — the
// PDA is derived client-side (createKey + members + threshold), then
// registered back via RegisterEscrowVault.
type EscrowSetup struct {
	EscrowID       string `json:"escrow_id"`
	BookingID      string `json:"booking_id"`
	Chain          string `json:"chain"`
	Threshold      int    `json:"threshold"`
	BuyerAddress   string `json:"buyer_address"`
	SellerAddress  string `json:"seller_address"`
	SellerUserID   string `json:"seller_user_id,omitempty"`
	ArbiterAddress string `json:"arbiter_address"`
	Asset          string `json:"asset"`
	AmountMinor    int64  `json:"amount_minor"`
	FeeMinor       int64  `json:"fee_minor"`
}

// PrepareEscrow resolves the booking parties into wallet addresses and
// returns the vault-creation parameters. Idempotent per booking — a second
// call returns the existing escrow's setup.
func (s *Service) PrepareEscrow(ctx context.Context, bookingID pgtype.UUID, callerUserID pgtype.UUID, asset string) (*EscrowSetup, error) {
	if existing, err := s.store.GetEscrowByBooking(ctx, bookingID); err == nil && existing != nil {
		// Idempotent re-prepare — but the party gate still applies: the
		// setup response leaks both parties' wallet addresses and amounts.
		if err := s.partyTo(ctx, existing, callerUserID); err != nil {
			return nil, err
		}
		return s.setupFor(ctx, existing)
	} else if err != nil && !errors.Is(err, ErrEscrowNotFound) {
		return nil, fmt.Errorf("stablecoin: escrow lookup: %w", err)
	}

	b, err := s.store.GetServiceBooking(ctx, bookingID)
	if err != nil {
		return nil, fmt.Errorf("stablecoin: booking: %w", err)
	}
	// Only a booking party may open the escrow — and only once the provider
	// has accepted (pending bookings have no committed counterparties;
	// cancelled/declined/disputed/refunded are terminal for escrow).
	if callerUserID.String() != b.BookerUserID && callerUserID.String() != b.SellerUserID {
		return nil, ErrEscrowParty
	}
	if b.Status != "confirmed" {
		return nil, fmt.Errorf("%w: booking %s", ErrEscrowState, b.Status)
	}
	// Escrow carries money only for paying booking rows. Mentorship inquiries
	// are explicitly unpaid (§102); inquiry/external purchase modes do not use
	// the vault checkout. `full` is the only escrow purchase mode; legacy `paid`
	// rows already collect the platform fee through §17 and must not be
	// double-charged in the vault. The feature flag is enforced at the route surface.
	if b.Intent != "booking" || b.PurchaseMode != "full" {
		return nil, fmt.Errorf("%w: %s/%s booking is not escrow-eligible", ErrEscrowState, b.Intent, b.PurchaseMode)
	}
	var buyerUID, sellerUID pgtype.UUID
	if err := buyerUID.Scan(b.BookerUserID); err != nil {
		return nil, fmt.Errorf("stablecoin: booking buyer: %w", err)
	}
	if err := sellerUID.Scan(b.SellerUserID); err != nil {
		return nil, fmt.Errorf("stablecoin: booking seller: %w", err)
	}
	buyer, err := s.store.GetWalletByUser(ctx, buyerUID)
	if err != nil {
		return nil, fmt.Errorf("stablecoin: buyer wallet: %w", err)
	}
	seller, err := s.store.GetWalletByUser(ctx, sellerUID)
	if err != nil {
		return nil, fmt.Errorf("stablecoin: seller wallet: %w", err)
	}
	// Unprovisioned parties can't escrow — booking doesn't require a wallet,
	// so either side may have never opened the wallet surface.
	if buyer == nil || seller == nil {
		return nil, ErrWalletNotFound
	}
	// Compliance-held wallets can't escrow — a suspended party may not open
	// new money movement (mirrors the settle-side recipient allowlist).
	if buyer.Status == WalletStatusSuspended || seller.Status == WalletStatusSuspended {
		return nil, ErrWalletSuspended
	}
	if asset == "" {
		asset = AssetUSDC
	}
	if ok := func() bool {
		for _, a := range s.assetList(ctx) {
			if a == asset {
				return true
			}
		}
		return false
	}(); !ok {
		return nil, fmt.Errorf("%w: unsupported asset %s", ErrEscrowState, asset)
	}

	// The arbiter must be a real key before any vault is created — an empty
	// ref would build a 2-of-3 that can never resolve a dispute or timeout.
	if s.arbiterAddress(ctx) == "" {
		return nil, fmt.Errorf("stablecoin: escrow_arbiter_ref unset")
	}

	// Platform share on the release (§128.8) — computed at prepare-time so
	// all parties see the split before funding. The booking prices in fiat
	// minor (payments.amount convention); the escrow settles in USD-token
	// minor — convert the total first, then split in minor so the legs
	// stay proportional.
	usdTotal, err := s.fiatToUsdMinor(ctx, b.TotalPrice, b.FeeCurrency)
	if err != nil {
		return nil, err
	}
	shareBps := s.settings.GetIntOr(ctx, "stablecoin.platform_share_bps", 1500)
	fee := usdTotal * int64(shareBps) / 10_000
	if usdTotal <= 0 || fee < 0 || fee >= usdTotal {
		return nil, fmt.Errorf("%w: booking amount %d / fee %d", ErrEscrowState, usdTotal, fee)
	}

	e, err := s.store.InsertEscrow(ctx, Escrow{
		BookingID:      b.ID,
		BuyerWalletID:  buyer.ID,
		SellerWalletID: seller.ID,
		VaultAddress:   "pending:" + bookingID.String(), // client derives real PDA
		Asset:          asset,
		AmountMinor:    usdTotal - fee,
		FeeMinor:       fee,
	})
	if err != nil {
		return nil, err
	}
	return s.setupFor(ctx, e)
}

func (s *Service) setupFor(ctx context.Context, e *Escrow) (*EscrowSetup, error) {
	buyer, err := s.walletByID(ctx, e.BuyerWalletID)
	if err != nil {
		return nil, err
	}
	seller, err := s.walletByID(ctx, e.SellerWalletID)
	if err != nil {
		return nil, err
	}
	arbiter := s.arbiterAddress(ctx)
	return &EscrowSetup{
		EscrowID:       e.ID,
		BookingID:      e.BookingID,
		Chain:          s.settings.GetStringOr(ctx, "stablecoin.network", "solana"),
		Threshold:      2, // §128 fixes the buyer+seller+arbiter quorum at 2-of-3.
		BuyerAddress:   buyer.Address,
		SellerAddress:  seller.Address,
		SellerUserID:   seller.UserID,
		ArbiterAddress: arbiter,
		Asset:          e.Asset,
		AmountMinor:    e.AmountMinor,
		FeeMinor:       e.FeeMinor,
	}, nil
}

// walletByID resolves a wallet row by its domain ID — escrow rows store
// wallet row IDs, not user IDs.
func (s *Service) walletByID(ctx context.Context, walletID string) (*Wallet, error) {
	id, err := pgUUID(walletID)
	if err != nil {
		return nil, err
	}
	return s.store.GetWalletByID(ctx, id)
}

// arbiterAddress is the platform's escrow-arbiter public key — a separate
// operational key from the delegated signer, so arbiter compromise can't
// spend member funds (§128.5).
func (s *Service) arbiterAddress(ctx context.Context) string {
	return s.settings.GetStringOr(ctx, "stablecoin.escrow_arbiter_ref", "")
}

// partyTo checks the caller is buyer or seller on the escrow — every
// member-side escrow mutation goes through this gate.
func (s *Service) partyTo(ctx context.Context, e *Escrow, callerUserID pgtype.UUID) error {
	buyer, bErr := s.walletByID(ctx, e.BuyerWalletID)
	seller, sErr := s.walletByID(ctx, e.SellerWalletID)
	if bErr != nil || sErr != nil {
		return ErrEscrowParty
	}
	if buyer.UserID != callerUserID.String() && seller.UserID != callerUserID.String() {
		return ErrEscrowParty
	}
	return nil
}

// RegisterEscrowVault records the client-derived Squads PDA after the
// vault exists onchain — caller must be a booking party.
func (s *Service) RegisterEscrowVault(ctx context.Context, escrowID pgtype.UUID, callerUserID pgtype.UUID, vaultAddr string) error {
	e, err := s.store.GetEscrow(ctx, escrowID)
	if err != nil {
		return err
	}
	if e == nil {
		return ErrEscrowNotFound
	}
	if err := s.partyTo(ctx, e, callerUserID); err != nil {
		return err
	}
	if e.State != EscrowFunding {
		return fmt.Errorf("%w: %s", ErrEscrowState, e.State)
	}
	// Reject placeholder-shaped or implausibly short values — a malformed
	// vault address would strand the funding flow later.
	if strings.HasPrefix(vaultAddr, "pending:") || len(vaultAddr) < 32 || strings.ContainsAny(vaultAddr, " 	\n") {
		return fmt.Errorf("%w: invalid vault address", ErrEscrowState)
	}
	// A real vault is already registered — same address is an idempotent
	// no-op, a different one is rejected: the Squads PDA encodes the member
	// set (buyer/seller/arbiter), so swapping it mid-flight could point
	// funding at a vault without the platform arbiter.
	if e.VaultAddress != "" && !strings.HasPrefix(e.VaultAddress, "pending:") {
		if e.VaultAddress == vaultAddr {
			return nil
		}
		return fmt.Errorf("%w: vault already registered", ErrEscrowState)
	}
	return s.store.SetEscrowVaultAddress(ctx, escrowID, vaultAddr)
}

// ConfirmEscrowFunded marks the vault funded — the buyer's passkey-signed
// funding tx landed (verified via the mirrored onchain event / client sig).
// Sets the buyer confirmation deadline.
func (s *Service) ConfirmEscrowFunded(ctx context.Context, escrowID pgtype.UUID, callerUserID pgtype.UUID, fundedSig string) error {
	e, err := s.store.GetEscrow(ctx, escrowID)
	if err != nil {
		return err
	}
	if e == nil {
		return ErrEscrowNotFound
	}
	if e.State != EscrowFunding {
		return fmt.Errorf("%w: %s", ErrEscrowState, e.State)
	}
	// Funding is the buyer's passkey-signed transfer. A seller must not be
	// able to move the row into funded with an unrelated/fabricated sig.
	buyer, err := s.walletByID(ctx, e.BuyerWalletID)
	if err != nil {
		return err
	}
	if buyer.UserID != callerUserID.String() {
		return ErrEscrowParty
	}
	// A claim with no signature is no claim at all — and without a real
	// vault there is nowhere for funding to have landed.
	if fundedSig == "" {
		return fmt.Errorf("%w: funding signature required", ErrEscrowState)
	}
	if strings.HasPrefix(e.VaultAddress, "pending:") {
		return fmt.Errorf("%w: vault not registered", ErrEscrowState)
	}
	// Verify the funding tx is visible to the provider before trusting the
	// client-reported signature. A found sig must pay THIS vault at the
	// full amount. Provider lag is retried by the client rather than
	// converting an unproven claim into a funded escrow.
	events, err := s.providerActivity(ctx, buyer.Locator, 3)
	if err != nil {
		return fmt.Errorf("%w: funding lookup: %v", ErrEscrowProof, err)
	}
	seen := false
	for _, ev := range events {
		if ev.TxSignature != fundedSig {
			continue
		}
		seen = true
		if ev.CounterAddr != "" && ev.CounterAddr != e.VaultAddress {
			return fmt.Errorf("%w: funding sig pays %s, not vault %s", ErrEscrowState, ev.CounterAddr, e.VaultAddress)
		}
		if ev.AmountMinor > 0 && ev.AmountMinor < e.AmountMinor+e.FeeMinor {
			return fmt.Errorf("%w: funding sig covers %d minor, vault needs %d", ErrEscrowState, ev.AmountMinor, e.AmountMinor+e.FeeMinor)
		}
		break
	}
	if !seen {
		return fmt.Errorf("%w: funding signature %s not visible", ErrEscrowProof, fundedSig)
	}
	// The buyer confirmation window opens at funding — after it lapses the
	// escrow_timeout task releases seller+arbiter (ghosted-buyer path).
	hours := s.settings.GetIntOr(ctx, "stablecoin.escrow_confirm_hours", 72)
	deadline := time.Now().Add(time.Duration(hours) * time.Hour)
	return s.store.SetEscrowStateIfCurrent(ctx, escrowID, []string{EscrowFunding}, EscrowFunded, fundedSig, "", nil, &deadline)
}

// ConfirmRelease is the buyer-side delivery confirmation. With no executed
// signature it records the buyer's seller-release authorization and parks the
// escrow in release_pending. Once authorization exists, either party may
// report the executed signature — the timeout path is signed by seller +
// arbiter, so seller-side completion must be possible. Terminal release still
// requires provider-visible chain proof.
func (s *Service) ConfirmRelease(ctx context.Context, escrowID pgtype.UUID, callerUserID pgtype.UUID, releaseSig string) error {
	e, err := s.store.GetEscrow(ctx, escrowID)
	if err != nil {
		return err
	}
	if e == nil {
		return ErrEscrowNotFound
	}
	if e.State == EscrowReleasePending {
		if err := s.partyTo(ctx, e, callerUserID); err != nil {
			return err
		}
		if releaseSig == "" {
			return nil // authorization already recorded — execution still pending
		}
		return s.ReleaseEscrow(ctx, escrowID, e.ArbiterDecision, releaseSig)
	}
	buyer, err := s.walletByID(ctx, e.BuyerWalletID)
	if err != nil {
		return err
	}
	if buyer.UserID != callerUserID.String() {
		return ErrEscrowParty
	}
	// Strict: a disputed escrow can only resolve through arbiter ruling —
	// the buyer must not release unilaterally once a dispute is open.
	if e.State != EscrowFunded {
		return fmt.Errorf("%w: %s", ErrEscrowState, e.State)
	}
	decision := &ArbiterDecision{
		ReleasedTo: "seller",
		DecidedBy:  callerUserID.String(),
		DecidedAt:  time.Now().UTC(),
		Note:       "buyer confirmed delivery",
	}
	if releaseSig != "" {
		return s.ReleaseEscrow(ctx, escrowID, decision, releaseSig)
	}
	return s.store.SetEscrowStateIfCurrent(ctx, escrowID, []string{EscrowFunded}, EscrowReleasePending, "", "", decision, nil)
}

// RequestEscrowRefund is the symmetric voluntary-refund path. Either party
// may record the refund authorization; execution still requires the Squads
// 2-of-3 ceremony (party + arbiter), and refunded becomes terminal only when
// the executed signature is supplied or mirrored.
func (s *Service) RequestEscrowRefund(ctx context.Context, escrowID pgtype.UUID, callerUserID pgtype.UUID, releaseSig, note string) error {
	e, err := s.store.GetEscrow(ctx, escrowID)
	if err != nil {
		return err
	}
	if e == nil {
		return ErrEscrowNotFound
	}
	if err := s.partyTo(ctx, e, callerUserID); err != nil {
		return err
	}
	if e.State == EscrowRefundPending {
		if releaseSig == "" {
			return nil
		}
		return s.ReleaseEscrow(ctx, escrowID, e.ArbiterDecision, releaseSig)
	}
	if e.State != EscrowFunded {
		return fmt.Errorf("%w: %s", ErrEscrowState, e.State)
	}
	if note == "" {
		note = "voluntary refund authorized"
	}
	decision := &ArbiterDecision{
		ReleasedTo: "buyer",
		DecidedBy:  callerUserID.String(),
		DecidedAt:  time.Now().UTC(),
		Note:       note,
	}
	if releaseSig != "" {
		return s.ReleaseEscrow(ctx, escrowID, decision, releaseSig)
	}
	return s.store.SetEscrowStateIfCurrent(ctx, escrowID, []string{EscrowFunded}, EscrowRefundPending, "", "", decision, nil)
}

// DisputeEscrow freezes a funded escrow pending arbiter review — either
// party may open the dispute.
func (s *Service) DisputeEscrow(ctx context.Context, escrowID pgtype.UUID, callerUserID pgtype.UUID, reason string) error {
	e, err := s.store.GetEscrow(ctx, escrowID)
	if err != nil {
		return err
	}
	if e == nil {
		return ErrEscrowNotFound
	}
	if e.State != EscrowFunded {
		return fmt.Errorf("%w: %s", ErrEscrowState, e.State)
	}
	if err := s.partyTo(ctx, e, callerUserID); err != nil {
		return err
	}
	// Record who opened the dispute and why — the arbiter reads it.
	return s.store.SetEscrowStateIfCurrent(ctx, escrowID, []string{EscrowFunded}, EscrowDisputed, "", "", &ArbiterDecision{
		DecidedBy: callerUserID.String(),
		DecidedAt: time.Now().UTC(),
		Note:      "dispute: " + reason,
	}, nil)
}

// providerActivity pages provider wallet activity with a small bounded page
// count. Escrow proof lookup must not miss a recent signature merely because
// the wallet had other transfers in page one; the bound keeps worker/API
// latency predictable.
func (s *Service) providerActivity(ctx context.Context, locator string, maxPages int) ([]ProviderEvent, error) {
	if maxPages <= 0 {
		maxPages = 1
	}
	var out []ProviderEvent
	cursor := ""
	for page := 0; page < maxPages; page++ {
		events, next, err := s.provider.Activity(ctx, locator, cursor)
		if err != nil {
			return nil, err
		}
		out = append(out, events...)
		if next == "" || next == cursor {
			break
		}
		cursor = next
	}
	return out, nil
}

// verifyEscrowExecution proves that the reported Squads transaction paid the
// expected recipient from this escrow vault. Missing counterparty/amount
// fields are treated as tolerant decode (existence is still required); present
// fields must match. The recipient wallet's provider activity is the proof
// source: seller receives amount_minor on release; buyer receives
// amount_minor+fee_minor on refund.
func (s *Service) verifyEscrowExecution(ctx context.Context, e *Escrow, decision *ArbiterDecision, releaseSig string) error {
	if releaseSig == "" {
		return fmt.Errorf("%w: executed release signature required", ErrEscrowState)
	}
	releasedTo := "seller"
	if decision != nil && decision.ReleasedTo == "buyer" {
		releasedTo = "buyer"
	}
	walletID := e.SellerWalletID
	expected := e.AmountMinor
	if releasedTo == "buyer" {
		walletID = e.BuyerWalletID
		expected = e.AmountMinor + e.FeeMinor
	}
	w, err := s.walletByID(ctx, walletID)
	if err != nil {
		return fmt.Errorf("%w: recipient wallet lookup: %v", ErrEscrowProof, err)
	}
	events, err := s.providerActivity(ctx, w.Locator, 3)
	if err != nil {
		return fmt.Errorf("%w: execution lookup: %v", ErrEscrowProof, err)
	}
	for _, ev := range events {
		if ev.TxSignature != releaseSig {
			continue
		}
		if ev.CounterAddr != "" && e.VaultAddress != "" && ev.CounterAddr != e.VaultAddress {
			return fmt.Errorf("%w: execution sig pays from %s, not vault %s", ErrEscrowState, ev.CounterAddr, e.VaultAddress)
		}
		if ev.AmountMinor > 0 && ev.AmountMinor < expected {
			return fmt.Errorf("%w: execution sig pays %d minor, expected at least %d", ErrEscrowState, ev.AmountMinor, expected)
		}
		return nil
	}
	return fmt.Errorf("%w: execution signature %s not visible", ErrEscrowProof, releaseSig)
}

// ReleaseEscrow records terminal chain execution after verifying the reported
// signature against provider-visible recipient activity. Authorization-only
// transitions must use release_pending/refund_pending instead of claiming
// value moved.
func (s *Service) ReleaseEscrow(ctx context.Context, escrowID pgtype.UUID, decision *ArbiterDecision, releaseSig string) error {
	e, err := s.store.GetEscrow(ctx, escrowID)
	if err != nil {
		return fmt.Errorf("stablecoin: escrow: %w", err)
	}
	if e == nil {
		return ErrEscrowNotFound
	}
	if decision == nil {
		decision = e.ArbiterDecision
	}
	if err := s.verifyEscrowExecution(ctx, e, decision, releaseSig); err != nil {
		return err
	}
	return s.releaseEscrowVerified(ctx, escrowID, decision, releaseSig)
}

// releaseEscrowVerified persists a terminal release/refund whose chain proof
// has already been established — either by verifyEscrowExecution above or by
// the mirror path that is currently processing the provider event itself.
func (s *Service) releaseEscrowVerified(ctx context.Context, escrowID pgtype.UUID, decision *ArbiterDecision, releaseSig string) error {
	if releaseSig == "" {
		return fmt.Errorf("%w: executed release signature required", ErrEscrowState)
	}
	e, err := s.store.GetEscrow(ctx, escrowID)
	if err != nil {
		return fmt.Errorf("stablecoin: escrow: %w", err)
	}
	if e == nil {
		return ErrEscrowNotFound
	}
	if e.State != EscrowFunded && e.State != EscrowDisputed && e.State != EscrowReleasePending && e.State != EscrowRefundPending {
		return fmt.Errorf("%w: %s", ErrEscrowState, e.State)
	}
	if decision == nil {
		decision = e.ArbiterDecision
	}
	newState := EscrowReleased
	if decision != nil && decision.ReleasedTo == "buyer" {
		newState = EscrowRefunded
	}
	return s.store.SetEscrowStateIfCurrent(ctx, escrowID, []string{EscrowFunded, EscrowDisputed, EscrowReleasePending, EscrowRefundPending}, newState, "", releaseSig, decision, nil)
}

// CompleteEscrowExecution is the admin operations path for non-disputed
// authorization states. It does not create or change the ruling; it only
// completes an already-authorized release/refund after verifying the executed
// signature. This covers timeout releases and voluntary refunds, neither of
// which should require opening an artificial dispute.
func (s *Service) CompleteEscrowExecution(ctx context.Context, escrowID pgtype.UUID, releaseSig string) (string, error) {
	e, err := s.store.GetEscrow(ctx, escrowID)
	if err != nil {
		return "", err
	}
	if e == nil {
		return "", ErrEscrowNotFound
	}
	if e.State != EscrowReleasePending && e.State != EscrowRefundPending {
		return "", fmt.Errorf("%w: %s", ErrEscrowState, e.State)
	}
	if e.ArbiterDecision == nil || e.ArbiterDecision.ReleasedTo == "" {
		return "", fmt.Errorf("%w: no release authorization recorded", ErrEscrowState)
	}
	terminal := EscrowReleased
	if e.ArbiterDecision.ReleasedTo == "buyer" {
		terminal = EscrowRefunded
	}
	if err := s.ReleaseEscrow(ctx, escrowID, e.ArbiterDecision, releaseSig); err != nil {
		return "", err
	}
	return terminal, nil
}

// ArbitrateEscrow is the admin dispute ruling — two phases on one route:
// phase 1 records the decision (escrow stays disputed; the arbiter then
// co-signs in Squads). Phase 2 — a second call carrying release_sig once
// the ceremony executes — completes the transition. DB never claims the
// outcome before the chain event exists.
func (s *Service) ArbitrateEscrow(ctx context.Context, escrowID pgtype.UUID, decision *ArbiterDecision, releaseSig string) error {
	e, err := s.store.GetEscrow(ctx, escrowID)
	if err != nil {
		return err
	}
	if e == nil {
		return ErrEscrowNotFound
	}
	if e.State != EscrowDisputed {
		return fmt.Errorf("%w: %s", ErrEscrowState, e.State)
	}
	// Phase 2: a prior decision exists and the caller reports the executed
	// release signature → complete the transition with the chain proof.
	if releaseSig != "" {
		if e.ArbiterDecision == nil || e.ArbiterDecision.ReleasedTo == "" {
			return fmt.Errorf("%w: no ruling recorded", ErrEscrowState)
		}
		return s.ReleaseEscrow(ctx, escrowID, e.ArbiterDecision, releaseSig)
	}
	// Phase 1: record the ruling — arbiter authority is decision-only.
	if decision == nil || (decision.ReleasedTo != "buyer" && decision.ReleasedTo != "seller") {
		return fmt.Errorf("stablecoin: arbiter decision must release to buyer or seller")
	}
	// Preserve the dispute context — the row's ArbiterDecision currently
	// carries who opened the dispute and why; overwriting it outright
	// would lose the only record of the complaint.
	if e.ArbiterDecision != nil && e.ArbiterDecision.Note != "" {
		decision.Note = e.ArbiterDecision.Note + " | ruling: " + decision.Note
	}
	return s.store.SetEscrowStateIfCurrent(ctx, escrowID, []string{EscrowDisputed}, EscrowDisputed, "", "", decision, nil)
}

// HandleEscrowTimeout is driven by stablecoin:escrow_timeout — releases
// funded escrows whose confirmation_deadline passed (ghosted buyers).
// Seller + arbiter co-sign the release (§128.5).
func (s *Service) HandleEscrowTimeout(ctx context.Context) error {
	expired, err := s.store.ListExpiredFundedEscrows(ctx, 100)
	if err != nil {
		return fmt.Errorf("stablecoin: escrow timeout list: %w", err)
	}
	for i := range expired {
		id, perr := pgUUID(expired[i].ID)
		if perr != nil {
			continue
		}
		// Funding proof before authorization: even though new funding
		// confirmations are provider-verified, rows may have been mirrored or
		// written before that hardening. Re-verify the funded sig before
		// auto-authorizing seller release — an unfunded vault must never
		// enter the timeout execution path.
		if !s.verifyEscrowFunding(ctx, &expired[i]) {
			slog.Warn("stablecoin: escrow timeout — funding not proven onchain, deferring release",
				"escrow", expired[i].ID, "funded_sig", expired[i].FundedSig)
			continue
		}
		// Timeout auto-release: authorized to seller, audit-trailed like an
		// arbiter ruling — the Squads release executes off-backend and the
		// mirror lands the executed sig when the chain reports it.
		decision := &ArbiterDecision{
			ReleasedTo: "seller",
			DecidedBy:  "system:escrow_timeout",
			DecidedAt:  time.Now().UTC(),
			Note:       "confirmation window lapsed — auto-release authorized",
		}
		if err := s.store.SetEscrowStateIfCurrent(ctx, id, []string{EscrowFunded}, EscrowReleasePending, "", "", decision, nil); err != nil {
			return fmt.Errorf("stablecoin: timeout release authorization %s: %w", expired[i].ID, err)
		}
	}
	return nil
}

// verifyEscrowFunding re-checks a funded escrow's signature against the
// provider's activity for the buyer wallet before timeout authorization.
// This is deliberately fail-closed: provider outages defer the timeout
// rather than turning an unproven registry row into a seller-release
// authorization. Present counterparty/amount data must match the vault and
// required funding total.
func (s *Service) verifyEscrowFunding(ctx context.Context, e *Escrow) bool {
	if e.FundedSig == "" {
		return false // funded state with no sig at all — never release
	}
	buyer, err := s.walletByID(ctx, e.BuyerWalletID)
	if err != nil {
		return false
	}
	events, err := s.providerActivity(ctx, buyer.Locator, 3)
	if err != nil {
		return false
	}
	for _, ev := range events {
		if ev.TxSignature != e.FundedSig {
			continue
		}
		if ev.CounterAddr != "" && ev.CounterAddr != e.VaultAddress {
			return false
		}
		if ev.AmountMinor > 0 && ev.AmountMinor < e.AmountMinor+e.FeeMinor {
			return false
		}
		return true
	}
	return false
}

// escrowForEvent resolves which escrow a mirrored event belongs to: the
// Squads vault counterparty is the precise join; the live-by-wallet lookup
// is the fallback when the provider omits a counterparty (tolerant decode).
func (s *Service) escrowForEvent(ctx context.Context, walletID, counterAddr string) *Escrow {
	if counterAddr != "" && !strings.HasPrefix(counterAddr, "pending:") {
		if e, err := s.store.GetEscrowByVault(ctx, counterAddr); err == nil && e != nil {
			return e
		}
	}
	wid, err := pgUUID(walletID)
	if err != nil {
		return nil
	}
	// The wallet heuristic may only resolve a single live escrow — two or
	// more makes the join unsafe: a wrong vault must never transition off
	// an ambiguous match (reconcile/the timeout task still recover it).
	e, err := s.store.GetUnambiguousLiveEscrowByWallet(ctx, wid)
	if err != nil {
		return nil
	}
	return e
}

// completeEscrowFunding is the mirror-driven funding transition: a mirrored
// escrow_funding event on a party wallet is chain proof — stronger than the
// client-reported sig in ConfirmEscrowFunded. Called by MirrorActivity on a
// fresh insert only.
func (s *Service) completeEscrowFunding(ctx context.Context, walletID, sig, counterAddr string, amountMinor int64) {
	e := s.escrowForEvent(ctx, walletID, counterAddr)
	if e == nil || e.State != EscrowFunding {
		return
	}
	// Partial funding must not flip state — the vault needs the full seller
	// share + fee for the release to pay out.
	if amountMinor > 0 && amountMinor < e.AmountMinor+e.FeeMinor {
		slog.Warn("stablecoin: escrow funding below required amount — staying in funding",
			"escrow", e.ID, "amount", amountMinor, "required", e.AmountMinor+e.FeeMinor)
		return
	}
	hours := s.settings.GetIntOr(ctx, "stablecoin.escrow_confirm_hours", 72)
	deadline := time.Now().Add(time.Duration(hours) * time.Hour)
	eid, err := pgUUID(e.ID)
	if err != nil {
		return
	}
	if err := s.store.SetEscrowStateIfCurrent(ctx, eid, []string{EscrowFunding}, EscrowFunded, sig, "", nil, &deadline); err != nil {
		slog.Warn("stablecoin: mirror escrow-funding transition failed", "escrow", e.ID, "error", err)
	}
}

// completeEscrowRelease is the mirror-driven release/refund transition — a
// mirrored escrow_release event carries the executed Squads signature the
// authorize-side calls can't supply. Arbiter rulings decide direction;
// everything else releases to the seller.
func (s *Service) completeEscrowRelease(ctx context.Context, walletID, sig, counterAddr string) {
	e := s.escrowForEvent(ctx, walletID, counterAddr)
	if e == nil {
		return
	}
	if e.State == EscrowReleased || e.State == EscrowRefunded {
		if e.ReleaseSig != "" || sig == "" {
			return
		}
		eid, err := pgUUID(e.ID)
		if err != nil {
			return
		}
		if err := s.store.SetEscrowStateIfCurrent(ctx, eid, []string{e.State}, e.State, "", sig, nil, nil); err != nil {
			slog.Warn("stablecoin: escrow release-sig backfill failed", "escrow", e.ID, "error", err)
		}
		return
	}
	if e.State != EscrowFunded && e.State != EscrowDisputed && e.State != EscrowReleasePending && e.State != EscrowRefundPending {
		return
	}
	eid, err := pgUUID(e.ID)
	if err != nil {
		return
	}
	decision := e.ArbiterDecision
	if decision == nil || decision.ReleasedTo == "" {
		releasedTo := "seller"
		if walletID == e.BuyerWalletID {
			releasedTo = "buyer"
		}
		decision = &ArbiterDecision{
			ReleasedTo: releasedTo,
			DecidedBy:  "system:chain_mirror",
			DecidedAt:  time.Now().UTC(),
			Note:       "direction inferred from recipient wallet",
		}
	}
	if err := s.releaseEscrowVerified(ctx, eid, decision, sig); err != nil {
		slog.Warn("stablecoin: mirror escrow-release transition failed", "escrow", e.ID, "error", err)
	}
}

// ── Read surfaces (member party scope + admin arbitration queue) ─────────

// ListMemberEscrows returns only escrows where the caller controls either
// party wallet. The optional booking filter powers the booking-detail panel.
func (s *Service) ListMemberEscrows(ctx context.Context, userID pgtype.UUID, bookingID, state string, limit, offset int32) ([]Escrow, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.store.ListEscrowsForMember(ctx, userID, bookingID, state, limit, offset)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		s.enrichEscrowRead(ctx, &rows[i])
	}
	return rows, nil
}

// GetEscrowByBooking is the internal orchestration lookup used by the
// booking-lifecycle bridge. It is intentionally not a member API read path;
// callers must apply their own authorization before acting on the row.
func (s *Service) GetEscrowByBooking(ctx context.Context, bookingID pgtype.UUID) (*Escrow, error) {
	return s.store.GetEscrowByBooking(ctx, bookingID)
}

func (s *Service) GetMemberEscrow(ctx context.Context, id, userID pgtype.UUID) (*Escrow, error) {
	e, err := s.store.GetEscrowForMember(ctx, id, userID)
	if e != nil {
		s.enrichEscrowRead(ctx, e)
	}
	return e, err
}

func (s *Service) ListAdminEscrows(ctx context.Context, state string, limit, offset int32) ([]Escrow, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.store.ListEscrowsAdmin(ctx, state, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	count, err := s.store.CountEscrowsAdmin(ctx, state)
	if err != nil {
		return nil, 0, err
	}
	for i := range rows {
		s.enrichEscrowRead(ctx, &rows[i])
	}
	return rows, count, nil
}

func (s *Service) GetAdminEscrow(ctx context.Context, id pgtype.UUID) (*Escrow, error) {
	e, err := s.store.GetEscrowAdmin(ctx, id)
	if e != nil {
		s.enrichEscrowRead(ctx, e)
	}
	return e, err
}

// enrichEscrowRead exposes the vault-member addresses needed to continue an
// interrupted vault-creation ceremony. The escrow table stores wallet ids,
// not addresses; arbiter is runtime configuration. Lookup failure is
// non-fatal because GDPR-erased wallets intentionally become NULL while the
// counterparty's record remains readable.
func (s *Service) enrichEscrowRead(ctx context.Context, e *Escrow) {
	if buyer, err := s.walletByID(ctx, e.BuyerWalletID); err == nil && buyer != nil {
		e.BuyerAddress = buyer.Address
	}
	if seller, err := s.walletByID(ctx, e.SellerWalletID); err == nil && seller != nil {
		e.SellerAddress = seller.Address
	}
	e.ArbiterAddress = s.arbiterAddress(ctx)
}
