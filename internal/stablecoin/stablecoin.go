// Package stablecoin implements non-custodial member smart wallets powered
// by stablecoin settlement (Section 128, ADR-140).
//
// Members own Crossmint smart wallets on Solana (device passkey + OTP
// recovery); Japa.to holds only a scope-capped delegated signer for seamless
// in-app spending — never member keys, never unilateral control. Platform
// revenue accumulates in a custodial hot/cold treasury.
//
// Two credit tiers face the member: balance credits (display denomination of
// the onchain wallet balance — withdrawable by member signature) and bonus
// credits (spend-only ledger instrument in internal/wallet — referral +
// signup-bonus sources only).
//
// Ref: japaconnect-engineering/sections/128-stablecoin-wallet-custody.md
// Ref: japaconnect-engineering/adr/ADR-140-non-custodial-stablecoin-wallets.md
package stablecoin

import (
	"errors"
	"time"
)

// ErrNotImplemented marks provider methods stubbed pending the Crossmint
// commercial/technical validations (§128 open items) — callers should map
// it to 503/feature-unavailable, never 500.
var ErrNotImplemented = errors.New("stablecoin: provider method not implemented")

// Asynq task names — registered in Section 11 (Rule 7).
const (
	TaskProvisionWallet     = "stablecoin:provision_wallet"  // lazy wallet provisioning
	TaskSyncActivity        = "stablecoin:sync_activity"     // webhook event → mirror
	TaskReconcileWallets    = "stablecoin:reconcile_wallets" // mirror-vs-chain sweep
	TaskSignerScopeRenew    = "stablecoin:signer_scope_renew"
	TaskEscrowTimeout       = "stablecoin:escrow_timeout"
	TaskTreasurySweep       = "stablecoin:treasury_sweep"
	TaskProcessOfframp      = "stablecoin:process_offramp"
	TaskTipSettleStablecoin = "tips:settle_stablecoin" // onchain tip settlement
)

// TipMethodStablecoin is the §125 tip method routed to onchain settlement
// (tips.method). Kept here rather than importing tips — the dependency
// arrow points tips→stablecoin for the settle seam.
const TipMethodStablecoin = "stablecoin"

// Wallet lifecycle states (stablecoin_wallets.status).
const (
	WalletStatusProvisioned = "provisioned"
	WalletStatusActive      = "active"
	WalletStatusSuspended   = "suspended"
)

// Assets accepted for settlement (native Solana SPL).
const (
	AssetUSDC = "usdc"
	AssetUSDT = "usdt"
)

// Activity kinds (stablecoin_activity.kind).
const (
	ActivityDeposit       = "deposit"
	ActivityTipIn         = "tip_in"
	ActivityTipOut        = "tip_out"
	ActivityPurchase      = "purchase"
	ActivityFee           = "fee"
	ActivityWithdrawal    = "withdrawal"
	ActivityOfframp       = "offramp"
	ActivityEscrowFunding = "escrow_funding"
	ActivityEscrowRelease = "escrow_release"
)

// Escrow states (service_escrows.state).
const (
	EscrowFunding        = "funding"
	EscrowFunded         = "funded"
	EscrowReleasePending = "release_pending"
	EscrowRefundPending  = "refund_pending"
	EscrowReleased       = "released"
	EscrowRefunded       = "refunded"
	EscrowDisputed       = "disputed"
)

// Treasury wallet roles (treasury_wallets.role).
const (
	TreasuryHot     = "hot"
	TreasuryCold    = "cold"
	TreasuryRevenue = "revenue"
)

// Wallet is a member's non-custodial smart wallet (mirror of
// stablecoin_wallets). Private keys never live here — the member's device
// secure enclave holds the operational signer; recovery is their email/phone
// OTP. All this row records is metadata + our delegated-signer registration.
type Wallet struct {
	ID              string           `json:"id"`
	UserID          string           `json:"user_id"`
	Chain           string           `json:"chain"`   // "solana"
	Address         string           `json:"address"` // smart wallet / PDA address
	Locator         string           `json:"locator"` // Crossmint wallet locator
	Status          string           `json:"status"`
	RecoveryMethods []string         `json:"recovery_methods"` // "email", "phone"
	DelegatedSigner *DelegatedSigner `json:"delegated_signer"`
	CreatedAt       time.Time        `json:"created_at"`
	UpdatedAt       time.Time        `json:"updated_at"`
}

