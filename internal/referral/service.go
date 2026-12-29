// Package referral provides business logic for the Referral System
// (Section 60, ADR-078). Every user gets a unique referral code. Sharing
// the code earns Credits when the referred user completes their first
// paid action. Single-level, first-click 30-day attribution, fraud-controlled.
// // The Service also manages the legacy referral_programs admin settings
// (referrer/referee reward cents, max referrals, cookie days).
// // Ref: japaconnect-engineering/sections/60-referral-system.md
// //	japaconnect-engineering/adr/ADR-078-referral-system.md
package referral

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/tiers"
	"github.com/jedafe/japa/internal/valkey"
	"github.com/jedafe/japa/internal/wallet"
	"github.com/valkey-io/valkey-go/valkeycompat"
)

// Status constants for referral lifecycle.
const (
	StatusPending   = "pending"
	StatusQualified = "qualified"
	StatusCredited  = "credited"
	StatusFlagged   = "flagged"
	StatusRejected  = "rejected"
)

// Task name constants.
const (
	TaskRecordClick      = "referral:record_click"
	TaskCheckConversion  = "referral:check_conversion"
	TaskReviewFlagged    = "referral:review_flagged"
	TaskAwardPoints      = "wallet:award_points"
	TaskSendNotification = "notification:send"
)

// TaskEnqueuer enqueues Asynq tasks fire-and-forget (Rule 8).
type TaskEnqueuer interface {
	Enqueue(taskType string, payload []byte, opts ...interface{}) error
}

// Program represents the referral program settings for a platform.
// programFromGen copies the singleton program row — the three query row
// types are shape-identical, and the callers convert through the fields.
func programFromFields(id pgtype.UUID, referrerCents, refereeCents, maxReferrals, cookieDays int32,
	isActive bool, description string, createdAt, updatedAt pgtype.Timestamptz) Program {
	return Program{
		ID: id, ReferrerRewardCents: referrerCents, RefereeRewardCents: refereeCents,
		MaxReferrals: maxReferrals, CookieDays: cookieDays, IsActive: isActive,
		Description: description, CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
}

type Program struct {
	ID pgtype.UUID `json:"id"`

	ReferrerRewardCents int32              `json:"referrer_reward_cents"`
	RefereeRewardCents  int32              `json:"referee_reward_cents"`
	MaxReferrals        int32              `json:"max_referrals"`
	CookieDays          int32              `json:"cookie_days"`
	IsActive            bool               `json:"is_active"`
	Description         string             `json:"description"`
	CreatedAt           pgtype.Timestamptz `json:"created_at"`
	UpdatedAt           pgtype.Timestamptz `json:"updated_at"`
}

// FeatureChecker resolves feature flag state from the feature_flags table —
// the single source of truth for feature reachability.
type FeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// Service coordinates referral program configuration, referral tracking,
// referral codes, attribution, and fraud-controlled credit awards.
type Service struct {
	db           *db.DB
	queries      *gen.Queries
	writeQueries *gen.Queries
	settings     *config.Settings
	checker      FeatureChecker
	valkey       valkeycompat.Cmdable
	enqueuer     TaskEnqueuer
	activity     wallet.ActivityEmitter
	tierResolver tiers.QuotaTierResolver
}

// SetTierResolver wires the tier resolver for referral.max_rewards_per_period.{tier}
// staff-tier quota overrides (001060).
func (s *Service) SetTierResolver(t tiers.QuotaTierResolver) { s.tierResolver = t }

// defaultStaffReferralCaps are the staff-tier fallbacks for
// referral.max_rewards_per_period.{tier}; subscription tiers fall back to
// the flat key. -1 = unlimited.
var defaultStaffReferralCaps = map[string]int{
	"staff":       50,
	"admin":       100,
	"super_admin": -1,
}

// NewService creates a Service backed by the given database pool.
func NewService(database *db.DB) *Service {
	return &Service{
		db:           database,
		queries:      gen.New(database.Reader),
		writeQueries: gen.New(database.Writer),
	}
}

// SetSettings injects the config.Settings provider.
func (s *Service) SetSettings(settings *config.Settings) { s.settings = settings }

// SetFeatureChecker injects the feature flag checker so Enabled reads the
// feature_flags table (the single source of truth for feature reachability,
// matching the feature.referral route gate) instead of system_settings.
// Falls back to the legacy referral.enabled system_setting when nil.
func (s *Service) SetFeatureChecker(c FeatureChecker) { s.checker = c }

// Enabled reads the feature.referral flag (ADR-078, §60) — the same key the
// route gate enforces. Falls back to the legacy referral.enabled
// system_setting when no checker is injected; defaults to true.
func (s *Service) Enabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "feature.referral")
	}

	if s.settings == nil {
		return true
	}

	return s.settings.GetBoolOr(ctx, "referral.enabled", true)
}

