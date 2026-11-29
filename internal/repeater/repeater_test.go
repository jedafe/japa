package repeater

import (
	"encoding/json"
	"testing"
)

func TestEnsureIDs_AssignsMissingOnly(t *testing.T) {
	in := []byte(`[{"title":"a"},{"title":"b","step_id":"keep-me"},{"title":"c"}]`)
	out, changed := EnsureIDs(in)
	if !changed {
		t.Fatal("expected change")
	}

	var arr []map[string]any
	if err := json.Unmarshal(out, &arr); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if arr[1]["step_id"] != "keep-me" {
		t.Fatalf("existing id rewritten: %#v", arr[1]["step_id"])
	}
	for i, elem := range arr {
		id, _ := elem["step_id"].(string)
		if id == "" {
			t.Fatalf("element %d has no id", i)
		}
	}
	// Ids are distinct.
	if arr[0]["step_id"] == arr[2]["step_id"] {
		t.Fatal("ids must be distinct")
	}
	// Order and content preserved.
	if arr[0]["title"] != "a" || arr[2]["title"] != "c" {
		t.Fatalf("content drift: %v", arr)
	}
}

func TestEnsureIDs_Idempotent(t *testing.T) {
	in := []byte(`[{"title":"a"}]`)
	once, _ := EnsureIDs(in)
	twice, changed := EnsureIDs(once)
	if changed {
		t.Fatal("second pass must not change anything")
	}
	if string(once) != string(twice) {
		t.Fatal("second pass output differs")
	}
}

func TestEnsureIDs_NonArrayPassesThrough(t *testing.T) {
	for _, in := range [][]byte{[]byte(`{"a":1}`), []byte(`null`), []byte(`"str"`), []byte(``), []byte(`[1,2,null]`)} {
		out, changed := EnsureIDs(in)
		if changed {
			t.Fatalf("%s: unexpected change", in)
		}
		if string(out) != string(in) {
			t.Fatalf("%s: input mutated", in)
		}
	}
}

func TestIndexOfID(t *testing.T) {
	raw := []byte(`[{"title":"a","step_id":"x1"},{"title":"b","step_id":"y2"},null]`)
	if got := IndexOfID(raw, "y2"); got != 1 {
		t.Fatalf("y2 index = %d", got)
	}
	if got := IndexOfID(raw, "missing"); got != -1 {
		t.Fatalf("missing = %d", got)
	}
	if got := IndexOfID(raw, ""); got != -1 {
		t.Fatalf("empty = %d", got)
	}
	if got := IndexOfID([]byte(`not-json`), "x1"); got != -1 {
		t.Fatalf("invalid = %d", got)
	}
}
