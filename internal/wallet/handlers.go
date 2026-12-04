// Package wallet — HTTP handlers for the Wallet & Credits System.
//
// Every handler is a method on Handlers so dependencies (Service) are
// injected via the constructor, never read from globals. Responses follow
// the JapaConnect API envelope: success bodies are wrapped in {"data": ...}
// and errors in {"error":{"code":"...","message":"..."}}. Permission
// enforcement is handled by middleware wired at the router level.
package wallet

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/auth"
	errpkg "github.com/jedafe/japa/internal/errors"
)

const defaultPageSize int32 = 20

// Handlers holds dependencies for wallet HTTP handlers.
type Handlers struct {
	Service *Service
}

// NewHandlers creates Handlers with the given Service.
func NewHandlers(service *Service) *Handlers {
	return &Handlers{Service: service}
}

// ---------------------------------------------------------------------------
// Shared helpers
// ---------------------------------------------------------------------------

// orEmpty normalizes a nil slice to an empty one so list endpoints emit
// `[]` rather than `null` — the API envelope contract (Rule 5, §3.1).
func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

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
	switch {
	case errors.Is(err, ErrStepUpRequired):
		errpkg.WriteError(w, http.StatusForbidden, "step_up_required",
			"Fresh verification required — call POST /auth/step-up and retry with step_up_token")
	case errors.Is(err, ErrVerificationRequired):
		errpkg.WriteError(w, http.StatusForbidden, "verification_required",
			"Account verification is required before withdrawing")
	default:
		errpkg.HandleServiceError(w, err)
	}
}

// stripSentinel removes the sentinel error prefix from an error message.
// For fmt.Errorf("%w: detail", sentinel) it returns just "detail".
func stripSentinel(err error) string {
	msg := err.Error()
	// Find the last ": " separator which separates sentinel from detail
	if i := strings.LastIndex(msg, ": "); i >= 0 {
		return msg[i+2:]
	}

	return msg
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
// Wallet Handlers
// ---------------------------------------------------------------------------

// GetBalance handles GET /api/v1/me/wallet.
func (h *Handlers) GetBalance(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	points, credits, err := h.Service.GetBalance(r.Context(), user.UserID)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	// BUG-W-003: include lifetime_points per Section 28 spec
	// ({ points_balance, credits_balance, lifetime_points }).
	lifetimePoints, err := h.Service.GetLifetimePoints(r.Context(), user.UserID)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	// Ref: japaconnect-engineering/sections/28-wallet-credits.md
	// Returns balances using the canonical Section 28 field names.
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]int64{
			"points_balance":  points,
			"credits_balance": credits,
			"lifetime_points": lifetimePoints,
		},
	})
}

// GetPointsBalance handles GET /api/v1/me/wallet/points.
// Returns the paginated points ledger per Section 28 (BUG-010 — previously
// returned only the balance number). The balance is included as a top-level
// field so clients that only need the number can avoid a second call.
func (h *Handlers) GetPointsBalance(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	points, _, err := h.Service.GetBalance(r.Context(), user.UserID)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	lt := LedgerTypePoints
	limit := parsePageSize(r)
	offset := parsePageSizeOffset(r)

	entries, err := h.Service.ListLedgerEntries(r.Context(), user.UserID, &lt, limit, offset)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"balance": points,
			"entries": orEmpty(entries),
		},
	})
}

// GetCreditsBalance handles GET /api/v1/me/wallet/credits.
// Returns the paginated credits ledger per Section 28 (BUG-010 — previously
// returned only the balance number). The balance is included as a top-level
// field so clients that only need the number can avoid a second call.
func (h *Handlers) GetCreditsBalance(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	_, credits, err := h.Service.GetBalance(r.Context(), user.UserID)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	lt := LedgerTypeCredits
	limit := parsePageSize(r)
	offset := parsePageSizeOffset(r)

	entries, err := h.Service.ListLedgerEntries(r.Context(), user.UserID, &lt, limit, offset)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"balance": credits,
			"entries": orEmpty(entries),
		},
	})
}

// GetLedger handles GET /api/v1/wallet/ledger.
func (h *Handlers) GetLedger(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	// Optional ledger_type filter
	var ledgerType *string
	if lt := r.URL.Query().Get("ledger_type"); lt != "" {
		ledgerType = &lt
	}

	limit := parsePageSize(r)
	offset := parsePageSizeOffset(r)

	entries, err := h.Service.ListLedgerEntries(r.Context(), user.UserID, ledgerType, limit, offset)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": orEmpty(entries)})
}

