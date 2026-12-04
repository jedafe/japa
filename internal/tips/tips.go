// Package tips implements the Donations & Tips system (Section 125).
// Three recipient kinds — platform, member (creator/mentor), organization —
// settle over credits wallet-ledger pairs (source='tip'), fiat via §17
// payments (purpose_type='donation') settling to recipient credits, and
// imported Open Collective contributions. ADR-136: points are no longer a
// tip method — the sender earns tip.sent activity points instead.
package tips

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/wallet"
)

// Recipient kinds.
const (
	RecipientPlatform     = "platform"
	RecipientUser         = "user"
	RecipientOrganization = "organization"
	// §05 space tips: member-created custom spaces may receive tips; the
	// credits land on the space owner's wallet (recipient_user_id snapshot).
	RecipientSpace = "space"
)

// Settle methods (tips.method CHECK mirror — the CHECK still allows
// 'points' for historical rows; it is never produced in code, ADR-136).
const (
	MethodPoints  = "points" // retired — historical rows only
	MethodCredits = "credits"
	// MethodStablecoin settles member→member onchain via the §128 delegated
	// signer (tips:settle_stablecoin) — the §128 tip rail; credits-denominated
	// at create time like MethodCredits.
	MethodStablecoin     = "stablecoin"
	MethodOpenCollective = "opencollective"
	MethodKofi           = "kofi"
	MethodBuyMeACoffee   = "buymeacoffee"
)

// taskSettleStablecoin enqueues onchain settlement for a pending tip —
// registered in Section 11 (stablecoin package handles it).
const taskSettleStablecoin = "tips:settle_stablecoin"

// Tip statuses.
const (
	StatusPending = "pending"
	// StatusSettling is the claim state: a settle worker holds it between
	// claim and completion so a concurrent refund/sweep can't flip the row
	// mid-send (the onchain leg can't sit inside the status-write tx).
	StatusSettling  = "settling"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
	StatusRefunded  = "refunded"
)

// LedgerSourceTip is the wallet_ledger.source value for tip settlement pairs.
const LedgerSourceTip = "tip"

// PlatformOwnerID is the zero-uuid sentinel owning the platform tip_settings
// row (spec §Concepts — platform owner).
const PlatformOwnerID = "00000000-0000-0000-0000-000000000000"

// maxExternalLinks caps outbound links per owner (spec: display-only links).
const maxExternalLinks = 10

// maxTipMessageLen bounds the free-text note attached to a tip — client-side
// maxlength=280, enforced server-side against raw-JSON abuse.
const maxTipMessageLen = 500

var (
	ErrTipsDisabled        = errors.New("tips are disabled")
	ErrRecipientNoTips     = errors.New("recipient does not accept tips")
	ErrMethodNotAccepted   = errors.New("recipient does not accept this tip method")
	ErrBelowMinimum        = errors.New("tip below recipient minimum")
	ErrAboveMaximum        = errors.New("tip above maximum")
	ErrSelfTip             = errors.New("cannot tip yourself")
	ErrInsufficientBalance = errors.New("insufficient balance")
	ErrNotEligible         = errors.New("tips.receive permission or mentor profile required")
	ErrNotFound            = errors.New("tip or settings not found")
	ErrInvalidMethod       = errors.New("invalid tip method")
	ErrInvalidRecipient    = errors.New("invalid tip recipient")
	ErrTipsNotAllowed      = errors.New("tips not allowed for this space")
	ErrInvalidAmount       = errors.New("invalid tip amount")
	ErrInvalidLink         = errors.New("invalid external link")
	ErrTooManyLinks        = errors.New("too many external links")
	ErrNotAuthorized       = errors.New("not authorized for this organization")
	ErrOCNotConnected      = errors.New("open collective not connected")
	ErrAlreadySettled      = errors.New("tip already settled")
	ErrDuplicateKey        = errors.New("duplicate idempotency key")
	ErrInvalidStatus       = errors.New("invalid tip status for this operation")
	ErrBlocked             = errors.New("cannot tip this user")
	ErrMessageTooLong      = errors.New("tip message is too long")
	ErrOCAccess            = errors.New("token has no access to this collective")
	ErrBMCAccess           = errors.New("token is invalid or lacks access")
	// ErrWalletNotReady rejects an onchain tip whose sender wallet cannot
	// originate a delegated-signer transfer — unprovisioned, suspended, or
	// signer never activated (§128: activation is a member-only ceremony).
	ErrWalletNotReady = errors.New("stablecoin wallet not ready")
)

