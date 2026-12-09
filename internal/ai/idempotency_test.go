package ai

import (
	"encoding/json"
	"strings"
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
		{"empty string is off", `{"client_operation_id":""}`, "", false},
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
