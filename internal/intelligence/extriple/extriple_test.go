package extriple

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
)

func strptr(s string) *string { return &s }

func TestValidateExternal_Valid(t *testing.T) {
	t.Parallel()

	ext := Extraction{
		"title":   {Value: "Chevening Scholarship", Confidence: 0.95, Evidence: strptr("Chevening Scholarship applications open")},
		"country": {Value: "GBR", Confidence: 0.9, Evidence: strptr("offered by the UK government")},
	}

	cleaned, errs := ValidateExternal(ext, schemas.Scholarship)
	if len(errs) != 0 {
		t.Fatalf("expected no errors, got %v", errs)
	}

	// country_array coercion: single string wrapped into an array.
	arr, ok := cleaned["country"].Value.([]string)
	if !ok {
		t.Fatalf("expected country coerced to []string, got %T", cleaned["country"].Value)
	}

	if len(arr) != 1 || arr[0] != "GBR" {
		t.Fatalf("unexpected coercion result: %v", arr)
	}
}

func TestValidateExternal_AcceptsAdditionalFacts(t *testing.T) {
	t.Parallel()

	ext := Extraction{
		"application_fee_text": {Value: "GBP 75", Confidence: 0.8, Evidence: strptr("The application fee is GBP 75")},
		"interview_required":   {Value: true, Confidence: 0.9, Evidence: strptr("Shortlisted applicants are interviewed")},
		"required_documents":   {Value: []any{"passport", "degree transcript"}, Confidence: 0.9, Evidence: strptr("Submit a passport and degree transcript")},
	}

	cleaned, errs := ValidateExternal(ext, schemas.Scholarship)
	if len(errs) != 0 {
		t.Fatalf("valid additional facts rejected: %v", errs)
	}

	if cleaned["application_fee_text"].Value != "GBP 75" {
		t.Fatalf("additional fact not preserved: %v", cleaned)
	}
}

func TestValidateExternal_RejectsMalformedAdditionalFacts(t *testing.T) {
	t.Parallel()

	cases := map[string]Extraction{
		"nested object": {"selection_process": {Value: map[string]any{"rounds": 2}, Confidence: 0.8, Evidence: strptr("two rounds")}},
		"null fact":     {"application_fee_text": {Value: nil, Confidence: 0.8, Evidence: nil}},
		"missing evidence": {
			"interview_required": {Value: true, Confidence: 0.8, Evidence: nil},
		},
		"machine key": {"_compose": {Value: "x", Confidence: 0.8, Evidence: strptr("ev")}},
	}

	for name, ext := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if _, errs := ValidateExternal(ext, schemas.Scholarship); len(errs) == 0 {
				t.Fatalf("expected malformed additional fact rejection")
			}
		})
	}
}

func TestValidateExternal_HallucinationGuardEnforced(t *testing.T) {
	t.Parallel()

	// Non-null value without evidence must reject — not silently null.
	ext := Extraction{
		"title": {Value: "Unsourced claim", Confidence: 0.9, Evidence: nil},
	}

	_, errs := ValidateExternal(ext, schemas.Scholarship)
	if len(errs) != 1 {
		t.Fatalf("expected 1 error, got %v", errs)
	}

	if !strings.Contains(errs[0].Message, "evidence") {
		t.Fatalf("unexpected error: %v", errs[0].Message)
	}

	// Empty-string evidence is equally rejected.
	ext = Extraction{
		"title": {Value: "Unsourced claim", Confidence: 0.9, Evidence: strptr("   ")},
	}

	_, errs = ValidateExternal(ext, schemas.Scholarship)
	if len(errs) != 1 {
		t.Fatalf("expected whitespace evidence rejected, got %v", errs)
	}
}

func TestValidateExternal_ConfidenceRange(t *testing.T) {
	t.Parallel()

	ext := Extraction{
		"title": {Value: "X", Confidence: 1.5, Evidence: strptr("ev")},
	}

	_, errs := ValidateExternal(ext, schemas.Scholarship)
	if len(errs) != 1 || !strings.Contains(errs[0].Message, "confidence") {
		t.Fatalf("expected confidence error, got %v", errs)
	}
}