// fiatMethods are the §17 payment providers usable for fiat tips.
var fiatMethods = map[string]bool{
	"stripe": true, "paystack": true, "nowpayments": true, "manual_transfer": true,
}

// IsFiatMethod reports whether m settles via a payment provider.
func IsFiatMethod(m string) bool { return fiatMethods[m] }

// IsValidMethod reports whether m is a creatable tips.method value.
// 'points' is deliberately excluded — retired (ADR-136).
func IsValidMethod(m string) bool {
	return m == MethodCredits || m == MethodStablecoin || m == MethodOpenCollective || fiatMethods[m]
}

// Owner identifies a tip_settings row's owner.
type Owner struct {
	Type string
	ID   pgtype.UUID
}

// UserOwner returns the owner handle for a member.
func UserOwner(id pgtype.UUID) Owner { return Owner{Type: RecipientUser, ID: id} }

// OrgOwner returns the owner handle for an organization.
func OrgOwner(id pgtype.UUID) Owner { return Owner{Type: RecipientOrganization, ID: id} }

// PlatformOwner returns the zero-uuid platform owner handle.
func PlatformOwner() Owner {
	var id pgtype.UUID
	_ = id.Scan(PlatformOwnerID)
	return Owner{Type: RecipientPlatform, ID: id}
}

// SpaceOwner returns the owner handle for a member-created custom space.
func SpaceOwner(id pgtype.UUID) Owner { return Owner{Type: RecipientSpace, ID: id} }

// Settings is the service-level view of a tip_settings row. The OC token
// ciphertext never leaves the service — HasOCToken derives presence.
type Settings struct {
	ID                    pgtype.UUID `json:"id"`
	OwnerType             string      `json:"owner_type"`
	OwnerID               pgtype.UUID `json:"owner_id"`
	TipsEnabled           bool        `json:"tips_enabled"`
	AcceptCredits         bool        `json:"accept_credits"`
	AcceptFiat            bool        `json:"accept_fiat"`
	AcceptExternal        bool        `json:"accept_external"`
	OCCollectiveSlug      *string     `json:"oc_collective_slug,omitempty"`
	HasOCToken            bool        `json:"has_oc_token"`
	OCWebhookURL          *string     `json:"oc_webhook_url,omitempty"`
	KofiWebhookURL        *string     `json:"kofi_webhook_url,omitempty"`
	KofiVerificationToken *string     `json:"kofi_verification_token,omitempty"`
	HasBMCToken           bool        `json:"has_bmc_token"`
	BMCPageSlug           *string     `json:"bmc_page_slug,omitempty"`
	MinTipAmount          int64       `json:"min_tip_amount"`
	ThankYouMessage       *string     `json:"thank_you_message,omitempty"`
	row                   gen.TipSetting
	hasRow                bool
}

// UpdateSettingsInput is the owner-editable settings patch. Nil fields keep
// their current values (PUT semantics: body sends all fields).
type UpdateSettingsInput struct {
	TipsEnabled     bool    `json:"tips_enabled"`
	AcceptCredits   bool    `json:"accept_credits"`
	AcceptFiat      bool    `json:"accept_fiat"`
	AcceptExternal  bool    `json:"accept_external"`
	MinTipAmount    int64   `json:"min_tip_amount"`
	ThankYouMessage *string `json:"thank_you_message"`
	// OCCollectiveSlug is optional — only meaningful on the platform row via
	// admin donation-settings; nil preserves the stored value (COALESCE).
	OCCollectiveSlug *string `json:"oc_collective_slug,omitempty"`
}

