package mcp

// Tests for the §119 v1.6 server-versioned prompt templates: capability
// declaration, anchor-tool gating across credential types, argument
// rendering/validation, and the unknown-or-inaccessible collapse.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/ai"
)

// registerAnchorTools puts the two prompt anchor tools into the test
// registry with no extra RBAC requirement, so catalog presence is driven
// purely by the credential gate under test.
func registerAnchorTools(deps *testDeps) {
	for _, name := range []string{"content.create", "wiki.generate_draft"} {
		deps.registry.RegisterConfig(name, ai.ToolConfig{
			FunctionName: name,
			Parameters:   map[string]any{"type": "object"},
		}, "", pgtype.UUID{})
		deps.registry.RegisterHandler(name, func(_ context.Context, _ json.RawMessage, _ pgtype.UUID) (*ai.ToolResult, error) {
			return &ai.ToolResult{Status: ai.ToolCallStatusSuccess, Content: `{}`}, nil
		})
	}
}

func promptNames(t *testing.T, out map[string]any) []string {
	t.Helper()

	result, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result in response: %v", out)
	}

	prompts, ok := result["prompts"].([]any)
	if !ok {
		t.Fatalf("no prompts array in result: %v", result)
	}

	names := make([]string, 0, len(prompts))
	for _, p := range prompts {
		names = append(names, p.(map[string]any)["name"].(string))
	}

	return names
}

func TestInitialize_DeclaresPromptsCapability(t *testing.T) {
	srv, _ := newTestMCP(t)

	_, out := postJSON(t, srv, withUser(t.Context(), testUserID), `{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": {"protocolVersion": "2024-11-05", "capabilities": {}, "clientInfo": {"name": "t", "version": "0"}}
	}`)

	caps := out["result"].(map[string]any)["capabilities"].(map[string]any)
	prompts, ok := caps["prompts"].(map[string]any)
	if !ok {
		t.Fatalf("prompts capability missing: %v", caps)
	}
	if prompts["listChanged"] != false {
		t.Errorf("listChanged = %v, want false", prompts["listChanged"])
	}
}

func TestPromptsList_JWTCallerSeesBothPrompts(t *testing.T) {
	srv, deps := newTestMCP(t)
	registerAnchorTools(deps)

	_, out := postJSON(t, srv, withUser(t.Context(), testUserID), `{
		"jsonrpc": "2.0", "id": 1, "method": "prompts/list"
	}`)

	names := promptNames(t, out)
	if len(names) != 2 {
		t.Fatalf("prompts = %v, want both seeded prompts", names)
	}
	// Sorted by name for a stable wire shape.
	if names[0] != "publish-content" || names[1] != "wiki-destination-draft" {
		t.Errorf("prompt order = %v, want [publish-content wiki-destination-draft]", names)
	}
}

func TestPromptsList_ReadOnlyKeySeesNoPrompts(t *testing.T) {
	srv, deps := newTestMCP(t)
	registerAnchorTools(deps)

	// A read-only key cannot invoke either anchor write tool, so the
	// workflows are useless to it — the honest list is empty.
	ctx := apiKeyCtx(withUser(t.Context(), testUserID), "agent.use", "api.read.content")

	_, out := postJSON(t, srv, ctx, `{
		"jsonrpc": "2.0", "id": 1, "method": "prompts/list"
	}`)

	if names := promptNames(t, out); len(names) != 0 {
		t.Errorf("read-only key prompts = %v, want empty", names)
	}
}

func TestPromptsList_WriteScopeKeySeesOnlyMatchingAnchor(t *testing.T) {
	srv, deps := newTestMCP(t)
	registerAnchorTools(deps)

	// api.write.content opens content.create but NOT wiki.generate_draft —
	// editorial pipeline writes remain agent.write-only (§119 v1.5).
	ctx := apiKeyCtx(withUser(t.Context(), testUserID), "agent.use", "api.write.content")

	_, out := postJSON(t, srv, ctx, `{
		"jsonrpc": "2.0", "id": 1, "method": "prompts/list"
	}`)

	names := promptNames(t, out)
	if len(names) != 1 || names[0] != "publish-content" {
		t.Errorf("write-content key prompts = %v, want [publish-content] only", names)
	}
}

func TestPromptsList_AgentWriteKeySeesBoth(t *testing.T) {
	srv, deps := newTestMCP(t)
	registerAnchorTools(deps)

	ctx := apiKeyCtx(withUser(t.Context(), testUserID), "agent.use", "agent.write")

	_, out := postJSON(t, srv, ctx, `{
		"jsonrpc": "2.0", "id": 1, "method": "prompts/list"
	}`)

	if names := promptNames(t, out); len(names) != 2 {
		t.Errorf("agent.write key prompts = %v, want both", names)
	}
}

func TestPromptsList_AnchorMissingFromRBACCatalog(t *testing.T) {
	srv, _ := newTestMCP(t)
	// Deliberately no registerAnchorTools: even a JWT caller must not see a
	// workflow whose anchor tool is absent from their catalog.
	_, out := postJSON(t, srv, withUser(t.Context(), testUserID), `{
		"jsonrpc": "2.0", "id": 1, "method": "prompts/list"
	}`)

	if names := promptNames(t, out); len(names) != 0 {
		t.Errorf("prompts without anchors = %v, want empty", names)
	}
}

