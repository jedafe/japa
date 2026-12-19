package control

import (
	"strings"
	"testing"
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
