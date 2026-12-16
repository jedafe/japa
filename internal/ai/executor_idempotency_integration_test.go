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
		return &ToolResult{Status: ToolCallStatusSuccess, Content: `{  "created":true,   "z":1,"a":2 }`}, nil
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
	// response_content is text — replay must be byte-identical to the
	// original, whitespace and key order included.
	want := `{  "created":true,   "z":1,"a":2 }`
	if res.Content != want {
		t.Fatalf("replay must be byte-identical: got %q want %q", res.Content, want)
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

// TestExecutorIdempotencyWriteFreeErrorReleasesKey pins the §103 step-4
// write-free exception: an error result the handler marked write-free
// releases the key exactly like a Go error, so a same-key retry re-executes
// after the underlying cause is corrected — the cached failure must not
// replay a rejection that world-state remediation has obsolete.
func TestExecutorIdempotencyWriteFreeErrorReleasesKey(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()

	var userID pgtype.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM users LIMIT 1`).Scan(&userID); err != nil {
		t.Skipf("no user fixture: %v", err)
	}

	store := NewStore(pool, pool)
	reg := NewToolHandlerRegistry()
	reg.RegisterConfig("spaces.create", ToolConfig{FunctionName: "spaces.create"}, "", pgtype.UUID{})

	fail := true
	calls := 0
	reg.RegisterHandler("spaces.create", func(ctx context.Context, args json.RawMessage, uid pgtype.UUID) (*ToolResult, error) {
		calls++
		if fail {
			return errorToolResultWriteFree("quota_exceeded", "maximum number of creatable spaces reached"), nil
		}
		return &ToolResult{Status: ToolCallStatusSuccess, Content: `{"created":true}`}, nil
	})

	exec := NewExecutor(reg,
		WithPermissionChecker(&stubPerms{granted: map[string]bool{}}),
		WithPrivacyChecker(&stubPrivacy{}),
		WithStore(store),
	)

	opID := "exec-itest-writefree"
	args := json.RawMessage(`{"name":"x","client_operation_id":"` + opID + `"}`)
	params := ExecuteParams{Call: ToolCall{Name: "spaces.create", Arguments: args}, UserID: userID}

	cleanup := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM agent_operation_idempotency WHERE user_id=$1`, userID)
	}
	cleanup()
	t.Cleanup(cleanup)

	// 1. first attempt returns the business error but releases the key.
	res, err := exec.Execute(ctx, params)
	if err != nil {
		t.Fatalf("business error must not surface as a Go error: %v", err)
	}
	if res.Status != ToolCallStatusError {
		t.Fatalf("status = %q, want error", res.Status)
	}
	if calls != 1 {
		t.Fatalf("handler calls %d", calls)
	}
	var count int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM agent_operation_idempotency WHERE user_id=$1 AND client_operation_id=$2`,
		userID, opID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("write-free error must abandon the row — count=%d err=%v", count, err)
	}

	// 2. after remediation the same key re-executes instead of replaying.
	fail = false
	res, err = exec.Execute(ctx, params)
	if err != nil || res.Status != ToolCallStatusSuccess {
		t.Fatalf("post-remediation retry: res=%+v err=%v", res, err)
	}
	if calls != 2 {
		t.Fatalf("same-key retry must re-dispatch — calls %d", calls)
	}

	// 3. the now-successful operation caches normally — a further retry
	// replays without re-dispatching.
	if _, err := exec.Execute(ctx, params); err != nil {
		t.Fatalf("success replay err: %v", err)
	}
	if calls != 2 {
		t.Fatalf("completed success must replay — calls %d", calls)
	}
}

// TestExecutorIdempotencyCacheableErrorStillReplays pins the unchanged half
// of the contract: an error result NOT marked write-free stays cached, so
// failures whose write state is unknown cannot be re-executed into a
// duplicate.
func TestExecutorIdempotencyCacheableErrorStillReplays(t *testing.T) {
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
		return errorToolResult("some_business_failure", "deterministic rejection"), nil
	})

	exec := NewExecutor(reg,
		WithPermissionChecker(&stubPerms{granted: map[string]bool{}}),
		WithPrivacyChecker(&stubPrivacy{}),
		WithStore(store),
	)

	opID := "exec-itest-cacheable"
	args := json.RawMessage(`{"title":"x","client_operation_id":"` + opID + `"}`)
	params := ExecuteParams{Call: ToolCall{Name: "content.create", Arguments: args}, UserID: userID}

	cleanup := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM agent_operation_idempotency WHERE user_id=$1`, userID)
	}
	cleanup()
	t.Cleanup(cleanup)

	if _, err := exec.Execute(ctx, params); err != nil {
		t.Fatalf("first execute: %v", err)
	}
	if calls != 1 {
		t.Fatalf("handler calls %d", calls)
	}

	res, err := exec.Execute(ctx, params)
	if err != nil {
		t.Fatalf("replay execute: %v", err)
	}
	if calls != 1 {
		t.Fatalf("cached business error must replay without re-dispatch — calls %d", calls)
	}
	if res.Metadata["idempotent_replay"] != true {
		t.Fatalf("replay flag missing: %v", res.Metadata)
	}
}

// TestExecutorIdempotencySuccessIgnoresReleaseFlag pins the safety invariant:
// the release flag is honored only on error-status results. A success result
// must always cache even if a handler mis-sets the flag — releasing a key
// whose write committed would defeat the duplication protection itself.
func TestExecutorIdempotencySuccessIgnoresReleaseFlag(t *testing.T) {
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
		return &ToolResult{Status: ToolCallStatusSuccess, Content: `{"created":true}`, ReleaseOperationKey: true}, nil
	})

	exec := NewExecutor(reg,
		WithPermissionChecker(&stubPerms{granted: map[string]bool{}}),
		WithPrivacyChecker(&stubPrivacy{}),
		WithStore(store),
	)

	opID := "exec-itest-successflag"
	args := json.RawMessage(`{"title":"x","client_operation_id":"` + opID + `"}`)
	params := ExecuteParams{Call: ToolCall{Name: "content.create", Arguments: args}, UserID: userID}

	cleanup := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM agent_operation_idempotency WHERE user_id=$1`, userID)
	}
	cleanup()
	t.Cleanup(cleanup)

	if _, err := exec.Execute(ctx, params); err != nil {
		t.Fatalf("first execute: %v", err)
	}
	if _, err := exec.Execute(ctx, params); err != nil {
		t.Fatalf("retry execute: %v", err)
	}
	if calls != 1 {
		t.Fatalf("success must cache despite the mis-set flag — calls %d", calls)
	}
}