// ExternalLink is an outbound tip option. Public configs carry the click-
// tracked /tips/links/{id}/out redirect URL; owner lists carry the raw URL.
type ExternalLink struct {
	ID         pgtype.UUID `json:"id"`
	Kind       string      `json:"kind"`
	Label      string      `json:"label"`
	URL        string      `json:"url"`
	Position   int32       `json:"position"`
	ClickCount int64       `json:"click_count"`
}

// LinkInput is the create/update payload for an external link.
type LinkInput struct {
	Kind     string `json:"kind"`
	Label    string `json:"label"`
	URL      string `json:"url"`
	Position int32  `json:"position"`
}

// PublicConfig is what unauthenticated viewers learn about a recipient.
type PublicConfig struct {
	Enabled bool     `json:"enabled"`
	Methods []string `json:"methods"`
	// AcceptCredits/AcceptFiat mirror the stored settings row — owner-facing
	// surfaces (the space settings form) derive their initial toggles from
	// the public config because spaces have no owner GET route. They are
	// honest metadata: the advertised method list implies the same thing
	// for viewers who can use those rails.
	AcceptCredits bool   `json:"accept_credits"`
	AcceptFiat    bool   `json:"accept_fiat"`
	MinTipAmount  int64  `json:"min_tip_amount"`
	FiatCurrency  string `json:"fiat_currency,omitempty"`
	// Fiat bounds and presets are minor units of FiatCurrency — emitted only
	// when a fiat method is advertised. They are currency-aware (derived
	// from currencies.credits_per_unit + the tips.min/max_fiat_* settings)
	// so the dialog's preset row and min hint match what createFiatTip will
	// accept for that currency (§125, Rule 16).
	FiatMinMinor     int64          `json:"fiat_min_minor,omitempty"`
	FiatMaxMinor     int64          `json:"fiat_max_minor,omitempty"`
	FiatPresets      []int64        `json:"fiat_presets,omitempty"`
	OCCollectiveSlug *string        `json:"oc_collective_slug,omitempty"`
	ExternalLinks    []ExternalLink `json:"external_links"`
	ThankYouMessage  *string        `json:"thank_you_message,omitempty"`
}

// Tip is the service-level tip record.
type Tip struct {
	ID                    pgtype.UUID `json:"id"`
	SenderUserID          pgtype.UUID `json:"sender_user_id,omitempty"`
	SenderName            string      `json:"sender_name"`
	ExternalSenderName    *string     `json:"external_sender_name,omitempty"`
	RecipientType         string      `json:"recipient_type"`
	RecipientUserID       pgtype.UUID `json:"recipient_user_id,omitempty"`
	RecipientWalletUserID pgtype.UUID `json:"recipient_wallet_user_id,omitempty"`
	RecipientOrgID        pgtype.UUID `json:"recipient_organization_id,omitempty"`
	RecipientSpaceID      pgtype.UUID `json:"recipient_space_id,omitempty"`
	RecipientName         string      `json:"recipient_name,omitempty"`
	ContentID             pgtype.UUID `json:"content_id,omitempty"`
	Method                string      `json:"method"`
	CreditsAmount         int64       `json:"credits_amount"`
	PointsAmount          int64       `json:"points_amount,omitempty"`
	FiatAmount            *int64      `json:"fiat_amount,omitempty"`
	FiatCurrency          *string     `json:"fiat_currency,omitempty"`
	FeeAmount             int64       `json:"fee_amount"`
	NetCredits            int64       `json:"net_credits"`
	PaymentID             pgtype.UUID `json:"payment_id,omitempty"`
	OcContributionID      *string     `json:"oc_contribution_id,omitempty"`
	Message               *string     `json:"message,omitempty"`
	IsAnonymous           bool        `json:"is_anonymous"`
	Status                string      `json:"status"`
	// SettledVia records which rail landed the tip — credits (bonus
	// ledger), backed (onchain wallet), or external (off-platform).
	SettledVia string             `json:"settled_via,omitempty"`
	CreatedAt  pgtype.Timestamptz `json:"created_at"`
	UpdatedAt  pgtype.Timestamptz `json:"updated_at,omitempty"`
}

