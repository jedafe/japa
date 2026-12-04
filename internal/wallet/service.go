package wallet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/ledger"
)

// ErrDuplicateActivity marks an activity event that was already recorded —
// the (activity_key, reference) dedupe index rejected the insert. Emitters
// should treat it as benign "already recorded", never an error. It wraps
// pgx.ErrNoRows so existing errors.Is(err, pgx.ErrNoRows) checks keep working.
var ErrDuplicateActivity = errors.New("wallet: duplicate activity event")

// floorPointsDebit clamps a downward points mutation at a zero balance —
// points never go negative (product rule). Returns the clamped amount and
// the resulting balance; non-negative amounts pass through unchanged.
func floorPointsDebit(amount, currentBalance int64) (adjAmount, newBalance int64) {
	if amount < 0 && currentBalance+amount < 0 {
		return -currentBalance, 0
	}
	return amount, currentBalance + amount
}

// EmitActivityEventInput holds parameters for emitting an activity event.
type EmitActivityEventInput struct {
	ActivityKey string
	Reference   string
	Payload     map[string]interface{}
}

// EmitActivityEvent records an activity event for async processing.
func (s *Service) EmitActivityEvent(ctx context.Context, userID pgtype.UUID, input EmitActivityEventInput) (gen.ActivityEvent, error) {
	if input.ActivityKey == "" {
		return gen.ActivityEvent{}, errors.New("activity_key is required")
	}

	if input.Reference == "" {
		return gen.ActivityEvent{}, errors.New("reference is required")
	}

	// Convert payload to JSON bytes
	var payload []byte

	if input.Payload != nil {
		var err error

		payload, err = json.Marshal(input.Payload)
		if err != nil {
			return gen.ActivityEvent{}, fmt.Errorf("marshaling payload: %w", err)
		}
	} else {
		payload = []byte("{}")
	}

	event, err := s.store.insertActivityEvent(ctx, gen.InsertActivityEventParams{
		UserID:      userID,
		ActivityKey: input.ActivityKey,
		Reference:   input.Reference,
		Payload:     payload,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// ON CONFLICT DO NOTHING + RETURNING yields no row on dedupe —
			// a typed sentinel so callers need not decode a bare ErrNoRows.
			return gen.ActivityEvent{}, fmt.Errorf("%w: %w", ErrDuplicateActivity, err)
		}

		return gen.ActivityEvent{}, err
	}

	return event, nil
}

// ProcessActivityEvent processes a single activity event (called by Asynq task).
// ProcessActivityEvent processes an activity event, then enqueues any
// compensation events that were waiting on it (ADR-136 — a revert whose
// undoes target was still unprocessed stays unprocessed until its award
// completes, so it can never dead-letter waiting on a stalled award).
func (s *Service) ProcessActivityEvent(ctx context.Context, eventID pgtype.UUID) error {
	if err := s.processActivityEvent(ctx, eventID); err != nil {
		return err
	}
	s.enqueueDependents(ctx, eventID)
	return nil
}

// enqueueDependents enqueues unprocessed events whose undoes payload points
// at the just-processed event — fire-and-forget (dedupe is idempotent).
func (s *Service) enqueueDependents(ctx context.Context, eventID pgtype.UUID) {
	// Read via the write pool — the dependent events were committed moments
	// ago and a lagging replica could miss them and strand the revert.
	event, err := s.store.write.GetActivityEventByID(ctx, eventID)
	if err != nil {
		return
	}
	deps, err := s.store.write.ListActivityEventsUndoing(ctx, gen.ListActivityEventsUndoingParams{
		Undoes:      event.Reference,
		ActivityKey: event.ActivityKey,
	})
	if err != nil {
		return
	}
	for _, dep := range deps {
		if err := s.EnqueueProcessActivityEvent(ctx, dep.ID); err != nil {
			slog.Warn("wallet: enqueue dependent event failed", "event_id", dep.ID.String(), "error", err)
		}
	}
}

