// Package worker — oga9sync.go registers the ADR-141 federation tasks:
// the scheduled directory pull (with reconcile sweep) and the push-ping
// processor. The ping carries no data — processing it means running a pull
// refresh, which the pull task already implements, so the ping handler
// delegates after recording the receipt as processed.
//
// Ref: japaconnect-engineering/adr/ADR-141-oga9-community-locator-integration.md
package worker

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/hibiken/asynq"
)

// OGA9Syncer is the subset of the sync service the worker needs — primitive
// signature only, so worker never imports communitylocator (the feature
// package already depends on worker for enqueueing; the adapter that drops
// the result struct lives at the wiring site in server setup).
type OGA9Syncer interface {
	PullSync(ctx context.Context) error
}

var oga9Syncer OGA9Syncer

// SetOGA9Syncer wires the sync service into the worker process.
func SetOGA9Syncer(s OGA9Syncer) { oga9Syncer = s }

// HandleOGA9LocatorPull — integrations:oga9_locator_pull: full directory pull
// plus reconcile sweep. Idempotent by design (upsert on oga9_org_id).
func HandleOGA9LocatorPull(ctx context.Context, t *asynq.Task) error {
	if oga9Syncer == nil {
		slog.Warn("oga9 pull: sync service not wired — skipping")
		return nil
	}
	if err := oga9Syncer.PullSync(ctx); err != nil {
		return err // asynq retry
	}
	return nil
}

// HandleOGA9ProcessPing — integrations:oga9_process_ping: a verified push
// means "this org changed". The canonical data path is the directory pull —
// the ping handler triggers exactly that refresh (the pull is cheap, public,
// and idempotent; per-org fetch granularity is a scaling refinement for
// when the directory shape supports id-keyed detail reads).
func HandleOGA9ProcessPing(ctx context.Context, t *asynq.Task) error {
	var payload struct {
		OrgID   string `json:"org_id"`
		Trigger string `json:"trigger"`
	}
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		return err
	}
	slog.Info("oga9 ping: refreshing via pull", "org", payload.OrgID, "trigger", payload.Trigger)
	return HandleOGA9LocatorPull(ctx, t)
}
