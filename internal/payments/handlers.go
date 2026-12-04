// Package payments — HTTP handlers for the Payment Core system.
// // Every handler is a method on Handlers so dependencies (Service) are
// injected via the constructor, never read from globals. Responses follow
// the JapaConnect API envelope: success bodies are wrapped in {"data": ...}
// and errors in {"error":{"code":"...","message":"..."}}. Permission
// enforcement is handled by middleware wired at the router level.
package payments

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
)

const defaultPageSize int32 = 20

// SettingsProvider abstracts system_settings access for pricing config
// (SETTING-001 / Rule 3). *config.Settings satisfies this structurally.
// When nil, the handler falls back to compiled-in defaults.
type SettingsProvider interface {
	GetIntOr(ctx context.Context, key string, fallback int) int
	GetStringOr(ctx context.Context, key, fallback string) string
}

// Handlers holds dependencies for payment HTTP handlers.
type Handlers struct {
	Service             *Service
	StripeSecretKey     string // JC_STRIPE_SECRET_KEY — Stripe API key
	StripeWebhookSecret string // JC_STRIPE_WEBHOOK_SECRET — Stripe webhook signing secret
	NOWPaymentsIPNKey   string // JC_NOWPAYMENTS_IPN_SECRET — NOWPayments IPN HMAC key
	PaystackSecretKey   string // Paystack secret key for webhook HMAC verification
	settings            SettingsProvider
	// PayoutWebhookHandler delegates transfer.* events to the wallet
	// payout processor (SEC-W-NGN) — wired to wallet.Service.
	PayoutWebhookHandler func(ctx context.Context, payload []byte, signature string) error
}

// NewHandlers creates Handlers with the given Service.
func NewHandlers(service *Service) *Handlers {
	return &Handlers{Service: service}
}

// SetSettings wires the hot-reloadable settings reader for pricing config
// (SETTING-001). When wired, plan prices are read from system_settings;
// otherwise compiled-in defaults are used.
func (h *Handlers) SetSettings(sp SettingsProvider) { h.settings = sp }

// ---------------------------------------------------------------------------
// Pricing Plans & Payment Providers
// ---------------------------------------------------------------------------

// PricingPlan represents a subscription plan available to users.
type PricingPlan struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Features    []PlanFeature `json:"features"`
	Monthly     PlanPricing   `json:"monthly"`
	Yearly      PlanPricing   `json:"yearly"`
	Highlighted bool          `json:"highlighted"`
	Tier        string        `json:"tier"`
	// Subscribable reports whether POST /subscriptions accepts a plan code
	// derived from this slug ({slug}_monthly|{slug}_yearly). §17 wires
	// recurring billing to the pro/business codes only — admin can create
	// arbitrary display plans, but without the flag the subscribe flow
	// offers plans that always fail with `invalid`.
	Subscribable bool `json:"subscribable"`
}

// ptrString dereferences a *string safely, returning "" for nil.
func ptrString(p *string) string {
	if p == nil {
		return ""
	}

	return *p
}

// PlanPricing holds price information for a billing cycle.
type PlanPricing struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

// PlanFeature describes a feature included in a plan.
type PlanFeature struct {
	Text     string `json:"text"`
	Included bool   `json:"included"`
}

// PaymentProviderInfo describes an available payment provider.
type PaymentProviderInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	// Recurring reports whether the provider can run subscription
	// (recurring) checkout — §17/ADR-012: Stripe and Paystack only. One-time
	// providers (credit, crypto, manual) must not be offered for
	// POST /subscriptions — checkout fails validation for them.
	Recurring bool `json:"recurring"`
}

// ListPricingPlans handles GET /api/v1/pricing/plans.
// Returns the available subscription plans with pricing details.
// Plans are read from the subscription_plans table (managed via the admin
// panel). If no rows exist yet, falls back to system_settings pricing config
// and ultimately to compiled-in defaults (Rule 3).
func (h *Handlers) ListPricingPlans(w http.ResponseWriter, r *http.Request) {
	// Try DB-managed plans first.
	dbPlans, err := gen.New(h.Service.db.Reader).ListActiveSubscriptionPlans(r.Context())
	if err == nil && len(dbPlans) > 0 {
		plans := make([]PricingPlan, 0, len(dbPlans))

		for _, p := range dbPlans {
			var features []PlanFeature
			_ = json.Unmarshal(p.Features, &features)
			plans = append(plans, PricingPlan{
				ID:           p.Slug,
				Name:         p.Name,
				Description:  p.Description,
				Highlighted:  p.Highlighted,
				Features:     features,
				Monthly:      PlanPricing{Amount: p.MonthlyAmount, Currency: p.Currency},
				Yearly:       PlanPricing{Amount: p.YearlyAmount, Currency: p.Currency},
				Tier:         ptrString(p.Tier),
				Subscribable: isValidSubscriptionPlan(p.Slug + "_monthly"),
			})
		}

		errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": plans})

		return
	}

	// Fallback: system_settings-configured defaults (SETTING-001 / Rule 3).
	currency := "NGN"
	proMonthly := int64(500000)
	proYearly := int64(5000000)
	bizMonthly := int64(1500000)
	bizYearly := int64(15000000)

	if h.settings != nil {
		currency = h.settings.GetStringOr(r.Context(), "pricing.currency", "NGN")
		proMonthly = int64(h.settings.GetIntOr(r.Context(), "pricing.plan.pro.monthly_amount", 500000))
		proYearly = int64(h.settings.GetIntOr(r.Context(), "pricing.plan.pro.yearly_amount", 5000000))
		bizMonthly = int64(h.settings.GetIntOr(r.Context(), "pricing.plan.business.monthly_amount", 1500000))
		bizYearly = int64(h.settings.GetIntOr(r.Context(), "pricing.plan.business.yearly_amount", 15000000))
	}

	plans := []PricingPlan{
		{
			ID:          "free",
			Name:        "Free",
			Description: "Get started with core community features",
			Highlighted: false,
			Features: []PlanFeature{
				{Text: "Community forum access", Included: true},
				{Text: "Basic profile", Included: true},
				{Text: "5 posts per month", Included: true},
				{Text: "Public spaces", Included: true},
				{Text: "AI assistant (10 queries/day)", Included: true},
				{Text: "Priority support", Included: false},
				{Text: "Advanced analytics", Included: false},
				{Text: "Custom branding", Included: false},
			},
			Monthly:      PlanPricing{Amount: 0, Currency: currency},
			Yearly:       PlanPricing{Amount: 0, Currency: currency},
			Tier:         "regular",
			Subscribable: false,
		},
		{
			ID:          "pro",
			Name:        "Pro",
			Description: "For professionals building their diaspora network",
			Highlighted: true,
			Features: []PlanFeature{
				{Text: "Everything in Free", Included: true},
				{Text: "Unlimited posts", Included: true},
				{Text: "AI assistant (100 queries/day)", Included: true},
				{Text: "Priority support", Included: true},
				{Text: "Advanced analytics", Included: true},
				{Text: "Document verification", Included: true},
				{Text: "Custom branding", Included: false},
			},
			Monthly:      PlanPricing{Amount: proMonthly, Currency: currency},
			Yearly:       PlanPricing{Amount: proYearly, Currency: currency},
			Tier:         "pro",
			Subscribable: true,
		},
		{
			ID:          "business",
			Name:        "Business",
			Description: "For organisations and power users",
			Highlighted: false,
			Features: []PlanFeature{
				{Text: "Everything in Pro", Included: true},
				{Text: "Unlimited AI queries", Included: true},
				{Text: "Team management", Included: true},
				{Text: "API access", Included: true},
				{Text: "Dedicated support", Included: true},
				{Text: "Custom integrations", Included: true},
				{Text: "Advanced analytics", Included: true},
				{Text: "Custom branding", Included: true},
			},
			Monthly:      PlanPricing{Amount: bizMonthly, Currency: currency},
			Yearly:       PlanPricing{Amount: bizYearly, Currency: currency},
			Tier:         "business",
			Subscribable: true,
		},
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": plans})
}

// ListPaymentProviders handles GET /api/v1/payment-providers.
// Returns the available payment providers with their availability status.
// `enabled` mirrors boot-time registration (ProviderNames) — the same
// truth CreatePayment dispatches on — so an uncredentialed provider is
// reported disabled instead of baiting an InitiatePayment failure at
// checkout. manual_transfer is donation-rail only, not a checkout option.
func (h *Handlers) ListPaymentProviders(w http.ResponseWriter, r *http.Request) {
	registered := map[string]bool{}
	for _, n := range h.Service.ProviderNames() {
		registered[n] = true
	}
	providers := []PaymentProviderInfo{
		{
			ID:          ProviderPaystack,
			Name:        "Paystack",
			Description: "Card, bank transfer, USSD",
			Enabled:     registered[ProviderPaystack],
			Recurring:   true, // §17/ADR-012: subscription-capable
		},
		{
			ID:          ProviderStripe,
			Name:        "Stripe",
			Description: "International cards",
			Enabled:     registered[ProviderStripe],
			Recurring:   true, // §17/ADR-012: subscription-capable
		},
		{
			ID:          ProviderNOWPayments,
			Name:        "Crypto",
			Description: "Bitcoin, USDT, ETH",
			Enabled:     registered[ProviderNOWPayments],
		},
		{
			ID:          ProviderCredit,
			Name:        "Wallet Credits",
			Description: "Pay from your balance",
			Enabled:     true, // Credit payments are always available
		},
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": providers})
}

// allowUnsignedWebhooks reports whether unsigned provider webhooks are
// accepted. This is a development-only escape hatch: it honours
// JC_ALLOW_UNSIGNED_WEBHOOKS=true only when JC_ENV is development/test, and
// logs a warning every time the bypass is taken so it can never slip into
// production silently. In production the bypass is always off — a missing
// secret returns 500 misconfigured.
func allowUnsignedWebhooks(provider string) bool {
	if !strings.EqualFold(os.Getenv("JC_ALLOW_UNSIGNED_WEBHOOKS"), "true") {
		return false
	}

	env := strings.ToLower(strings.TrimSpace(os.Getenv("JC_ENV")))
	if env != "" && env != "development" && env != "test" && env != "testing" {
		slog.Error("payments: JC_ALLOW_UNSIGNED_WEBHOOKS ignored outside development/test",
			"provider", provider, "env", os.Getenv("JC_ENV"))

		return false
	}

	slog.Warn("payments: accepting unsigned webhook (dev bypass JC_ALLOW_UNSIGNED_WEBHOOKS)",
		"provider", provider)

	return true
}

// ---------------------------------------------------------------------------
// Shared helpers
// ---------------------------------------------------------------------------

// parseUUIDParam extracts a URL parameter and scans it into a pgtype.UUID.
func parseUUIDParam(r *http.Request, param string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(chi.URLParam(r, param)); err != nil {
		return pgtype.UUID{}, err
	}

	return id, nil
}

// requireUser resolves the authenticated user from the request context.
func (h *Handlers) requireUser(w http.ResponseWriter, r *http.Request) (*auth.AuthenticatedUser, bool) {
	user := auth.FromContext(r.Context())
	if user == nil {
		errpkg.WriteError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return nil, false
	}

	return user, true
}

// handleServiceError translates a Service-layer error into the appropriate HTTP response.
func handleServiceError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrProviderNotConfigured) {
		// Deployment can't serve that provider — same class as
		// plan_not_configured, so 503 rather than a misleading 500.
		errpkg.WriteError(w, http.StatusServiceUnavailable, "provider_not_configured",
			"This payment provider is not configured on this deployment")
		return
	}
	if errors.Is(err, ErrProviderFailure) {
		// §17: provider-first calls must surface upstream failure as 502,
		// not a generic 500 — a 500 invites retry where the provider call
		// may already have succeeded (divergence).
		errpkg.WriteError(w, http.StatusBadGateway, "provider_error",
			"The payment provider could not complete the request")
		return
	}
	if errors.Is(err, ErrRefundExceedsBalance) {
		errpkg.WriteError(w, http.StatusConflict, "refund_exceeds_balance", err.Error())
		return
	}
	if errors.Is(err, ErrSubscriptionCheckoutInProgress) {
		errpkg.WriteError(w, http.StatusConflict, "subscription_checkout_in_progress",
			"A subscription checkout is already in progress — finish or let it expire first")
		return
	}
	errpkg.HandleServiceError(w, err)
}

