package ai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestHashRequestArgsDeterministicAcrossKeyOrder(t *testing.T) {
	a := json.RawMessage(`{"title":"Visa guide","tags":["x","y"],"nested":{"b":2,"a":1},"client_operation_id":"op-1"}`)
	b := json.RawMessage(`{"nested":{"a":1,"b":2},"tags":["x","y"],"title":"Visa guide","client_operation_id":"op-1"}`)

	if hashRequestArgs(a) != hashRequestArgs(b) {
		t.Fatal("semantically identical args must hash identically regardless of key order")
	}
}

func TestHashRequestArgsIgnoresOperationID(t *testing.T) {
	a := json.RawMessage(`{"title":"x","client_operation_id":"op-1"}`)
	b := json.RawMessage(`{"title":"x","client_operation_id":"op-2"}`)

	if hashRequestArgs(a) != hashRequestArgs(b) {
		t.Fatal("client_operation_id must not affect the request hash — the key is not part of the payload")
	}
}

func TestHashRequestArgsDistinguishesPayloads(t *testing.T) {
	a := json.RawMessage(`{"title":"x"}`)
	b := json.RawMessage(`{"title":"y"}`)

	if hashRequestArgs(a) == hashRequestArgs(b) {
		t.Fatal("different payloads must hash differently")
	}
}

func TestClientOperationIDExtraction(t *testing.T) {
	if got := clientOperationID(json.RawMessage(`{"client_operation_id":"op-9","title":"x"}`)); got != "op-9" {
		t.Fatalf("got %q", got)
	}
	if got := clientOperationID(json.RawMessage(`{"title":"x"}`)); got != "" {
		t.Fatalf("absent key must yield empty, got %q", got)
	}
	if got := clientOperationID(json.RawMessage(`not json`)); got != "" {
		t.Fatalf("invalid json must yield empty, got %q", got)
	}
}

func TestCanonicalJSONNestedOrdering(t *testing.T) {
	got := canonicalJSON(map[string]any{
		"z": []any{map[string]any{"b": 1.0, "a": 2.0}},
		"a": "x",
	})
	want := `{"a":"x","z":[{"a":2,"b":1}]}`
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestHashRequestArgsLargeIntegerPrecision(t *testing.T) {
	// 2^53+1 rounds to 2^53+2 in float64 — with plain Unmarshal these two
	// distinct payloads would collide into one hash and replay the wrong
	// cached response.
	h1 := hashRequestArgs(json.RawMessage(`{"n":9007199254740993}`))
	h2 := hashRequestArgs(json.RawMessage(`{"n":9007199254740995}`))
	if h1 == h2 {
		t.Fatal("distinct large integers must not collide in the payload hash")
	}
}

func TestHashRequestArgsKeyOrderInvariant(t *testing.T) {
	h1 := hashRequestArgs(json.RawMessage(`{"a":1,"b":"x"}`))
	h2 := hashRequestArgs(json.RawMessage(`{"b":"x","a":1}`))
	if h1 != h2 {
		t.Fatal("key ordering must not affect the hash")
	}
}

func TestHashRequestArgsExcludesOperationKey(t *testing.T) {
	h1 := hashRequestArgs(json.RawMessage(`{"a":1}`))
	h2 := hashRequestArgs(json.RawMessage(`{"a":1,"client_operation_id":"op-1"}`))
	if h1 != h2 {
		t.Fatal("client_operation_id must be excluded from the hash")
	}
}

func TestClientOperationIDValidated(t *testing.T) {
	cases := []struct {
		name    string
		args    string
		wantID  string
		invalid bool
	}{
		{"absent", `{"a":1}`, "", false},
		{"valid", `{"client_operation_id":"op-1"}`, "op-1", false},
		{"empty string rejected", `{"client_operation_id":""}`, "", true},
		{"whitespace only", `{"client_operation_id":"   "}`, "", true},
		{"non-string", `{"client_operation_id":42}`, "", true},
		{"too long", `{"client_operation_id":"` + strings.Repeat("x", 129) + `"}`, "", true},
		{"null is absent", `{"client_operation_id":null}`, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, invalid := clientOperationIDValidated(json.RawMessage(tc.args))
			if invalid != tc.invalid {
				t.Fatalf("invalid=%v want %v", invalid, tc.invalid)
			}
			if !invalid && id != tc.wantID {
				t.Fatalf("id=%q want %q", id, tc.wantID)
			}
		})
	}
}