// GetActivityEvents handles GET /api/v1/me/wallet/activity — processed
// activity events with their settle outcome so members can see why an
// action earned nothing (capped, floored, no_rule, killswitch, …).
func (h *Handlers) GetActivityEvents(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	limit := parsePageSize(r)
	offset := parsePageSizeOffset(r)

	events, err := h.Service.ListActivityEvents(r.Context(), user.UserID, limit, offset)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": orEmpty(events)})
}

// GetSettings handles GET /api/v1/wallet/settings.
func (h *Handlers) GetSettings(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	settings, err := h.Service.GetWalletSettings(r.Context())
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"settings": settings,
		},
	})
}

// GetMemberSettings handles GET /api/v1/me/wallet/settings.
//
// Member-facing, read-only view of wallet limits — daily earn cap, earning
// killswitch, and the purchase/withdrawal minimums the wallet pages need —
// without requiring the admin `wallet.admin.settings.manage` node (ADR-136:
// conversion fields removed; Points and Credits never exchange).
//
// Ref: japaconnect-engineering/sections/28-wallet-credits.md (Wallet API Routes).
func (h *Handlers) GetMemberSettings(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	settings, err := h.Service.GetWalletSettings(r.Context())
	if err != nil {
		handleServiceError(w, err)
		return
	}

	memberSettings := map[string]any{
		"daily_earning_cap": settings.DailyEarningCap,
		"enable_earning":    settings.EnableEarning,
	}

	// min_purchase_credits from system_settings (default 100, Section 58).
	// Exposed here so the frontend purchase page can use it instead of
	// hardcoding the minimum (BUG-011, Rule 16).
	minPurchaseCredits := 100
	if h.Service.settings != nil {
		minPurchaseCredits = h.Service.settings.GetIntOr(r.Context(), "wallet.min_purchase_credits", 100)
	}

	// min_withdrawal_credits from system_settings (default 1000, Section 58).
	// Exposed here so the frontend withdraw page can use it instead of
	// hardcoding the minimum (Rule 16).
	minWithdrawalCredits := 1000
	if h.Service.settings != nil {
		minWithdrawalCredits = h.Service.settings.GetIntOr(r.Context(), "wallet.min_withdrawal_credits", 1000)
	}

	// purchase_enabled: the §128 killswitch state plus the caller's grant —
	// staff holding wallet.credits.purchase see the surface even while it
	// stays off for members.
	purchaseEnabled := false
	if h.Service.settings != nil {
		purchaseEnabled = h.Service.settings.GetBoolOr(r.Context(), "wallet.credit_purchase_enabled", false)
	}
	if !purchaseEnabled && h.Service.perms != nil {
		purchaseEnabled = h.Service.perms.Can(r.Context(), user.UserID, "wallet.credits.purchase")
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"settings":               memberSettings,
			"min_purchase_credits":   minPurchaseCredits,
			"min_withdrawal_credits": minWithdrawalCredits,
			"purchase_enabled":       purchaseEnabled,
		},
	})
}