// parsePageSize extracts and clamps the page_size query parameter.
func parsePageSize(r *http.Request) int32 {
	s := r.URL.Query().Get("page_size")
	if s == "" {
		return defaultPageSize
	}

	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return defaultPageSize
	}

	if n > MaxPageSize {
		return MaxPageSize
	}

	// #nosec G109 // value bounded by MaxPageSize check
	return int32(n)
}

// parsePageSizeOffset extracts the page_offset query parameter.
func parsePageSizeOffset(r *http.Request) int32 {
	s := r.URL.Query().Get("page_offset")
	if s == "" {
		return 0
	}

	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}

	// #nosec G109 // value bounded by MaxPageSize check
	// #nosec G115 // value bounded by caller
	return int32(n)
}

// ---------------------------------------------------------------------------
// Payment Handlers
// ---------------------------------------------------------------------------

// InitiatePayment handles POST /api/v1/payments/initiate.
func (h *Handlers) InitiatePayment(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	var input struct {
		Provider     string                 `json:"provider"`
		PurposeType  string                 `json:"purpose_type"`
		PurposeID    string                 `json:"purpose_id"`
		Amount       int64                  `json:"amount"`
		Currency     string                 `json:"currency"`
		Metadata     map[string]interface{} `json:"metadata"`
		DiscountCode string                 `json:"discount_code"`
		ReturnURL    string                 `json:"return_url"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	if input.Provider == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_provider", "provider is required")
		return
	}

	// BUG-P015: validate provider against the recognized enum so an invalid
	// value gets a structured 400 instead of surfacing as a raw 500 from the
	// DB CHECK constraint (migration 000211).
	if !IsValidProvider(input.Provider) {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_provider",
			fmt.Sprintf("provider must be one of: paystack, stripe, nowpayments, manual_transfer, credit (got %q)", input.Provider))
		return
	}

	if input.PurposeType == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_purpose_type", "purpose_type is required")
		return
	}

	// BUG-P015: validate purpose_type against the recognized enum so an
	// invalid value gets a structured 400 instead of surfacing as a raw 500
	// from the DB CHECK constraint (migration 000358).
	if !IsValidPurposeType(input.PurposeType) {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_purpose_type",
			fmt.Sprintf("purpose_type must be one of: pro_membership, org_boost, donation, course_access, credit_purchase, ad_slot, form_submission, service_booking_fee (got %q)", input.PurposeType))
		return
	}

	// §111: booking-fee payments are minted only by the booking checkout
	// (POST /services/:id/bookings) — its amount is the server-computed
	// platform fee and its purpose_id the booking row. Letting callers
	// create them directly with arbitrary amounts/purpose_ids would let a
	// cheap self-made payment mark another user's booking as "paid".
	if input.PurposeType == PurposeServiceBookingFee {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_purpose_type",
			"service_booking_fee payments are created by the booking checkout")
		return
	}

	// ad_slot has no fulfillment consumer — campaigns are funded from
	// wallet credits (§61), not payment intents. Accepting the purpose
	// would let a payment mark itself "paid" while funding nothing.
	if input.PurposeType == PurposeAdSlot {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_purpose_type",
			"ad_slot payments are not accepted — campaigns are funded from wallet credits")
		return
	}

	// credit_purchase + pro_membership have dedicated server-priced flows
	// (POST /wallet/credits/purchase, the subscription checkout) that own the
	// amount AND the metadata. Via this endpoint a caller could supply
	// metadata.credits_to_grant / currency_code verbatim — minting arbitrary
	// wallet credits for a kobo — or attach a cheap self-made payment to a
	// Pro activation. Reject them here; the service-level CreatePayment used
	// by those flows is unaffected.
	if input.PurposeType == PurposeCreditPurchase || input.PurposeType == PurposeProMembership {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_purpose_type",
			input.PurposeType+" payments are created by their dedicated checkout")
		return
	}

	// org_boost is likewise minted by the dedicated boost checkout — a
	// self-made intent settles as a bare paid row that grants nothing, which
	// only serves to pollute the ledger and webhook surface.
	if input.PurposeType == PurposeOrgBoost {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_purpose_type",
			"org_boost payments are created by the boost checkout")
		return
	}

	// donation is minted only by the tip checkout (POST /tips →
	// createFiatTip) — its purpose_id IS the tip row and the payment worker
	// keys settle/fail/clawback on it. A caller-supplied purpose_id would
	// let a cheap self-made payment settle, fail, or claw back someone
	// else's tip (same class as service_booking_fee above).
	if input.PurposeType == PurposeDonation {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_purpose_type",
			"donation payments are created by the tip flow")
		return
	}

	if input.Amount <= 0 {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_amount", "Amount must be positive")
		return
	}

	// Look up the payer's email — Paystack /transaction/initialize requires
	// it (BUG-004). Other providers ignore the field.
	email, _ := gen.New(h.Service.db.Reader).GetUserEmail(r.Context(),
		user.UserID,
	)

	result, err := h.Service.CreatePayment(r.Context(), user.UserID, CreatePaymentInput{
		Provider:     input.Provider,
		PurposeType:  input.PurposeType,
		PurposeID:    input.PurposeID,
		Amount:       input.Amount,
		Currency:     input.Currency,
		Email:        email,
		Metadata:     input.Metadata,
		DiscountCode: input.DiscountCode,
		ReturnURL:    input.ReturnURL,
	})
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{
		"data": toPaymentAPIResponse(result.Payment, result.CheckoutURL),
	})
}

// HandlePaystackWebhook handles POST /api/v1/payments/webhook/paystack.
// This endpoint is public (no auth required) as webhooks come from external services.
func (h *Handlers) HandlePaystackWebhook(w http.ResponseWriter, r *http.Request) {
	// Read raw body for signature verification.
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Failed to read request body")
		return
	}

	defer func() { _ = r.Body.Close() }()

	// Verify Paystack webhook signature (HMAC-SHA256 of body with secret key).
	// Reject unsigned webhooks unless the dev-only bypass is active (§5.2).
	if h.PaystackSecretKey == "" {
		if !allowUnsignedWebhooks(ProviderPaystack) {
			errpkg.WriteError(w, http.StatusInternalServerError, "misconfigured", "Paystack webhook secret not configured")
			return
		}
	} else {
		sig := r.Header.Get("X-Paystack-Signature")
		if err := verifyPaystackSignature(body, sig, h.PaystackSecretKey); err != nil {
			errpkg.WriteError(w, http.StatusUnauthorized, "invalid_signature", "Invalid webhook signature")
			return
		}
	}

	// Parse event — populate Payload map from raw body for provider-specific
	// field access, then extract event ID and provider reference.
	var event WebhookEvent

	event.Payload = make(map[string]interface{})
	if err := json.Unmarshal(body, &event.Payload); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_event", "Invalid webhook event")
		return
	}

	event.Provider = ProviderPaystack
	event.RawPayload = body
	event.EventID = extractPaystackEventID(event.Payload)
	event.ProviderRef = extractPaystackProviderRef(event.Payload)
	event.EventType, _ = event.Payload["event"].(string)

	// Resolve payment status from the Paystack event type in the payload.
	status := resolvePaystackStatus(event)

	// SEC-W-NGN: transfer.* events are OUTBOUND payouts (wallet package),
	// not inbound payments — delegate to the payout webhook processor.
	// Paystack has a single webhook URL so both share this route.
	if strings.HasPrefix(event.EventType, "transfer.") {
		if h.PayoutWebhookHandler != nil {
			sig := r.Header.Get("x-paystack-signature")
			if err := h.PayoutWebhookHandler(r.Context(), body, sig); err != nil {
				slog.Error("paystack payout webhook failed", "error", err)
				errpkg.WriteError(w, http.StatusUnauthorized, "payout_webhook_error", "Failed to process transfer event")
				return
			}
		}
		errpkg.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}

	// Process webhook
	if err := h.Service.ProcessWebhook(r.Context(), ProviderPaystack, event, status); err != nil {
		slog.Error("paystack webhook processing failed", "error", err)
		errpkg.CaptureException(fmt.Errorf("paystack webhook processing failed %w", err))
		errpkg.WriteError(w, http.StatusInternalServerError, "webhook_error", "Failed to process webhook")

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// HandleStripeWebhook handles POST /api/v1/payments/webhook/stripe.
// This endpoint is public (no auth required) as webhooks come from external services.
func (h *Handlers) HandleStripeWebhook(w http.ResponseWriter, r *http.Request) {
	// Read raw body for signature verification.
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Failed to read request body")
		return
	}

	defer func() { _ = r.Body.Close() }()

	// Verify Stripe webhook signature (HMAC-SHA256 with webhook secret).
	// Reject unsigned webhooks unless the dev-only bypass is active (§5.2).
	if h.StripeWebhookSecret == "" {
		if !allowUnsignedWebhooks(ProviderStripe) {
			errpkg.WriteError(w, http.StatusInternalServerError, "misconfigured", "Stripe webhook secret not configured")
			return
		}
	} else {
		sig := r.Header.Get("Stripe-Signature")
		if err := verifyStripeSignature(body, sig, h.StripeWebhookSecret); err != nil {
			errpkg.WriteError(w, http.StatusUnauthorized, "invalid_signature", "Invalid webhook signature")
			return
		}
	}

	// Parse event — populate Payload map from raw body for provider-specific
	// field access, then extract event ID and provider reference.
	var event WebhookEvent

	event.Payload = make(map[string]interface{})
	if err := json.Unmarshal(body, &event.Payload); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_event", "Invalid webhook event")
		return
	}

	event.Provider = ProviderStripe
	event.RawPayload = body
	event.EventID = extractStripeEventID(event.Payload)
	event.ProviderRef = extractStripeProviderRef(event.Payload)
	event.AlternateProviderRef = extractStripePaymentIntentRef(event.Payload)
	event.EventType, _ = event.Payload["type"].(string)

	// Resolve payment status from the Stripe event type.
	status := resolveStripeStatus(event)

	// Process webhook
	if err := h.Service.ProcessWebhook(r.Context(), ProviderStripe, event, status); err != nil {
		slog.Error("stripe webhook processing failed", "error", err)
		errpkg.CaptureException(fmt.Errorf("stripe webhook processing failed %w", err))
		errpkg.WriteError(w, http.StatusInternalServerError, "webhook_error", "Failed to process webhook")

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// HandleNOWPaymentsWebhook handles POST /api/v1/payments/webhook/nowpayments.
// This endpoint is public (no auth required) as webhooks come from external services.
// NOWPayments IPN sends HMAC-SHA256 of the payload using the IPN secret,
// with the signature in the x-nowpayments-sig header.
func (h *Handlers) HandleNOWPaymentsWebhook(w http.ResponseWriter, r *http.Request) {
	// Read raw body for signature verification.
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Failed to read request body")
		return
	}

	defer func() { _ = r.Body.Close() }()

	// Verify NOWPayments IPN signature (HMAC-SHA256 with IPN secret).
	// Reject unsigned webhooks unless the dev-only bypass is active (§5.2).
	if h.NOWPaymentsIPNKey == "" {
		if !allowUnsignedWebhooks(ProviderNOWPayments) {
			errpkg.WriteError(w, http.StatusInternalServerError, "misconfigured", "NOWPayments IPN secret not configured")
			return
		}
	} else {
		sig := r.Header.Get("x-nowpayments-sig")
		if err := verifyNOWPaymentsSignature(body, sig, h.NOWPaymentsIPNKey); err != nil {
			errpkg.WriteError(w, http.StatusUnauthorized, "invalid_signature", "Invalid webhook signature")
			return
		}
	}

	// Parse event — populate Payload map from raw body for provider-specific
	// field access, then extract event ID and provider reference.
	var event WebhookEvent

	event.Payload = make(map[string]interface{})
	if err := json.Unmarshal(body, &event.Payload); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_event", "Invalid webhook event")
		return
	}

	event.Provider = ProviderNOWPayments
	event.RawPayload = body
	event.EventID = extractNOWPaymentsEventID(event.Payload)
	event.ProviderRef = extractNOWPaymentsProviderRef(event.Payload)

	if ps, ok := event.Payload["payment_status"].(string); ok {
		event.EventType = ps
	}

	// Resolve payment status from the NOWPayments event payload.
	status := resolveNOWPaymentsStatus(event)

	// Process webhook
	if err := h.Service.ProcessWebhook(r.Context(), ProviderNOWPayments, event, status); err != nil {
		slog.Error("nowpayments webhook processing failed", "error", err)
		errpkg.CaptureException(fmt.Errorf("nowpayments webhook processing failed %w", err))
		errpkg.WriteError(w, http.StatusInternalServerError, "webhook_error", "Failed to process webhook")

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// resolvePaystackStatus maps Paystack event types to payment status strings.
// Handles the common Paystack event types; unknown events default to
// "processing" rather than "failed" so pending/in-progress payments are not
// prematurely marked failed (Guide §3.2).
func resolvePaystackStatus(event WebhookEvent) string {
	ev, _ := event.Payload["event"].(string)
	switch ev {
	case "charge.success", "transfer.success":
		return "succeeded"
	case "refund.processed":
		return "refunded"
	case "charge.dispute.create", "charge.dispute.remind":
		return "disputed"
	case "charge.dispute.resolve":
		if data, ok := event.Payload["data"].(map[string]interface{}); ok {
			switch data["resolution"] {
			case "merchant-accepted":
				return "refunded"
			case "declined":
				// Paystack uses "declined" for the merchant's evidence response.
				// Treat it as a win only when the dispute object itself is final;
				// an awaiting-bank-feedback response keeps the payment disputed.
				if data["status"] == "resolved" {
					return "succeeded"
				}
			}
		}
		return "disputed"
	case "not.processed", "transfer.failed", "charge.failed":
		return "failed"
	}

	return "processing"
}

// resolveStripeStatus maps Stripe event types to payment status strings.
// Handles payment_intent, charge, and refund events; unknown events default
// to "processing" rather than "failed".
func resolveStripeStatus(event WebhookEvent) string {
	ev, _ := event.Payload["type"].(string)
	switch ev {
	case "payment_intent.succeeded", "charge.succeeded":
		return "succeeded"
	case "payment_intent.payment_failed", "charge.failed":
		return "failed"
	case "charge.refunded":
		return "refunded"
	case "checkout.session.completed":
		// Checkout completion is only a payment success when the session is
		// actually paid; async methods can complete checkout before funds move.
		if data, ok := event.Payload["data"].(map[string]interface{}); ok {
			if obj, ok := data["object"].(map[string]interface{}); ok {
				switch obj["payment_status"] {
				case "paid", "no_payment_required":
					return "succeeded"
				}
			}
		}
		return "processing"
	case "checkout.session.async_payment_succeeded":
		return "succeeded"
	case "checkout.session.async_payment_failed", "checkout.session.expired":
		return "failed"
	case "charge.dispute.created", "charge.dispute.updated", "charge.dispute.funds_withdrawn":
		return "disputed"
	case "charge.dispute.funds_reinstated":
		return "succeeded"
	case "charge.dispute.closed":
		if data, ok := event.Payload["data"].(map[string]interface{}); ok {
			if obj, ok := data["object"].(map[string]interface{}); ok {
				switch obj["status"] {
				case "lost":
					return "refunded"
				case "won", "warning_closed":
					return "succeeded"
				}
			}
		}
		return "disputed"
	}

	return "processing"
}

// resolveNOWPaymentsStatus maps NOWPayments event data for payment status.
// NOWPayments sends "payment_status" with specific statuses.
func resolveNOWPaymentsStatus(event WebhookEvent) string {
	if ps, ok := event.Payload["payment_status"].(string); ok {
		switch ps {
		case "finished", "confirmed", "completed":
			return "succeeded"
		case "failed", "expired":
			return "failed"
		case "refunded":
			return "refunded"
		case "waiting", "confirming", "partially_paid":
			return "processing"
		}
	}

	return "processing"
}

// extractPaystackEventID extracts the event ID from a Paystack webhook payload.
// Paystack events carry "event" (type) and a "data.reference" (transaction ref).
// // The event ID is the dedup key for payment_webhook_events
// (UNIQUE(provider, event_id)), so it MUST be unique per logical event.
// Falling back to the bare event type (e.g. "charge.success") is unsafe —
// every charge.success in the platform would collide and the second payment
// would be silently skipped (BUG-007). Returning the bare transaction
// reference is equally unsafe — Paystack sends multiple event types for the
// same transaction (charge.success then refund.processed), and they would
// collide on the reference, silently dropping the refund event (BUG-P010).
// We therefore compose the event ID from reference + event_type so distinct
// events for the same transaction are processed independently while retries
// of the same event are deduped.
func extractPaystackEventID(payload map[string]interface{}) string {
	ev, _ := payload["event"].(string)
	providerRef := extractPaystackProviderRef(payload)

	if providerRef != "" && ev != "" {
		return fmt.Sprintf("%s:%s", providerRef, ev)
	}
	// Fall back to top-level id if present (some Paystack event formats).
	if id, ok := payload["id"].(string); ok && id != "" {
		return id
	}

	// Subscription/invoice lifecycle events have no transaction reference —
	// they nest the object id under data.id. Without this, every such event
	// produces an empty event_id and the payment_webhook_events dedupe
	// collapses them all onto a single (provider, "") row: the first event
	// wins and every later lifecycle event is silently dropped.
	if data, ok := payload["data"].(map[string]interface{}); ok {
		switch v := data["id"].(type) {
		case float64:
			return fmt.Sprintf("%s:%d", ev, int64(v))
		case string:
			if v != "" {
				return fmt.Sprintf("%s:%s", ev, v)
			}
		}
		// Last resort: the subscription code distinguishes lifecycle events
		// on the same object across event types.
		if code, ok := data["subscription_code"].(string); ok && code != "" && ev != "" {
			return fmt.Sprintf("%s:%s", ev, code)
		}
	}

	// Final fallback: hash the canonical payload — identical provider retries
	// dedupe correctly while distinct events never collapse onto "".
	if raw, err := json.Marshal(payload); err == nil {
		sum := sha256.Sum256(raw)
		return fmt.Sprintf("%s:%x", ev, sum[:16])
	}

	return ""
}

// extractPaystackProviderRef extracts the transaction reference that matches
// payments.provider_ref from a Paystack webhook payload.
func extractPaystackProviderRef(payload map[string]interface{}) string {
	if data, ok := payload["data"].(map[string]interface{}); ok {
		if ref, ok := data["reference"].(string); ok && ref != "" {
			return ref
		}
		// Dispute payloads wrap the original transaction; the dispute row
		// itself has no reference matching payments.provider_ref.
		if tx, ok := data["transaction"].(map[string]interface{}); ok {
			if ref, ok := tx["reference"].(string); ok && ref != "" {
				return ref
			}
		}
	}

	return ""
}

// extractStripeEventID extracts the event ID from a Stripe webhook payload.
// Stripe events have a top-level "id" field (evt_...) and "data.object.id".
func extractStripeEventID(payload map[string]interface{}) string {
	if id, ok := payload["id"].(string); ok && id != "" {
		return id
	}

	return ""
}

// extractStripeProviderRef extracts the object ID that matches
// payments.provider_ref from a Stripe webhook payload. For payment_intent
// events this is data.object.id (pi_... or cs_... for checkout sessions).
func extractStripeProviderRef(payload map[string]interface{}) string {
	if data, ok := payload["data"].(map[string]interface{}); ok {
		if obj, ok := data["object"].(map[string]interface{}); ok {
			objectKind, _ := obj["object"].(string)
			id, _ := obj["id"].(string)
			// Dispute and charge objects point at the payment intent; the
			// dp_/ch_ object id itself never matches payments.provider_ref.
			// A checkout session is different: its own cs_ id is the initial
			// provider_ref until the worker migrates the row to the payment intent.
			if objectKind != "checkout.session" && !strings.HasPrefix(id, "cs_") {
				if pi, ok := obj["payment_intent"].(string); ok && pi != "" {
					return pi
				}
			}
			// For payment_intent.succeeded, object.id is the payment intent ID.
			// For checkout.session.completed, object.id is the checkout session ID.
			if id != "" {
				return id
			}
		}
	}

	return ""
}

// extractStripePaymentIntentRef returns the canonical payment-intent reference
// carried by a Checkout Session. The worker uses it as a retry-safe alternate
// while migrating the payment row from the checkout-session reference.
func extractStripePaymentIntentRef(payload map[string]interface{}) string {
	if data, ok := payload["data"].(map[string]interface{}); ok {
		if obj, ok := data["object"].(map[string]interface{}); ok {
			if pi, ok := obj["payment_intent"].(string); ok {
				return pi
			}
		}
	}
	return ""
}

// extractNOWPaymentsEventID extracts the event ID from a NOWPayments IPN payload.
// // NOWPayments sends multiple IPN events for the same payment as it
// transitions waiting → confirming → finished, all sharing the same
// payment_id. Because payment_webhook_events dedups on
// UNIQUE(provider, event_id), using the bare payment_id would collapse
// all status transitions into one event — only the first IPN (e.g.
// "waiting" → processing) is processed and the "finished" IPN is
// silently dropped, so the payment is never marked succeeded (BUG-008).
// We therefore compose the event ID from payment_id + payment_status so
// each status transition is a distinct, dedup-safe event.
func extractNOWPaymentsEventID(payload map[string]interface{}) string {
	paymentID, _ := payload["payment_id"].(string)
	if paymentID == "" {
		// Fall back to order_id when payment_id is absent (early IPNs).
		paymentID, _ = payload["order_id"].(string)
	}

	if paymentID == "" {
		return ""
	}

	status, _ := payload["payment_status"].(string)
	if status == "" {
		return paymentID
	}

	return fmt.Sprintf("%s:%s", paymentID, status)
}

// extractNOWPaymentsProviderRef extracts the reference matching
// payments.provider_ref from a NOWPayments IPN payload.
func extractNOWPaymentsProviderRef(payload map[string]interface{}) string {
	if id, ok := payload["pay_address"].(string); ok && id != "" {
		return id
	}

	if id, ok := payload["order_id"].(string); ok && id != "" {
		return id
	}

	return ""
}

// ListPayments handles GET /api/v1/payments.
func (h *Handlers) ListPayments(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	limit := parsePageSize(r)
	offset := parsePageSizeOffset(r)

	payments, err := h.Service.ListPaymentsByUser(r.Context(), user.UserID, limit, offset)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": toPaymentAPIResponses(payments)})
}

// GetPayment handles GET /api/v1/me/payments/{id}.
// The route is user-scoped (/me/) so the payment must belong to the
// authenticated user — without this check any user in the platform could
// read another user's payment details by ID enumeration (BUG-P004).
func (h *Handlers) GetPayment(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid payment ID")
		return
	}

	payment, err := h.Service.GetPayment(r.Context(), id)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	// Enforce user ownership — the /me/ prefix means only the payer may
	// view their own payment. A mismatch indicates cross-user access.
	if payment.UserID != user.UserID {
		errpkg.WriteError(w, http.StatusForbidden, "payment_not_owned", "You do not have access to this payment")
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": toPaymentAPIResponse(payment, "")})
}

// RefundPayment handles POST /api/v1/payments/{id}/refund.
// Gated by payments.refund (admin-only). Verifies the payment exists in
// the platform and is in a refundable state (succeeded) before creating
// the refund record (BUG-P008, BUG-P009).
func (h *Handlers) RefundPayment(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid payment ID")
		return
	}

	// Verify the payment exists in this platform and is refundable.
	// Without this check, a refund could be created for a payment in
	// another platform (BUG-P008) or for a payment that was never
	// succeeded (BUG-P009).
	payment, err := h.Service.GetPayment(r.Context(), id)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	if payment.Status != PaymentStatusSucceeded {
		errpkg.WriteError(w, http.StatusConflict, "payment_not_refundable",
			"Payment must be in 'succeeded' status to be refunded")
		return
	}

	var input struct {
		Amount int64  `json:"amount"`
		Reason string `json:"reason"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	if input.Amount <= 0 {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_amount", "Amount must be positive")
		return
	}

	// Cap at the NET charged (gross − discount); the service enforces the
	// cumulative cap across prior refunds.
	if input.Amount > payment.Amount-payment.DiscountAmount {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_amount", "Refund amount cannot exceed amount paid")
		return
	}

	refund, err := h.Service.CreateRefund(r.Context(), CreateRefundInput{
		PaymentID: id.String(),

		Amount: input.Amount,
		Reason: input.Reason,
	})
	if err != nil {
		handleServiceError(w, err)
		return
	}

	// Defense-in-depth audit: every issued refund records the acting admin,
	// the payment, and its owner so cross-user refunds are traceable.
	slog.Warn("payments: refund issued",
		"actor_user_id", user.UserID.String(),
		"payment_id", id.String(),
		"payment_user_id", payment.UserID.String(),
		"amount", input.Amount,
		"currency", payment.Currency,
		"refund_id", refund.ID.String())

	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": refund})
}

// ---------------------------------------------------------------------------
// Subscription Handlers
// ---------------------------------------------------------------------------

// CreateSubscription handles POST /api/v1/subscriptions.
func (h *Handlers) CreateSubscription(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	var input struct {
		Plan     string `json:"plan"`
		Provider string `json:"provider"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	if input.Plan == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_plan", "plan is required")
		return
	}

	if input.Provider == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_provider", "provider is required")
		return
	}

	result, err := h.Service.CreateSubscription(r.Context(), user.UserID, CreateSubscriptionInput{
		Plan:     input.Plan,
		Provider: input.Provider,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrAlreadySubscribed):
			errpkg.WriteError(w, http.StatusConflict, "already_subscribed", "An active subscription already exists — cancel it before starting a new one")
		case errors.Is(err, ErrPlanNotConfigured):
			errpkg.WriteError(w, http.StatusServiceUnavailable, "plan_not_configured", "This plan is not available for the selected provider")
		case errors.Is(err, ErrProviderFailure):
			errpkg.WriteError(w, http.StatusBadGateway, "provider_error", "The payment provider could not start checkout")
		default:
			handleServiceError(w, err)
		}

		return
	}

	// Hosted checkout — the client redirects to checkout_url. No local row
	// exists until the provider's first-charge webhook confirms (§17).
	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": result})
}

// ListSubscriptions handles GET /api/v1/subscriptions.
func (h *Handlers) ListSubscriptions(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	limit := parsePageSize(r)
	offset := parsePageSizeOffset(r)

	subscriptions, err := h.Service.ListSubscriptionsByUser(r.Context(), user.UserID, limit, offset)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": subscriptions})
}

// GetActiveSubscription handles GET /api/v1/subscriptions/active.
func (h *Handlers) GetActiveSubscription(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	subscription, err := h.Service.GetActiveSubscription(r.Context(), user.UserID)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": subscription})
}

// CancelMySubscription handles POST /api/v1/me/subscription/cancel — cancels
// the caller's own active subscription (catalog: no ID in the path, derived
// from the authenticated user via GetActiveSubscription).
func (h *Handlers) CancelMySubscription(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	active, err := h.Service.GetActiveSubscription(r.Context(), user.UserID)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	subscription, err := h.Service.CancelSubscription(r.Context(), active.ID)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": subscription})
}

// ---------------------------------------------------------------------------
// Discount Code Handlers
// ---------------------------------------------------------------------------

// CreateDiscountCode handles POST /api/v1/discount-codes.
func (h *Handlers) CreateDiscountCode(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	var input struct {
		Code          string  `json:"code"`
		DiscountType  string  `json:"discount_type"`
		DiscountValue float64 `json:"discount_value"`
		ApplicableTo  string  `json:"applicable_to"`
		MaxUses       *int32  `json:"max_uses"`
		UsesPerUser   int32   `json:"uses_per_user"`
		GroupID       string  `json:"group_id"`
		ValidFrom     string  `json:"valid_from"`
		ValidUntil    string  `json:"valid_until"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	if input.Code == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_code", "code is required")
		return
	}

	if input.DiscountType == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_discount_type", "discount_type is required")
		return
	}

	if input.ApplicableTo == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_applicable_to", "applicable_to is required")
		return
	}

	validFrom := time.Now()
	if input.ValidFrom != "" {
		if err := validFrom.UnmarshalText([]byte(input.ValidFrom)); err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_valid_from", "Invalid valid_from format")
			return
		}
	}

	var validUntil *time.Time

	if input.ValidUntil != "" {
		t, err := time.Parse(time.RFC3339, input.ValidUntil)
		if err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_valid_until", "Invalid valid_until format")
			return
		}

		validUntil = &t
	}

	code, err := h.Service.CreateDiscountCode(r.Context(), CreateDiscountCodeInput{
		Code:          input.Code,
		DiscountType:  input.DiscountType,
		DiscountValue: input.DiscountValue,
		ApplicableTo:  input.ApplicableTo,
		MaxUses:       input.MaxUses,
		UsesPerUser:   input.UsesPerUser,
		GroupID:       input.GroupID,
		ValidFrom:     validFrom,
		ValidUntil:    validUntil,
		CreatedBy:     user.UserID.String(),
	})
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": code})
}

