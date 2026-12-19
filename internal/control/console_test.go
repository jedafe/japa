package control

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/auth"
)

// Ref: .jeos/specs/2026-12-19-control-agent-console.md — the single-line
// invariant is load-bearing because the Terminu insert path accepts no
// control bytes; these tests pin the rendering contract the row-level
// CHECK constraint backs.

func TestWorkflowRegistryComplete(t *testing.T) {
	want := []string{
		"publish", "publish-content", "publish-docs", "publish-wiki",
		"publish-academy", "publish-comparison", "publish-tool-record",
		"publish-release", "publish-campaign", "audit-content",
		"regenerate-from-intel", "intel-extract", "provision-persona",
		"provision-space", "resume-publish",
	}
	if len(consoleWorkflows) != len(want) {
		t.Fatalf("registry size: got %d want %d", len(consoleWorkflows), len(want))
	}
	for _, key := range want {
		if workflowByKey(key) == nil {
			t.Errorf("missing workflow %q", key)
		}
	}
	if workflowByKey("nonexistent") != nil {
		t.Error("unknown key must resolve nil")
	}
	// Every template must be single-line and carry the opid placeholder —
	// the idempotency contract depends on the key reaching the agent.
	for _, wf := range consoleWorkflows {
		if strings.ContainsAny(wf.Template, "\r\n") {
			t.Errorf("%s: template must be single-line", wf.Key)
		}
		if !strings.Contains(wf.Template, "{opid}") {
			t.Errorf("%s: template missing {opid} placeholder", wf.Key)
		}
		if !strings.Contains(wf.Template, "{goal}") {
			t.Errorf("%s: template missing {goal} placeholder", wf.Key)
		}
	}
}

func TestRenderKickoffSubstitutes(t *testing.T) {
	wf := workflowByKey("publish-content")
	out := renderKickoff(wf, "Canada PGWP changes", map[string]string{"content_type": "guide"}, "opid-123")

	if !strings.Contains(out, "Canada PGWP changes") {
		t.Errorf("goal not substituted: %q", out)
	}
	if !strings.Contains(out, "opid-123") {
		t.Errorf("opid not substituted: %q", out)
	}
	if !strings.Contains(out, "(type: guide)") {
		t.Errorf("param fragment not substituted: %q", out)
	}
	if strings.Contains(out, "{content_type_line}") {
		t.Errorf("placeholder survived: %q", out)
	}
}

func TestRenderKickoffFlattensControlBytes(t *testing.T) {
	wf := workflowByKey("publish")
	out := renderKickoff(wf, "line one\nline two\r\nline three", nil, "opid-9")

	if strings.ContainsAny(out, "\r\n") {
		t.Fatalf("multi-line kickoff must be impossible: %q", out)
	}
	if !strings.Contains(out, "line one line two line three") {
		t.Errorf("flattening must collapse whitespace runs: %q", out)
	}
}

func TestRenderKickoffEmptyParamDropsFragment(t *testing.T) {
	wf := workflowByKey("publish-content")
	out := renderKickoff(wf, "topic", map[string]string{}, "opid-1")

	if strings.Contains(out, "(type:") {
		t.Errorf("empty param must drop its fragment: %q", out)
	}
}

func TestRenderKickoffWithinBudgetForTypicalGoal(t *testing.T) {
	wf := workflowByKey("publish")
	goal := strings.Repeat("reasonable length goal text ", 20)
	out := renderKickoff(wf, goal, nil, "00000000-0000-0000-0000-000000000000")
	if len(out) > kickoffBudget {
		t.Errorf("typical kickoff must fit the insertion budget: %d > %d", len(out), kickoffBudget)
	}
}

func TestSingleLineCollapsesWhitespace(t *testing.T) {
	cases := map[string]string{
		"a\nb":       "a b",
		"a\r\nb":     "a b",
		"a\rb":       "a b",
		"a  b":       "a b",
		"  a\t\tb  ": "a b",
		"single":     "single",
	}
	for in, want := range cases {
		if got := singleLine(in); got != want {
			t.Errorf("singleLine(%q) = %q, want %q", in, got, want)
		}
	}
}