// CreateTipInput is the POST /tips payload.
type CreateTipInput struct {
	RecipientType    string      `json:"recipient_type"` // user|organization|platform
	RecipientUserID  pgtype.UUID `json:"-"`
	RecipientOrgID   pgtype.UUID `json:"-"`
	RecipientSpaceID pgtype.UUID `json:"-"`
	ContentID        pgtype.UUID `json:"-"`
	Method           string      `json:"method"`
	CreditsAmount    int64       `json:"credits_amount,omitempty"`
	FiatAmount       int64       `json:"fiat_amount,omitempty"`
	FiatCurrency     string      `json:"fiat_currency,omitempty"`
	Message          string      `json:"message,omitempty"`
	IsAnonymous      bool        `json:"is_anonymous"`
}

// CreateTipResult carries the tip plus a checkout URL for fiat methods.
type CreateTipResult struct {
	Tip         Tip    `json:"tip"`
	CheckoutURL string `json:"checkout_url,omitempty"`
	Duplicate   bool   `json:"-"`
}

// --- Dependency seams -------------------------------------------------------

// SettingsReader reads global system_settings with fallbacks.
type SettingsReader interface {
	GetIntOr(ctx context.Context, key string, fallback int) int
	GetBoolOr(ctx context.Context, key string, fallback bool) bool
	GetStringOr(ctx context.Context, key, fallback string) string
}

// PermChecker resolves RBAC permission for a user (rbac resolver).
type PermChecker interface {
	Can(ctx context.Context, userID pgtype.UUID, node string) bool
}

// PaymentCreator creates §17 payment rows for fiat tips (purpose_type='donation').
type PaymentCreator interface {
	CreatePayment(ctx context.Context, userID pgtype.UUID, input PaymentCreateInput) (PaymentCreateResult, error)
}

// PaymentRefunder issues a provider-side refund through §17 for fiat tips
// (payments.Service.CreateRefund — marks the payment refunded and enqueues
// the webhook reversal, which re-runs ClawbackTip idempotently).
type PaymentRefunder interface {
	RefundPayment(ctx context.Context, paymentID string, amount int64, reason string) error
}

// ProviderLister reports which §17 payment providers are actually configured
// at boot — public tip-configs only advertise usable fiat methods.
type ProviderLister interface {
	ProviderNames() []string
}

// SyncLocker takes a short-lived distributed lock (Valkey SET NX EX) so one
// OC sync runs per owner at a time. Nil seam → sync proceeds unlocked.
// Unlock releases the lock early so a completed sync doesn't hold it until
// TTL expiry; callers must only Unlock after a successful TryLock.
type SyncLocker interface {
	TryLock(ctx context.Context, key string, ttlSeconds int) (bool, error)
	Unlock(ctx context.Context, key string) error
}

// PaymentCreateInput mirrors payments.CreatePaymentInput.
type PaymentCreateInput struct {
	Provider    string
	PurposeType string
	PurposeID   string
	Amount      int64
	Currency    string
	Email       string // payer email — required by Paystack /transaction/initialize
	Metadata    map[string]interface{}
}

// PaymentCreateResult mirrors the payment fields the settle path needs.
type PaymentCreateResult struct {
	ID          string
	Provider    string
	ProviderRef string
	CheckoutURL string
	Status      string
	Amount      int64
	Currency    string
}

// OrgRoleChecker resolves an org membership role (organizations.MemberRole).
type OrgRoleChecker interface {
	MemberRole(ctx context.Context, orgID, userID pgtype.UUID) (string, error)
	OrganizationOwner(ctx context.Context, orgID pgtype.UUID) (pgtype.UUID, error)
}

// Notifier fans out tip.received notifications (tips:notify_received task).
type Notifier interface {
	NotifyTipReceived(ctx context.Context, tipID pgtype.UUID) error
}

// OCClient is the Open Collective GraphQL API boundary (internal/opencollective).
type OCClient interface {
	VerifyToken(ctx context.Context, token string) (string, error)
	// VerifyCollectiveAccess reports whether the token-holder administers or
	// is a member of the given collective — guards contribution-import spoofing.
	VerifyCollectiveAccess(ctx context.Context, token, slug string) (bool, error)
	ListContributions(ctx context.Context, slug, token string, limit, offset int) ([]OCContribution, error)
}