// ListDiscountCodes handles GET /api/v1/discount-codes.
func (h *Handlers) ListDiscountCodes(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	limit := parsePageSize(r)
	offset := parsePageSizeOffset(r)

	codes, err := h.Service.ListDiscountCodes(r.Context(), limit, offset)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": codes})
}

// ValidateDiscountCode handles POST /api/v1/discount-codes/validate.
func (h *Handlers) ValidateDiscountCode(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	var input struct {
		Code        string `json:"code"`
		PurposeType string `json:"purpose_type"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	if input.Code == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_code", "code is required")
		return
	}

	if input.PurposeType == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_purpose_type", "purpose_type is required")
		return
	}

	code, err := h.Service.ValidateDiscountCode(r.Context(), user.UserID, input.Code, input.PurposeType)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	// Serialize discount_value as a plain number — the raw pgtype.Numeric
	// marshals to an object that breaks the frontend's discount preview.
	var value float64
	if f, ferr := code.DiscountValue.Float64Value(); ferr == nil && f.Valid {
		value = f.Float64
	}

	var validUntil *time.Time
	if code.ValidUntil.Valid {
		validUntil = &code.ValidUntil.Time
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"id":             code.ID,
		"code":           code.Code,
		"discount_type":  code.DiscountType,
		"discount_value": value,
		"applicable_to":  code.ApplicableTo,
		"valid_until":    validUntil,
	}})
}

// DeleteDiscountCode handles DELETE /api/v1/discount-codes/{id}.
func (h *Handlers) DeleteDiscountCode(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid discount code ID")
		return
	}

	if err := h.Service.DeleteDiscountCode(r.Context(), id); err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusNoContent, nil)
}

// ---------------------------------------------------------------------------
// Webhook Signature Verification Helpers
// ---------------------------------------------------------------------------

// verifyNOWPaymentsSignature validates a NOWPayments IPN signature. Their
// scheme (ALG-012) is HMAC-SHA512 of the payload canonicalized with object
// keys sorted recursively — NOT HMAC-SHA256 of the raw body. Verifying the
// raw bytes can never match, which silently rejected every real IPN.
func verifyNOWPaymentsSignature(payload []byte, signature, secret string) error {
	if secret == "" {
		return errors.New("nowpayments IPN secret not configured")
	}

	if signature == "" {
		return errors.New("missing signature")
	}

	canonical, err := canonicalJSONSorted(payload)
	if err != nil {
		return fmt.Errorf("canonicalizing ipn payload: %w", err)
	}

	mac := hmac.New(sha512.New, []byte(secret))
	mac.Write(canonical)
	expected := hex.EncodeToString(mac.Sum(nil))

	if !hmac.Equal([]byte(signature), []byte(expected)) {
		return errors.New("invalid signature")
	}

	return nil
}

// canonicalJSONSorted re-serializes a JSON document with every object's keys
// sorted alphabetically (recursive), matching the NOWPayments IPN convention.
func canonicalJSONSorted(raw []byte) ([]byte, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	if err := writeSortedJSON(&buf, v); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

func writeSortedJSON(buf *bytes.Buffer, v any) error {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}

		sort.Strings(keys)

		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}

			kb, _ := json.Marshal(k)
			buf.Write(kb)
			buf.WriteByte(':')

			if err := writeSortedJSON(buf, t[k]); err != nil {
				return err
			}
		}

		buf.WriteByte('}')

		return nil
	case []any:
		buf.WriteByte('[')

		for i, e := range t {
			if i > 0 {
				buf.WriteByte(',')
			}

			if err := writeSortedJSON(buf, e); err != nil {
				return err
			}
		}

		buf.WriteByte(']')

		return nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}

		buf.Write(b)

		return nil
	}
}

// verifyHMACSHA256 computes HMAC-SHA256 of payload with the given secret and
// compares it against the provided signature using constant-time comparison.
func verifyHMACSHA256(payload []byte, signature, secret string) error {
	if secret == "" {
		// Without a secret every caller could compute a valid signature.
		return errors.New("webhook secret not configured")
	}

	if signature == "" {
		return errors.New("missing signature")
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	expected := hex.EncodeToString(mac.Sum(nil))

	if !hmac.Equal([]byte(signature), []byte(expected)) {
		return errors.New("invalid signature")
	}

	return nil
}

// verifyStripeSignature verifies a Stripe webhook signature.
// Header format: t=<timestamp>,v1=<signature>[v1=<signature>...]
// Rejects payloads older than 5 minutes to prevent replay attacks.
func verifyStripeSignature(payload []byte, header, secret string) error {
	if secret == "" {
		return errors.New("stripe webhook secret not configured")
	}

	if header == "" {
		return errors.New("missing Stripe-Signature header")
	}

	var timestamp, sig string

	for _, part := range strings.Split(header, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}

		switch kv[0] {
		case "t":
			timestamp = kv[1]
		case "v1":
			if sig == "" {
				sig = kv[1]
			}
		}
	}

	if timestamp == "" {
		return errors.New("missing timestamp in Stripe-Signature header")
	}

	if sig == "" {
		return errors.New("missing v1 signature in Stripe-Signature header")
	}

	// Reject payloads older than 5 minutes (replay protection).
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid timestamp: %w", err)
	}

	if age := time.Now().Unix() - ts; age > 300 || age < -300 {
		return fmt.Errorf("timestamp too old or in the future (age=%ds)", age)
	}

	// Compute expected: HMAC-SHA256(secret, timestamp + "." + payload)
	signedPayload := timestamp + "." + string(payload)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signedPayload))
	expected := hex.EncodeToString(mac.Sum(nil))

	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return errors.New("invalid signature")
	}

	return nil
}

// ─── P5.6 Payment Extras ─────────────────────────────────────────────────

// UpdateDiscountCode handles PATCH /admin/discount-codes/:id.
func (h *Handlers) UpdateDiscountCode(w http.ResponseWriter, r *http.Request) {
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid discount code ID")
		return
	}

	var input struct {
		Code          string  `json:"code"`
		DiscountType  string  `json:"discount_type"`
		DiscountValue float64 `json:"discount_value"`
		ApplicableTo  string  `json:"applicable_to"`
		MaxUses       *int32  `json:"max_uses"`
		ValidFrom     string  `json:"valid_from"`
		ValidUntil    *string `json:"valid_until"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	// Validate discount_type if provided (BUG-P007): the DB CHECK allows
	// 'percent', 'fixed', and 'percentage', but calculateDiscount only
	// handled 'percent' and 'fixed' — a 'percentage' code would silently
	// compute zero discount. Validate here to reject unsupported values
	// early with a clear error instead of a silent zero-discount.
	if input.DiscountType != "" {
		switch input.DiscountType {
		case DiscountTypePercent, DiscountTypeFixed, "percentage":
			// valid
		default:
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_discount_type",
				"discount_type must be 'percent' or 'fixed'")
			return
		}
	}

	// Validate applicable_to if provided.
	if input.ApplicableTo != "" {
		switch input.ApplicableTo {
		case ApplicableToCourseAccess, ApplicableToProMembership, ApplicableToAll:
			// valid
		default:
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_applicable_to",
				"applicable_to must be 'course_access', 'pro_membership', or 'all'")
			return
		}
	}

	// Build nullable valid_until: explicit null clears the field, missing key keeps existing.
	var validUntil pgtype.Timestamptz

	if input.ValidUntil != nil {
		if *input.ValidUntil == "" {
			validUntil = pgtype.Timestamptz{Valid: false}
		} else {
			t, err := time.Parse(time.RFC3339, *input.ValidUntil)
			if err != nil {
				errpkg.WriteError(w, http.StatusBadRequest, "invalid_valid_until", "Invalid valid_until format")
				return
			}

			validUntil = pgtype.Timestamptz{Time: t, Valid: true}
		}
	} else {
		// Key not present — keep existing value (pass NULL so COALESCE preserves it).
		validUntil = pgtype.Timestamptz{Valid: false}
	}

	var validFrom pgtype.Timestamptz

	if input.ValidFrom != "" {
		t, err := time.Parse(time.RFC3339, input.ValidFrom)
		if err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_valid_from", "Invalid valid_from format")
			return
		}

		validFrom = pgtype.Timestamptz{Time: t, Valid: true}
	}

	var discountValue pgtype.Numeric
	if input.DiscountValue != 0 {
		discountValue = pgtype.Numeric{}
		_ = discountValue.Scan(input.DiscountValue)
	}

	queries := gen.New(h.Service.db.Writer)

	updated, err := queries.UpdateDiscountCode(r.Context(), gen.UpdateDiscountCodeParams{
		ID: id,

		NewCode:       input.Code,
		DiscountType:  input.DiscountType,
		DiscountValue: discountValue,
		ApplicableTo:  input.ApplicableTo,
		MaxUses:       input.MaxUses,
		ValidFrom:     validFrom,
		ValidUntil:    validUntil,
	})
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to update discount code")
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": updated})
}

