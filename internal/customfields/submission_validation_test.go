package customfields

import (
	"strings"
	"testing"
)

func TestValidateFormValuesCanonicalizesAndSanitizes(t *testing.T) {
	t.Parallel()

	defs := []fieldDef{
		{
			Label: "Purpose", Key: "purpose", FieldType: FieldTypeSelect, IsRequired: true,
			Options: []byte(`[{"value":"study","label":"Study Abroad"},{"value":"work","label":"Work"}]`),
		},
		{
			Label: "Needs", Key: "needs", FieldType: FieldTypeMultiselect,
			Options: []byte(`[{"value":"housing","label":"Housing"},{"value":"jobs","label":"Jobs"}]`),
		},
		{Label: "Details", Key: "details", FieldType: FieldTypeRichText},
	}
	values := map[string]any{
		"purpose": "Study Abroad",           // key-addressed, label value
		"Needs":   []any{"Housing", "jobs"}, // label-addressed, mixed canonical forms
		"details": `<p>Hello</p><script>bad()</script>`,
	}
	sanitized := false

	msg, ok := validateFormValues(defs, nil, values, func(raw string) string {
		sanitized = true
		return strings.ReplaceAll(raw, `<script>bad()</script>`, "")
	})
	if !ok {
		t.Fatalf("validateFormValues failed: %s", msg)
	}
	if !sanitized {
		t.Fatal("rich_text sanitizer was not invoked")
	}
	if values["purpose"] != "study" {
		t.Fatalf("select label was not canonicalized: %#v", values["purpose"])
	}
	gotNeeds, _ := values["Needs"].([]any)
	if len(gotNeeds) != 2 || gotNeeds[0] != "housing" || gotNeeds[1] != "jobs" {
		t.Fatalf("multiselect values were not canonicalized: %#v", values["Needs"])
	}
	if strings.Contains(values["details"].(string), "script") {
		t.Fatalf("rich text was not sanitized: %#v", values["details"])
	}
}

func TestValidateFormValuesRejectsUnknownField(t *testing.T) {
	t.Parallel()

	msg, ok := validateFormValues([]fieldDef{{Label: "Name", Key: "name", FieldType: FieldTypeText}}, nil, map[string]any{"unknown": "x"}, nil)
	if ok || !strings.Contains(msg, "Unknown field") {
		t.Fatalf("unknown field result = (%q,%v), want rejection", msg, ok)
	}
}

func TestValidateFormValuesHiddenRequiredDoesNotBlock(t *testing.T) {
	t.Parallel()

	defs := []fieldDef{
		{Label: "Purpose", Key: "purpose", FieldType: FieldTypeSelect, IsRequired: true, Options: []byte(`[{"value":"study","label":"Study"},{"value":"work","label":"Work"}]`)},
		{
			Label: "Admission", Key: "admission", FieldType: FieldTypeText, IsRequired: true,
			Config: []byte(`{"visible_if":{"all":[{"field":"purpose","op":"eq","value":"study"}]}}`),
		},
	}
	values := map[string]any{"purpose": "work", "admission": "stale"}

	msg, ok := validateFormValues(defs, nil, values, nil)
	if !ok {
		t.Fatalf("hidden required field blocked submission: %s", msg)
	}
	if _, exists := values["admission"]; exists {
		t.Fatalf("hidden value survived canonical projection: %#v", values)
	}
}

func TestValidateFormValuesRequiredAndTypedFields(t *testing.T) {
	t.Parallel()

	defs := []fieldDef{
		{Label: "Email", Key: "email", FieldType: FieldTypeEmail, IsRequired: true},
		{Label: "Website", Key: "website", FieldType: FieldTypeURL},
	}
	msg, ok := validateFormValues(defs, nil, map[string]any{"website": "https://example.com"}, nil)
	if ok || !strings.Contains(msg, "required") {
		t.Fatalf("missing required email result = (%q,%v), want required rejection", msg, ok)
	}

	msg, ok = validateFormValues(defs, nil, map[string]any{"email": "not-an-email", "website": "https://example.com"}, nil)
	if ok || !strings.Contains(msg, "valid email") {
		t.Fatalf("invalid email result = (%q,%v), want type rejection", msg, ok)
	}

	if msg, ok = validateFormValues(defs, nil, map[string]any{"email": "member@example.com", "website": "https://example.com"}, nil); !ok {
		t.Fatalf("valid typed values rejected: %s", msg)
	}
}

func TestCanonicalAnswersNormalizesStringSliceMultiselect(t *testing.T) {
	t.Parallel()

	field := fieldDef{
		Label: "Pets", Key: "pets", FieldType: FieldTypeMultiselect,
		Options: []byte(`[{"value":"dog","label":"Dog"},{"value":"cat","label":"Cat"}]`),
	}
	got := canonicalAnswers([]fieldDef{field}, map[string]any{"pets": []string{"Dog", "cat"}})
	arr, ok := got["pets"].([]any)
	if !ok || len(arr) != 2 || arr[0] != "dog" || arr[1] != "cat" {
		t.Fatalf("canonical string-slice multiselect = %#v, want canonical []any values", got["pets"])
	}
}

func TestValidateFormValuesEmptyMapStillRequiresVisibleFields(t *testing.T) {
	t.Parallel()

	defs := []fieldDef{{Label: "Name", Key: "name", FieldType: FieldTypeText, IsRequired: true}}
	msg, ok := validateFormValues(defs, nil, map[string]any{}, nil)
	if ok || !strings.Contains(msg, "required") {
		t.Fatalf("empty submission result = (%q,%v), want required rejection", msg, ok)
	}
}