// SetValkey injects the Valkey client for attribution caching.
func (s *Service) SetValkey(vk valkeycompat.Cmdable) { s.valkey = vk }

// SetEnqueuer injects the Asynq task enqueuer.
func (s *Service) SetEnqueuer(e TaskEnqueuer) { s.enqueuer = e }

// SetActivityEmitter injects the wallet activity emitter (ADR-136 —
// referral.completed points for the referrer). Optional — nil-safe.
func (s *Service) SetActivityEmitter(e wallet.ActivityEmitter) { s.activity = e }

// emitActivity records a points activity event — fire-and-forget (Rule 8).
func (s *Service) emitActivity(ctx context.Context, userID pgtype.UUID, key, reference string) {
	if s.activity == nil || !userID.Valid {
		return
	}
	event, err := s.activity.EmitActivityEvent(ctx, userID, wallet.EmitActivityEventInput{ActivityKey: key, Reference: reference})
	if err != nil {
		return // duplicate reference → already recorded
	}
	_ = s.activity.EnqueueProcessActivityEvent(ctx, event.ID)
}

// ---------------------------------------------------------------------------
// Legacy: Referral Program admin settings (referral_programs table)
// ---------------------------------------------------------------------------

// GetProgram returns the referral program settings for the platform. If no row
// exists yet (first admin visit), it seeds a default row using the column
// defaults from migration 000056 and returns it — so the admin UI always has
// a program to render instead of a 500.
func (s *Service) GetProgram(ctx context.Context) (Program, error) {
	var p Program

	row, err := gen.New(s.db.Reader).GetReferralProgram(ctx)
	if err == nil {
		p = programFromFields(row.ID, row.ReferrerRewardCents, row.RefereeRewardCents,
			row.MaxReferrals, row.CookieDays, row.IsActive, row.Description, row.CreatedAt, row.UpdatedAt)
		return p, nil
	}

	if !errors.Is(err, pgx.ErrNoRows) {
		return Program{}, fmt.Errorf("fetching referral program: %w", err)
	}

	return s.seedDefaultProgram(ctx)
}

// seedDefaultProgram inserts a default referral_programs row for the platform
// and returns it. On a unique-violation race it re-reads the existing row.
func (s *Service) seedDefaultProgram(ctx context.Context) (Program, error) {
	var p Program

	row, err := gen.New(s.db.Writer).SeedReferralProgram(ctx)
	if err == nil {
		p = programFromFields(row.ID, row.ReferrerRewardCents, row.RefereeRewardCents,
			row.MaxReferrals, row.CookieDays, row.IsActive, row.Description, row.CreatedAt, row.UpdatedAt)
		return p, nil
	}

	if !errors.Is(err, pgx.ErrNoRows) {
		return Program{}, fmt.Errorf("seeding referral program: %w", err)
	}

	row2, err := gen.New(s.db.Reader).GetReferralProgram(ctx)
	if err != nil {
		return Program{}, fmt.Errorf("re-reading seeded referral program: %w", err)
	}
	p = programFromFields(row2.ID, row2.ReferrerRewardCents, row2.RefereeRewardCents,
		row2.MaxReferrals, row2.CookieDays, row2.IsActive, row2.Description, row2.CreatedAt, row2.UpdatedAt)

	return p, nil
}

