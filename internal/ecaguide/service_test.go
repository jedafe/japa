package ecaguide

import (
	"encoding/json"
	"testing"
)

func TestMergeGuideCFV(t *testing.T) {
	steps := []any{
		map[string]any{"step": "Community corrected step", "fee_estimate": "CAD 300"},
	}
	dto := &GuideDTO{
		Purpose:      "immigration",
		PathwaySteps: json.RawMessage(`[{"step":"Admin base step"}]`),
		Status:       "published",
	}

	mergeGuideCFV(dto, map[string]any{
		"pathway_steps": steps,
		"purpose":       "employment", // typed identity must not shadow the DTO column
		"status":        "draft",      // lifecycle must not shadow either
	})

	if dto.Purpose != "immigration" {
		t.Fatalf("typed purpose was shadowed: %q", dto.Purpose)
	}
	if dto.Status != "published" {
		t.Fatalf("typed status was shadowed: %q", dto.Status)
	}
	if dto.FieldValues["purpose"] != "employment" {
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

func TestMergeGuideCFVRejectsNonArraySteps(t *testing.T) {
	base := json.RawMessage(`[{"step":"base"}]`)
	dto := &GuideDTO{PathwaySteps: base}

	mergeGuideCFV(dto, map[string]any{"pathway_steps": map[string]any{"step": "not an array"}})

	if string(dto.PathwaySteps) != string(base) {
		t.Fatalf("non-array CFV replaced base steps: %s", dto.PathwaySteps)
	}
}

func TestMergeGuideCFVNilSafe(t *testing.T) {
	dto := &GuideDTO{PathwaySteps: json.RawMessage(`[{"step":"base"}]`)}

	mergeGuideCFV(dto, nil)
	mergeGuideCFV(nil, map[string]any{"pathway_steps": []any{}})

	var got []map[string]any
	if err := json.Unmarshal(dto.PathwaySteps, &got); err != nil || len(got) != 1 {
		t.Fatalf("nil cfv mutated base steps: %s", dto.PathwaySteps)
	}
	if dto.FieldValues != nil {
		t.Fatalf("nil cfv populated field_values: %#v", dto.FieldValues)
	}
}