// ── Handler validation-path tests ───────────────────────────────────────
// These exercise the pre-DB validation and auth gates directly; the state
// machine itself is enforced in the sqlc WHERE clauses (a non-pending row
// simply does not match the update), verified by generation against the
// real schema.

func authedConsoleRequest(t *testing.T, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	h := &Handlers{}
	var rdr *strings.Reader
	if body == "" {
		rdr = strings.NewReader("")
	} else {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rdr)
	u := &auth.AuthenticatedUser{UserID: pgtype.UUID{Bytes: uuid.New(), Valid: true}}
	req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, u))
	rec := httptest.NewRecorder()

	switch {
	case strings.HasPrefix(target, "/control/console-jobs") && method == http.MethodPost:
		h.CreateConsoleJob(rec, req)
	case strings.HasPrefix(target, "/control/console-jobs") && method == http.MethodGet:
		h.ListConsoleJobs(rec, req)
	}
	return rec
}

func TestCreateConsoleJobValidation(t *testing.T) {
	t.Parallel()

	longGoal := strings.Repeat("x", 2001)
	tests := []struct {
		name string
		body string
		want int
	}{
		{"unknown workflow", `{"workflow":"nope","goal":"x"}`, http.StatusUnprocessableEntity},
		{"empty goal", `{"workflow":"publish","goal":"  "}`, http.StatusUnprocessableEntity},
		{"goal too long", `{"workflow":"publish","goal":"` + longGoal + `"}`, http.StatusUnprocessableEntity},
		{"malformed json", `{"workflow":`, http.StatusUnprocessableEntity},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rec := authedConsoleRequest(t, http.MethodPost, "/control/console-jobs", tt.body)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d — %s", rec.Code, tt.want, rec.Body.String())
			}
		})
	}
}

func TestCreateConsoleJobRequiresAuth(t *testing.T) {
	t.Parallel()
	h := &Handlers{}
	req := httptest.NewRequest(http.MethodPost, "/control/console-jobs", strings.NewReader(`{"workflow":"publish","goal":"x"}`))
	rec := httptest.NewRecorder()
	h.CreateConsoleJob(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestListConsoleJobsStatusValidation(t *testing.T) {
	t.Parallel()
	h := &Handlers{}
	req := httptest.NewRequest(http.MethodGet, "/control/console-jobs?status=bogus", nil)
	rec := httptest.NewRecorder()
	h.ListConsoleJobs(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 — %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateConsoleJobValidation(t *testing.T) {
	t.Parallel()
	h := &Handlers{}

	call := func(target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPatch, target, strings.NewReader(body))
		rctx := chi.NewRouteContext()
		parts := strings.Split(strings.TrimPrefix(target, "/control/console-jobs/"), "?")
		rctx.URLParams.Add("id", parts[0])
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		rec := httptest.NewRecorder()
		h.UpdateConsoleJob(rec, req)
		return rec
	}

	validID := uuid.NewString()

	if rec := call("/control/console-jobs/not-a-uuid", `{"status":"dispatched"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid uuid: status = %d, want 400 — %s", rec.Code, rec.Body.String())
	}
	if rec := call("/control/console-jobs/"+validID, `{}`); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("empty patch: status = %d, want 422 — %s", rec.Code, rec.Body.String())
	}
	if rec := call("/control/console-jobs/"+validID, `{"status":"bogus"}`); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("bogus status: status = %d, want 422 — %s", rec.Code, rec.Body.String())
	}
	if rec := call("/control/console-jobs/"+validID, `{"kickoff":"  \n  "}`); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("whitespace kickoff: status = %d, want 422 — %s", rec.Code, rec.Body.String())
	}
	longKickoff := strings.Repeat("k", 4001)
	if rec := call("/control/console-jobs/"+validID, `{"kickoff":"`+longKickoff+`"}`); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("overlong kickoff: status = %d, want 422 — %s", rec.Code, rec.Body.String())
	}
	if rec := call("/control/console-jobs/"+validID, `{"kickoff":"run it","status":"dispatched"}`); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("kickoff+status together: status = %d, want 422 — %s", rec.Code, rec.Body.String())
	}
}