// UpdateProgram updates the referral program settings for the platform.
func (s *Service) UpdateProgram(ctx context.Context, referrerRewardCents, refereeRewardCents, maxReferrals, cookieDays *int32, isActive *bool, description *string) (Program, error) {
	current, err := s.GetProgram(ctx)
	if err != nil {
		return Program{}, err
	}

	rr := current.ReferrerRewardCents
	if referrerRewardCents != nil {
		rr = *referrerRewardCents
	}

	rf := current.RefereeRewardCents
	if refereeRewardCents != nil {
		rf = *refereeRewardCents
	}

	mr := current.MaxReferrals
	if maxReferrals != nil {
		mr = *maxReferrals
	}

	cd := current.CookieDays
	if cookieDays != nil {
		cd = *cookieDays
	}

	ia := current.IsActive
	if isActive != nil {
		ia = *isActive
	}

	desc := current.Description
	if description != nil {
		desc = *description
	}

	var updated Program

	urow, err := gen.New(s.db.Writer).UpdateReferralProgram(ctx, gen.UpdateReferralProgramParams{
		ReferrerRewardCents: rr,
		RefereeRewardCents:  rf,
		MaxReferrals:        mr,
		CookieDays:          cd,
		IsActive:            ia,
		Description:         desc,
	})
	if err != nil {
		return Program{}, fmt.Errorf("updating referral program: %w", err)
	}
	updated = programFromFields(urow.ID, urow.ReferrerRewardCents, urow.RefereeRewardCents,
		urow.MaxReferrals, urow.CookieDays, urow.IsActive, urow.Description, urow.CreatedAt, urow.UpdatedAt)

	return updated, nil
}

// ---------------------------------------------------------------------------
// V2: Referral codes, attribution, and conversion tracking
// ---------------------------------------------------------------------------

// GenerateReferralCode generates a unique 8-character alphanumeric code.
func GenerateReferralCode() (string, error) {
	const charset = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

	code := make([]byte, 8)
	for i := range code {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(charset))))
		if err != nil {
			return "", fmt.Errorf("referral: generate code: %w", err)
		}

		code[i] = charset[n.Int64()]
	}

	return string(code), nil
}

// GetOrCreateCode returns the user's referral code, creating one if it doesn't exist.
func (s *Service) GetOrCreateCode(ctx context.Context, userID pgtype.UUID) (gen.ReferralCode, error) {
	code, err := s.queries.GetReferralCodeByUserID(ctx,

		userID,
	)
	if err == nil {
		return code, nil
	}

	newCode, err := GenerateReferralCode()
	if err != nil {
		return gen.ReferralCode{}, err
	}

	code, err = s.writeQueries.CreateReferralCode(ctx, gen.CreateReferralCodeParams{
		UserID: userID,
		Code:   newCode,
	})
	if err != nil {
		return gen.ReferralCode{}, fmt.Errorf("referral: create code: %w", err)
	}

	return code, nil
}

// GetReferralStats returns the user's referral statistics.
func (s *Service) GetReferralStats(ctx context.Context, userID pgtype.UUID) (map[string]interface{}, error) {
	code, err := s.GetOrCreateCode(ctx, userID)
	if err != nil {
		return nil, err
	}

	total, err := s.queries.CountReferralsByReferrer(ctx, gen.CountReferralsByReferrerParams{
		ReferrerID: userID,
		Status:     "",
	})
	if err != nil {
		return nil, fmt.Errorf("referral: count total: %w", err)
	}

	credited, err := s.queries.CountReferralsByReferrer(ctx, gen.CountReferralsByReferrerParams{
		ReferrerID: userID,
		Status:     StatusCredited,
	})
	if err != nil {
		return nil, fmt.Errorf("referral: count credited: %w", err)
	}

	pending, err := s.queries.CountReferralsByReferrer(ctx, gen.CountReferralsByReferrerParams{
		ReferrerID: userID,
		Status:     StatusPending,
	})
	if err != nil {
		return nil, fmt.Errorf("referral: count pending: %w", err)
	}

	return map[string]interface{}{
		"code":        code.Code,
		"click_count": code.ClickCount,
		"total":       total,
		"credited":    credited,
		"pending":     pending,
	}, nil
}

