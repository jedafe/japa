// Package ai — tools_content_grounding_test.go tests the System One
// grounding-verification hook in the content write lane
// (specs/2026-12-18-content-grounding-verification.md): verdict injection
// into field_values, response enrichment, and the fail-open invariant.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// stubGroundingVerifier implements ContentGroundingVerifier for tests.
type stubGroundingVerifier struct {
	called    bool
	lastInput ContentGroundingInput
	verdict   *ContentGroundingVerdict
	err       error
}

func (s *stubGroundingVerifier) VerifyContentGrounding(_ context.Context, input ContentGroundingInput) (*ContentGroundingVerdict, error) {
	s.called = true
	s.lastInput = input

	if s.err != nil {
		return nil, s.err
	}

	return s.verdict, nil
}

func groundingTestVerdict() *ContentGroundingVerdict {
	fabrication := 0.08

	return &ContentGroundingVerdict{
		Verified:               true,
		Severity:               "clean",
		ContradictedFields:     []string{},
		FabricationProbability: &fabrication,
		Provider:               TypeSafeProviderType,
		Model:                  "jev-1.16.0",
		VerdictJSON:            json.RawMessage(`{"schema_version":"content.grounding_verification/v1","severity":"clean"}`),
	}
}

const (
	groundingTestIntelRecordID = "00000000-0000-0000-0000-000000000042"
	groundingTestEntityType    = "scholarship"
	groundingTestTitle         = "Scholarship Guide"
	groundingTestBody          = "The deadline is March 15, 2027."
	groundingTestContentType   = "guide"
	groundingTestArgBody       = "body"
	groundingTestArgType       = "content_type"
	groundingTestArgFieldVals  = "field_values"
	groundingTestStatusDraft   = "draft"
	groundingTestSlug          = "test"
)

func groundingProvenanceBag() map[string]any {
	return map[string]any{
		"_ai_provenance": map[string]any{
			"intel_record_id": groundingTestIntelRecordID,
			"entity_type":     groundingTestEntityType,
		},
	}
}

func captureCreateDraftDeps(t *testing.T, verifier ContentGroundingVerifier) (*ToolDeps, *ContentCreateInput) {
	t.Helper()

	captured := &ContentCreateInput{}

	deps := &ToolDeps{
		ContentCreator: func(_ context.Context, input ContentCreateInput) (ContentCreateRow, error) {
			*captured = input

			return ContentCreateRow{
				ID:          mustUUID(t, "00000000-0000-0000-0000-000000000001"),
				Title:       input.Title,
				Slug:        "test-draft",
				Status:      groundingTestStatusDraft,
				ContentType: input.ContentType,
				AuthorID:    input.AuthorID,
			}, nil
		},
		HITL:                     &stubHITLStore{},
		ContentGroundingVerifier: verifier,
	}

	return deps, captured
}

func TestCreateDraft_GroundingVerdictRidesFieldValues(t *testing.T) {
	t.Parallel()

	verifier := &stubGroundingVerifier{verdict: groundingTestVerdict()}
	deps, captured := captureCreateDraftDeps(t, verifier)

	args := map[string]any{
		systemOneTestKeyTitle:     groundingTestTitle,
		groundingTestArgBody:      groundingTestBody,
		groundingTestArgType:      groundingTestContentType,
		groundingTestArgFieldVals: groundingProvenanceBag(),
	}
	argsJSON, _ := json.Marshal(args)

	handler := ContentCreateDraftHandler(deps)
	callingUser := mustUUID(t, "00000000-0000-0000-0000-000000000099")

	tr, err := handler(t.Context(), argsJSON, callingUser)
	if err != nil {
		t.Fatalf("handler: %v", err)
	}

	if !verifier.called {
		t.Fatal("verifier must run for intel-grounded writes")
	}

	if verifier.lastInput.IntelRecordID.String() != groundingTestIntelRecordID {
		t.Fatalf("record id = %q, want %q", verifier.lastInput.IntelRecordID.String(), groundingTestIntelRecordID)
	}

	// The verdict must ride the same field_values write — no second write.
	var bag map[string]any
	if err := json.Unmarshal(captured.FieldValues, &bag); err != nil {
		t.Fatalf("unmarshal field values: %v", err)
	}

	groundingRaw, ok := bag["_grounding"]
	if !ok {
		t.Fatal("_grounding system key missing from written field_values")
	}

	groundingMap, ok := groundingRaw.(map[string]any)
	if !ok {
		t.Fatalf("_grounding is %T, want object", groundingRaw)
	}

	if groundingMap["severity"] != "clean" {
		t.Fatalf("severity = %v, want clean", groundingMap["severity"])
	}

	// Response telemetry present.
	var out map[string]any
	if err := json.Unmarshal([]byte(tr.Content), &out); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	groundingOut, ok := out["grounding"].(map[string]any)
	if !ok {
		t.Fatal("response missing grounding telemetry object")
	}

	if groundingOut["verified"] != true || groundingOut["severity"] != "clean" {
		t.Fatalf("grounding telemetry = %v", groundingOut)
	}
}