// UpdateSettings handles PUT /api/v1/wallet/settings.
func (h *Handlers) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	var input struct {
		DailyEarningCap int32 `json:"daily_earning_cap"`
		EnableEarning   bool  `json:"enable_earning"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	// -1 is the documented "unlimited" sentinel (ADR-136); anything below is
	// meaningless and would silently disable the cap.
	if input.DailyEarningCap < -1 {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_daily_earning_cap", "daily_earning_cap must be -1 (unlimited), 0 (no cap), or a positive limit")
		return
	}

	settings, err := h.Service.UpdateWalletSettings(r.Context(), UpdateWalletSettingsInput{
		DailyEarningCap: input.DailyEarningCap,
		EnableEarning:   input.EnableEarning,
	})
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": settings})
}

// HandleListEmittedActivityKeys handles GET /api/v1/admin/wallet/activity-keys.
// Returns the canonical emitted activity_key catalog so the admin UI can
// offer every key a rule could target (the registry alone can't surface
// keys that have no rule yet — a rule for an un-emitted key is inert).
func (h *Handlers) HandleListEmittedActivityKeys(w http.ResponseWriter, r *http.Request) {
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": EmittedActivityKeys})
}

// ListRules handles GET /api/v1/wallet/rules.
func (h *Handlers) ListRules(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	limit := parsePageSize(r)
	offset := parsePageSizeOffset(r)

	rules, err := h.Service.ListActivityRules(r.Context(), limit, offset)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": orEmpty(rules)})
}

// CreateOrUpdateRule handles POST /api/v1/wallet/rules.
func (h *Handlers) CreateOrUpdateRule(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	var input struct {
		ActivityKey string  `json:"activity_key"`
		PointValue  int32   `json:"point_value"`
		IsEnabled   bool    `json:"is_enabled"`
		OneTime     bool    `json:"one_time"`
		CapPerDay   *int32  `json:"cap_per_day"`
		CapPerWeek  *int32  `json:"cap_per_week"`
		Description *string `json:"description"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	if input.ActivityKey == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_activity_key", "activity_key is required")
		return
	}

	rule, err := h.Service.CreateOrUpdateActivityRule(r.Context(), CreateOrUpdateActivityRuleInput{
		ActivityKey: input.ActivityKey,
		PointValue:  input.PointValue,
		IsEnabled:   input.IsEnabled,
		OneTime:     input.OneTime,
		CapPerDay:   input.CapPerDay,
		CapPerWeek:  input.CapPerWeek,
		Description: input.Description,
	})
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": rule})
}

// UpdateRule handles PATCH /api/v1/admin/wallet/rules/{id}.
// Updates the rule identified by the {id} URL parameter (BUG-005 — previously
// this route called CreateOrUpdateRule which ignored {id} and upserted by
// activity_key, potentially updating the wrong rule).
func (h *Handlers) UpdateRule(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid rule ID")
		return
	}

	var input struct {
		ActivityKey string  `json:"activity_key"`
		PointValue  int32   `json:"point_value"`
		IsEnabled   bool    `json:"is_enabled"`
		OneTime     bool    `json:"one_time"`
		CapPerDay   *int32  `json:"cap_per_day"`
		CapPerWeek  *int32  `json:"cap_per_week"`
		Description *string `json:"description"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	rule, err := h.Service.UpdateActivityRuleByID(r.Context(), id, CreateOrUpdateActivityRuleInput{
		ActivityKey: input.ActivityKey,
		PointValue:  input.PointValue,
		IsEnabled:   input.IsEnabled,
		OneTime:     input.OneTime,
		CapPerDay:   input.CapPerDay,
		CapPerWeek:  input.CapPerWeek,
		Description: input.Description,
	})
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": rule})
}

// ToggleRule handles PATCH /api/v1/wallet/rules/{id}/toggle.
func (h *Handlers) ToggleRule(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid rule ID")
		return
	}

	rule, err := h.Service.ToggleActivityRule(r.Context(), id)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": rule})
}

// DeleteRule handles DELETE /api/v1/admin/wallet/rules/{id}.
func (h *Handlers) DeleteRule(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid rule ID")
		return
	}

	if err := h.Service.DeleteActivityRule(r.Context(), id); err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]bool{"deleted": true}})
}

// AdminAdjust handles POST /api/v1/wallet/admin/adjust.
func (h *Handlers) AdminAdjust(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	var input struct {
		UserID     string `json:"user_id"`
		LedgerType string `json:"ledger_type"`
		Amount     int64  `json:"amount"`
		Reason     string `json:"reason"`
		Reference  string `json:"reference"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	if input.UserID == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_user_id", "user_id is required")
		return
	}

	if input.LedgerType == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_ledger_type", "ledger_type is required")
		return
	}

	if input.Amount == 0 {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_amount", "Amount cannot be zero")
		return
	}

	if input.Reason == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_reason", "Reason is required for admin adjustments")
		return
	}

	balance, err := h.Service.AdminAdjustBalance(r.Context(), user.UserID, AdminAdjustInput{
		UserID:     input.UserID,
		LedgerType: input.LedgerType,
		Amount:     input.Amount,
		Reason:     input.Reason,
		Reference:  input.Reference,
	})
	if err != nil {
		slog.Error("admin wallet adjustment failed", "target_user_id", input.UserID, "amount", input.Amount, "error", err)
		errpkg.CaptureException(fmt.Errorf("admin wallet adjustment failed (target_user=%s, amount=%d): %w", input.UserID, input.Amount, err))
		handleServiceError(w, err)

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]int64{
			"balance": balance,
		},
	})
}

