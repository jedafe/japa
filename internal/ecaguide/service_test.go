package ecaguide

import (
	"encoding/json"
	"testing"

	"github.com/jedafe/japa/internal/repeater"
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

func TestEffectivePathwaySteps_LegacyMismatchUsesCFVLocator(t *testing.T) {
	// The 001248-era legacy state: the typed compatibility column and the CFV
	// copy carry different random step_ids for the same logical step. The
	// public page renders the CFV copy, so a user submits the CFV locator —
	// validation must resolve it, which only happens when the effective
	// projection is CFV-first.
	typed := json.RawMessage(`[{"step":"a","step_id":"typed-id-1"}]`)
	cfv := map[string]any{
		"pathway_steps": []any{
			map[string]any{"step": "a", "step_id": "cfv-id-1"},
		},
	}

	effective := effectivePathwaySteps(typed, cfv)

	if idx := repeater.IndexOfID(effective, "cfv-id-1"); idx != 0 {
		t.Fatalf("CFV locator must resolve in effective steps, got index %d", idx)
	}
	if idx := repeater.IndexOfID(effective, "typed-id-1"); idx != -1 {
		t.Fatalf("shadowed typed locator must not resolve once CFV wins, got index %d", idx)
	}
}

func TestEffectivePathwaySteps_Fallbacks(t *testing.T) {
	typed := json.RawMessage(`[{"step":"a","step_id":"typed-id-1"}]`)

	// No CFV row at all — the typed projection is the effective one.
	if got := effectivePathwaySteps(typed, nil); repeater.IndexOfID(got, "typed-id-1") != 0 {
		t.Fatalf("typed locator must resolve without CFV")
	}

	// A non-array CFV value is malformed, not canonical — typed wins.
	malformed := map[string]any{"pathway_steps": "not-an-array"}
	if got := effectivePathwaySteps(typed, malformed); repeater.IndexOfID(got, "typed-id-1") != 0 {
		t.Fatalf("typed locator must resolve when CFV is malformed")
	}
}