// GetDiscountCodeUsage handles GET /admin/discount-codes/:id/usage.
func (h *Handlers) GetDiscountCodeUsage(w http.ResponseWriter, r *http.Request) {
	codeID, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid discount code ID")
		return
	}

	// Use a COUNT query for the total instead of len(list) capped at 1000
	// (BUG-012 — same class as BUG-018). The user list is still paginated
	// with a 1000-row window for the slide-over display.
	total, err := h.Service.store.countDiscountCodeUses(r.Context(), codeID)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to get usage count")
		return
	}

	queries := gen.New(h.Service.db.Reader)

	uses, err := queries.ListDiscountCodeUses(r.Context(), gen.ListDiscountCodeUsesParams{
		CodeID:     codeID,
		PageLimit:  1000,
		PageOffset: 0,
	})
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to get usage stats")
		return
	}

	type userUse struct {
		UserID string `json:"user_id"`
		UsedAt string `json:"used_at"`
	}

	users := make([]userUse, 0, len(uses))
	for _, u := range uses {
		users = append(users, userUse{
			UserID: u.UserID.String(),
			UsedAt: u.UsedAt.Time.Format("2006-01-02T15:04:05Z"),
		})
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"users": users,
			"total": total,
		},
	})
}

// DeleteSubscription handles DELETE /subscriptions/:id.
// Verifies the subscription belongs to the authenticated user before
// mutating — without this check any user in the platform could delete
// another user's subscription by ID enumeration (BUG-P003).
//
// §17: cancel calls the provider first, then mutates local state — a
// local-only cancel diverges (provider keeps billing) and a row marked
// 'canceled' outright escapes the expiry sweep, so the granted tier is
// never revoked. Rows with a live provider subscription (active, trialing,
// past_due) therefore go through Service.CancelSubscription (provider
// cancel-at-period-end + local pending-cancel flag; the sweep expires the
// row and revokes the tier at current_period_end). Rows that already ended
// (canceled/expired) have no provider subscription to stop and get the
// local mark only.
func (h *Handlers) DeleteSubscription(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid subscription ID")
		return
	}

	// Fetch the subscription and verify ownership before mutating.
	sub, err := h.Service.GetSubscription(r.Context(), id)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	if sub.UserID != user.UserID {
		errpkg.WriteError(w, http.StatusForbidden, "subscription_not_owned", "You do not have access to this subscription")
		return
	}

	// Active, trialing, and past_due rows all have a live provider
	// subscription to stop — canceled/expired rows do not.
	if sub.Status == SubscriptionStatusActive || sub.Status == SubscriptionStatusTrialing || sub.Status == SubscriptionStatusPastDue {
		if _, err := h.Service.CancelSubscription(r.Context(), id); err != nil {
			handleServiceError(w, err)
			return
		}

		errpkg.WriteJSON(w, http.StatusNoContent, nil)
		return
	}

	queries := gen.New(h.Service.db.Writer)

	err = queries.SoftDeleteSubscription(r.Context(),
		id,
	)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to delete subscription")
		return
	}

	errpkg.WriteJSON(w, http.StatusNoContent, nil)
}