func (s *Service) processActivityEvent(ctx context.Context, eventID pgtype.UUID) error {
	// Get the event
	event, err := s.store.getActivityEventByID(ctx, eventID)
	if err != nil {
		return fmt.Errorf("getting activity event: %w", err)
	}

	// BUG-W-001: skip already-processed events. Asynq retries the task if the
	// worker crashes after committing the ledger entry but before acking. The
	// ledger idempotency key would catch a duplicate insert, but as a unique-
	// constraint error that re-fails the task and creates a poison-pill retry
	// loop. Checking the processed flag turns a retry into a clean no-op.
	if event.Processed != nil && *event.Processed {
		return nil
	}

	// Get the activity rule
	rule, err := s.store.getActivityRuleByKey(ctx, event.ActivityKey)
	if err != nil {
		// If rule not found, skip processing (rule may have been deleted).
		// Distinguish "not found" from real DB errors (BUG-007). The activity
		// still counts for badges/challenges even without a point rule.
		if errors.Is(err, pgx.ErrNoRows) {
			return s.settleWithoutPoints(ctx, event, "no_rule")
		}

		return fmt.Errorf("getting activity rule: %w", err)
	}

	// Check if rule is enabled
	if rule.IsEnabled != nil && !*rule.IsEnabled {
		return s.settleWithoutPoints(ctx, event, "disabled")
	}

	// ADR-136 compensation events carry {undoes_key, undoes} — decoded here
	// so the early gates below can treat them as corrections, not earnings.
	var payloadObj struct {
		Undoes    string `json:"undoes"`
		UndoesKey string `json:"undoes_key"`
	}
	if len(event.Payload) > 0 {
		_ = json.Unmarshal(event.Payload, &payloadObj)
	}
	isCompensation := payloadObj.Undoes != "" && payloadObj.UndoesKey != ""

	// Check the global earning killswitch (BUG-003). EnableEarning gates
	// *earning* only — penalty rules (negative point_value, ADR-136) are
	// moderation signals and always apply. Compensation events are
	// corrections, not earnings, and likewise bypass the switch.
	if !isCompensation && s.settings != nil && rule.PointValue > 0 {
		ws, werr := s.store.getWalletSettings(ctx)
		if werr == nil {
			// EnableEarning killswitch — no points, but the activity still
			// counts toward badges/challenges.
			if !ws.EnableEarning {
				return s.settleWithoutPoints(ctx, event, "killswitch")
			}
		}
	}

	// Check frequency caps (read-only queries outside tx — safe, caps are
	// advisory). Compensation events bypass caps — reverting an award must
	// not depend on how many reversions happened today.
	if !isCompensation && rule.CapPerDay != nil {
		count, err := s.store.countUserActivityToday(ctx, event.UserID, event.ActivityKey)
		if err != nil {
			return fmt.Errorf("checking daily cap: %w", err)
		}

		if count > int64(*rule.CapPerDay) {
			return s.settleWithoutPoints(ctx, event, "capped")
		}
	}

	if !isCompensation && rule.CapPerWeek != nil {
		count, err := s.store.countUserActivityThisWeek(ctx, event.UserID, event.ActivityKey)
		if err != nil {
			return fmt.Errorf("checking weekly cap: %w", err)
		}

		if count > int64(*rule.CapPerWeek) {
			return s.settleWithoutPoints(ctx, event, "capped")
		}
	}

	// Begin transaction to atomically read balance and insert ledger entry.
	//  Previously this path lacked both a tx and an
	// advisory lock, so concurrent earns could silently overwrite each other.
	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	qtx := ledger.New(s.store.write.WithTx(tx))

	// Serialize concurrent balance mutations for this user.
	lockKey := "wallet::" + event.UserID.String()
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", lockKey); err != nil {
		return fmt.Errorf("acquiring wallet lock: %w", err)
	}

	// ADR-136 compensation events: a revert (reaction.reverted /
	// reaction.negative.reverted) carries {"undoes_key","undoes"} pointing at
	// the award it undoes and applies the exact negative of that award's
	// ledger amount — not its own rule's point_value. This converges the
	// balance regardless of rule tuning, never deducts for an award that
	// never credited (cap, killswitch, disabled rule), and retries if the
	// award event hasn't processed yet (out-of-order delivery).
	if isCompensation {
		refEvent, rerr := qtx.GetActivityEventByReference(ctx, gen.GetActivityEventByReferenceParams{
			ActivityKey: payloadObj.UndoesKey,
			Reference:   payloadObj.Undoes,
		})
		if errors.Is(rerr, pgx.ErrNoRows) {
			// No award event exists — nothing to undo. Mark processed.
			if err := qtx.MarkEventProcessed(ctx, gen.MarkEventProcessedParams{ID: eventID, Outcome: strPtr("reverted")}); err != nil {
				return fmt.Errorf("marking no-op revert processed: %w", err)
			}
			if err := tx.Commit(ctx); err != nil {
				return fmt.Errorf("committing no-op revert: %w", err)
			}
			s.evaluateGamification(ctx, event)
			return nil
		}
		if rerr != nil {
			return fmt.Errorf("getting undone event: %w", rerr)
		}
		if refEvent.Processed == nil || !*refEvent.Processed {
			// The award event hasn't run yet — leave this event unprocessed
			// and return success. When the award completes, its
			// enqueueDependents step picks this revert up; no retry/DLQ
			// window can strand it (ADR-136).
			return nil
		}

		entry, lerr := qtx.GetLedgerEntryByReference(ctx, gen.GetLedgerEntryByReferenceParams{
			UserID:     event.UserID,
			LedgerType: LedgerTypePoints,
			Reference:  &payloadObj.Undoes,
		})
		if errors.Is(lerr, pgx.ErrNoRows) {
			// The award event processed but credited nothing (cap,
			// killswitch, disabled) — there is no debt to undo.
			if err := qtx.MarkEventProcessed(ctx, gen.MarkEventProcessedParams{ID: eventID, Outcome: strPtr("reverted")}); err != nil {
				return fmt.Errorf("marking uncredited revert processed: %w", err)
			}
			if err := tx.Commit(ctx); err != nil {
				return fmt.Errorf("committing uncredited revert: %w", err)
			}
			s.evaluateGamification(ctx, event)
			return nil
		}
		if lerr != nil {
			return fmt.Errorf("getting undone ledger entry: %w", lerr)
		}

		// Compensation = exact negative of what actually credited. Skip the
		// caps/killswitch entirely — a correction is not an earning. The
		// 'refund' operation keeps reverts out of lifetime_points and the
		// positive-earn cap (both filter operation='earn').
		compensation := -entry.Amount
		balance, berr := qtx.GetLatestBalance(ctx, gen.GetLatestBalanceParams{
			UserID:     event.UserID,
			LedgerType: LedgerTypePoints,
		})
		if berr != nil && !errors.Is(berr, pgx.ErrNoRows) {
			return fmt.Errorf("getting balance for revert: %w", berr)
		}
		// Points floor at zero — a revert can only take back what the user
		// still holds; clamp instead of driving the balance negative.
		compensation, newBalance := floorPointsDebit(compensation, balance)
		if compensation == 0 {
			// The award's points are already spent — nothing left to claw
			// back. Settle without a phantom zero-amount row.
			if err := qtx.MarkEventProcessed(ctx, gen.MarkEventProcessedParams{ID: eventID, Outcome: strPtr("spent")}); err != nil {
				return fmt.Errorf("marking spent revert processed: %w", err)
			}
			if err := tx.Commit(ctx); err != nil {
				return fmt.Errorf("committing spent revert: %w", err)
			}
			s.evaluateGamification(ctx, event)
			return nil
		}
		idempotencyKey := fmt.Sprintf("activity::%s:%s:%s", event.UserID.String(), event.ActivityKey, event.Reference)
		if _, err = qtx.InsertLedgerEntry(ctx, gen.InsertLedgerEntryParams{
			UserID:           event.UserID,
			LedgerType:       LedgerTypePoints,
			Operation:        OperationRefund,
			Amount:           compensation,
			ResultingBalance: newBalance,
			Source:           &event.ActivityKey,
			Reference:        &event.Reference,
			IdempotencyKey:   &idempotencyKey,
		}); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				if merr := qtx.MarkEventProcessed(ctx, gen.MarkEventProcessedParams{ID: eventID, Outcome: strPtr("reverted")}); merr != nil {
					return fmt.Errorf("marking duplicate revert processed: %w", merr)
				}
				if cerr := tx.Commit(ctx); cerr != nil {
					return fmt.Errorf("committing duplicate revert: %w", cerr)
				}
				s.evaluateGamification(ctx, event)
				return nil
			}
			return fmt.Errorf("inserting revert ledger entry: %w", err)
		}
		if err := qtx.MarkEventProcessed(ctx, gen.MarkEventProcessedParams{ID: eventID, Outcome: strPtr("reverted")}); err != nil {
			return fmt.Errorf("marking revert processed: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("committing revert: %w", err)
		}
		s.evaluateGamification(ctx, event)
		return nil
	}

	// One-time rules: award only the first matching activity per user.
	// Checked after the per-user lock so concurrent first-time events for the
	// same source cannot both pass the count and insert.
	if rule.OneTime {
		count, err := qtx.CountUserLedgerBySource(ctx, gen.CountUserLedgerBySourceParams{
			UserID: event.UserID,
			Source: &event.ActivityKey,
		}, LedgerTypePoints)
		if err != nil {
			return fmt.Errorf("checking one-time rule ledger: %w", err)
		}

		if count > 0 {
			// Mark processed so the event is not retried.
			if err := qtx.MarkEventProcessed(ctx, gen.MarkEventProcessedParams{ID: eventID, Outcome: strPtr("one_time")}); err != nil {
				return fmt.Errorf("marking one-time event processed: %w", err)
			}

			if err := tx.Commit(ctx); err != nil {
				return fmt.Errorf("committing one-time event skip: %w", err)
			}

			// The activity still counts toward badges/challenges.
			s.evaluateGamification(ctx, event)

			return nil
		}
	}

	// Get current balance within the transaction.
	currentBalance, err := qtx.GetLatestBalance(ctx, gen.GetLatestBalanceParams{
		UserID:     event.UserID,
		LedgerType: LedgerTypePoints,
	})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("getting current balance: %w", err)
		}

		currentBalance = 0
	}

	// Enforce the global daily earning cap (BUG-003). Sum all earn ledger
	// entries for this user today; if adding this rule's points would exceed
	// the cap, skip the award. The cap is read from wallet_settings
	// (DailyEarningCap) or system_settings (wallet.max_daily_earn_points).
	// Penalty rules (negative point_value, ADR-136) are not earnings — the
	// cap does not gate them.
	dailyCap := int64(0)
	if rule.PointValue > 0 && s.settings != nil {
		dailyCap = int64(s.settings.GetIntOr(ctx, "wallet.max_daily_earn_points", 0))
		// Tier-scoped override (wallet.max_daily_earn_points.{tier}) — a
		// negative value means unlimited for that tier (ADR-136); a missing
		// key falls back to the global cap, except staff tiers which use
		// their own finite-but-generous defaults.
		if s.tierResolver != nil {
			if tier, terr := s.tierResolver.ResolveUserTier(ctx, event.UserID); terr == nil && tier != "" {
				fallback := int(dailyCap)
				if d, ok := defaultStaffEarnCaps[tier]; ok {
					fallback = d
				}
				dailyCap = int64(s.settings.GetIntOr(ctx, "wallet.max_daily_earn_points."+tier, fallback))
			}
		}
	}

	if rule.PointValue > 0 && dailyCap == 0 {
		// Fall back to wallet_settings DailyEarningCap.
		ws, werr := s.store.getWalletSettings(ctx)
		if werr == nil && ws.DailyEarningCap > 0 {
			dailyCap = int64(ws.DailyEarningCap)
		}
	}

	if dailyCap > 0 {
		var earnedToday int64

		// amount > 0: penalty entries (negative 'earn', ADR-136) must not
		// refund cap headroom — the cap throttles points earned, not net
		// balance change. idempotency_key LIKE 'activity::%' scopes the sum
		// to activity-event earns only (Section 28) — reward earns routed
		// through wallet:award_points ('award::'/'one_time::' keys: badge
		// points_reward, challenge reward_points, checklist/referral/
		// scholarship grants) are real achievements and never consume cap.
		row := tx.QueryRow(ctx, `
			SELECT COALESCE(SUM(amount), 0) FROM wallet_ledger
			WHERE user_id = $1 AND ledger_type = 'points' AND amount > 0
			  AND operation = 'earn' AND created_at >= CURRENT_DATE
			  AND idempotency_key LIKE 'activity::%'`, event.UserID)
		if qerr := row.Scan(&earnedToday); qerr != nil {
			return fmt.Errorf("checking daily earning cap: %w", qerr)
		}

		if dailyCap > 0 && earnedToday+int64(rule.PointValue) > dailyCap {
			// Cap reached — no points, but the activity still counts toward
			// badges/challenges. Mark processed inside the tx for exactly-once
			// evaluation on any replay (same pattern as the one-time skip).
			if merr := qtx.MarkEventProcessed(ctx, gen.MarkEventProcessedParams{ID: eventID, Outcome: strPtr("capped")}); merr != nil {
				return fmt.Errorf("marking capped event processed: %w", merr)
			}

			if cerr := tx.Commit(ctx); cerr != nil {
				return fmt.Errorf("committing capped event skip: %w", cerr)
			}

			s.evaluateGamification(ctx, event)

			return nil
		}
	}

	// Calculate new balance — points floor at zero: a penalty (negative
	// point_value) can only deduct what the user holds, so a -20 spam hit
	// on a +4 balance records -4, not -16.
	amount := int64(rule.PointValue)
	amount, newBalance := floorPointsDebit(amount, currentBalance)

	// A penalty fully floored at zero records nothing — no phantom
	// zero-amount row. The event still settles so the activity counts for
	// badges/challenges.
	if amount == 0 {
		if err := qtx.MarkEventProcessed(ctx, gen.MarkEventProcessedParams{ID: eventID, Outcome: strPtr("floored")}); err != nil {
			return fmt.Errorf("marking floored event processed: %w", err)
		}

		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("committing floored event: %w", err)
		}

		s.evaluateGamification(ctx, event)

		return nil
	}

	// Create idempotency key from event. Include platform and user to avoid
	// cross-platform collisions (ADR-004, Section 28).
	idempotencyKey := fmt.Sprintf("activity::%s:%s:%s", event.UserID.String(), event.ActivityKey, event.Reference)

	// Insert ledger entry
	_, err = qtx.InsertLedgerEntry(ctx, gen.InsertLedgerEntryParams{
		UserID:           event.UserID,
		LedgerType:       LedgerTypePoints,
		Operation:        OperationEarn,
		Amount:           amount,
		ResultingBalance: newBalance,
		Source:           &event.ActivityKey,
		Reference:        &event.Reference,
		IdempotencyKey:   &idempotencyKey,
		Reason:           nil,
	})
	if err != nil {
		// A duplicate idempotency key means an equivalent event was already
		// credited — a second activity_events row for the same
		// (user, key, reference) arrives here when emitters replay. Treat it
		// as already-processed instead of dead-lettering the task (ALG-019).
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if merr := qtx.MarkEventProcessed(ctx, gen.MarkEventProcessedParams{ID: eventID, Outcome: strPtr("duplicate")}); merr != nil {
				return fmt.Errorf("marking duplicate event processed: %w", merr)
			}

			if cerr := tx.Commit(ctx); cerr != nil {
				return fmt.Errorf("committing duplicate event skip: %w", cerr)
			}

			return nil
		}

		return fmt.Errorf("inserting ledger entry: %w", err)
	}

	// Mark event as processed within the transaction.
	if err := qtx.MarkEventProcessed(ctx, gen.MarkEventProcessedParams{ID: eventID, Outcome: strPtr("earned")}); err != nil {
		return fmt.Errorf("marking event processed: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("committing transaction: %w", err)
	}

	// Evaluate gamification badges after the ledger earn is committed
	// (BUG-GAMMA-001, ADR-082 §2). Fire-and-forget — a badge evaluation
	// failure must not fail the already-committed ledger entry; the event
	// is marked processed and the points are already credited.
	s.evaluateGamification(ctx, event)

	return nil
}