func TestEnrichIdempotencySchemasInjectsIntoWriteTools(t *testing.T) {
	reg := NewToolHandlerRegistry()

	writeTool := ToolConfig{
		FunctionName:   "content.create",
		WritesUserData: true,
		Parameters: map[string]any{
			"type":       "object",
			"required":   []any{"title"},
			"properties": map[string]any{"title": map[string]any{"type": "string"}},
		},
	}
	readTool := ToolConfig{
		FunctionName:   "content.read",
		WritesUserData: false,
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{"id": map[string]any{"type": "string"}},
		},
	}
	// Writes via override even though writes_user_data is false — the MCP
	// annotation resolution wins, mirroring mcp.annotationsForTool.
	readOnlyFalse := false
	overrideWrite := ToolConfig{
		FunctionName:   "compute.heavy",
		WritesUserData: false,
		MCPAnnotations: &ToolMCPAnnotations{ReadOnlyHint: &readOnlyFalse},
		Parameters:     map[string]any{"type": "object", "properties": map[string]any{}},
	}
	// A write tool annotated read-only is not a write — no injection.
	readOnlyTrue := true
	overrideRead := ToolConfig{
		FunctionName:   "publishing.preflight",
		WritesUserData: true,
		MCPAnnotations: &ToolMCPAnnotations{ReadOnlyHint: &readOnlyTrue},
		Parameters:     map[string]any{"type": "object", "properties": map[string]any{}},
	}
	// Already-declared schemas are left untouched (idempotent).
	predeclared := ToolConfig{
		FunctionName:   "content.update",
		WritesUserData: true,
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{"client_operation_id": map[string]any{"type": "string", "description": "custom"}},
		},
	}

	for _, cfg := range []ToolConfig{writeTool, readTool, overrideWrite, overrideRead, predeclared} {
		reg.RegisterConfig(cfg.FunctionName, cfg, "", pgtype.UUID{})
	}

	if n := reg.EnrichIdempotencySchemas(); n != 2 {
		t.Fatalf("expected 2 schemas patched (writeTool + overrideWrite), got %d", n)
	}

	// Second pass is a no-op.
	if n := reg.EnrichIdempotencySchemas(); n != 0 {
		t.Fatalf("second pass must be a no-op, patched %d", n)
	}

	assertProp := func(name string, want bool) {
		cfg, ok := reg.Config(name)
		if !ok {
			t.Fatalf("tool %s not loaded", name)
		}
		props, _ := cfg.Parameters["properties"].(map[string]any)
		_, declared := props["client_operation_id"]
		if declared != want {
			t.Fatalf("%s: client_operation_id declared=%v, want %v", name, declared, want)
		}
	}

	assertProp("content.create", true)
	assertProp("compute.heavy", true)
	assertProp("content.read", false)
	assertProp("publishing.preflight", false)
	assertProp("content.update", true)

	// The pre-declared custom fragment must not be overwritten.
	cfg, _ := reg.Config("content.update")
	props := cfg.Parameters["properties"].(map[string]any)
	frag := props["client_operation_id"].(map[string]any)
	if frag["description"] != "custom" {
		t.Fatalf("pre-declared fragment overwritten: %v", frag)
	}

	// The injected fragment is optional: never in required.
	cfg, _ = reg.Config("content.create")
	required, _ := cfg.Parameters["required"].([]any)
	for _, r := range required {
		if r == "client_operation_id" {
			t.Fatal("client_operation_id must never be required")
		}
	}

	// Fragment shape matches the §103 contract: string type, 128 cap.
	props = cfg.Parameters["properties"].(map[string]any)
	frag = props["client_operation_id"].(map[string]any)
	if frag["type"] != "string" || frag["maxLength"] != 128 {
		t.Fatalf("fragment shape wrong: %v", frag)
	}
	if frag["description"] == "" {
		t.Fatal("fragment must carry the retry-contract description")
	}
}

func TestEnrichIdempotencySchemasHandlesNilParameters(t *testing.T) {
	reg := NewToolHandlerRegistry()
	reg.RegisterConfig("write.noargs", ToolConfig{
		FunctionName:   "write.noargs",
		WritesUserData: true,
	}, "", pgtype.UUID{})

	if n := reg.EnrichIdempotencySchemas(); n != 1 {
		t.Fatalf("expected 1 patch, got %d", n)
	}

	cfg, _ := reg.Config("write.noargs")
	props, ok := cfg.Parameters["properties"].(map[string]any)
	if !ok {
		t.Fatal("properties object must be created when parameters were absent")
	}
	if _, declared := props["client_operation_id"]; !declared {
		t.Fatal("client_operation_id missing after enrichment")
	}
}