// ReactivateSubscription handles POST /me/subscription/reactivate.
func (h *Handlers) ReactivateSubscription(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	subscription, err := h.Service.ReactivateSubscription(r.Context(), user.UserID)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": subscription})
}

// ---------------------------------------------------------------------------
// Admin: Subscription Plans CRUD (GET/POST/PATCH/DELETE /admin/plans)
// ---------------------------------------------------------------------------

// AdminPlanFeature is the JSON shape for a single feature row in plan create/update.
type AdminPlanFeature struct {
	Text     string `json:"text"`
	Included bool   `json:"included"`
}

// AdminPlanInput is the request body for creating/updating a plan.
type AdminPlanInput struct {
	Slug          string             `json:"slug"`
	Name          string             `json:"name"`
	Description   string             `json:"description"`
	Features      []AdminPlanFeature `json:"features"`
	MonthlyAmount int64              `json:"monthly_amount"`
	YearlyAmount  int64              `json:"yearly_amount"`
	Currency      string             `json:"currency"`
	Highlighted   bool               `json:"highlighted"`
	SortOrder     int32              `json:"sort_order"`
	Status        string             `json:"status"`
	Tier          *string            `json:"tier"`
}

// adminPlanSlugPattern constrains plan slugs — they are interpolated into
// subscription plan codes ({slug}_{monthly|yearly}) and provider settings
// keys, so anything outside [a-z0-9_-] produces unreachable config.
var adminPlanSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