// RecordClick increments the click count for a referral code and sets the
// Valkey attribution key. Called by the referral:record_click task.
func (s *Service) RecordClick(ctx context.Context, code, sessionID string) error {
	if err := s.writeQueries.IncrementReferralClickCount(ctx, code); err != nil {
		return fmt.Errorf("referral: increment click: %w", err)
	}

	if s.valkey != nil {
		ttlDays := 30
		if s.settings != nil {
			ttlDays = s.settings.GetIntOr(ctx, "referral.attribution_window_days", 30)
		}

		ttl := time.Duration(ttlDays) * 24 * time.Hour
		// BUG-010 fix: platform-scope the attribution key (Rule 4, §4.2). The
		// session_id alone is not globally unique across platforms.
		key := valkey.MustKey("referral_attr:%s", sessionID)
		if err := s.valkey.Set(ctx, key, code, ttl).Err(); err != nil {
			slog.Warn("referral: set attribution key failed", "error", err)
		}
	}

	return nil
}

// EnqueueRecordClick enqueues the referral:record_click task fire-and-forget
// (Rule 8). Called by the redirect handler so click recording is decoupled
// from the request lifecycle (BUG-005).
func (s *Service) EnqueueRecordClick(code, sessionID, ip, userAgent string) error {
	if s.enqueuer == nil {
		// Graceful degradation — no enqueuer wired (tests, dev). Fall back to
		// a direct call with context.Background() so click tracking still works.
		ctx := context.Background()
		return s.RecordClick(ctx, code, sessionID)
	}

	payload, _ := json.Marshal(map[string]any{
		"code":       code,
		"session_id": sessionID,
		"ip":         ip,
		"user_agent": userAgent,
	})

	return s.enqueuer.Enqueue(TaskRecordClick, payload)
}

// GetAttribution retrieves the referral code from Valkey for a session.
func (s *Service) GetAttribution(ctx context.Context, sessionID string) (string, error) {
	if s.valkey == nil {
		return "", errors.New("referral: valkey not configured")
	}

	key := valkey.MustKey("referral_attr:%s", sessionID)

	code, err := s.valkey.Get(ctx, key).Result()
	if err != nil {
		return "", fmt.Errorf("referral: get attribution: %w", err)
	}

	return code, nil
}

// CreateReferral creates a pending referral record linking referrer to referee.
func (s *Service) CreateReferral(ctx context.Context, referrerID, refereeID pgtype.UUID, code string) (gen.Referral, error) {
	referral, err := s.writeQueries.CreateReferral(ctx, gen.CreateReferralParams{
		ReferrerID:   referrerID,
		RefereeID:    refereeID,
		ReferralCode: code,
	})
	if err != nil {
		return gen.Referral{}, fmt.Errorf("referral: create: %w", err)
	}

	return referral, nil
}

// CaptureSignupReferral resolves a ref code to its owner and creates a pending
// referral row linking the referrer to the newly registered user. Guards:
// unknown code → no-op (returns nil); self-referral → no-op; duplicate referee
// → no-op (ON CONFLICT (referee_id) DO NOTHING in the sqlc query).
// Implements auth.ReferralCapturer (§60, ADR-078).
func (s *Service) CaptureSignupReferral(ctx context.Context, refereeUserID pgtype.UUID, refCode string) error {
	refCode = strings.TrimSpace(refCode)
	if refCode == "" {
		return nil
	}

	refCodeRow, err := s.queries.GetReferralCodeByCode(ctx, refCode)
	if err != nil {
		// Unknown code — not a referred user; no-op (not an error).
		return nil
	}

	// Self-referral guard — a user cannot refer themselves.
	if refCodeRow.UserID == refereeUserID {
		return nil
	}

	referral, err := s.CreateReferral(ctx, refCodeRow.UserID, refereeUserID, refCode)
	if err != nil {
		return fmt.Errorf("referral: capture signup: %w", err)
	}

	// Gamification v2 — the referrer earns referral.created (Recruiter
	// track). Dedupe ref is the referral row.
	s.emitActivity(ctx, refCodeRow.UserID, "referral.created", "referral:"+referral.ID.String())

	return nil
}