// evaluateGamification runs badge and challenge evaluation for the activity.
// Fire-and-forget (Rule 8): a failure is logged, never propagated — the
// points decision is already settled by the time this runs.
func (s *Service) evaluateGamification(ctx context.Context, event gen.ActivityEvent) {
	if s.gamificationEvaluator == nil {
		return
	}

	if err := s.gamificationEvaluator.EvaluateForWallet(ctx, event.UserID, event.ActivityKey); err != nil {
		slog.Warn("wallet: gamification badge evaluation failed",
			"user_id", event.UserID.String(),
			"activity_key", event.ActivityKey,
			"error", err)
	}
}

// settleWithoutPoints marks the event processed and runs gamification
// evaluation for it. Used on paths where the activity occurred but no
// points are credited — no rule, disabled rule, or frequency caps.
// Badges/challenges count the activity itself, not the payout (Section 64);
// marking processed gives exactly-once evaluation on any replay.
//
// The mark must succeed BEFORE eval (PTS-025): UpsertChallengeProgress
// increments are not idempotent, so an eval that ran against an
// unprocessed event would double-count on any later replay. Propagating
// the mark error lets Asynq retry — the retry re-marks then evals once.
func (s *Service) settleWithoutPoints(ctx context.Context, event gen.ActivityEvent, outcome string) error {
	if err := s.store.markEventProcessed(ctx, event.ID, outcome); err != nil {
		return fmt.Errorf("marking event processed: %w", err)
	}

	s.evaluateGamification(ctx, event)
	return nil
}