var adminPlanCurrencyPattern = regexp.MustCompile(`^[A-Za-z]{3}$`)

// validateAdminPlanInput returns a machine-readable error code when the
// create/update payload is malformed. Without this, bad values surfaced as
// CHECK-constraint 500s (tier) or silently invisible plans (unknown status,
// negative amounts).
func validateAdminPlanInput(input *AdminPlanInput, requireIdentity bool) string {
	if requireIdentity {
		if input.Name == "" || input.Slug == "" {
			return "missing_fields"
		}
	}

	if input.Slug != "" && !adminPlanSlugPattern.MatchString(input.Slug) {
		return "invalid_slug"
	}

	if input.Status != "" && input.Status != "active" && input.Status != "inactive" {
		return "invalid_status"
	}

	if input.Tier != nil && *input.Tier != "" {
		switch *input.Tier {
		case "regular", "pro", "business":
		default:
			return "invalid_tier"
		}
	}

	if input.MonthlyAmount < 0 || input.YearlyAmount < 0 {
		return "invalid_amount"
	}

	if input.Currency != "" && !adminPlanCurrencyPattern.MatchString(input.Currency) {
		return "invalid_currency"
	}

	for _, f := range input.Features {
		if strings.TrimSpace(f.Text) == "" {
			return "invalid_features"
		}
	}

	return ""
}