// AdminGetUserLedger handles GET /api/v1/admin/wallet/user/{userId}/ledger.
func (h *Handlers) AdminGetUserLedger(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	userID, err := parseUUIDParam(r, "userId")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_user_id", "Invalid user ID")
		return
	}

	var ledgerType *string
	if lt := r.URL.Query().Get("ledger_type"); lt != "" {
		ledgerType = &lt
	}

	pageSize := parsePageSize(r)

	// Pagination dialect bridge: the canonical list params are
	// page_size/page_offset (2026-07-12 convention), but admin DataTables
	// drive off 1-indexed ?page=. Either may be supplied; an explicit
	// page_offset still wins when both are present so offset-based
	// consumers are unaffected.
	offset := parsePageSizeOffset(r)
	page := int32(1)
	if p := r.URL.Query().Get("page"); p != "" {
		if n, perr := strconv.Atoi(p); perr == nil && n > 0 {
			page = int32(min(n, 1<<20)) // #nosec G109,G115 -- bounded above
		}
	}
	if offset == 0 && page > 1 {
		offset = (page - 1) * pageSize
	} else if offset > 0 {
		page = offset/pageSize + 1
	}

	entries, err := h.Service.ListLedgerEntries(r.Context(), userID, ledgerType, pageSize, offset)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	total, err := h.Service.CountLedgerEntries(r.Context(), userID, ledgerType)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	// Meta envelope matches the admin DataTable contract
	// (page/page_size/total/total_pages) used by the newer entity list
	// endpoints; data stays the bare array for existing consumers.
	totalPages := int32(1)
	if pageSize > 0 {
		totalPages = int32((total + int64(pageSize) - 1) / int64(pageSize)) // #nosec G115 -- total is a row count
		if totalPages < 1 {
			totalPages = 1
		}
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": orEmpty(entries),
		"meta": map[string]any{
			"page":        page,
			"page_size":   pageSize,
			"total":       total,
			"total_pages": totalPages,
		},
	})
}