// ReprocessUnprocessedEvents re-enqueues activity_events still unprocessed
// (PTS-024). Events enqueue with their deterministic dedupe already applied
// — a row re-enqueued after a successful settle is skipped by the
// processed-flag check, and undoes-dependents whose award hasn't settled
// remain unprocessed for the next sweep. Idempotent: repeated sweeps
// converge, never double-apply.
func (s *Service) ReprocessUnprocessedEvents(ctx context.Context) error {
	const sweepBatch = 200

	events, err := s.store.listUnprocessedEvents(ctx, sweepBatch)
	if err != nil {
		return fmt.Errorf("listing unprocessed events: %w", err)
	}

	for _, event := range events {
		if err := s.EnqueueProcessActivityEvent(ctx, event.ID); err != nil {
			slog.Warn("wallet: reprocess enqueue failed",
				"event_id", event.ID.String(), "error", err)
		}
	}

	return nil
}

// GetBalance returns the current balance for a user (points and/or credits).
func (s *Service) GetBalance(ctx context.Context, userID pgtype.UUID) (points, credits int64, err error) {
	points, err = s.store.getLatestBalance(ctx, userID, LedgerTypePoints)
	if err != nil {
		// Only treat "no rows" as zero balance; propagate real DB errors
		// (BUG-004 — previously swallowed all errors as "no balance yet").
		if !errors.Is(err, pgx.ErrNoRows) {
			return 0, 0, fmt.Errorf("getting points balance: %w", err)
		}

		points = 0
	}

	credits, err = s.store.getLatestBalance(ctx, userID, LedgerTypeCredits)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return 0, 0, fmt.Errorf("getting credits balance: %w", err)
		}

		credits = 0
	}

	return points, credits, nil
}

// GetLifetimePoints returns the total positive points ever earned by a user
// (never decreases — used for badges/tiers per Section 28). BUG-W-003.
func (s *Service) GetLifetimePoints(ctx context.Context, userID pgtype.UUID) (int64, error) {
	return s.store.read.GetLifetimePoints(ctx,

		userID,
	)
}

// GetPointsBalance returns only the Points balance for a user. Used by the
// users service to surface points on a public profile when the user has
// consented via show_points_publicly (Section 28). Credits are never exposed.
func (s *Service) GetPointsBalance(ctx context.Context, userID pgtype.UUID) (int64, error) {
	points, _, err := s.GetBalance(ctx, userID)
	return points, err
}