// CheckConversion is called on payment completion. It checks if the payer
// has a referral attribution, runs fraud checks, and transitions the referral
// status. Called by the referral:check_conversion task.
func (s *Service) CheckConversion(ctx context.Context, payerID, paymentID pgtype.UUID, sessionID string) error {
	code, err := s.GetAttribution(ctx, sessionID)
	if err != nil {
		return nil // No attribution — not a referred user.
	}

	refCode, err := s.queries.GetReferralCodeByCode(ctx, code)
	if err != nil {
		return fmt.Errorf("referral: get code: %w", err)
	}

	// Self-referral check.
	if refCode.UserID == payerID {
		return s.flagReferral(ctx, payerID, "self_referral")
	}

	referral, err := s.queries.GetReferralByReferee(ctx,

		payerID,
	)
	if err != nil {
		return nil // No referral record — nothing to do.
	}

	// Check monthly cap (referral.max_rewards_per_period; .{tier} staff
	// overrides).
	maxPerPeriod := tiers.QuotaLimit(ctx, s.tierResolver, s.settings, referral.ReferrerID, "referral.max_rewards_per_period", 10, defaultStaffReferralCaps)

	periodStart := time.Now().AddDate(0, -1, 0)

	creditedThisPeriod, err := s.queries.CountCreditedReferralsByReferrerThisPeriod(ctx, gen.CountCreditedReferralsByReferrerThisPeriodParams{
		ReferrerID:  referral.ReferrerID,
		PeriodStart: pgtype.Timestamptz{Time: periodStart, Valid: true},
	})
	if err != nil {
		return fmt.Errorf("referral: count credited this period: %w", err)
	}

	// Negative means unlimited (tiers.QuotaLimit convention).
	if maxPerPeriod >= 0 && creditedThisPeriod >= int64(maxPerPeriod) {
		return s.flagReferralByID(ctx, referral.ID, "monthly_cap_exceeded")
	}

	// Qualify + credit in a single transaction (BUG-011). Without a tx, a
	// CreditReferral failure leaves the referral in 'qualified' with no credit
	// awarded — non-idempotent and unrecoverable without manual SQL.
	// Rewards are POINTS (reputation), never credits — promotional awards
	// must not mint withdrawable value (SEC-W-014 policy decision).
	rewardPoints := 500
	if s.settings != nil {
		rewardPoints = s.settings.GetIntOr(ctx, "referral.reward_points",
			s.settings.GetIntOr(ctx, "referral.reward_credits", 500))
	}

	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("referral: begin tx: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	qtx := s.queries.WithTx(tx)

	if _, err = qtx.QualifyReferral(ctx, gen.QualifyReferralParams{
		ID:                 referral.ID,
		QualifiedPaymentID: paymentID,
	}); err != nil {
		return fmt.Errorf("referral: qualify: %w", err)
	}

	if _, err = qtx.CreditReferral(ctx, gen.CreditReferralParams{
		ID:           referral.ID,
		RewardAmount: pgtype.Numeric{Int: big.NewInt(int64(rewardPoints)), Exp: 0, Valid: true},
	}); err != nil {
		return fmt.Errorf("referral: credit: %w", err)
	}

	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("referral: commit: %w", err)
	}

	// ADR-136: a completed referral earns the referrer points (dedupe by ref).
	s.emitActivity(ctx, referral.ReferrerID, "referral.completed", "referral:"+referral.ID.String())

	// §128.3: a completed referral earns the referrer bonus credits
	// (dedupe by ref) — the only member-earnable credit source besides
	// the one-time signup bonus. Fire-and-forget per Rule 8.
	if s.enqueuer != nil {
		payload, _ := json.Marshal(map[string]interface{}{
			"user_id":     referral.ReferrerID.String(),
			"amount":      rewardPoints,
			"ledger_type": "credits",
			"reason":      "referral_reward",
		})
		if err := s.enqueuer.Enqueue(TaskAwardPoints, payload); err != nil {
			slog.Warn("referral: enqueue award points failed", "error", err)
		}
	}

	return nil
}

