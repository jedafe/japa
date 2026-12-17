package stores

import (
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
)

// testFieldDeadline is the extraction field key shared by the review-lifecycle fixtures.
const testFieldDeadline = "deadline"

func TestApproveIntelRecordForPromotionCommitsAuditAndEdge(t *testing.T) {
	t.Parallel()

	database, store := extExtractDB(t)
	ctx := t.Context()

	recordID, actorID := extExtractFixture(t, database, "review_required", json.RawMessage(`{"amount":{"value":"10000","confidence":0.9,"evidence":"document states so"}}`))

	moved, err := store.ApproveIntelRecordForPromotion(ctx, recordID, actorID, json.RawMessage(`{"amount":{"value":"edited elsewhere","confidence":0.9,"evidence":"document states so"}}`), "stale extraction approval")
	if err != nil {
		t.Fatalf("stale ApproveIntelRecordForPromotion: %v", err)
	}

	if moved {
		t.Fatal("stale extraction approval moved = true, want false")
	}

	moved, err = store.ApproveIntelRecordForPromotion(ctx, recordID, actorID, json.RawMessage(`{"amount":{"value":"10000","confidence":0.9,"evidence":"document states so"}}`), "approve durable edge test")
	if err != nil {
		t.Fatalf("ApproveIntelRecordForPromotion: %v", err)
	}

	if !moved {
		t.Fatal("ApproveIntelRecordForPromotion moved = false, want true")
	}

	var status string
	if err := database.Writer.QueryRow(ctx, `SELECT status FROM intel_records WHERE id = $1`, recordID).Scan(&status); err != nil {
		t.Fatalf("load approved record: %v", err)
	}

	if status != "approved" {
		t.Errorf("status = %q, want approved", status)
	}

	assertApproveAuditRows(t, database, recordID, actorID, 1)

	if n := countOutboxEdges(t, database, recordID, "intel:promote"); n != 1 {
		t.Fatalf("promote outbox edges = %d, want 1", n)
	}

	assertPromoteEdgePayload(t, database, recordID, actorID.String(), 1)

	moved, err = store.ApproveIntelRecordForPromotion(ctx, recordID, actorID, json.RawMessage(`{"amount":{"value":"10000","confidence":0.9,"evidence":"document states so"}}`), "duplicate approval")
	if err != nil {
		t.Fatalf("duplicate ApproveIntelRecordForPromotion: %v", err)
	}

	if moved {
		t.Fatal("duplicate ApproveIntelRecordForPromotion moved = true, want false")
	}

	assertApproveAuditRows(t, database, recordID, actorID, 1)

	// A reviewer edit after approval materially changes the approved payload.
	// The same transaction must increment the generation and replace the
	// durable promote edge; otherwise the older generationed delivery would be
	// skipped as stale and the approved row would strand.
	_, err = store.ApplyIntelReviewEdit(ctx, recordID, actorID, map[string]json.RawMessage{
		testFieldDeadline: json.RawMessage(`"2027-01-15"`),
	}, "post-approval correction")
	if err != nil {
		t.Fatalf("ApplyIntelReviewEdit approved record: %v", err)
	}

	var generation int64
	if err := database.Writer.QueryRow(ctx, `SELECT pipeline_generation FROM intel_records WHERE id = $1`, recordID).Scan(&generation); err != nil {
		t.Fatalf("load generation after review edit: %v", err)
	}

	if generation != 2 {
		t.Fatalf("pipeline generation after review edit = %d, want 2", generation)
	}

	assertPromoteEdgePayload(t, database, recordID, actorID.String(), 2)
}

