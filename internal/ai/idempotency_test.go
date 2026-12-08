package ai

import (
	"encoding/json"
	"testing"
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