func (s *Service) flagReferral(ctx context.Context, refereeID pgtype.UUID, reason string) error {
	referral, err := s.queries.GetReferralByReferee(ctx,

		refereeID,
	)
	if err != nil {
		return nil
	}

	return s.flagReferralByID(ctx, referral.ID, reason)
}

func (s *Service) flagReferralByID(ctx context.Context, referralID pgtype.UUID, reason string) error {
	_, err := s.writeQueries.FlagReferral(ctx, gen.FlagReferralParams{
		ID:            referralID,
		FlaggedReason: &reason,
	})

	return err
}

// ListReferralHistory returns the referrer's referral list (status only, no PII).
func (s *Service) ListReferralHistory(ctx context.Context, referrerID pgtype.UUID, status string, page, limit int) ([]gen.Referral, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := int32((page - 1) * limit) // #nosec

	rows, err := s.queries.ListReferralsByReferrer(ctx, gen.ListReferralsByReferrerParams{
		ReferrerID: referrerID,
		Status:     status,
		PageLimit:  int32(limit), // #nosec
		PageOffset: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("referral: list history: %w", err)
	}

	total, err := s.queries.CountReferralsByReferrer(ctx, gen.CountReferralsByReferrerParams{
		ReferrerID: referrerID,
		Status:     status,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("referral: count history: %w", err)
	}

	return rows, total, nil
}

// AdminListReferrals returns all referrals for admin oversight.
func (s *Service) AdminListReferrals(ctx context.Context, status string, page, limit int) ([]gen.Referral, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := int32((page - 1) * limit) // #nosec

	rows, err := s.queries.AdminListReferrals(ctx, gen.AdminListReferralsParams{
		Status:     status,
		PageLimit:  int32(limit), // #nosec
		PageOffset: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("referral: admin list: %w", err)
	}

	total, err := s.queries.AdminCountReferrals(ctx,

		status,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("referral: admin count: %w", err)
	}

	return rows, total, nil
}

// AdminResolveFlagged resolves a flagged referral (credit or reject).
// BUG-003 fix: the "credit" action now uses CreditFlaggedReferral which
// transitions flagged→credited (CreditReferral only accepts status='qualified'
// and would return ErrNoRows for a flagged referral).
func (s *Service) AdminResolveFlagged(ctx context.Context, referralID pgtype.UUID, action string) error {
	switch strings.ToLower(action) {
	case "credit":
		// Points reward — same precedence chain as the conversion path.
		rewardPoints := 500
		if s.settings != nil {
			rewardPoints = s.settings.GetIntOr(ctx, "referral.reward_points",
				s.settings.GetIntOr(ctx, "referral.reward_credits", 500))
		}

		_, err := s.writeQueries.CreditFlaggedReferral(ctx, gen.CreditFlaggedReferralParams{
			ID:           referralID,
			RewardAmount: pgtype.Numeric{Int: big.NewInt(int64(rewardPoints)), Exp: 0, Valid: true},
		})

		return err
	case "reject":
		return s.writeQueries.RejectReferral(ctx,

			referralID,
		)
	default:
		return fmt.Errorf("%w: invalid action: %s", errpkg.ErrInvalid, action)
	}
}

// AdminReferralStats returns totals by status.
func (s *Service) AdminReferralStats(ctx context.Context) ([]gen.AdminReferralStatsRow, error) {
	return s.queries.AdminReferralStats(ctx)
}

// AdminListFlagged returns the flagged referral queue.
func (s *Service) AdminListFlagged(ctx context.Context, page, limit int) ([]gen.Referral, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := int32((page - 1) * limit) // #nosec

	rows, err := s.queries.AdminListFlaggedReferrals(ctx, gen.AdminListFlaggedReferralsParams{
		PageLimit:  int32(limit), // #nosec
		PageOffset: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("referral: admin flagged list: %w", err)
	}

	total, err := s.queries.AdminCountFlaggedReferrals(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("referral: admin flagged count: %w", err)
	}

	return rows, total, nil
}

// ---------------------------------------------------------------------------
// Legacy: Direct pgx referral listing (old schema, kept for backward compat)
// ---------------------------------------------------------------------------

// Referral represents a single referral record (legacy struct for old routes).
// referralFromJoin/referralFromRow convert the generated rows — nullable
// referee and reward timestamps ride pointers in the domain type.
func referralNullableIDs(refereeID pgtype.UUID, paidAt pgtype.Timestamptz) (*pgtype.UUID, *pgtype.Timestamptz) {
	var referee *pgtype.UUID
	if refereeID.Valid {
		r := refereeID
		referee = &r
	}

	var paid *pgtype.Timestamptz
	if paidAt.Valid {
		t := paidAt
		paid = &t
	}

	return referee, paid
}

func referralFromJoin(row gen.ListReferralsWithUsersRow) Referral {
	referee, paid := referralNullableIDs(row.RefereeID, row.RewardPaidAt)

	return Referral{
		ID: row.ID, ReferrerID: row.ReferrerID, RefereeID: referee,
		ReferralCode: row.ReferralCode, Status: row.Status, RewardPaidAt: paid,
		CreatedAt: row.CreatedAt, ReferrerUsername: row.ReferrerUsername,
		ReferrerDisplayName: row.ReferrerDisplayName, RefereeUsername: row.RefereeUsername,
		RefereeDisplayName: row.RefereeDisplayName,
	}
}

func referralFromRow(row gen.GetReferralRowByIDRow) Referral {
	referee, paid := referralNullableIDs(row.RefereeID, row.RewardPaidAt)

	return Referral{
		ID: row.ID, ReferrerID: row.ReferrerID, RefereeID: referee,
		ReferralCode: row.ReferralCode, Status: row.Status, RewardPaidAt: paid,
		CreatedAt: row.CreatedAt,
	}
}

type Referral struct {
	ID pgtype.UUID `json:"id"`

	ReferrerID          pgtype.UUID         `json:"referrer_id"`
	RefereeID           *pgtype.UUID        `json:"referee_id,omitempty"`
	ReferralCode        string              `json:"referral_code"`
	Status              string              `json:"status"`
	RewardPaidAt        *pgtype.Timestamptz `json:"reward_paid_at,omitempty"`
	CreatedAt           pgtype.Timestamptz  `json:"created_at"`
	ReferrerUsername    *string             `json:"referrer_username,omitempty"`
	ReferrerDisplayName *string             `json:"referrer_display_name,omitempty"`
	RefereeUsername     *string             `json:"referee_username,omitempty"`
	RefereeDisplayName  *string             `json:"referee_display_name,omitempty"`
}

// ListReferrals returns all referrals for the platform (legacy direct pgx).
func (s *Service) ListReferrals(ctx context.Context, limit, offset int32) ([]Referral, error) {
	rows, err := gen.New(s.db.Reader).ListReferralsWithUsers(ctx, gen.ListReferralsWithUsersParams{
		LimitRows:  limit,
		OffsetRows: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing referrals: %w", err)
	}

	var referrals []Referral

	for _, row := range rows {
		referrals = append(referrals, referralFromJoin(row))
	}

	return referrals, nil
}

// GetReferral returns a single referral by ID (legacy direct pgx).
func (s *Service) GetReferral(ctx context.Context, id pgtype.UUID) (Referral, error) {
	var ref Referral

	row, err := gen.New(s.db.Reader).GetReferralRowByID(ctx, id)
	if err != nil {
		return Referral{}, fmt.Errorf("fetching referral %s: %w", id, err)
	}
	ref = referralFromRow(row)

	return ref, nil
}

// DeleteReferral soft-deletes a referral by setting status to 'rejected'
// (the old 'expired' status is not in the V2 CHECK constraint).
func (s *Service) DeleteReferral(ctx context.Context, id pgtype.UUID) error {
	cmd, err := gen.New(s.db.Writer).RejectReferralByID(ctx, id)
	if err != nil {
		return fmt.Errorf("deleting referral %s: %w", id, err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}
