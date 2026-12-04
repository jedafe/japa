// tips.go — §125 Asynq handlers: settle_fiat credits the recipient after a
// donation payment succeeds, notify_received fans out the tip.received
// notification, oc_sync polls connected Open Collective collectives.
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
)

// TipSettlement is the worker-side seam into internal/tips.Service — kept
// narrow so worker never imports the domain package directly.
type TipSettlement interface {
	SettleFiatTip(ctx context.Context, tipID, paymentID pgtype.UUID) error
	ClawbackTip(ctx context.Context, tipID, paymentID pgtype.UUID) error
	FailTip(ctx context.Context, tipID, paymentID pgtype.UUID) error
	NotifyTipReceived(ctx context.Context, tipID pgtype.UUID) error
	SyncOC(ctx context.Context) error
	SyncBMC(ctx context.Context) error
	SweepStalePending(ctx context.Context) error
}

var tipSettlement TipSettlement

// RegisterTipSettlement injects the tips settlement adapter at server boot.
func RegisterTipSettlement(s TipSettlement) {
	tipSettlement = s
}

// HandleTipsSettleFiat processes tips:settle_fiat — payload
// {"tip_id": uuid, "payment_id": uuid}. payment_id repairs tip.payment_id
// when the create-time attach raced/failed.
func HandleTipsSettleFiat(ctx context.Context, t *asynq.Task) error {
	if tipSettlement == nil {
		return fmt.Errorf("tips settlement not registered")
	}
	var p struct {
		TipID     string `json:"tip_id"`
		PaymentID string `json:"payment_id"`
	}
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("unmarshaling tip_id: %w", err)
	}
	var tipID pgtype.UUID
	if err := tipID.Scan(p.TipID); err != nil {
		return fmt.Errorf("invalid tip_id %q: %w", p.TipID, err)
	}
	var paymentID pgtype.UUID
	if p.PaymentID != "" {
		_ = paymentID.Scan(p.PaymentID)
	}
	// The hold is measured from payment success, but a card dispute can open
	// inside that window. Never settle backed value while the upstream payment
	// is disputed or already reversed; a won dispute re-enqueues settlement
	// when the payment returns to succeeded.
	if paymentID.Valid {
		queries, err := requireDB()
		if err != nil {
			return fmt.Errorf("checking tip payment state: %w", err)
		}
		payment, err := queries.GetPaymentByID(ctx, paymentID)
		if err != nil {
			return fmt.Errorf("loading tip payment %s: %w", paymentID, err)
		}
		switch payment.Status {
		case paymentStatusSucceeded:
			// settle below
		case "disputed", "refunded", "failed", "cancelled":
			return nil
		default:
			return fmt.Errorf("tip payment %s is not succeeded (status %s)", paymentID, payment.Status)
		}
	}
	if err := tipSettlement.SettleFiatTip(ctx, tipID, paymentID); err != nil {
		return fmt.Errorf("settling fiat tip %s: %w", p.TipID, err)
	}
	return nil
}

// HandleTipsNotifyReceived processes tips:notify_received.
func HandleTipsNotifyReceived(ctx context.Context, t *asynq.Task) error {
	if tipSettlement == nil {
		return nil // notification is best-effort; don't retry without a service
	}
	var p struct {
		TipID string `json:"tip_id"`
	}
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("unmarshaling tip_id: %w", err)
	}
	var tipID pgtype.UUID
	if err := tipID.Scan(p.TipID); err != nil {
		return fmt.Errorf("invalid tip_id %q: %w", p.TipID, err)
	}
	return tipSettlement.NotifyTipReceived(ctx, tipID)
}

// HandleTipsOCSync processes tips:oc_sync — sweeps every collective with a
// stored token under a Valkey SET-NX lock per owner.
func HandleTipsOCSync(ctx context.Context, t *asynq.Task) error {
	if tipSettlement == nil {
		return nil
	}
	return tipSettlement.SyncOC(ctx)
}

// HandleTipsBMCSync processes tips:bmc_sync — sweeps settings rows with a
// stored BMC token under a per-owner Valkey lock.
func HandleTipsBMCSync(ctx context.Context, t *asynq.Task) error {
	if tipSettlement == nil {
		return nil
	}
	return tipSettlement.SyncBMC(ctx)
}

// enqueueTipsSettleFiat fires the fiat settlement task from the payment
// success hook — fire-and-forget (Rule 8).
func enqueueTipsSettleFiat(ctx context.Context, tipID, paymentID pgtype.UUID) {
	if taskEnqueuer == nil {
		return
	}
	payload, _ := json.Marshal(map[string]string{"tip_id": tipID.String(), "payment_id": paymentID.String()})
	var opts []interface{}
	hold := 72
	if appSettings != nil {
		hold = appSettings.GetIntOr(ctx, "stablecoin.fiat_tip_settlement_hold_hours", 72)
	}
	if featureChecker != nil && !featureChecker.IsEnabled(ctx, "feature.stablecoin_wallet") {
		hold = 0 // legacy credits path has no reversible backed treasury send
	}
	if hold < 0 {
		hold = 0
	}
	if hold > 0 {
		delay := time.Duration(hold) * time.Hour
		// The dedupe TTL must outlive the scheduled hold; otherwise a duplicate
		// payment-success event near the end of the first hour could enqueue an
		// immediate settlement and bypass the risk window.
		opts = append(opts, asynq.ProcessIn(delay), asynq.Unique(delay+time.Hour))
	}
	_ = taskEnqueuer.Enqueue(TypeTipsSettleFiat, payload, opts...)
}

// enqueueTipsSettleFiatAfterDispute uses a distinct payload so the reinstated
// settlement is not swallowed by the original delayed task's asynq uniqueness
// lock. Settlement itself remains idempotent through the tip claim/status guard.
func enqueueTipsSettleFiatAfterDispute(tipID, paymentID pgtype.UUID) error {
	if taskEnqueuer == nil {
		return nil
	}
	payload, _ := json.Marshal(map[string]string{"tip_id": tipID.String(), "payment_id": paymentID.String(), "reason": "dispute_reinstated"})
	if err := taskEnqueuer.Enqueue(TypeTipsSettleFiat, payload); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
		return err
	}
	return nil
}

// HandleTipsStaleSweep processes tips:stale_sweep — TTL-janitor for pending
// fiat tips whose payment can no longer charge (abandoned checkout).
func HandleTipsStaleSweep(ctx context.Context, t *asynq.Task) error {
	if tipSettlement == nil {
		return nil
	}
	return tipSettlement.SweepStalePending(ctx)
}