// SpendCreditsInput holds parameters for spending credits.
type SpendCreditsInput struct {
	Amount      int64
	Source      string
	Reference   string
	PurposeType string
	PurposeID   string
}

// SpendCredits spends credits (synchronous, not a Provider).
func (s *Service) SpendCredits(ctx context.Context, userID pgtype.UUID, input SpendCreditsInput) (int64, error) {
	if input.Amount <= 0 {
		return 0, errors.New("amount must be positive")
	}

	// Begin transaction to atomically check balance and insert ledger entry.
	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("beginning transaction: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	qtx := ledger.New(s.store.write.WithTx(tx))

	// Serialize concurrent balance mutations for this user. See AUDIT-BE-005.
	lockKey := "wallet::" + userID.String()
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", lockKey); err != nil {
		return 0, fmt.Errorf("acquiring wallet lock: %w", err)
	}

	// Get current credits balance within the transaction. A user with no
	// ledger rows has a zero balance — NoRows must not leak through as a
	// generic 500/404 upstream.
	currentCredits, err := qtx.GetLatestBalance(ctx, gen.GetLatestBalanceParams{
		UserID:     userID,
		LedgerType: LedgerTypeCredits,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, fmt.Errorf("%w: no credits ledger", errpkg.ErrInsufficientBalance)
		}

		return 0, fmt.Errorf("getting credits balance: %w", err)
	}

	// Check sufficient balance
	if currentCredits < input.Amount {
		return 0, fmt.Errorf("%w: insufficient credits balance", errpkg.ErrInsufficientBalance)
	}

	// New balance
	newBalance := currentCredits - input.Amount

	// Create idempotency key
	idempotencyKey := fmt.Sprintf("spend:%x:%s:%s", userID.Bytes, input.Source, input.Reference)

	// Insert ledger entry
	_, err = qtx.InsertLedgerEntry(ctx, gen.InsertLedgerEntryParams{
		UserID:           userID,
		LedgerType:       LedgerTypeCredits,
		Operation:        OperationSpend,
		Amount:           -input.Amount,
		ResultingBalance: newBalance,
		Source:           &input.Source,
		Reference:        &input.Reference,
		IdempotencyKey:   &idempotencyKey,
		Reason:           nil,
	})
	if err != nil {
		return 0, fmt.Errorf("inserting spend entry: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("committing transaction: %w", err)
	}

	return newBalance, nil
}

// AdminAdjustInput holds parameters for admin adjustment.
type AdminAdjustInput struct {
	UserID     string
	LedgerType string
	Amount     int64
	Reason     string
	Reference  string
}

// AdminAdjustBalance performs a manual admin adjustment.
func (s *Service) AdminAdjustBalance(ctx context.Context, actorUserID pgtype.UUID, input AdminAdjustInput) (int64, error) {
	if input.Amount == 0 {
		return 0, errors.New("amount cannot be zero")
	}

	if input.Reason == "" {
		return 0, errors.New("reason is required for admin adjustments")
	}

	if input.LedgerType != LedgerTypePoints && input.LedgerType != LedgerTypeCredits {
		return 0, fmt.Errorf("invalid ledger type: %s", input.LedgerType)
	}

	// Parse target user ID
	var targetUserID pgtype.UUID
	if err := targetUserID.Scan(input.UserID); err != nil {
		return 0, fmt.Errorf("invalid user_id: %w", err)
	}

	// Begin transaction to atomically check balance and insert ledger entry.
	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("beginning transaction: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	qtx := ledger.New(s.store.write.WithTx(tx))

	// Serialize concurrent balance mutations for the target user. See AUDIT-BE-005.
	lockKey := "wallet::" + targetUserID.String()
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", lockKey); err != nil {
		return 0, fmt.Errorf("acquiring wallet lock: %w", err)
	}

	// Get current balance within the transaction.
	currentBalance, err := qtx.GetLatestBalance(ctx, gen.GetLatestBalanceParams{
		UserID:     targetUserID,
		LedgerType: input.LedgerType,
	})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return 0, fmt.Errorf("getting current balance: %w", err)
		}
		currentBalance = 0
	}

	// New balance. Credits reject an overdraw (§1.3, Checklist B.10);
	// points floor at zero — a downward adjustment is clamped to what the
	// user holds rather than driving the balance negative.
	newBalance := currentBalance + input.Amount
	if newBalance < 0 {
		if input.LedgerType == LedgerTypeCredits {
			return 0, fmt.Errorf("%w: current=%d, adjustment=%d", errpkg.ErrInsufficientBalance, currentBalance, input.Amount)
		}
		input.Amount = -currentBalance
		newBalance = 0
	}

	// A downward adjust on an already-zero points balance has nothing to
	// take — reject rather than write a phantom zero-amount row.
	if input.Amount == 0 {
		return 0, fmt.Errorf("%w: points balance already zero", errpkg.ErrInsufficientBalance)
	}

	// Create idempotency key — include a UUID so multiple adjustments with
	// the same reason and amount to the same user don't collide (BUG-006).
	// The admin adjust route lacks client-supplied idempotency middleware, so
	// a server-generated unique key is the correct approach.
	idempotencyKey := fmt.Sprintf("admin_adjust:%s:%x:%s:%d", uuid.NewString(), targetUserID.Bytes, input.Reason, input.Amount)

	// Insert ledger entry
	entry, err := qtx.InsertLedgerEntry(ctx, gen.InsertLedgerEntryParams{
		UserID:           targetUserID,
		LedgerType:       input.LedgerType,
		Operation:        OperationAdminAdjust,
		Amount:           input.Amount,
		ResultingBalance: newBalance,
		Source:           strPtr("admin_adjust"),
		ActorUserID:      actorUserID,
		Reference:        &input.Reference,
		IdempotencyKey:   &idempotencyKey,
		Reason:           &input.Reason,
	})
	if err != nil {
		return 0, fmt.Errorf("inserting admin adjust entry: %w", err)
	}

	// SEC-W-011: credits minting is a monetary write — audit-log it the same
	// way credits refunds do, in the same transaction.
	if input.LedgerType == LedgerTypeCredits {
		meta, _ := json.Marshal(map[string]any{
			"entry_id": entry.ID.String(), "amount": input.Amount, "balance_after": newBalance,
			"reason": input.Reason, "reference": input.Reference,
		})
		if err := qtx.InsertWalletAuditLog(ctx, gen.InsertWalletAuditLogParams{
			ActorUserID: actorUserID,
			ActionType:  "wallet.admin_adjust",
			TargetType:  strPtr("credits_ledger"),
			TargetID:    entry.ID,
			Metadata:    meta,
		}); err != nil {
			return 0, fmt.Errorf("writing admin adjust audit log: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("committing transaction: %w", err)
	}

	return newBalance, nil
}

// AdminReverseInput holds the body for POST /admin/wallet/entries/{id}/reverse.
type AdminReverseInput struct {
	Reason string
	// Amount is the refund magnitude for credits entries. Nil means the full
	// remaining unrefunded amount. Points entries accept full reversal only.
	Amount *int64
	// RefundID scopes the idempotency key for credits refunds so a series of
	// partial refunds against one entry is retry-safe
	// ("refund:{entryID}:{refundID}"). Optional; generated when empty.
	RefundID string
}

// AdminReverseLedgerEntry posts a compensating entry that undoes an existing
// ledger row. Points entries get a full negating reversal (idempotent on
// "reverse:{entryID}"). Credits entries get a refund (ADR-136, split plan):
// partial amounts supported, the total refunded never exceeds the original
// magnitude, reverses_id links every refund to its original, and purchase
// linkage is carried through payment_id.
func (s *Service) AdminReverseLedgerEntry(ctx context.Context, actorUserID, entryID pgtype.UUID, input AdminReverseInput) (int64, error) {
	original, err := ledger.New(s.store.write).GetLedgerEntryByID(ctx, entryID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, fmt.Errorf("%w: ledger entry %s", errpkg.ErrNotFound, entryID.String())
		}
		return 0, fmt.Errorf("loading ledger entry: %w", err)
	}
	if original.Amount == 0 {
		return 0, fmt.Errorf("%w: zero-amount entry", errpkg.ErrInvalid)
	}
	if input.Reason == "" {
		src := "entry"
		if original.Source != nil {
			src = *original.Source
		}
		input.Reason = fmt.Sprintf("Reversal of %s entry %s", src, entryID.String())
	}

	if original.LedgerType == LedgerTypeCredits {
		return 0, fmt.Errorf("%w: credits entries are refunded via POST /admin/wallet/credits/{id}/refund", errpkg.ErrInvalid)
	}

	if input.Amount != nil {
		return 0, fmt.Errorf("%w: points entries support full reversal only", errpkg.ErrInvalid)
	}
	return s.adminReversePointsEntry(ctx, actorUserID, entryID, original, input.Reason)
}