// AdminPlanResponse is the JSON-serializable plan shape returned by admin endpoints.
// The gen.SubscriptionPlan.Features field is []byte (raw JSONB), which json.Marshal
// base64-encodes. This struct parses features into a proper JSON array so the
// frontend receives a usable array.
type AdminPlanResponse struct {
	ID string `json:"id"`

	Slug          string             `json:"slug"`
	Name          string             `json:"name"`
	Description   string             `json:"description"`
	Features      []AdminPlanFeature `json:"features"`
	MonthlyAmount int64              `json:"monthly_amount"`
	YearlyAmount  int64              `json:"yearly_amount"`
	Currency      string             `json:"currency"`
	Highlighted   bool               `json:"highlighted"`
	SortOrder     int32              `json:"sort_order"`
	Status        string             `json:"status"`
	Tier          string             `json:"tier"`
	CreatedAt     string             `json:"created_at"`
	UpdatedAt     string             `json:"updated_at"`
}

// toAdminPlanResponse converts a gen.SubscriptionPlan to an AdminPlanResponse,
// parsing the raw JSONB features bytes into a proper slice.
func toAdminPlanResponse(p gen.SubscriptionPlan) AdminPlanResponse {
	var features []AdminPlanFeature
	if len(p.Features) > 0 {
		_ = json.Unmarshal(p.Features, &features)
	}

	resp := AdminPlanResponse{
		Slug:          p.Slug,
		Name:          p.Name,
		Description:   p.Description,
		Features:      features,
		MonthlyAmount: p.MonthlyAmount,
		YearlyAmount:  p.YearlyAmount,
		Currency:      p.Currency,
		Highlighted:   p.Highlighted,
		SortOrder:     p.SortOrder,
		Status:        p.Status,
		Tier:          ptrString(p.Tier),
	}
	if p.ID.Valid {
		resp.ID = p.ID.String()
	}

	if p.CreatedAt.Valid {
		resp.CreatedAt = p.CreatedAt.Time.Format(time.RFC3339)
	}

	if p.UpdatedAt.Valid {
		resp.UpdatedAt = p.UpdatedAt.Time.Format(time.RFC3339)
	}

	return resp
}

// ListAdminPlans handles GET /api/v1/admin/plans.
func (h *Handlers) ListAdminPlans(w http.ResponseWriter, r *http.Request) {
	plans, err := gen.New(h.Service.db.Reader).ListSubscriptionPlans(r.Context())
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to list plans")
		return
	}

	resp := make([]AdminPlanResponse, 0, len(plans))
	for _, p := range plans {
		resp = append(resp, toAdminPlanResponse(p))
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": resp})
}

// CreateAdminPlan handles POST /api/v1/admin/plans.
func (h *Handlers) CreateAdminPlan(w http.ResponseWriter, r *http.Request) {
	var input AdminPlanInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	if code := validateAdminPlanInput(&input, true); code != "" {
		errpkg.WriteError(w, http.StatusBadRequest, code, "Invalid plan payload")
		return
	}

	if input.Status == "" {
		input.Status = "active"
	}

	if input.Currency == "" {
		input.Currency = "NGN"
	} else {
		input.Currency = strings.ToUpper(input.Currency)
	}

	featuresJSON, _ := json.Marshal(input.Features)
	if input.Features == nil {
		featuresJSON = []byte("[]")
	}

	plan, err := gen.New(h.Service.db.Writer).CreateSubscriptionPlan(r.Context(), gen.CreateSubscriptionPlanParams{
		Slug:          input.Slug,
		Name:          input.Name,
		Description:   input.Description,
		Features:      featuresJSON,
		MonthlyAmount: input.MonthlyAmount,
		YearlyAmount:  input.YearlyAmount,
		Currency:      input.Currency,
		Highlighted:   input.Highlighted,
		SortOrder:     input.SortOrder,
		Status:        input.Status,
		Tier:          input.Tier,
	})
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			errpkg.WriteError(w, http.StatusConflict, "plan_exists", "A plan with this slug already exists")
			return
		}

		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to create plan")

		return
	}

	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": toAdminPlanResponse(plan)})
}

