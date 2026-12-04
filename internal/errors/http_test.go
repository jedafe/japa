package errors

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func encodeBody(v any) string {
	rec := httptest.NewRecorder()
	WriteJSON(rec, 200, v)
	return rec.Body.String()
}

func TestNormalizeNilSlicesTopLevel(t *testing.T) {
	var rows []string
	b, _ := json.Marshal(NormalizeJSON(rows))
	if string(b) != "[]" {
		t.Fatalf("nil slice should serialize as [], got %s", b)
	}
}

func TestNormalizeNilSlicesInEnvelope(t *testing.T) {
	type row struct {
		ID int `json:"id"`
	}
	var rows []row
	env := map[string]any{
		"data":       rows,
		"pagination": map[string]any{"page": 1, "total": 0},
		"nested":     map[string]any{"inner": map[string]any{"items": rows}},
		"scalar":     "untouched",
		"nullval":    nil,
	}
	body := encodeBody(env)
	for _, bad := range []string{`"data":null`, `"items":null`} {
		if strings.Contains(body, bad) {
			t.Fatalf("found %s in %s", bad, body)
		}
	}
	if !strings.Contains(body, `"data":[]`) || !strings.Contains(body, `"items":[]`) {
		t.Fatalf("empty arrays missing: %s", body)
	}
	if !strings.Contains(body, `"nullval":null`) {
		t.Fatalf("real nulls must be preserved: %s", body)
	}
}

func TestNormalizeNilSliceFieldsInsideStructs(t *testing.T) {
	type row struct {
		ID   int      `json:"id"`
		Tags []string `json:"tags"`
	}
	rows := []row{{ID: 1, Tags: nil}, {ID: 2, Tags: []string{"x"}}}
	body := encodeBody(map[string]any{"data": rows})
	if !strings.Contains(body, `"tags":[]`) {
		t.Fatalf("nil slice struct field should be []: %s", body)
	}
	if !strings.Contains(body, `"tags":["x"]`) {
		t.Fatalf("populated tags must be preserved: %s", body)
	}
}

func TestNormalizePreservesTimeFields(t *testing.T) {
	type row struct {
		CreatedAt time.Time `json:"created_at"`
		Tags      []string  `json:"tags"`
	}
	ts := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	body := encodeBody(map[string]any{"data": row{CreatedAt: ts}})
	if !strings.Contains(body, `"created_at":"2026-12-04T10:00:00Z"`) {
		t.Fatalf("time.Time corrupted: %s", body)
	}
}

func TestNormalizePreservesNilRawMessage(t *testing.T) {
	type row struct {
		JSONLD json.RawMessage `json:"json_ld,omitempty"`
	}
	body := encodeBody(map[string]any{"data": row{JSONLD: nil}})
	// must remain valid JSON — a nil RawMessage corrupted into an empty one
	// would make Encode fail and the body would be empty or truncated
	if body == "" {
		t.Fatal("body empty — RawMessage likely corrupted")
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("response not valid JSON: %v — %q", err, body)
	}
}

func TestNormalizeByteSlicesUntouched(t *testing.T) {
	var b []byte
	out := NormalizeJSON(map[string]any{"bin": b})
	body, _ := json.Marshal(out)
	if !strings.Contains(string(body), `"bin":null`) {
		t.Fatalf("byte slices are binary, not lists — must stay null: %s", body)
	}
}

func TestNormalizePointerToStruct(t *testing.T) {
	type detail struct {
		Items []string `json:"items"`
	}
	body := encodeBody(map[string]any{"data": &detail{Items: nil}})
	if !strings.Contains(body, `"items":[]`) {
		t.Fatalf("pointer-to-struct nil slice should be []: %s", body)
	}
}

func TestNormalizeTypedMaps(t *testing.T) {
	var inner []string
	body := encodeBody(map[string]any{"data": map[string][]string{"a": inner, "b": {"y"}}})
	if !strings.Contains(body, `"a":[]`) || !strings.Contains(body, `"b":["y"]`) {
		t.Fatalf("typed map values should normalize: %s", body)
	}
}

func TestNormalizeNilPointerStaysNull(t *testing.T) {
	type detail struct {
		Items []string `json:"items"`
	}
	var d *detail
	body := encodeBody(map[string]any{"data": d})
	if !strings.Contains(body, `"data":null`) {
		t.Fatalf("nil pointers are absent objects, not lists: %s", body)
	}
}