// adminReversePointsEntry negates a points entry in full — e.g. a
// spam.detected penalty issued in error. Idempotent on "reverse:{entryID}".
// The negative-balance guard only blocks downward moves past zero — undoing
// a penalty on an already-negative balance must always succeed.
func (s *Service) adminReversePointsEntry(ctx context.Context, actorUserID, entryID pgtype.UUID, original gen.WalletLedger, reason string) (int64, error) {
	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("beginning transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	qtx := ledger.New(s.store.write.WithTx(tx))

	// Same per-user lock as AdminAdjustBalance (AUDIT-BE-005).
	lockKey := "wallet::" + original.UserID.String()
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", lockKey); err != nil {
		return 0, fmt.Errorf("acquiring wallet lock: %w", err)
	}

	// Inside the lock, refuse a second reversal of the same entry.
	idempotencyKey := "reverse:" + entryID.String()
	if exists, err := qtx.CheckIdempotencyKey(ctx, &idempotencyKey); err == nil && exists {
		return 0, fmt.Errorf("%w: entry %s already reversed", errpkg.ErrDuplicate, entryID.String())
	}

	currentBalance, err := qtx.GetLatestBalance(ctx, gen.GetLatestBalanceParams{
		UserID:     original.UserID,
		LedgerType: original.LedgerType,
	})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return 0, fmt.Errorf("getting current balance: %w", err)
		}
		currentBalance = 0
	}

	reversal := -original.Amount
	// Points floor at zero — a downward reversal can only take back what
	// remains; clamp instead of driving the balance negative.
	reversal, newBalance := floorPointsDebit(reversal, currentBalance)
	if reversal == 0 {
		return 0, fmt.Errorf("%w: nothing to reverse — points balance already zero", errpkg.ErrInsufficientBalance)
	}
	if reversal != -original.Amount {
		reason += " (partial — clamped at zero balance)"
	}

	reference := "reverse:" + entryID.String()
	_, err = qtx.InsertLedgerEntry(ctx, gen.InsertLedgerEntryParams{
		UserID:           original.UserID,
		LedgerType:       original.LedgerType,
		Operation:        OperationAdminAdjust,
		Amount:           reversal,
		ResultingBalance: newBalance,
		Source:           strPtr("admin_reversal"),
		ActorUserID:      actorUserID,
		Reference:        &reference,
		IdempotencyKey:   &idempotencyKey,
		Reason:           &reason,
	})
	if err != nil {
		return 0, fmt.Errorf("inserting reversal entry: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("committing transaction: %w", err)
	}

	return newBalance, nil
}

// AdminRefundCreditEntry posts a refund entry linked to the original
// credits row via reverses_id — the monetary counterpart of the points
// reversal. Unlike the points path, reason is REQUIRED (§28: no silent
// balance changes) and every refund writes an audit_logs row in the same
// transaction. Gated at the route by wallet.admin.credits_refund.
func (s *Service) AdminRefundCreditEntry(ctx context.Context, actorUserID, entryID pgtype.UUID, input AdminReverseInput) (int64, error) {
	if input.Reason == "" {
		return 0, fmt.Errorf("%w: reason is required for credits refunds", errpkg.ErrInvalid)
	}
	merged, err := ledger.New(s.store.write).GetLedgerEntryByID(ctx, entryID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, fmt.Errorf("%w: ledger entry %s", errpkg.ErrNotFound, entryID.String())
		}
		return 0, fmt.Errorf("loading ledger entry: %w", err)
	}
	if merged.LedgerType != LedgerTypeCredits {
		return 0, fmt.Errorf("%w: only credits entries can be refunded", errpkg.ErrInvalid)
	}
	return s.adminRefundCreditEntry(ctx, actorUserID, entryID, merged, input)
}