func TestCreateDraft_NoProvenanceSkipsVerification(t *testing.T) {
	t.Parallel()

	verifier := &stubGroundingVerifier{verdict: groundingTestVerdict()}
	deps, captured := captureCreateDraftDeps(t, verifier)

	args := map[string]any{
		systemOneTestKeyTitle: "Plain Guide",
		groundingTestArgBody:  "No intel linkage here.",
		groundingTestArgType:  groundingTestContentType,
	}
	argsJSON, _ := json.Marshal(args)

	handler := ContentCreateDraftHandler(deps)
	callingUser := mustUUID(t, "00000000-0000-0000-0000-000000000099")

	if _, err := handler(t.Context(), argsJSON, callingUser); err != nil {
		t.Fatalf("handler: %v", err)
	}

	if verifier.called {
		t.Fatal("verifier must not run without intel provenance")
	}

	var bag map[string]any
	if err := json.Unmarshal(captured.FieldValues, &bag); err != nil {
		t.Fatalf("unmarshal field values: %v", err)
	}

	if _, ok := bag["_grounding"]; ok {
		t.Fatal("_grounding must not appear on unverified writes")
	}
}

func TestCreateDraft_VerifierFailureIsFailOpen(t *testing.T) {
	t.Parallel()

	verifier := &stubGroundingVerifier{err: errors.New("provider transport reset")}
	deps, captured := captureCreateDraftDeps(t, verifier)

	args := map[string]any{
		systemOneTestKeyTitle:     groundingTestTitle,
		groundingTestArgBody:      groundingTestBody,
		groundingTestArgType:      groundingTestContentType,
		groundingTestArgFieldVals: groundingProvenanceBag(),
	}
	argsJSON, _ := json.Marshal(args)

	handler := ContentCreateDraftHandler(deps)
	callingUser := mustUUID(t, "00000000-0000-0000-0000-000000000099")

	tr, err := handler(t.Context(), argsJSON, callingUser)
	if err != nil {
		t.Fatalf("handler must succeed despite verifier failure: %v", err)
	}

	if tr.Status != ToolCallStatusHITLQueued && tr.Status != "" && tr.Status != ToolCallStatusSuccess {
		t.Fatalf("unexpected status %q", tr.Status)
	}

	var bag map[string]any
	if err := json.Unmarshal(captured.FieldValues, &bag); err != nil {
		t.Fatalf("unmarshal field values: %v", err)
	}

	if _, ok := bag["_grounding"]; ok {
		t.Fatal("failure is never evidence — no verdict may be written on the fail-open path")
	}
}

func TestCreateDraft_UnverifiedOutcomeLeavesNoVerdict(t *testing.T) {
	t.Parallel()

	verifier := &stubGroundingVerifier{verdict: &ContentGroundingVerdict{Verified: false}}
	deps, captured := captureCreateDraftDeps(t, verifier)

	args := map[string]any{
		systemOneTestKeyTitle:     groundingTestTitle,
		groundingTestArgBody:      groundingTestBody,
		groundingTestArgType:      groundingTestContentType,
		groundingTestArgFieldVals: groundingProvenanceBag(),
	}
	argsJSON, _ := json.Marshal(args)

	handler := ContentCreateDraftHandler(deps)
	callingUser := mustUUID(t, "00000000-0000-0000-0000-000000000099")

	if _, err := handler(t.Context(), argsJSON, callingUser); err != nil {
		t.Fatalf("handler: %v", err)
	}

	var bag map[string]any
	if err := json.Unmarshal(captured.FieldValues, &bag); err != nil {
		t.Fatalf("unmarshal field values: %v", err)
	}

	if _, ok := bag["_grounding"]; ok {
		t.Fatal("unverified outcome must not persist a verdict")
	}
}

func TestContentCreate_GroundingVerdictInResponse(t *testing.T) {
	t.Parallel()

	verifier := &stubGroundingVerifier{verdict: groundingTestVerdict()}

	var capturedInput ContentCreateInput

	deps := &ToolDeps{
		ContentCreator: func(_ context.Context, input ContentCreateInput) (ContentCreateRow, error) {
			capturedInput = input

			return ContentCreateRow{
				ID:          mustUUID(t, "00000000-0000-0000-0000-000000000001"),
				Title:       input.Title,
				Slug:        groundingTestSlug,
				Status:      groundingTestStatusDraft,
				ContentType: input.ContentType,
			}, nil
		},
		ContentGroundingVerifier: verifier,
	}

	args := map[string]any{
		systemOneTestKeyTitle:     groundingTestTitle,
		groundingTestArgBody:      groundingTestBody,
		groundingTestArgType:      groundingTestContentType,
		"author_id":               "00000000-0000-0000-0000-0000000000ff",
		groundingTestArgFieldVals: groundingProvenanceBag(),
	}
	argsJSON, _ := json.Marshal(args)

	handler := ContentCreateHandler(deps)
	callingUser := mustUUID(t, "00000000-0000-0000-0000-000000000099")

	tr, err := handler(t.Context(), argsJSON, callingUser)
	if err != nil {
		t.Fatalf("handler: %v", err)
	}

	if !verifier.called {
		t.Fatal("verifier must run for intel-grounded create")
	}

	var out map[string]any
	if err := json.Unmarshal([]byte(tr.Content), &out); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if _, ok := out["grounding"]; !ok {
		t.Fatal("create response missing grounding telemetry")
	}

	var bag map[string]any
	if err := json.Unmarshal(capturedInput.FieldValues, &bag); err != nil {
		t.Fatalf("unmarshal field values: %v", err)
	}

	if _, ok := bag["_grounding"]; !ok {
		t.Fatal("verdict must ride the create field_values write")
	}
}
