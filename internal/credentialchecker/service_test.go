package credentialchecker

import (
	"encoding/json"
	"testing"
)

func TestMergePathwayCFV(t *testing.T) {
	steps := []any{
		map[string]any{"step": "Community corrected step", "fee_estimate": "£500"},
	}
	dto := &PathwayDTO{
		PathwayType:  "direct",
		PathwaySteps: json.RawMessage(`[{"step":"Admin base step"}]`),
		Status:       "published",
	}

	mergePathwayCFV(dto, map[string]any{
		"pathway_steps": steps,
		"pathway_type":  "full_requalification", // typed identity must not shadow the DTO column
		"status":        "draft",                // lifecycle must not shadow either
	})

	if dto.PathwayType != "direct" {
		t.Fatalf("typed pathway_type was shadowed: %q", dto.PathwayType)
	}
	if dto.Status != "published" {
		t.Fatalf("typed status was shadowed: %q", dto.Status)
	}
	if dto.FieldValues["pathway_type"] != "full_requalification" {
		t.Fatalf("schema-keyed CFV missing from field_values: %#v", dto.FieldValues)
	}

	var got []map[string]any
	if err := json.Unmarshal(dto.PathwaySteps, &got); err != nil {
		t.Fatalf("merged pathway_steps invalid: %v", err)
	}
	if len(got) != 1 || got[0]["step"] != "Community corrected step" {
		t.Fatalf("CFV pathway_steps did not win: %s", dto.PathwaySteps)
	}
}

func TestMergePathwayCFVRejectsNonArraySteps(t *testing.T) {
	base := json.RawMessage(`[{"step":"base"}]`)
	dto := &PathwayDTO{PathwaySteps: base}

	mergePathwayCFV(dto, map[string]any{"pathway_steps": map[string]any{"step": "not an array"}})

	if string(dto.PathwaySteps) != string(base) {
		t.Fatalf("non-array CFV replaced base steps: %s", dto.PathwaySteps)
	}
}

func TestMergePathwayCFVNilSafe(t *testing.T) {
	dto := &PathwayDTO{PathwaySteps: json.RawMessage(`[{"step":"base"}]`)}

	mergePathwayCFV(dto, nil)
	mergePathwayCFV(nil, map[string]any{"pathway_steps": []any{}})

	var got []map[string]any
	if err := json.Unmarshal(dto.PathwaySteps, &got); err != nil || len(got) != 1 {
		t.Fatalf("nil cfv mutated base steps: %s", dto.PathwaySteps)
	}
	if dto.FieldValues != nil {
		t.Fatalf("nil cfv populated field_values: %#v", dto.FieldValues)
	}
}