// adminRefundCreditEntry posts a refund entry linked to the original
// credits row via reverses_id (ADR-136, split plan refund design). The
// refund magnitude defaults to the unrefunded remainder of the original;
// the sum of linked refunds may never exceed |original.amount|, enforced
// inside the per-user advisory lock. Downward refunds (undoing a
// purchase/earn) are additionally bounded by the credits floor. The
// original's payment_id is carried onto the refund for purchase linkage.
func (s *Service) adminRefundCreditEntry(ctx context.Context, actorUserID, entryID pgtype.UUID, merged gen.WalletLedger, input AdminReverseInput) (int64, error) {
	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("beginning transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	qtx := ledger.New(s.store.write.WithTx(tx))

	lockKey := "wallet::" + merged.UserID.String()
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", lockKey); err != nil {
		return 0, fmt.Errorf("acquiring wallet lock: %w", err)
	}

	// Full credits row — payment_id/reverses_id aren't on the merged shape.
	original, err := qtx.GetCreditLedgerEntryByID(ctx, entryID)
	if err != nil {
		return 0, fmt.Errorf("loading credits entry: %w", err)
	}

	magnitude := original.Amount
	if magnitude < 0 {
		magnitude = -magnitude
	}

	refunded, err := qtx.GetCreditRefundedTotal(ctx, entryID)
	if err != nil {
		return 0, fmt.Errorf("reading refunded total: %w", err)
	}

	remaining := magnitude - refunded

	var amount int64
	if input.Amount == nil {
		amount = remaining
	} else {
		amount = *input.Amount
	}
	if amount <= 0 {
		return 0, fmt.Errorf("%w: refund amount must be positive", errpkg.ErrInvalid)
	}
	if amount > remaining {
		return 0, fmt.Errorf("%w: refund %d exceeds unrefunded remainder %d of entry %s", errpkg.ErrInvalid, amount, remaining, entryID.String())
	}

	// Refund direction mirrors the original: a positive entry (earn/
	// purchase) refunds downward, a negative entry (spend/withdraw/
	// clawback) refunds upward.
	delta := amount
	if original.Amount > 0 {
		delta = -amount
	}

	currentBalance, err := qtx.GetLatestBalance(ctx, gen.GetLatestBalanceParams{
		UserID:     merged.UserID,
		LedgerType: LedgerTypeCredits,
	})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return 0, fmt.Errorf("getting credits balance: %w", err)
		}
		currentBalance = 0
	}

	newBalance := currentBalance + delta
	if delta < 0 && newBalance < 0 {
		return 0, fmt.Errorf("%w: refunding a purchase the user has already spent (current=%d, refund=%d)", errpkg.ErrInsufficientBalance, currentBalance, amount)
	}

	// Purchase linkage: refunds of a purchase entry must carry a payment_id —
	// inherited from the original.
	if original.Operation == OperationPurchase && !original.PaymentID.Valid {
		return 0, fmt.Errorf("%w: purchase entry %s has no payment linkage", errpkg.ErrInvalid, entryID.String())
	}

	idempotencyKey := "refund:" + entryID.String() + ":" + input.RefundID
	if input.RefundID == "" {
		idempotencyKey = "refund:" + entryID.String() + ":" + uuid.NewString()
	}

	source := "admin_refund"
	reference := "refund:" + entryID.String()
	if _, err = qtx.InsertCreditLedgerEntry(ctx, gen.InsertCreditLedgerEntryParams{
		UserID:           merged.UserID,
		Operation:        OperationRefund,
		Amount:           delta,
		ResultingBalance: newBalance,
		Source:           &source,
		ActorUserID:      actorUserID,
		Reference:        &reference,
		IdempotencyKey:   &idempotencyKey,
		Reason:           &input.Reason,
		PaymentID:        original.PaymentID,
		ReversesID:       original.ID,
	}); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return 0, fmt.Errorf("%w: refund %s already recorded", errpkg.ErrDuplicate, idempotencyKey)
		}
		return 0, fmt.Errorf("inserting refund entry: %w", err)
	}

	meta, _ := json.Marshal(map[string]any{
		"entry_id": entryID.String(), "amount": delta, "balance_after": newBalance,
		"reason": input.Reason, "refund_id": input.RefundID, "reverses_id": original.ID.String(),
	})
	if err := qtx.InsertWalletAuditLog(ctx, gen.InsertWalletAuditLogParams{
		ActorUserID: actorUserID,
		ActionType:  "wallet.credits_refund",
		TargetType:  strPtr("credits_ledger"),
		TargetID:    original.ID,
		Metadata:    meta,
	}); err != nil {
		return 0, fmt.Errorf("writing refund audit log: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("committing refund: %w", err)
	}

	return newBalance, nil
}

// GetWalletSettings returns wallet settings. When no wallet_settings row
// exists yet, compiled-in defaults are synthesized (ADR-136 — conversion
// settings removed; only earning cap + killswitch remain).
func (s *Service) GetWalletSettings(ctx context.Context) (gen.WalletSetting, error) {
	settings, err := s.store.getWalletSettings(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.WalletSetting{
				DailyEarningCap: 1000,
				EnableEarning:   true,
			}, nil
		}

		return gen.WalletSetting{}, err
	}

	return settings, nil
}

// UpdateWalletSettingsInput holds parameters for updating wallet settings.
type UpdateWalletSettingsInput struct {
	DailyEarningCap int32
	EnableEarning   bool
}

// UpdateWalletSettings updates wallet settings for a platform.
func (s *Service) UpdateWalletSettings(ctx context.Context, input UpdateWalletSettingsInput) (gen.WalletSetting, error) {
	return s.store.upsertWalletSettings(ctx, input.DailyEarningCap, input.EnableEarning)
}