// AdminRefundCreditEntry handles POST /api/v1/admin/wallet/credits/{entryId}/refund.
func (h *Handlers) AdminRefundCreditEntry(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	entryID, err := parseUUIDParam(r, "entryId")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_entry_id", "Invalid ledger entry ID")
		return
	}

	var input struct {
		Reason   string `json:"reason"`
		Amount   *int64 `json:"amount"`
		RefundID string `json:"refund_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&input)
	if input.Reason == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_reason", "reason is required for credits refunds")
		return
	}

	balance, err := h.Service.AdminRefundCreditEntry(r.Context(), user.UserID, entryID, AdminReverseInput{
		Reason:   input.Reason,
		Amount:   input.Amount,
		RefundID: input.RefundID,
	})
	if err != nil {
		slog.Error("admin credits refund failed", "entry_id", entryID, "error", err)
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]int64{
			"balance": balance,
		},
	})
}

// AdminReverseEntry handles POST /api/v1/admin/wallet/entries/{entryId}/reverse.
func (h *Handlers) AdminReverseEntry(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	entryID, err := parseUUIDParam(r, "entryId")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_entry_id", "Invalid ledger entry ID")
		return
	}

	var input struct {
		Reason   string `json:"reason"`
		Amount   *int64 `json:"amount"`
		RefundID string `json:"refund_id"`
	}
	// Optional body — a malformed/absent body still allows the default reason.
	_ = json.NewDecoder(r.Body).Decode(&input)

	balance, err := h.Service.AdminReverseLedgerEntry(r.Context(), user.UserID, entryID, AdminReverseInput{
		Reason:   input.Reason,
		Amount:   input.Amount,
		RefundID: input.RefundID,
	})
	if err != nil {
		slog.Error("admin ledger reversal failed", "entry_id", entryID, "error", err)
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]int64{
			"balance": balance,
		},
	})
}

// AdminGetUserBalance handles GET /api/v1/wallet/admin/user/{userId}/balance.
func (h *Handlers) AdminGetUserBalance(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	userID, err := parseUUIDParam(r, "userId")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_user_id", "Invalid user ID")
		return
	}

	username, points, credits, err := h.Service.GetUserBalanceWithInfo(r.Context(), userID)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"user_id":  userID.String(),
			"username": username,
			"points":   points,
			"credits":  credits,
		},
	})
}

// CalculateWithdrawal handles POST /api/v1/wallet/withdraw/calculate.
//
// Ref: japaconnect-engineering/sections/58-credit-currency-system.md.
func (h *Handlers) CalculateWithdrawal(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	var input struct {
		CreditAmount int64  `json:"credit_amount"`
		CurrencyCode string `json:"currency_code"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	result, err := h.Service.CalculateWithdrawal(r.Context(), user.UserID, CalculateWithdrawalInput{
		CreditAmount: input.CreditAmount,
		CurrencyCode: input.CurrencyCode,
	})
	if err != nil {
		slog.Error("withdrawal calculation failed", "user_id", user.UserID, "error", err)
		handleServiceError(w, err)

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": result})
}

// CreateWithdrawal handles POST /api/v1/me/wallet/withdraw.
//
// Ref: japaconnect-engineering/sections/58-credit-currency-system.md.
func (h *Handlers) CreateWithdrawal(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	var input struct {
		CreditAmount   int64  `json:"credit_amount"`
		CurrencyCode   string `json:"currency_code"`
		PayoutMethodID string `json:"payout_method_id"`
		StepUpToken    string `json:"step_up_token"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	idempotencyKey := r.Header.Get("Idempotency-Key")

	result, err := h.Service.CreateWithdrawal(r.Context(), user.UserID, CreateWithdrawalInput{
		CreditAmount:   input.CreditAmount,
		CurrencyCode:   input.CurrencyCode,
		PayoutMethodID: input.PayoutMethodID,
		IdempotencyKey: idempotencyKey,
		StepUpToken:    input.StepUpToken,
	})
	if err != nil {
		slog.Error("withdrawal creation failed", "user_id", user.UserID, "error", err)
		handleServiceError(w, err)

		return
	}

	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": result})
}

// ListWithdrawalProviders handles GET /api/v1/wallet/withdraw/providers.
// Returns the supported payout provider keys so the frontend can render the
// provider selector without hardcoding the list (Rule 16).
func (h *Handlers) ListWithdrawalProviders(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	providers := h.Service.ListWithdrawalProviders(r.Context())
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": providers})
}

// CreateWithdrawalMethod handles POST /api/v1/me/wallet/withdrawal-methods.
func (h *Handlers) CreateWithdrawalMethod(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	var input struct {
		Provider     string `json:"provider"`
		Label        string `json:"label"`
		Account      string `json:"account"`
		CurrencyCode string `json:"currency_code"`
		IsDefault    bool   `json:"is_default"`
		Metadata     any    `json:"metadata"`
		StepUpToken  string `json:"step_up_token"`
	}

	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}

	method, err := h.Service.CreateWithdrawalMethod(r.Context(), user.UserID, CreateWithdrawalMethodInput{
		Provider:     input.Provider,
		Label:        input.Label,
		Account:      input.Account,
		CurrencyCode: input.CurrencyCode,
		IsDefault:    input.IsDefault,
		Metadata:     input.Metadata,
		StepUpToken:  input.StepUpToken,
	})
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": method})
}

// ListWithdrawalMethods handles GET /api/v1/me/wallet/withdrawal-methods.
func (h *Handlers) ListWithdrawalMethods(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	methods, err := h.Service.ListWithdrawalMethods(r.Context(), user.UserID)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": orEmpty(methods)})
}

// UpdateWithdrawalMethod handles PATCH /api/v1/me/wallet/withdrawal-methods/{id}.
// Only active/default state is mutable; payout destination details are
// immutable because provider-side recipient artifacts bind to them.
func (h *Handlers) UpdateWithdrawalMethod(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid withdrawal method ID")
		return
	}
	var input struct {
		IsDefault *bool `json:"is_default"`
		IsActive  *bool `json:"is_active"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}
	method, err := h.Service.UpdateWithdrawalMethod(r.Context(), user.UserID, id, UpdateWithdrawalMethodInput{
		IsDefault: input.IsDefault,
		IsActive:  input.IsActive,
	})
	if err != nil {
		handleServiceError(w, err)
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": method})
}

// GetWithdrawal handles GET /api/v1/me/wallet/withdrawals/{id}.
func (h *Handlers) GetWithdrawal(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid withdrawal ID")
		return
	}
	withdrawal, err := h.Service.GetWithdrawal(r.Context(), user.UserID, id)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": withdrawal})
}

// AdminListWithdrawals handles GET /api/v1/admin/wallet/withdrawals.
func (h *Handlers) AdminListWithdrawals(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	status := r.URL.Query().Get("status")
	userID := r.URL.Query().Get("user_id")
	limit := parsePageSize(r)
	offset := parsePageSizeOffset(r)

	withdrawals, count, err := h.Service.AdminListWithdrawals(r.Context(), status, userID, limit, offset)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data":  orEmpty(withdrawals),
		"count": count,
	})
}

