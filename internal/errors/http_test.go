package errors

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeNilSlicesTopLevel(t *testing.T) {
	var rows []string
	out := normalizeNilSlices(rows, 0)
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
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
	rec := httptest.NewRecorder()
	WriteJSON(rec, 200, env)
	body := rec.Body.String()
	if strings.Contains(body, `"data":null`) {
		t.Fatalf("data should not be null: %s", body)
	}
	if !strings.Contains(body, `"data":[]`) {
		t.Fatalf("data should be []: %s", body)
	}
	if !strings.Contains(body, `"items":[]`) {
		t.Fatalf("deeply nested items should be []: %s", body)
	}
	if !strings.Contains(body, `"scalar":"untouched"`) {
		t.Fatalf("scalars must pass through: %s", body)
	}
	if !strings.Contains(body, `"nullval":null`) {
		t.Fatalf("real nulls must be preserved: %s", body)
	}
}

func TestNormalizeNilSlicesNonNilUntouched(t *testing.T) {
	rows := []int{1, 2}
	env := map[string]any{"data": rows}
	rec := httptest.NewRecorder()
	WriteJSON(rec, 200, env)
	if !strings.Contains(rec.Body.String(), `[1,2]`) {
		t.Fatalf("non-nil slice content must be preserved: %s", rec.Body.String())
	}
}

func TestNormalizeNilSlicesInInterfaceSlice(t *testing.T) {
	var inner []string
	env := map[string]any{"data": []any{inner, "x"}}
	rec := httptest.NewRecorder()
	WriteJSON(rec, 200, env)
	body := rec.Body.String()
	if !strings.Contains(body, `[[],"x"]`) {
		t.Fatalf("nil slice inside []any should normalize: %s", body)
	}
}