// UpdateAdminPlan handles PATCH /api/v1/admin/plans/{id}.
func (h *Handlers) UpdateAdminPlan(w http.ResponseWriter, r *http.Request) {
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid plan ID")
		return
	}

	var input AdminPlanInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	if code := validateAdminPlanInput(&input, false); code != "" {
		errpkg.WriteError(w, http.StatusBadRequest, code, "Invalid plan payload")
		return
	}

	if input.Currency != "" {
		input.Currency = strings.ToUpper(input.Currency)
	}

	// features is the only field that may be legitimately absent in a PATCH —
	// nil must keep the stored JSONB (query COALESCEs), not write literal 'null'.
	var featuresJSON []byte
	if input.Features != nil {
		featuresJSON, _ = json.Marshal(input.Features)
	}

	plan, err := gen.New(h.Service.db.Writer).UpdateSubscriptionPlan(r.Context(), gen.UpdateSubscriptionPlanParams{
		ID: id,

		Slug:          input.Slug,
		Name:          input.Name,
		Description:   input.Description,
		Features:      featuresJSON,
		MonthlyAmount: input.MonthlyAmount,
		YearlyAmount:  input.YearlyAmount,
		Currency:      input.Currency,
		Highlighted:   input.Highlighted,
		SortOrder:     input.SortOrder,
		Status:        input.Status,
		Tier:          input.Tier,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errpkg.WriteError(w, http.StatusNotFound, "plan_not_found", "Plan not found")
			return
		}

		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to update plan")

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": toAdminPlanResponse(plan)})
}

// DeleteAdminPlan handles DELETE /api/v1/admin/plans/{id}.
func (h *Handlers) DeleteAdminPlan(w http.ResponseWriter, r *http.Request) {
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid plan ID")
		return
	}

	err = gen.New(h.Service.db.Writer).DeleteSubscriptionPlan(r.Context(),
		id,
	)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to delete plan")
		return
	}

	errpkg.WriteJSON(w, http.StatusNoContent, nil)
}

// ListAdminPayments handles GET /api/v1/admin/payments.
// Lists all payments across the platform with optional filters (JEOS §17
// "Admin Payment Routes"). Gated by payments.refund permission (admin-only).
func (h *Handlers) ListAdminPayments(w http.ResponseWriter, r *http.Request) {
	limit := parsePageSize(r)
	offset := parsePageSizeOffset(r)

	// Parse optional filters from query params.
	var params gen.ListAdminPaymentsParams

	params.PageLimit = limit
	params.PageOffset = offset

	if v := r.URL.Query().Get("user_id"); v != "" {
		var uid pgtype.UUID
		if err := uid.Scan(v); err == nil {
			params.UserID = uid
		}
	}

	if v := r.URL.Query().Get("status"); v != "" {
		params.Status = &v
	}

	if v := r.URL.Query().Get("purpose_type"); v != "" {
		params.PurposeType = &v
	}

	if v := r.URL.Query().Get("provider"); v != "" {
		params.Provider = &v
	}

	if v := r.URL.Query().Get("start"); v != "" {
		var t pgtype.Timestamptz
		if err := t.Scan(v); err == nil {
			params.StartDate = t
		}
	}

	if v := r.URL.Query().Get("end"); v != "" {
		var t pgtype.Timestamptz
		if err := t.Scan(v); err == nil {
			params.EndDate = t
		}
	}

	payments, err := h.Service.ListAdminPayments(r.Context(), params)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": toPaymentAPIResponses(payments)})
}

// GetAdminPayment handles GET /api/v1/admin/payments/:id.
// Returns payment detail (JEOS §17 "Admin Payment Routes").
func (h *Handlers) GetAdminPayment(w http.ResponseWriter, r *http.Request) {
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid payment ID")
		return
	}

	payment, err := h.Service.GetAdminPayment(r.Context(), id)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": toPaymentAPIResponse(payment, "")})
}

// ─── Subscription Plan ↔ Track management (migration 000273) ──────────────

// PlanTrackResponse is the DTO for a track listed under a plan.
type PlanTrackResponse struct {
	TrackID string `json:"track_id"`
}

// AdminListPlanTracks handles GET /api/v1/admin/plans/{id}/tracks.
func (h *Handlers) AdminListPlanTracks(w http.ResponseWriter, r *http.Request) {
	planID, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid plan ID")
		return
	}

	trackIDs, err := gen.New(h.Service.db.Reader).ListTrackIDsForPlan(r.Context(),
		planID,
	)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to list plan tracks")
		return
	}

	resp := make([]PlanTrackResponse, 0, len(trackIDs))
	for _, tid := range trackIDs {
		resp = append(resp, PlanTrackResponse{TrackID: tid.String()})
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": resp})
}

// AdminSetPlanTracks handles PUT /api/v1/admin/plans/{id}/tracks.
// Replaces the entire track list for a plan.
func (h *Handlers) AdminSetPlanTracks(w http.ResponseWriter, r *http.Request) {
	planID, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid plan ID")
		return
	}

	var input struct {
		TrackIDs []string `json:"track_ids"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	// BUG-P016: wrap the clear + re-add in a single transaction so a failure
	// mid-way doesn't leave the plan with a partial track list (some old
	// tracks removed, some new tracks missing). The previous code issued
	// RemoveAllTracksFromPlan + N x AddTrackToPlan as independent DB calls.
	ctx := r.Context()

	tx, err := h.Service.db.Writer.Begin(ctx)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to begin transaction")
		return
	}

	defer func() { _ = tx.Rollback(ctx) }()

	qtx := gen.New(tx)
	if err := qtx.RemoveAllTracksFromPlan(ctx, planID); err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to clear plan tracks")
		return
	}

	added := 0

	for _, tidStr := range input.TrackIDs {
		var tid pgtype.UUID
		if err := tid.Scan(tidStr); err != nil {
			continue // skip invalid IDs
		}

		if err := qtx.AddTrackToPlan(ctx, gen.AddTrackToPlanParams{
			PlanID:  planID,
			TrackID: tid,
		}); err != nil {
			errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to add track to plan")
			return
		}

		added++
	}

	if err := tx.Commit(ctx); err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to commit plan tracks")
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]int{"count": added}})
}

// AdminAddTrackToPlan handles POST /api/v1/admin/plans/{id}/tracks/{trackId}.
func (h *Handlers) AdminAddTrackToPlan(w http.ResponseWriter, r *http.Request) {
	planID, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid plan ID")
		return
	}

	trackID, err := parseUUIDParam(r, "trackId")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid track ID")
		return
	}

	if err := gen.New(h.Service.db.Writer).AddTrackToPlan(r.Context(), gen.AddTrackToPlanParams{
		PlanID:  planID,
		TrackID: trackID,
	}); err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to add track to plan")
		return
	}

	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": map[string]bool{"added": true}})
}

// AdminRemoveTrackFromPlan handles DELETE /api/v1/admin/plans/{id}/tracks/{trackId}.
func (h *Handlers) AdminRemoveTrackFromPlan(w http.ResponseWriter, r *http.Request) {
	planID, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid plan ID")
		return
	}

	trackID, err := parseUUIDParam(r, "trackId")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid track ID")
		return
	}

	if err := gen.New(h.Service.db.Writer).RemoveTrackFromPlan(r.Context(), gen.RemoveTrackFromPlanParams{
		PlanID:  planID,
		TrackID: trackID,
	}); err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to remove track from plan")
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]bool{"removed": true}})
}

// PublicListPlanTracks handles GET /api/v1/pricing/plans/{slug}/tracks.
// Returns the track IDs included in a plan (empty = all tracks).
func (h *Handlers) PublicListPlanTracks(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if slug == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_slug", "Plan slug is required")
		return
	}

	plan, err := gen.New(h.Service.db.Reader).GetSubscriptionPlanBySlug(r.Context(),

		slug,
	)
	if err != nil {
		errpkg.WriteError(w, http.StatusNotFound, "plan_not_found", "Plan not found")
		return
	}

	trackIDs, err := gen.New(h.Service.db.Reader).ListTrackIDsForPlan(r.Context(),
		plan.ID,
	)
	if err != nil {
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to list plan tracks")
		return
	}

	resp := make([]string, 0, len(trackIDs))
	for _, tid := range trackIDs {
		resp = append(resp, tid.String())
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": resp})
}

// verifyPaystackSignature accepts HMAC-SHA512 (Paystack's documented
// algorithm) and falls back to HMAC-SHA256 for backward compatibility
// with the legacy verifier — either validates, never both required.
func verifyPaystackSignature(payload []byte, signature, secret string) error {
	if signature == "" {
		return errors.New("missing signature")
	}
	for _, h := range []hash.Hash{sha512.New(), sha256.New()} {
		mac := hmac.New(func() hash.Hash { return h }, []byte(secret))
		mac.Write(payload)
		if hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(signature)) {
			return nil
		}
	}
	return errors.New("invalid signature")
}