// AdminGetWithdrawal handles GET /api/v1/admin/wallet/withdrawals/{id}.
func (h *Handlers) AdminGetWithdrawal(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid withdrawal ID")
		return
	}
	withdrawal, err := h.Service.AdminGetWithdrawal(r.Context(), id)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": withdrawal})
}

// AdminListPayoutProviders handles GET /api/v1/admin/wallet/payout-providers.
func (h *Handlers) AdminListPayoutProviders(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	rows, err := h.Service.AdminListPayoutProviders(r.Context())
	if err != nil {
		handleServiceError(w, err)
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": orEmpty(rows)})
}

// AdminCreatePayoutProvider handles POST /api/v1/admin/wallet/payout-providers.
func (h *Handlers) AdminCreatePayoutProvider(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	var input struct {
		Type                string          `json:"type"`
		Name                string          `json:"name"`
		IsActive            bool            `json:"is_active"`
		IsDefault           bool            `json:"is_default"`
		Config              json.RawMessage `json:"config"`
		SupportedCurrencies []string        `json:"supported_currencies"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}
	row, err := h.Service.AdminCreatePayoutProvider(r.Context(), PayoutProviderInput{
		Type:                input.Type,
		Name:                input.Name,
		IsActive:            input.IsActive,
		IsDefault:           input.IsDefault,
		Config:              input.Config,
		SupportedCurrencies: input.SupportedCurrencies,
	})
	if err != nil {
		handleServiceError(w, err)
		return
	}
	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": row})
}

// AdminUpdatePayoutProvider handles PATCH /api/v1/admin/wallet/payout-providers/{id}.
func (h *Handlers) AdminUpdatePayoutProvider(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid payout provider ID")
		return
	}
	var input struct {
		Name                *string         `json:"name"`
		IsActive            *bool           `json:"is_active"`
		IsDefault           *bool           `json:"is_default"`
		Config              json.RawMessage `json:"config"`
		SupportedCurrencies *[]string       `json:"supported_currencies"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}
	row, err := h.Service.AdminUpdatePayoutProvider(r.Context(), id, PatchPayoutProviderInput{
		Name:                input.Name,
		IsActive:            input.IsActive,
		IsDefault:           input.IsDefault,
		Config:              input.Config,
		SupportedCurrencies: input.SupportedCurrencies,
	})
	if err != nil {
		handleServiceError(w, err)
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": row})
}

// AdminListWithdrawalFeeTiers handles GET /api/v1/admin/wallet/withdrawal-fee-tiers.
func (h *Handlers) AdminListWithdrawalFeeTiers(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	rows, err := h.Service.AdminListWithdrawalFeeTiers(r.Context())
	if err != nil {
		handleServiceError(w, err)
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": orEmpty(rows)})
}

type withdrawalFeeTierBody struct {
	MinAmount int32  `json:"min_amount"`
	MaxAmount *int32 `json:"max_amount"`
	FeeType   string `json:"fee_type"`
	FeeValue  int32  `json:"fee_value"`
	TierMode  string `json:"tier_mode"`
	IsActive  bool   `json:"is_active"`
	Position  int32  `json:"position"`
}

func (b withdrawalFeeTierBody) input() WithdrawalFeeTierInput {
	return WithdrawalFeeTierInput{
		MinAmount: b.MinAmount,
		MaxAmount: b.MaxAmount,
		FeeType:   b.FeeType,
		FeeValue:  b.FeeValue,
		TierMode:  b.TierMode,
		IsActive:  b.IsActive,
		Position:  b.Position,
	}
}

// AdminCreateWithdrawalFeeTier handles POST /api/v1/admin/wallet/withdrawal-fee-tiers.
func (h *Handlers) AdminCreateWithdrawalFeeTier(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	var body withdrawalFeeTierBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}
	row, err := h.Service.AdminCreateWithdrawalFeeTier(r.Context(), body.input())
	if err != nil {
		handleServiceError(w, err)
		return
	}
	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": row})
}

// AdminUpdateWithdrawalFeeTier handles PATCH /api/v1/admin/wallet/withdrawal-fee-tiers/{id}.
func (h *Handlers) AdminUpdateWithdrawalFeeTier(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid fee tier ID")
		return
	}
	var body withdrawalFeeTierBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid JSON body")
		return
	}
	row, err := h.Service.AdminUpdateWithdrawalFeeTier(r.Context(), id, body.input())
	if err != nil {
		handleServiceError(w, err)
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": row})
}

// AdminDeleteWithdrawalFeeTier handles DELETE /api/v1/admin/wallet/withdrawal-fee-tiers/{id}.
func (h *Handlers) AdminDeleteWithdrawalFeeTier(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid fee tier ID")
		return
	}
	if err := h.Service.AdminDeleteWithdrawalFeeTier(r.Context(), id); err != nil {
		handleServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ProcessWithdrawal handles POST /api/v1/admin/wallet/withdrawals/{id}/process.
func (h *Handlers) ProcessWithdrawal(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid withdrawal ID")
		return
	}

	var body struct {
		Action      string `json:"action"`
		AdminNote   string `json:"admin_note"`
		StepUpToken string `json:"step_up_token"`
	}

	_ = json.NewDecoder(r.Body).Decode(&body)

	var result WithdrawalResult
	if body.Action == "reject" {
		result, err = h.Service.RejectWithdrawal(r.Context(), user.UserID, id, body.AdminNote, body.StepUpToken)
	} else {
		result, err = h.Service.ProcessWithdrawal(r.Context(), user.UserID, id, body.StepUpToken)
	}

	if err != nil {
		slog.Error("process withdrawal failed", "withdrawal_id", id, "error", err)
		handleServiceError(w, err)

		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": result})
}

// HandleNOWPaymentsPayoutWebhook handles POST /api/v1/payments/webhook/nowpayments/payout.
// Public endpoint — NOWPayments IPN posts signed payout status updates here
// (SEC-W-008). Signature verified against JC_NOWPAYMENTS_IPN_SECRET inside
// the service; unsigned or bad-signature callbacks are rejected 401.
func (h *Handlers) HandleNOWPaymentsPayoutWebhook(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Failed to read request body")
		return
	}
	defer func() { _ = r.Body.Close() }()

	sig := r.Header.Get("x-nowpayments-sig")
	if err := h.Service.ProcessPayoutWebhook(r.Context(), "nowpayments", body, sig); err != nil {
		if errors.Is(err, ErrInvalidPayoutSignature) {
			errpkg.WriteError(w, http.StatusUnauthorized, "invalid_signature", "Invalid webhook signature")
			return
		}
		slog.Error("nowpayments payout webhook processing failed", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "webhook_error", "Failed to process webhook")
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// ListWithdrawals handles GET /api/v1/me/wallet/withdrawals.
func (h *Handlers) ListWithdrawals(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}

	limit := parsePageSize(r)
	offset := parsePageSizeOffset(r)

	withdrawals, err := h.Service.ListWithdrawals(r.Context(), user.UserID, limit, offset)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": orEmpty(withdrawals)})
}

// ListNGNBanks handles GET /api/v1/me/wallet/banks — the Paystack bank
// list for the bank_code picker on POST /me/wallet/withdrawal-methods
// (SEC-W-NGN, Rule 16: no hardcoded bank lists in the frontend).
func (h *Handlers) ListNGNBanks(w http.ResponseWriter, r *http.Request) {
	_, ok := h.requireUser(w, r)
	if !ok {
		return
	}
	banks, err := h.Service.ListNGNBanks(r.Context(), r.URL.Query().Get("country"))
	if err != nil {
		slog.Error("bank list failed", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "banks_error", "Failed to load banks")
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": banks})
}

// GetPayoutFloat handles GET /api/v1/admin/wallet/payout-float — each
// provider's spendable balance for ops (SEC-W-NGN).
func (h *Handlers) GetPayoutFloat(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": h.Service.PayoutFloat(r.Context())})
}

// DisablePaystackOTP handles POST /api/v1/admin/wallet/paystack/otp/disable —
// asks Paystack to send the business an OTP for disabling transfer OTP.
func (h *Handlers) DisablePaystackOTP(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	msg, err := h.Service.DisableTransferOTP(r.Context())
	if err != nil {
		slog.Error("paystack otp disable failed", "error", err)
		errpkg.WriteError(w, http.StatusBadGateway, "otp_disable_failed", err.Error())
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"message": msg}})
}

// FinalizePaystackOTP handles POST /api/v1/admin/wallet/paystack/otp/finalize —
// submits the OTP code to complete disabling transfer OTP.
func (h *Handlers) FinalizePaystackOTP(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	var body struct {
		OTP string `json:"otp"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.OTP == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_otp", "otp is required")
		return
	}
	if err := h.Service.FinalizeTransferOTP(r.Context(), body.OTP); err != nil {
		slog.Error("paystack otp finalize failed", "error", err)
		errpkg.WriteError(w, http.StatusBadGateway, "otp_finalize_failed", err.Error())
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"status": "otp_disabled"}})
}

// AdminListWalletRecoveryCases handles GET /api/v1/admin/wallet/recovery-cases.
func (h *Handlers) AdminListWalletRecoveryCases(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	pageSize := parsePageSize(r)
	offset := parsePageSizeOffset(r)
	page := int32(1)
	if p := r.URL.Query().Get("page"); p != "" {
		if n, e := strconv.Atoi(p); e == nil && n > 0 {
			page = int32(n)
			offset = (page - 1) * pageSize
		}
	}
	var userID pgtype.UUID
	if raw := r.URL.Query().Get("user_id"); raw != "" {
		if err := userID.Scan(raw); err != nil {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_user_id", "Invalid user ID")
			return
		}
	}
	status := r.URL.Query().Get("status")
	if status != "" && status != "open" && status != "resolved" && status != "written_off" {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_status", "Invalid recovery case status")
		return
	}
	res, err := h.Service.AdminListWalletRecoveryCases(r.Context(), status, r.URL.Query().Get("q"), r.URL.Query().Get("sort"), userID, pageSize, offset)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	totalPages := int32((res.Total + int64(pageSize) - 1) / int64(pageSize))
	if totalPages < 1 {
		totalPages = 1
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": res.Cases, "meta": map[string]any{"page": page, "page_size": pageSize, "total": res.Total, "total_pages": totalPages}})
}

// AdminGetWalletRecoveryCase handles GET /api/v1/admin/wallet/recovery-cases/{id}.
func (h *Handlers) AdminGetWalletRecoveryCase(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireUser(w, r); !ok {
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, 400, "invalid_id", "Invalid recovery case ID")
		return
	}
	c, err := h.Service.AdminGetWalletRecoveryCase(r.Context(), id)
	if err != nil {
		handleServiceError(w, err)
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": c})
}

// AdminRetryWalletRecoveryCase handles POST /api/v1/admin/wallet/recovery-cases/{id}/retry.
func (h *Handlers) AdminRetryWalletRecoveryCase(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, 400, "invalid_id", "Invalid recovery case ID")
		return
	}
	if err := h.Service.AdminRetryWalletRecoveryCase(r.Context(), user.UserID, id); err != nil {
		handleServiceError(w, err)
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]bool{"ok": true}})
}

// AdminWriteOffWalletRecoveryCase handles POST /api/v1/admin/wallet/recovery-cases/{id}/write-off.
func (h *Handlers) AdminWriteOffWalletRecoveryCase(w http.ResponseWriter, r *http.Request) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}
	id, err := parseUUIDParam(r, "id")
	if err != nil {
		errpkg.WriteError(w, 400, "invalid_id", "Invalid recovery case ID")
		return
	}
	var input struct {
		Note string `json:"note"`
	}
	_ = json.NewDecoder(r.Body).Decode(&input)
	if err := h.Service.AdminWriteOffWalletRecoveryCase(r.Context(), user.UserID, id, input.Note); err != nil {
		handleServiceError(w, err)
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]bool{"ok": true}})
}