// OCContribution mirrors opencollective.Contribution without the import.
// AmountCents is OC's valueInCents — a fixed ×100 of the major unit for
// every currency, NOT ISO-4217 minor units. Callers must convert via
// majorToMinor(AmountCents/100) before building an ExternalContribution.
type OCContribution struct {
	ID          string
	AmountCents int64
	Currency    string
	FromName    string
	FromSlug    string
	FromEmail   string
}

// ExternalContribution is the import boundary for every external donation
// source (OC, Ko-fi, BMC). AmountMinor is ISO-4217 minor units — providers
// that report in other conventions must convert before constructing this.
type ExternalContribution struct {
	ID          string
	AmountMinor int64
	Currency    string
	FromName    string
	FromSlug    string
	FromEmail   string
}

// tipEnqueuer is the subset of worker.Enqueuer tips needs.
type tipEnqueuer interface {
	Enqueue(taskType string, payload []byte, opts ...interface{}) error
}

type backedRecoveryRecorder interface {
	RecordBackedTipRefund(ctx context.Context, tipID, paymentID pgtype.UUID) error
}

// SetBackedRecovery wires the §128 backed-refund recovery recorder.
func (s *Service) SetBackedRecovery(recovery backedRecoveryRecorder) { s.backedRecovery = recovery }

type tipRecoveryManager interface {
	RecordWalletRecoveryCase(ctx context.Context, userID pgtype.UUID, kind string, sourceID pgtype.UUID, amount int64, reason string, metadata map[string]any) error
	ResolveWalletRecoveryCaseBySource(ctx context.Context, kind string, sourceID pgtype.UUID, actor pgtype.UUID, note string) error
}

// SetRecoveryManager wires the wallet recovery-case owner without giving the
// tips service direct access to wallet tables.
func (s *Service) SetRecoveryManager(recovery tipRecoveryManager) { s.recovery = recovery }

// Service coordinates tip settings, settlement, and history. Transactional
// boundaries (wallet ledger pairs) live inside *Store; tests fake tipStore.
type Service struct {
	store          tipStore
	recovery       tipRecoveryManager
	backedRecovery backedRecoveryRecorder
	settings       SettingsReader
	perms          PermChecker
	payments       PaymentCreator
	refunder       PaymentRefunder
	providers      ProviderLister
	features       FeatureChecker
	orgs           OrgRoleChecker
	oc             OCClient
	notifier       Notifier
	enqueuer       tipEnqueuer
	locker         SyncLocker
	clawNotifier   NotificationCreator
	// activity emits wallet activity events — the tip.sent points award for
	// the sender (ADR-136). Optional — nil-safe.
	activity    wallet.ActivityEmitter
	affResolver AffiliateURLResolver
	bmc         BMCClient
	siteURL     string
	// backedSettler routes fiat tip settlement to the recipient's backed
	// (onchain) balance — §128: real-money value must not land as
	// spend-only bonus credits. Satisfied by *stablecoin.Service when the
	// feature is live; nil keeps the legacy credits settle.
	backedSettler BackedSettler
	// senderWallets reports whether a member's §128 wallet can originate a
	// delegated-signer transfer — the create-time gate for MethodStablecoin
	// so an unsettleable sender fails fast instead of leaving a pending tip
	// for the TTL sweep. Nil seam → no pre-create check (unit tests).
	senderWallets SenderWalletChecker
}

// SenderWalletChecker reports whether a member's §128 wallet is ready to
// send — provisioned, active, delegated signer registered (the same gate
// stablecoin.Settle enforces at send time).
type SenderWalletChecker interface {
	WalletSettleable(ctx context.Context, userID pgtype.UUID) (bool, error)
}

// SetSenderWalletChecker injects the §128 sender-wallet seam.
func (s *Service) SetSenderWalletChecker(c SenderWalletChecker) { s.senderWallets = c }