func TestPromptsGet_RendersWithDefaults(t *testing.T) {
	srv, deps := newTestMCP(t)
	registerAnchorTools(deps)

	_, out := postJSON(t, srv, withUser(t.Context(), testUserID), `{
		"jsonrpc": "2.0", "id": 1, "method": "prompts/get",
		"params": {"name": "publish-content", "arguments": {"topic": "moving to Lisbon"}}
	}`)
	if out["error"] != nil {
		t.Fatalf("get failed: %v", out["error"])
	}

	result := out["result"].(map[string]any)
	messages := result["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("messages = %d, want 1", len(messages))
	}

	msg := messages[0].(map[string]any)
	if msg["role"] != "user" {
		t.Errorf("role = %v, want user", msg["role"])
	}

	text := msg["content"].(map[string]any)["text"].(string)
	for _, want := range []string{"moving to Lisbon", "blog_post", "public", "publishing.preflight", "client_operation_id", "hitl_queued", "publishing.verify"} {
		if !strings.Contains(text, want) {
			t.Errorf("rendered prompt missing %q", want)
		}
	}
}

func TestPromptsGet_WikiFocusConditional(t *testing.T) {
	srv, deps := newTestMCP(t)
	registerAnchorTools(deps)

	get := func(args string) string {
		_, out := postJSON(t, srv, withUser(t.Context(), testUserID), `{
			"jsonrpc": "2.0", "id": 1, "method": "prompts/get",
			"params": {"name": "wiki-destination-draft", "arguments": `+args+`}
		}`)
		if out["error"] != nil {
			t.Fatalf("get failed: %v", out["error"])
		}

		return out["result"].(map[string]any)["messages"].([]any)[0].(map[string]any)["content"].(map[string]any)["text"].(string)
	}

	withFocus := get(`{"destination": "Canada", "focus": "student visas"}`)
	if !strings.Contains(withFocus, "student visas") || !strings.Contains(withFocus, "Editorial focus") {
		t.Error("focus argument not rendered into template")
	}

	without := get(`{"destination": "Canada"}`)
	if strings.Contains(without, "Editorial focus") {
		t.Error("focus line should be omitted when the argument is absent")
	}
	if !strings.Contains(without, "Canada") {
		t.Error("destination not rendered")
	}
}

func TestPromptsGet_MissingRequiredArgument(t *testing.T) {
	srv, deps := newTestMCP(t)
	registerAnchorTools(deps)

	_, out := postJSON(t, srv, withUser(t.Context(), testUserID), `{
		"jsonrpc": "2.0", "id": 1, "method": "prompts/get",
		"params": {"name": "publish-content", "arguments": {}}
	}`)

	errObj, ok := out["error"].(map[string]any)
	if !ok {
		t.Fatalf("expected error, got %v", out)
	}
	if errObj["code"].(float64) != -32602 {
		t.Errorf("code = %v, want -32602", errObj["code"])
	}
	if !strings.Contains(errObj["data"].(string), "topic") {
		t.Errorf("error should name the missing argument: %v", errObj)
	}
}

func TestPromptsGet_UnknownPrompt(t *testing.T) {
	srv, deps := newTestMCP(t)
	registerAnchorTools(deps)

	_, out := postJSON(t, srv, withUser(t.Context(), testUserID), `{
		"jsonrpc": "2.0", "id": 1, "method": "prompts/get",
		"params": {"name": "does-not-exist"}
	}`)

	if errObj := out["error"].(map[string]any); errObj["code"].(float64) != -32602 {
		t.Errorf("code = %v, want -32602", errObj["code"])
	}
}

func TestPromptsGet_InaccessibleIndistinguishableFromUnknown(t *testing.T) {
	srv, deps := newTestMCP(t)
	registerAnchorTools(deps)

	// A read-only key asking for publish-content must get the same -32602 as
	// a nonexistent prompt — the gate never confirms existence.
	ctx := apiKeyCtx(withUser(t.Context(), testUserID), "agent.use", "api.read.content")

	_, out := postJSON(t, srv, ctx, `{
		"jsonrpc": "2.0", "id": 1, "method": "prompts/get",
		"params": {"name": "publish-content", "arguments": {"topic": "x"}}
	}`)

	errObj, ok := out["error"].(map[string]any)
	if !ok {
		t.Fatalf("expected error, got %v", out)
	}
	if errObj["code"].(float64) != -32602 {
		t.Errorf("code = %v, want -32602", errObj["code"])
	}
	if !strings.Contains(errObj["data"].(string), "unknown prompt") {
		t.Errorf("inaccessible should read as unknown: %v", errObj["data"])
	}
}

// The wire shape of a prompt argument is exactly {name, description?,
// required?} — server-side rendering internals like the Default field must
// never leak into prompts/list output (non-spec keys with wrong casing).
func TestPromptsList_ArgumentWireShapeExact(t *testing.T) {
	srv, deps := newTestMCP(t)
	registerAnchorTools(deps)

	_, out := postJSON(t, srv, withUser(t.Context(), testUserID), `{
		"jsonrpc": "2.0", "id": 1, "method": "prompts/list"
	}`)

	result := out["result"].(map[string]any)
	prompts := result["prompts"].([]any)
	if len(prompts) == 0 {
		t.Fatal("no prompts listed")
	}

	for _, p := range prompts {
		pm := p.(map[string]any)
		for _, a := range pm["arguments"].([]any) {
			am := a.(map[string]any)
			for key := range am {
				switch key {
				case "name", "description", "required":
				default:
					t.Errorf("prompt %v argument %v carries non-spec key %q", pm["name"], am["name"], key)
				}
			}
		}
	}

	// And the defaults are still discoverable through the description text.
	for _, p := range prompts {
		pm := p.(map[string]any)
		if pm["name"] != "publish-content" {
			continue
		}

		for _, a := range pm["arguments"].([]any) {
			am := a.(map[string]any)
			if am["name"] == "content_type" && !strings.Contains(am["description"].(string), "blog_post") {
				t.Error("content_type description should surface the default")
			}
		}
	}
}