func TestValidateExternal_EnumEnforced(t *testing.T) {
	t.Parallel()

	ext := Extraction{
		"degree_level": {Value: "habilitation", Confidence: 0.9, Evidence: strptr("ev")},
	}

	_, errs := ValidateExternal(ext, schemas.Scholarship)
	if len(errs) != 1 || !strings.Contains(errs[0].Message, "enum") {
		t.Fatalf("expected enum error, got %v", errs)
	}
}

func TestValidateExternal_NullValueWithEvidenceRejected(t *testing.T) {
	t.Parallel()

	ext := Extraction{
		"title": {Value: nil, Confidence: 0, Evidence: strptr("inconsistent")},
	}

	_, errs := ValidateExternal(ext, schemas.Scholarship)
	if len(errs) != 1 || !strings.Contains(errs[0].Message, "null value") {
		t.Fatalf("expected null/evidence inconsistency error, got %v", errs)
	}
}

func TestValidateExternal_RequiredNotEnforcedOnPartialSubmission(t *testing.T) {
	t.Parallel()

	// Submitting only ONE optional field must pass — merge semantics mean the
	// record accumulates completeness across passes; the review queue is the
	// completeness gate.
	ext := Extraction{
		"university": {Value: "University of Oxford", Confidence: 0.8, Evidence: strptr("hosted at Oxford")},
	}

	_, errs := ValidateExternal(ext, schemas.Scholarship)
	if len(errs) != 0 {
		t.Fatalf("partial submission must not enforce required fields, got %v", errs)
	}
}

func TestValidateExternal_DateCoercion(t *testing.T) {
	t.Parallel()

	ext := Extraction{
		"deadline": {Value: "2026-11-01", Confidence: 0.9, Evidence: strptr("deadline is 1 November 2026")},
	}

	cleaned, errs := ValidateExternal(ext, schemas.Scholarship)
	if len(errs) != 0 {
		t.Fatalf("valid date rejected: %v", errs)
	}

	if cleaned["deadline"].Value != "2026-11-01" {
		t.Fatalf("unexpected date value: %v", cleaned["deadline"].Value)
	}

	ext = Extraction{
		"deadline": {Value: "November 1st", Confidence: 0.9, Evidence: strptr("ev")},
	}

	_, errs = ValidateExternal(ext, schemas.Scholarship)
	if len(errs) != 1 {
		t.Fatalf("non-ISO date must reject, got %v", errs)
	}
}

func TestParseExternal_RejectsFlatValues(t *testing.T) {
	t.Parallel()

	_, err := ParseExternal(json.RawMessage(`{"title": "flat value"}`))
	if err == nil || !strings.Contains(err.Error(), "flat values are not accepted") {
		t.Fatalf("expected flat rejection, got %v", err)
	}
}

func TestParseExternal_RejectsEmpty(t *testing.T) {
	t.Parallel()

	_, err := ParseExternal(json.RawMessage(`{}`))
	if err == nil {
		t.Fatal("empty extraction must reject")
	}
}

func TestParseExternal_AcceptsTriples(t *testing.T) {
	t.Parallel()

	ext, err := ParseExternal(json.RawMessage(`{"title": {"value": "X", "confidence": 0.9, "evidence": "quote"}}`))
	if err != nil {
		t.Fatalf("valid triple rejected: %v", err)
	}

	if ext["title"].Value != "X" || ext["title"].Confidence != 0.9 {
		t.Fatalf("unexpected parse: %+v", ext["title"])
	}
}