// BackedSettler settles a fiat tip to the recipient's stablecoin wallet.
// Returns (done true) when the onchain path applied; false → caller falls
// back to the credits ledger (recipient unprovisioned/suspended). Errors
// are retryable — callers must not fall back on error or a tip could
// settle twice.
type BackedSettler interface {
	SettleTipBacked(ctx context.Context, tipID, recipientUserID pgtype.UUID, netCredits int64) (bool, error)
}

// SetBackedSettler injects the §128 backed-settle seam.
func (s *Service) SetBackedSettler(b BackedSettler) { s.backedSettler = b }

// BMCSupporter is one imported Buy Me a Coffee donation. The amount stays
// in raw major units (Coffees × CoffeePrice, denominated in Currency) —
// majorToMinor owns the ISO-4217 conversion at import time.
type BMCSupporter struct {
	ID          string
	Coffees     float64
	CoffeePrice float64
	Currency    string
	Name        string
	Email       string
}

// BMCClient lists Buy Me a Coffee supporters for a personal access token.
// Nil seam → tips:bmc_sync is a no-op.
type BMCClient interface {
	ListSupporters(ctx context.Context, token string, page int) ([]BMCSupporter, bool, error)
}

// SetBMCClient injects the Buy Me a Coffee API client (§125).
func (s *Service) SetBMCClient(c BMCClient) { s.bmc = c }

// AffiliateURLResolver injects platform affiliate tracking into an outbound
// URL when its host matches an active §55 provider. Nil seam → no injection.
type AffiliateURLResolver interface {
	// Returns (resolvedURL, matched, err). matched=false → keep original URL.
	ResolveAffiliateLinkByURL(ctx context.Context, rawURL string) (resolved string, matched bool, err error)
	// SupportedDomains lists active providers a 'product' link may target —
	// surfaced to the settings UI so members link monetizable platforms only.
	SupportedDomains(ctx context.Context) ([]ProviderDomain, error)
}

// ProviderDomain is a monetizable platform (name + link host).
type ProviderDomain struct {
	Name   string `json:"name"`
	Domain string `json:"domain"`
}

// SupportedProductDomains returns the active provider list for the settings
// UI — nil resolver or disabled affiliate flag yields an empty list.
func (s *Service) SupportedProductDomains(ctx context.Context) []ProviderDomain {
	if s.affResolver == nil {
		return nil
	}
	if s.features != nil && !s.features.IsEnabled(ctx, "feature.affiliate_program") {
		return nil
	}
	doms, err := s.affResolver.SupportedDomains(ctx)
	if err != nil {
		return nil
	}
	return doms
}

// SetAffiliateResolver injects the §55 affiliate matcher used by the
// /tips/links/{id}/out redirect (§125 external link monetization).
func (s *Service) SetAffiliateResolver(r AffiliateURLResolver) { s.affResolver = r }

// ResolveAffiliateURL returns the tracking-injected URL when the affiliate
// program is enabled and rawURL's host matches a provider; (rawURL, false,
// nil) otherwise. Resolver errors degrade to a plain redirect — a broken
// provider lookup must never strand a donor.
func (s *Service) ResolveAffiliateURL(ctx context.Context, rawURL string) (string, bool, error) {
	if s.affResolver == nil || (s.features != nil && !s.features.IsEnabled(ctx, "feature.affiliate_program")) {
		return rawURL, false, nil
	}
	resolved, matched, err := s.affResolver.ResolveAffiliateLinkByURL(ctx, rawURL)
	if err != nil {
		slog.Warn("tips: affiliate resolution failed, redirecting untracked", "error", err)
		return rawURL, false, nil
	}
	return resolved, matched, nil
}

// SetSettings injects the global system_settings reader.
func (s *Service) SetSettings(r SettingsReader) { s.settings = r }

// SetPermChecker injects the RBAC resolver adapter.
func (s *Service) SetPermChecker(p PermChecker) { s.perms = p }

// SetPaymentsService injects the §17 payment creator for fiat tips.
func (s *Service) SetPaymentsService(p PaymentCreator) { s.payments = p }

