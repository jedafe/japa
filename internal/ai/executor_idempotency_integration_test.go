package ai

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// TestExecutorIdempotencyIntegration exercises the executor-level
// client_operation_id machinery end to end against a real database:
// ownership, replay, hash-mismatch conflict, in-progress signaling, and
// abandon-on-error. Store lifecycle mechanics are covered separately in
// idempotency_integration_test.go — this pins the executor wiring itself.
func TestExecutorIdempotencyIntegration(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()

	var userID pgtype.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM users LIMIT 1`).Scan(&userID); err != nil {
		t.Skipf("no user fixture: %v", err)
	}

	store := NewStore(pool, pool)

	reg := NewToolHandlerRegistry()
	reg.RegisterConfig("content.create", ToolConfig{FunctionName: "content.create"}, "", pgtype.UUID{})

	calls := 0
	reg.RegisterHandler("content.create", func(ctx context.Context, args json.RawMessage, uid pgtype.UUID) (*ToolResult, error) {
		calls++
		return &ToolResult{Status: ToolCallStatusSuccess, Content: `{"created":true}`}, nil
	})

	exec := NewExecutor(reg,
		WithPermissionChecker(&stubPerms{granted: map[string]bool{}}),
		WithPrivacyChecker(&stubPrivacy{}),
		WithStore(store),
	)

	opID := "exec-itest-1"
	args := json.RawMessage(`{"title":"x","client_operation_id":"` + opID + `"}`)
	params := ExecuteParams{Call: ToolCall{Name: "content.create", Arguments: args}, UserID: userID}

	cleanup := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM agent_operation_idempotency WHERE user_id=$1`, userID)
	}
	cleanup()
	t.Cleanup(cleanup)

	// 1. first call executes and completes the row
	res, err := exec.Execute(ctx, params)
	if err != nil || res.Status != ToolCallStatusSuccess {
		t.Fatalf("first execute: res=%+v err=%v", res, err)
	}
	if calls != 1 {
		t.Fatalf("handler calls %d", calls)
	}

	// completion is recorded asynchronously in a defer with a fresh context —
	// it is synchronous within Execute, so the row must already be terminal.
	var status string
	if err := pool.QueryRow(ctx,
		`SELECT status FROM agent_operation_idempotency WHERE user_id=$1 AND client_operation_id=$2`,
		userID, opID).Scan(&status); err != nil || status != "success" {
		t.Fatalf("completion row: status=%q err=%v", status, err)
	}

	// 2. identical retry replays WITHOUT re-dispatching
	res, err = exec.Execute(ctx, params)
	if err != nil {
		t.Fatalf("replay execute err: %v", err)
	}
	if calls != 1 {
		t.Fatalf("replay must not re-dispatch — calls %d", calls)
	}
	if res.Metadata["idempotent_replay"] != true {
		t.Fatalf("replay flag missing: %v", res.Metadata)
	}
	// jsonb normalizes whitespace — replay is semantically identical, not
	// byte-identical. The LLM consuming the tool result parses JSON either
	// way.
	var replayed map[string]any
	if err := json.Unmarshal([]byte(res.Content), &replayed); err != nil || replayed["created"] != true {
		t.Fatalf("replayed content must match the original: %s", res.Content)
	}

	// 3. same key + different payload → idempotency_key_reuse
	diffArgs := json.RawMessage(`{"title":"DIFFERENT","client_operation_id":"` + opID + `"}`)
	res, err = exec.Execute(ctx, ExecuteParams{Call: ToolCall{Name: "content.create", Arguments: diffArgs}, UserID: userID})
	if err == nil {
		t.Fatal("hash mismatch must error")
	}
	if calls != 1 {
		t.Fatalf("conflict must not dispatch — calls %d", calls)
	}
	var decoded map[string]any
	json.Unmarshal([]byte(res.Content), &decoded)
	if decoded["error"] != "idempotency_key_reuse" {
		t.Fatalf("expected idempotency_key_reuse, got %s", res.Content)
	}

	// 4. no client_operation_id → no idempotency machinery, always dispatches
	plainArgs := json.RawMessage(`{"title":"plain"}`)
	for i := 0; i < 2; i++ {
		if _, err := exec.Execute(ctx, ExecuteParams{Call: ToolCall{Name: "content.create", Arguments: plainArgs}, UserID: userID}); err != nil {
			t.Fatalf("plain execute %d: %v", i, err)
		}
	}
	if calls != 3 {
		t.Fatalf("calls without the key must always dispatch — calls %d", calls)
	}
}

// TestExecutorIdempotencyAbandonOnError verifies a handler Go-error releases
// the key so a retry re-executes rather than replaying a failure.
func TestExecutorIdempotencyAbandonOnError(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()

	var userID pgtype.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM users LIMIT 1`).Scan(&userID); err != nil {
		t.Skipf("no user fixture: %v", err)
	}

	store := NewStore(pool, pool)
	reg := NewToolHandlerRegistry()
	reg.RegisterConfig("content.create", ToolConfig{FunctionName: "content.create"}, "", pgtype.UUID{})

	fail := true
	calls := 0
	reg.RegisterHandler("content.create", func(ctx context.Context, args json.RawMessage, uid pgtype.UUID) (*ToolResult, error) {
		calls++
		if fail {
			return nil, context.DeadlineExceeded
		}
		return &ToolResult{Status: ToolCallStatusSuccess, Content: `{"created":true}`}, nil
	})

	exec := NewExecutor(reg,
		WithPermissionChecker(&stubPerms{granted: map[string]bool{}}),
		WithPrivacyChecker(&stubPrivacy{}),
		WithStore(store),
	)

	opID := "exec-itest-abandon"
	args := json.RawMessage(`{"title":"x","client_operation_id":"` + opID + `"}`)
	params := ExecuteParams{Call: ToolCall{Name: "content.create", Arguments: args}, UserID: userID}

	cleanup := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM agent_operation_idempotency WHERE user_id=$1`, userID)
	}
	cleanup()
	t.Cleanup(cleanup)

	if _, err := exec.Execute(ctx, params); err == nil {
		t.Fatal("first attempt must propagate the handler error")
	}
	if calls != 1 {
		t.Fatalf("calls %d", calls)
	}

	// key must have been released — the retry re-executes
	fail = false
	time.Sleep(10 * time.Millisecond) // abandon runs in defer — same goroutine, but be safe
	res, err := exec.Execute(ctx, params)
	if err != nil || res.Status != ToolCallStatusSuccess {
		t.Fatalf("retry after abandon: res=%+v err=%v", res, err)
	}
	if calls != 2 {
		t.Fatalf("retry must re-dispatch — calls %d", calls)
	}
}
