package attestationguide

import (
	"encoding/json"
	"testing"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/repeater"
)

func TestIsJSONArray(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{"empty array", `[]`, true},
		{"array of objects", `[{"step":1},{"step":2}]`, true},
		{"whitespace padded", "  \n\t[1, 2]  \n", true},
		{"json object", `{"a":1}`, false},
		{"json string", `"text"`, false},
		{"json number", `42`, false},
		{"json null literal", `null`, false},
		{"json true", `true`, false},
		{"empty input", ``, false},
		{"whitespace only", "   ", false},
		{"invalid json starting with bracket", `[{`, false},
		{"invalid json not bracket", `not-json`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isJSONArray([]byte(tt.input)); got != tt.want {
				t.Errorf("isJSONArray(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestParsePathwayStepsFromAIResponse(t *testing.T) {
	tests := []struct {
		name string
		raw  map[string]any
		want string
	}{
		{
			"plain text key is wrapped as one step",
			map[string]any{"text": "Notarize the document."},
			`[{"step":"Notarize the document."}]`,
		},
		{
			"content key is wrapped as one step",
			map[string]any{"content": "Do the thing."},
			`[{"step":"Do the thing."}]`,
		},
		{
			"json array in text passes through verbatim",
			map[string]any{"text": `[{"step":"a"},{"step":"b"}]`},
			`[{"step":"a"},{"step":"b"}]`,
		},
		{
			"fenced json array passes through",
			map[string]any{"text": "```json\n[{\"step\":\"a\"}]\n```"},
			`[{"step":"a"}]`,
		},
		{
			"openai choices shape is extracted",
			map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "Step one."}}}},
			`[{"step":"Step one."}]`,
		},
		{
			"empty response yields empty array",
			map[string]any{},
			`[]`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parsePathwayStepsFromAIResponse(ai.Response{Raw: tt.raw})
			if !isJSONArray(got) {
				t.Fatalf("parsePathwayStepsFromAIResponse(%v) = %s — not a JSON array", tt.raw, got)
			}
			if string(got) != tt.want {
				t.Errorf("parsePathwayStepsFromAIResponse(%v) = %s, want %s", tt.raw, got, tt.want)
			}
		})
	}
}

func TestMergePathwayCFV(t *testing.T) {
	steps := []any{
		map[string]any{"step": "Community corrected step", "fee_estimate": "₦10,000"},
	}
	dto := &PathwayDTO{
		DocumentType:      "birth_certificate",
		PathwaySteps:      json.RawMessage(`[{"step":"Admin base step"}]`),
		ApostilleRequired: true,
	}

	mergePathwayCFV(dto, map[string]any{
		"pathway_steps": steps,
		"document_type": "degree", // typed identity must not shadow the DTO column
	})

	if dto.DocumentType != "birth_certificate" {
		t.Fatalf("typed document_type was shadowed: %q", dto.DocumentType)
	}
	if !dto.ApostilleRequired {
		t.Fatal("typed apostille_required was shadowed")
	}
	if dto.FieldValues["document_type"] != "degree" {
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

	if got := effectivePathwaySteps(typed, nil); repeater.IndexOfID(got, "typed-id-1") != 0 {
		t.Fatalf("typed locator must resolve without CFV")
	}

	malformed := map[string]any{"pathway_steps": map[string]any{"not": "an array"}}
	if got := effectivePathwaySteps(typed, malformed); repeater.IndexOfID(got, "typed-id-1") != 0 {
		t.Fatalf("typed locator must resolve when CFV is malformed")
	}
}
