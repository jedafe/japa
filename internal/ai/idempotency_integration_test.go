package ai

import (
	"encoding/json"
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// integrationPool connects to the opt-in test database; skipped otherwise.
func integrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping DB integration test")
	}

	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Skipf("cannot connect to test DB: %v", err)
	}
	t.Cleanup(pool.Close)

	return pool
}

func TestIdempotencyLifecycleIntegration(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()

	// Fixture user — the FK requires a real users row.
	var userID pgtype.UUID
	suffix := time.Now().UnixNano()
	err := pool.QueryRow(ctx,
		`INSERT INTO users (username, email) VALUES ($1, $2) RETURNING id`,
		"idemtest_"+string(rune('a'+suffix%26)), "idem_"+string(rune('a'+suffix%26))+string(rune('0'+suffix%10))+"@test.dev").
		Scan(&userID)
	if err != nil {
		// fall back to any existing user — the test only needs a valid FK
		if err2 := pool.QueryRow(ctx, `SELECT id FROM users LIMIT 1`).Scan(&userID); err2 != nil {
			t.Skipf("no usable user fixture: %v / %v", err, err2)
		}
	}

	store := NewStore(pool, pool)
	opID := "itest-op-1"
	tool := "content.create"
	hash := "hash-a"

	cleanup := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM agent_operation_idempotency WHERE user_id=$1`, userID)
	}
	cleanup()
	t.Cleanup(cleanup)

	// 1. first start wins ownership
	_, owned, err := store.TryStartOperation(ctx, userID, tool, opID, hash)
	if err != nil || !owned {
		t.Fatalf("first start: owned=%v err=%v", owned, err)
	}

	// 2. same key while in_progress → conflict report
	rec, owned, err := store.TryStartOperation(ctx, userID, tool, opID, hash)
	if err != nil {
		t.Fatalf("second start err: %v", err)
	}
	if owned || rec == nil || rec.Status != "in_progress" {
		t.Fatalf("expected in_progress conflict, got owned=%v rec=%+v", owned, rec)
	}

	// 3. completion stores the response
	if err := store.CompleteOperation(ctx, userID, tool, opID, "success", []byte(`{"id":"abc"}`), []byte(`{"hitl_review_id":"x"}`)); err != nil {
		t.Fatalf("complete: %v", err)
	}

	// 4. same key + same hash → completed replay data available
	rec, owned, err = store.TryStartOperation(ctx, userID, tool, opID, hash)
	if err != nil || owned {
		t.Fatalf("replay start: owned=%v err=%v", owned, err)
	}
	if rec.Status != "success" {
		t.Fatalf("replay rec: %+v", rec)
	}
	// jsonb normalizes whitespace — compare semantically, not bytewise.
	var decoded map[string]any
	if err := json.Unmarshal(rec.ResponseContent, &decoded); err != nil || decoded["id"] != "abc" {
		t.Fatalf("replay content: %s err=%v", rec.ResponseContent, err)
	}

	// 5. hash mismatch is detectable by the caller
	rec, owned, err = store.TryStartOperation(ctx, userID, tool, opID, "hash-b")
	if err != nil || owned {
		t.Fatalf("mismatch start: owned=%v err=%v", owned, err)
	}
	if rec.RequestHash != "hash-a" {
		t.Fatalf("stored hash %q — mismatch detection impossible", rec.RequestHash)
	}

	// 6. abandon releases an in_progress key for retry
	cleanup()
	_, owned, _ = store.TryStartOperation(ctx, userID, tool, opID, hash)
	if !owned {
		t.Fatal("setup: expected ownership")
	}
	if err := store.AbandonOperation(ctx, userID, tool, opID); err != nil {
		t.Fatalf("abandon: %v", err)
	}
	_, owned, err = store.TryStartOperation(ctx, userID, tool, opID, hash)
	if err != nil || !owned {
		t.Fatalf("post-abandon retry must re-own: owned=%v err=%v", owned, err)
	}

	// 7. stale reclamation: age the in_progress row beyond the threshold and
	// verify the next start reclaims + re-owns atomically.
	if _, err := pool.Exec(ctx, `
		UPDATE agent_operation_idempotency SET created_at = now() - interval '20 minutes'
		WHERE user_id=$1 AND tool_name=$2 AND client_operation_id=$3`, userID, tool, opID); err != nil {
		t.Fatalf("aging row: %v", err)
	}
	_, owned, err = store.TryStartOperation(ctx, userID, tool, opID, hash)
	if err != nil || !owned {
		t.Fatalf("stale row must be reclaimed: owned=%v err=%v", owned, err)
	}

	// 8. terminal rows are never reclaimed by the stale logic
	if err := store.CompleteOperation(ctx, userID, tool, opID, "success", []byte(`{}`), nil); err != nil {
		t.Fatalf("complete2: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE agent_operation_idempotency SET created_at = now() - interval '20 minutes'
		WHERE user_id=$1 AND tool_name=$2 AND client_operation_id=$3`, userID, tool, opID); err != nil {
		t.Fatalf("aging terminal row: %v", err)
	}
	rec, owned, err = store.TryStartOperation(ctx, userID, tool, opID, hash)
	if err != nil {
		t.Fatalf("terminal start err: %v", err)
	}
	if owned {
		t.Fatal("terminal rows must never be reclaimed — replay must win")
	}
	if rec.Status != "success" {
		t.Fatalf("expected terminal replay, got %+v", rec)
	}
}