// ListActivityRules returns activity rules for a platform.
func (s *Service) ListActivityRules(ctx context.Context, limit, offset int32) ([]gen.ActivityPointRule, error) {
	return s.store.listActivityRulesByPlatform(ctx, limit, offset)
}

// CreateOrUpdateActivityRuleInput holds parameters for creating/updating an activity rule.
type CreateOrUpdateActivityRuleInput struct {
	ActivityKey string
	PointValue  int32
	IsEnabled   bool
	OneTime     bool
	CapPerDay   *int32
	CapPerWeek  *int32
	Description *string
}

// validateRuleCaps rejects negative cap values — nil means "no cap" but a
// negative cap is unambiguously an invalid config that would silently
// suppress all earning for the rule.
func validateRuleCaps(input CreateOrUpdateActivityRuleInput) error {
	if input.CapPerDay != nil && *input.CapPerDay < 0 {
		return fmt.Errorf("%w: cap_per_day cannot be negative", errpkg.ErrInvalid)
	}
	if input.CapPerWeek != nil && *input.CapPerWeek < 0 {
		return fmt.Errorf("%w: cap_per_week cannot be negative", errpkg.ErrInvalid)
	}
	return nil
}

// CreateOrUpdateActivityRule creates or updates an activity rule.
func (s *Service) CreateOrUpdateActivityRule(ctx context.Context, input CreateOrUpdateActivityRuleInput) (gen.ActivityPointRule, error) {
	if input.ActivityKey == "" {
		return gen.ActivityPointRule{}, fmt.Errorf("%w: activity_key is required", errpkg.ErrInvalid)
	}

	// PTS-019: a rule for a key nothing emits is silently inert — reject it
	// instead of letting the admin believe it works.
	if !IsEmittedActivityKey(input.ActivityKey) {
		return gen.ActivityPointRule{}, fmt.Errorf("%w: activity_key %q is not emitted by any platform activity", errpkg.ErrInvalid, input.ActivityKey)
	}

	if err := validateRuleCaps(input); err != nil {
		return gen.ActivityPointRule{}, err
	}

	return s.store.upsertActivityRule(ctx, gen.UpsertActivityRuleParams{
		ActivityKey: input.ActivityKey,
		PointValue:  input.PointValue,
		IsEnabled:   &input.IsEnabled,
		OneTime:     input.OneTime,
		CapPerDay:   input.CapPerDay,
		CapPerWeek:  input.CapPerWeek,
		Description: input.Description,
	})
}

// ToggleActivityRule toggles an activity rule's enabled state.
func (s *Service) ToggleActivityRule(ctx context.Context, id pgtype.UUID) (gen.ActivityPointRule, error) {
	return s.store.toggleActivityRule(ctx, id)
}

// UpdateActivityRuleByID updates an activity rule by its primary key (BUG-005).
// Unlike CreateOrUpdateActivityRule (which upserts by activity_key), this
// method updates the rule identified by {id} — the {id} from the URL route
// parameter — so PATCH /admin/wallet/rules/{id} updates the correct rule.
func (s *Service) UpdateActivityRuleByID(ctx context.Context, id pgtype.UUID, input CreateOrUpdateActivityRuleInput) (gen.ActivityPointRule, error) {
	if err := validateRuleCaps(input); err != nil {
		return gen.ActivityPointRule{}, err
	}

	return s.store.updateActivityRuleByID(ctx, gen.UpdateActivityRuleByIDParams{
		ID: id,

		PointValue:  input.PointValue,
		IsEnabled:   &input.IsEnabled,
		OneTime:     input.OneTime,
		CapPerDay:   input.CapPerDay,
		CapPerWeek:  input.CapPerWeek,
		Description: input.Description,
	})
}

// DeleteActivityRule deletes an activity rule.
func (s *Service) DeleteActivityRule(ctx context.Context, id pgtype.UUID) error {
	return s.store.deleteActivityRule(ctx, id)
}

// ListActivityEvents returns a user's processed activity events with
// their settle outcome — surfaces "did X but earned nothing" rows
// (capped, floored, no_rule) that the ledger feed alone can't explain.
func (s *Service) ListActivityEvents(ctx context.Context, userID pgtype.UUID, limit, offset int32) ([]gen.ListUserActivityEventsRow, error) {
	return s.store.listUserActivityEvents(ctx, userID, limit, offset)
}

// ListLedgerEntries returns ledger entries for a user.
func (s *Service) ListLedgerEntries(ctx context.Context, userID pgtype.UUID, ledgerType *string, limit, offset int32) ([]gen.WalletLedger, error) {
	return s.store.listLedgerEntriesByUser(ctx, userID, ledgerType, limit, offset)
}

// CountLedgerEntries returns the total merged-ledger row count for the
// admin ledger endpoint's pagination meta.
func (s *Service) CountLedgerEntries(ctx context.Context, userID pgtype.UUID, ledgerType *string) (int64, error) {
	return s.store.countLedgerEntriesByUser(ctx, userID, ledgerType)
}

// GetLedgerEntry returns a ledger entry by ID.
func (s *Service) GetLedgerEntry(ctx context.Context, id pgtype.UUID) (gen.WalletLedger, error) {
	return s.store.getLedgerEntryByID(ctx, id)
}

// GetUserBalance returns the balance for any user (admin operation).
func (s *Service) GetUserBalance(ctx context.Context, userID pgtype.UUID) (points, credits int64, err error) {
	return s.GetBalance(ctx, userID)
}

// GetUserBalanceWithInfo returns balance plus basic user info for admin display.
func (s *Service) GetUserBalanceWithInfo(ctx context.Context, userID pgtype.UUID) (username string, points, credits int64, err error) {
	points, credits, err = s.GetBalance(ctx, userID)
	if err != nil {
		return "", 0, 0, err
	}

	user, err := s.store.read.GetUserByID(ctx,

		userID,
	)
	if err != nil {
		return "", 0, 0, fmt.Errorf("looking up user: %w", err)
	}

	return user.Username, points, credits, nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func strPtr(s string) *string {
	return &s
}