func TestMergeExtracted_PerFieldOverwrite(t *testing.T) {
	t.Parallel()

	stored := []byte(`{"title": {"value": "Old", "confidence": 0.5, "evidence": "old ev"}, "university": {"value": "Kept", "confidence": 0.7, "evidence": "kept ev"}}`)
	submitted := Extraction{
		"title": {Value: "New", Confidence: 0.95, Evidence: strptr("new ev")},
	}

	merged, err := MergeExtracted(stored, submitted)
	if err != nil {
		t.Fatalf("merge failed: %v", err)
	}

	var m map[string]json.RawMessage
	if err := json.Unmarshal(merged, &m); err != nil {
		t.Fatalf("merged output unparseable: %v", err)
	}

	// Submitted field overwritten.
	var title Triple
	if err := json.Unmarshal(m["title"], &title); err != nil {
		t.Fatalf("title unparseable: %v", err)
	}

	if title.Value != "New" {
		t.Fatalf("expected overwrite, got %v", title.Value)
	}

	// Absent field preserved.
	var uni Triple
	if err := json.Unmarshal(m["university"], &uni); err != nil {
		t.Fatalf("university unparseable: %v", err)
	}

	if uni.Value != "Kept" {
		t.Fatalf("expected preservation, got %v", uni.Value)
	}
}

func TestMergeExtracted_OntoEmptyAndCorrupt(t *testing.T) {
	t.Parallel()

	submitted := Extraction{
		"title": {Value: "X", Confidence: 0.9, Evidence: strptr("ev")},
	}

	// Empty stub payload.
	merged, err := MergeExtracted([]byte(`{}`), submitted)
	if err != nil {
		t.Fatalf("merge onto empty failed: %v", err)
	}

	if !strings.Contains(string(merged), `"X"`) && !strings.Contains(string(merged), `"value":"X"`) {
		t.Fatalf("unexpected merge result: %s", merged)
	}

	// Corrupt stored payload is treated as empty — the submission is the
	// repair path.
	if _, err := MergeExtracted([]byte(`{corrupt`), submitted); err != nil {
		t.Fatalf("corrupt stored payload must not fail the write: %v", err)
	}
}

func TestMeanConfidence(t *testing.T) {
	t.Parallel()

	payload := []byte(`{
		"a": {"value": "x", "confidence": 0.8, "evidence": "e"},
		"b": {"value": "y", "confidence": 0.4, "evidence": "e"},
		"c": {"value": null, "confidence": 0, "evidence": null},
		"d": "flat legacy edit"
	}`)

	got := MeanConfidence(payload)
	if got < 0.59 || got > 0.61 {
		t.Fatalf("expected mean of non-null triples ≈0.6, got %v", got)
	}

	if MeanConfidence([]byte(`{}`)) != 0 {
		t.Fatal("empty payload must yield 0")
	}

	if MeanConfidence([]byte(`{corrupt`)) != 0 {
		t.Fatal("corrupt payload must yield 0")
	}
}

func TestMeanSchemaConfidence_IgnoresAdditionalFacts(t *testing.T) {
	t.Parallel()

	payload := json.RawMessage(`{
		"title":{"value":"Test Scholarship","confidence":0.6,"evidence":"Test Scholarship"},
		"application_fee_text":{"value":"USD 75","confidence":1,"evidence":"fee is USD 75"},
		"interview_required":{"value":true,"confidence":1,"evidence":"interviews are required"}
	}`)

	got := MeanSchemaConfidence(payload, schemas.Scholarship)
	if got != 0.6 {
		t.Fatalf("MeanSchemaConfidence = %v, want 0.6 (facts excluded)", got)
	}

	all := MeanConfidence(payload)
	if all <= got {
		t.Fatalf("generic mean should include facts and exceed schema-only mean: all=%v schema=%v", all, got)
	}
}

func TestURLLikeFieldValueSafe(t *testing.T) {
	t.Parallel()

	for _, bad := range []any{"javascript:alert(1)", "data:text/html,x", "notaurl", []any{"https://example.org", "javascript:alert(1)"}} {
		if URLLikeFieldValueSafe("application_url", bad) {
			t.Fatalf("unsafe URL-like value accepted: %#v", bad)
		}
	}

	if !URLLikeFieldValueSafe("application_url", "https://example.org/apply") {
		t.Fatal("safe https URL rejected")
	}

	if !URLLikeFieldValueSafe("summary", "not a url field") {
		t.Fatal("non-url field incorrectly constrained")
	}

	if URLLikeFieldValueSafe("application_url", 42) {
		t.Fatal("wrongly typed URL-like value accepted")
	}
}