// DelegatedSigner is Japa.to's scope-capped operational signer on a member
// wallet. Scopes are enforced onchain — the platform cannot exceed them even
// if fully compromised.
type DelegatedSigner struct {
	SignerRef    string        `json:"signer_ref"` // provider signer reference / public key
	Scopes       []SignerScope `json:"scopes"`
	RegisteredAt time.Time     `json:"registered_at"`
}

// SignerScope bounds one delegated-signer capability onchain.
type SignerScope struct {
	Asset         string    `json:"asset"`           // usdc | usdt
	DailyCapMinor int64     `json:"daily_cap_minor"` // USD minor units/day
	ExpiresAt     time.Time `json:"expires_at"`      // short-lived; renewed by member ceremony
	// Recipients is the chain-level destination whitelist (docs-confirmed:
	// scope.recipients — addresses or wallet locators; empty = any). A
	// treasury-allowlisted scope only adds value on a separate signer —
	// scope matching is union-style, so it can't restrict alongside a
	// broad scope on the same token.
	Recipients []string `json:"recipients"`
}

// Activity is one mirrored onchain event (stablecoin_activity). Chain is
// truth; these rows are the render cache for the unified history feed.
type Activity struct {
	ID                 string
	WalletID           string
	Direction          string // in | out
	Kind               string
	Asset              string
	AmountMinor        int64
	CreditsAmount      int64 // display value at event-time ratio
	CounterpartyUserID *string
	TxSignature        string
	Slot               int64
	Status             string // pending | confirmed | failed
	OccurredAt         time.Time
	Raw                []byte // provider event payload — forensic/debug trail
}

// Escrow is a Squads 2-of-3 multisig vault settling one §111 service
// booking (buyer, seller, platform-arbiter). The arbiter key can co-sign
// but never move funds alone.
type Escrow struct {
	ID                   string           `json:"id"`
	BookingID            string           `json:"booking_id"`
	BuyerWalletID        string           `json:"buyer_wallet_id"`
	SellerWalletID       string           `json:"seller_wallet_id"`
	BuyerUserID          string           `json:"buyer_user_id,omitempty"`
	SellerUserID         string           `json:"seller_user_id,omitempty"`
	BookingStatus        string           `json:"booking_status,omitempty"`
	BookingIntent        string           `json:"booking_intent,omitempty"`
	ServiceTitle         string           `json:"service_title,omitempty"`
	OrganizationName     string           `json:"organization_name,omitempty"`
	BuyerAddress         string           `json:"buyer_address,omitempty"`
	SellerAddress        string           `json:"seller_address,omitempty"`
	ArbiterAddress       string           `json:"arbiter_address,omitempty"`
	VaultAddress         string           `json:"vault_address"` // Squads multisig PDA
	Asset                string           `json:"asset"`
	AmountMinor          int64            `json:"amount_minor"`
	FeeMinor             int64            `json:"fee_minor"`
	State                string           `json:"state"`
	FundedSig            string           `json:"funded_sig,omitempty"`
	ReleaseSig           string           `json:"release_sig,omitempty"`
	ConfirmationDeadline time.Time        `json:"confirmation_deadline,omitempty"`
	ArbiterDecision      *ArbiterDecision `json:"arbiter_decision,omitempty"`
	CreatedAt            time.Time        `json:"created_at,omitempty"`
	UpdatedAt            time.Time        `json:"updated_at,omitempty"`
}

// ArbiterDecision records a dispute ruling. The node grants decision
// authority only — execution still needs an onchain co-signer.
type ArbiterDecision struct {
	ReleasedTo string    `json:"released_to"` // buyer | seller
	DecidedBy  string    `json:"decided_by"`  // admin user id / system actor / party user id
	DecidedAt  time.Time `json:"decided_at"`
	Note       string    `json:"note"`
}

// TreasuryWallet is a platform-owned custodial wallet (hot float / cold
// vault / revenue collection). This is OUR money — the only pool whose keys
// the platform controls.
type TreasuryWallet struct {
	ID            string `json:"id"`
	Role          string `json:"role"` // hot | cold | revenue
	Chain         string `json:"chain"`
	Address       string `json:"address"`
	Locator       string `json:"locator,omitempty"` // provider locator; empty for Squads cold vault
	FloatCapMinor int64  `json:"float_cap_minor"`   // hot only
}

// BalanceSummary is what the wallet surface shows — credits-denominated.
type BalanceSummary struct {
	BackedCredits int64 `json:"backed_credits"` // onchain USDC/USDT mirror
	BonusCredits  int64 `json:"bonus_credits"`  // spend-only ledger tier
	Pending       int64 `json:"pending"`        // mirrored but unconfirmed
}