func TestApplyIntelReviewEditReopensUnprojectedAutoPublishedRecord(t *testing.T) {
	t.Parallel()

	database, store := extExtractDB(t)
	ctx := t.Context()

	recordID, actorID := extExtractFixture(t, database, "auto_published", json.RawMessage(`{"amount":{"value":"10000","confidence":0.9,"evidence":"document states so"}}`))

	_, err := store.ApplyIntelReviewEdit(ctx, recordID, actorID, map[string]json.RawMessage{
		testFieldDeadline: json.RawMessage(`"2027-01-15"`),
	}, "correct machine-approved extraction")
	if err != nil {
		t.Fatalf("ApplyIntelReviewEdit auto_published record: %v", err)
	}

	var (
		status     string
		generation int64
	)
	if err := database.Writer.QueryRow(ctx, `SELECT status, pipeline_generation FROM intel_records WHERE id = $1`, recordID).Scan(&status, &generation); err != nil {
		t.Fatalf("load auto_published edit result: %v", err)
	}

	if status != intelStoreTestStatusExtracted {
		t.Errorf("status = %q, want extracted after material edit", status)
	}

	if generation != 2 {
		t.Errorf("pipeline generation = %d, want 2", generation)
	}

	var payload []byte
	if err := database.Writer.QueryRow(ctx, `
		SELECT payload FROM intel_pipeline_outbox
		WHERE task_type = 'intel:dedup' AND payload->>'record_id' = $1`, recordID.String()).Scan(&payload); err != nil {
		t.Fatalf("load replacement dedup edge: %v", err)
	}

	var decoded struct {
		Generation int64 `json:"generation"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("decode replacement dedup edge: %v", err)
	}

	if decoded.Generation != 2 {
		t.Errorf("dedup edge generation = %d, want 2", decoded.Generation)
	}
}

func TestPublishIntelRecordTerminalGuard(t *testing.T) {
	t.Parallel()

	database, store := extExtractDB(t)
	ctx := t.Context()

	publishableID, _ := extExtractFixture(t, database, "review_required", nil)

	moved, err := store.PublishIntelRecord(ctx, publishableID)
	if err != nil {
		t.Fatalf("PublishIntelRecord review_required: %v", err)
	}

	if !moved {
		t.Fatal("PublishIntelRecord review_required moved = false, want true")
	}

	moved, err = store.PublishIntelRecord(ctx, publishableID)
	if err != nil {
		t.Fatalf("PublishIntelRecord idempotent published row: %v", err)
	}

	if !moved {
		t.Fatal("PublishIntelRecord idempotent published row moved = false, want true")
	}

	for _, terminal := range []string{"rejected", "off_topic"} {
		recordID, _ := extExtractFixture(t, database, terminal, nil)

		moved, err = store.PublishIntelRecord(ctx, recordID)
		if err != nil {
			t.Fatalf("PublishIntelRecord %s: %v", terminal, err)
		}

		if moved {
			t.Fatalf("PublishIntelRecord %s moved = true, want false", terminal)
		}

		var status string
		if err := database.Writer.QueryRow(ctx, `SELECT status FROM intel_records WHERE id = $1`, recordID).Scan(&status); err != nil {
			t.Fatalf("load %s record: %v", terminal, err)
		}

		if status != terminal {
			t.Errorf("terminal status = %q, want %q", status, terminal)
		}
	}
}

func TestApplyIntelReviewEditPublishedRecordCommitsPromoteEdge(t *testing.T) {
	t.Parallel()

	database, store := extExtractDB(t)
	ctx := t.Context()

	recordID, actorID := extExtractFixture(t, database, "published", json.RawMessage(`{"amount":{"value":"10000","confidence":0.9,"evidence":"document states so"}}`))

	_, err := store.ApplyIntelReviewEdit(ctx, recordID, actorID, map[string]json.RawMessage{
		testFieldDeadline: json.RawMessage(`"2027-01-15"`),
	}, "correct published scholarship")
	if err != nil {
		t.Fatalf("ApplyIntelReviewEdit published record: %v", err)
	}

	if n := countOutboxEdges(t, database, recordID, "intel:promote"); n != 1 {
		t.Fatalf("published-edit promote edges = %d, want 1", n)
	}

	if generation := outboxPayloadGeneration(t, database, recordID, "intel:promote"); generation != 2 {
		t.Fatalf("published-edit promote generation = %d, want 2", generation)
	}
}

// assertApproveAuditRows verifies the exact number of approve audit entries
// written for a record/actor pair — the atomicity contract that duplicate or
// stale approvals must never multiply.
func assertApproveAuditRows(t *testing.T, database *db.DB, recordID, actorID pgtype.UUID, want int) {
	t.Helper()

	var rows int
	if err := database.Writer.QueryRow(t.Context(), `
		SELECT count(*) FROM intel_review_log
		WHERE intel_record_id = $1 AND actor_user_id = $2 AND action = 'approve'`,
		recordID, actorID).Scan(&rows); err != nil {
		t.Fatalf("count approval audit rows: %v", err)
	}

	if rows != want {
		t.Errorf("approval audit rows = %d, want %d", rows, want)
	}
}

// assertPromoteEdgePayload loads the durable intel:promote outbox edge for a
// record and verifies the payload contract: schema version, reviewer
// provenance, and the pipeline generation the delivery must match.
func assertPromoteEdgePayload(t *testing.T, database *db.DB, recordID pgtype.UUID, wantReviewer string, wantGeneration int64) {
	t.Helper()

	var payload []byte
	if err := database.Writer.QueryRow(t.Context(), `
		SELECT payload FROM intel_pipeline_outbox
		WHERE task_type = 'intel:promote' AND payload->>'record_id' = $1`, recordID.String()).Scan(&payload); err != nil {
		t.Fatalf("load promote outbox payload: %v", err)
	}

	var decoded struct {
		Version        string `json:"version"`
		ReviewerUserID string `json:"reviewer_user_id"`
		Generation     int64  `json:"generation"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("decode promote outbox payload: %v", err)
	}

	if decoded.Version != "v1" {
		t.Errorf("payload version = %q, want v1", decoded.Version)
	}

	if decoded.ReviewerUserID != wantReviewer {
		t.Errorf("reviewer_user_id = %q, want %q", decoded.ReviewerUserID, wantReviewer)
	}

	if decoded.Generation != wantGeneration {
		t.Errorf("generation = %d, want %d", decoded.Generation, wantGeneration)
	}
}