// SetProviderLister injects the configured-provider reporter for public
// fiat-method filtering.
func (s *Service) SetProviderLister(p ProviderLister) { s.providers = p }

// SetPaymentRefunder injects the §17 provider-refund seam used by
// AdminRefundTip so fiat tips refund the donor, not just claw back credits.
func (s *Service) SetPaymentRefunder(r PaymentRefunder) { s.refunder = r }

// SetSyncLocker injects the distributed lock used by OC collective sync.
func (s *Service) SetSyncLocker(l SyncLocker) { s.locker = l }

// SetClawbackNotifier injects the synchronous notification creator used to
// tell recipients their tip was refunded and their wallet debited.
func (s *Service) SetClawbackNotifier(n NotificationCreator) { s.clawNotifier = n }

// SetOrgChecker injects the organizations role/owner seam.
func (s *Service) SetOrgChecker(o OrgRoleChecker) { s.orgs = o }

// SetOCClient injects the Open Collective API client.
func (s *Service) SetOCClient(c OCClient) { s.oc = c }

// SetNotifier injects the tip.received notification fan-out.
func (s *Service) SetNotifier(n Notifier) { s.notifier = n }

// SetEnqueuer injects the Asynq enqueuer.
func (s *Service) SetEnqueuer(e tipEnqueuer) { s.enqueuer = e }

// SetActivityEmitter injects the wallet activity emitter used to award the
// sender tip.sent points on settled tips (ADR-136 — the tip sender is the
// points recipient, not the tip receiver). Optional — nil-safe.
func (s *Service) SetActivityEmitter(e wallet.ActivityEmitter) { s.activity = e }

// emitActivity records a wallet activity event and enqueues its processing.
// Fire-and-forget (Rule 8): failures are logged, never propagated.
func (s *Service) emitActivity(ctx context.Context, userID pgtype.UUID, key, reference string) {
	if s.activity == nil || !userID.Valid {
		return
	}

	event, err := s.activity.EmitActivityEvent(ctx, userID, wallet.EmitActivityEventInput{
		ActivityKey: key,
		Reference:   reference,
	})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("tips: emit activity event failed", "activity_key", key, "error", err)
		}
		return
	}

	if err := s.activity.EnqueueProcessActivityEvent(ctx, event.ID); err != nil {
		slog.Warn("tips: enqueue activity event failed", "activity_key", key, "error", err)
	}
}

// SetSiteURL sets the public site URL for building webhook URLs.
func (s *Service) SetSiteURL(u string) { s.siteURL = u }

// FeatureChecker reads the feature_flags table (features.Checker). The
// admin UI toggles tips.enabled/tips.opencollective there — NOT in
// system_settings — so this seam is required for the flag to work.
type FeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// SetFeatureChecker injects the feature-flag checker.
func (s *Service) SetFeatureChecker(f FeatureChecker) { s.features = f }

func (s *Service) featureEnabled(ctx context.Context) bool {
	if s.features != nil {
		return s.features.IsEnabled(ctx, "tips.enabled")
	}
	// Fallback keeps unit tests working without a features seam.
	return s.settings != nil && s.settings.GetBoolOr(ctx, "tips.enabled", false)
}

func (s *Service) ocEnabled(ctx context.Context) bool {
	if s.features != nil {
		return s.features.IsEnabled(ctx, "tips.opencollective")
	}
	return s.settings != nil && s.settings.GetBoolOr(ctx, "tips.opencollective", false)
}

func (s *Service) feePercent(ctx context.Context) int {
	if s.settings == nil {
		return 0
	}
	pct := s.settings.GetIntOr(ctx, "tips.fee_percent", 0)
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

// IsBlocked reports whether either user has blocked the other (§41).
func (s *Service) IsBlocked(ctx context.Context, a, b pgtype.UUID) (bool, error) {
	// tipStore is an interface; only the concrete *Store can run the
	// user_blocks EXISTS check. Test fakes have no DB — treat as unblocked.
	if st, ok := s.store.(*Store); ok {
		return st.isBlocked(ctx, a, b)
	}
	return false, nil
}
