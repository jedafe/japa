// Package ai — tools_capabilities_test.go tests the agent.capabilities
// self-introspection handler (§103, 2026-12-14 amendment).
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

type capabilitiesResult struct {
	UserID        string          `json:"user_id"`
	AgentSkipHITL bool            `json:"agent_skip_hitl"`
	Permissions   map[string]bool `json:"permissions"`
	DefaultKeySet bool            `json:"default_key_set"`
	HITLSensitive map[string]bool `json:"hitl_sensitive_paths"`
}

func decodeCapabilitiesResult(t *testing.T, res *ToolResult) capabilitiesResult {
	t.Helper()

	var out capabilitiesResult
	if err := json.Unmarshal([]byte(res.Content), &out); err != nil {
		t.Fatalf("success result must be JSON, got %q", res.Content)
	}

	return out
}

func TestAgentCapabilitiesHandler_DefaultsAndSkipHITL(t *testing.T) {
	t.Parallel()

	userID := mustScanUUID(t, "00000000-0000-0000-0000-0000000000cc")
	perms := &stubPerms{granted: map[string]bool{
		"agent.skip_hitl": true,
		"campaign.run":    true,
	}}
	handler := AgentCapabilitiesHandler(&ToolDeps{Permission: perms})

	res, err := handler(context.Background(), json.RawMessage(`{}`), userID)
	if err != nil {
		t.Fatalf("handler returned go error: %v", err)
	}
	if res.Status != ToolCallStatusSuccess {
		t.Fatalf("expected success, got %s: %s", res.Status, res.Content)
	}

	out := decodeCapabilitiesResult(t, res)
	if out.UserID != userID.String() {
		t.Fatalf("user_id = %q, want %q", out.UserID, userID.String())
	}
	if !out.AgentSkipHITL || !out.HITLSensitive["studio_campaign_generation"] {
		t.Fatalf("skip_hitl must be reflected in top-level and sensitive-path flags: %+v", out)
	}
	if !out.DefaultKeySet {
		t.Fatal("omitted permission_keys must use the default key set")
	}
	if !out.Permissions["campaign.run"] {
		t.Fatal("granted campaign.run must resolve true")
	}
	if out.Permissions["docs.admin"] {
		t.Fatal("ungranted docs.admin must resolve false")
	}
}

func TestAgentCapabilitiesHandler_CustomKeys(t *testing.T) {
	t.Parallel()

	perms := &stubPerms{granted: map[string]bool{"docs.admin": true}}
	handler := AgentCapabilitiesHandler(&ToolDeps{Permission: perms})

	res, err := handler(context.Background(), runToolArgs(t, map[string]any{
		"permission_keys": []string{"docs.admin", "docs.admin", "wiki.edit"},
	}), mustScanUUID(t, "00000000-0000-0000-0000-0000000000cd"))
	if err != nil {
		t.Fatalf("handler returned go error: %v", err)
	}

	out := decodeCapabilitiesResult(t, res)
	if out.DefaultKeySet {
		t.Fatal("explicit permission_keys must not be marked as the default set")
	}
	if len(out.Permissions) != 2 || !out.Permissions["docs.admin"] || out.Permissions["wiki.edit"] {
		t.Fatalf("unexpected permission map: %+v", out.Permissions)
	}
	if out.AgentSkipHITL {
		t.Fatal("skip_hitl must be false when ungranted")
	}
}

func TestAgentCapabilitiesHandler_KeyValidation(t *testing.T) {
	t.Parallel()

	handler := AgentCapabilitiesHandler(&ToolDeps{Permission: &stubPerms{}})

	tooMany := make([]string, agentCapabilitiesMaxKeys+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("perm.%d", i)
	}

	res, _ := handler(context.Background(), runToolArgs(t, map[string]any{"permission_keys": tooMany}), mustScanUUID(t, "00000000-0000-0000-0000-0000000000ce"))
	if got := toolErrorCode(t, res); got != "too_many_permission_keys" {
		t.Fatalf("code = %q, want too_many_permission_keys", got)
	}

	res, _ = handler(context.Background(), runToolArgs(t, map[string]any{"permission_keys": []string{""}}), mustScanUUID(t, "00000000-0000-0000-0000-0000000000cf"))
	if got := toolErrorCode(t, res); got != "invalid_permission_key" {
		t.Fatalf("code = %q, want invalid_permission_key", got)
	}
}

func TestAgentCapabilitiesHandler_FailsClosedWithoutResolver(t *testing.T) {
	t.Parallel()

	handler := AgentCapabilitiesHandler(&ToolDeps{})
	res, _ := handler(context.Background(), json.RawMessage(`{}`), mustScanUUID(t, "00000000-0000-0000-0000-0000000000d0"))
	if got := toolErrorCode(t, res); got != "capabilities_unavailable" {
		t.Fatalf("code = %q, want capabilities_unavailable", got)
	}
}
