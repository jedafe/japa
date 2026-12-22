package extractassist

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/extriple"
	"github.com/valkey-io/valkey-go"
	"github.com/valkey-io/valkey-go/valkeycompat"
)

type fakeSettings map[string]any

func (s fakeSettings) GetStringOr(_ context.Context, key, fallback string) string {
	if v, ok := s[key].(string); ok {
		return v
	}

	return fallback
}

func (s fakeSettings) GetFloatOr(_ context.Context, key string, fallback float64) float64 {
	if v, ok := s[key].(float64); ok {
		return v
	}

	return fallback
}

func (s fakeSettings) GetIntOr(_ context.Context, key string, fallback int) int {
	if v, ok := s[key].(int); ok {
		return v
	}

	return fallback
}

type fakeDispatcher struct {
	calls       int
	respond     func(req ai.SystemOneRequest) (ai.SystemOneResponse, error)
	lastRequest ai.SystemOneRequest
}

func (d *fakeDispatcher) DispatchSystemOne(_ context.Context, category string, req ai.SystemOneRequest) (ai.SystemOneResponse, error) {
	d.calls++
	d.lastRequest = req

	if category != classificationCategory {
		return ai.SystemOneResponse{}, errors.New("unexpected category")
	}

	if d.respond != nil {
		return d.respond(req)
	}

	return ai.SystemOneResponse{}, errors.New("no response configured")
}

func assistTestSettings() fakeSettings {
	return fakeSettings{
		"intel.extraction_assist_backend":     BackendSystemOne,
		"intel.extraction_assist_timeout_ms":  1000,
		"intel.extraction_assist_max_records": 3,
		"intel.extraction_assist_max_fields":  8,
		"intel.extraction_confidence_review":  0.50,
	}
}

func triple(value any, confidence float64, evidence string) extriple.Triple {
	return extriple.Triple{Value: value, Confidence: confidence, Evidence: &evidence}
}

func scholarshipExtraction() extriple.Extraction {
	return extriple.Extraction{
		scholarshipTitleField:     triple("Example Scholarship", 0.95, "The Example Scholarship is fully funded"),
		scholarshipStudyModeField: triple(scholarshipStudyModeOnline, 0.90, "Study mode is online"),
	}
}

const scholarshipSource = "The Example Scholarship is fully funded. Study mode is online. Applications open in May."

const (
	scholarshipTitleField      = "title"
	scholarshipStudyModeField  = "study_mode"
	scholarshipStudyModeOnline = "online"
)

func responseForFields(support, recordTrust float64, enumChoice string, enumProbability float64) func(ai.SystemOneRequest) (ai.SystemOneResponse, error) {
	return func(req ai.SystemOneRequest) (ai.SystemOneResponse, error) {
		answers := make(map[string]ai.SystemOneAnswer, len(req.Questions))

		for name, question := range req.Questions {
			switch question.Type {
			case ai.SystemOneQuestionTypeNoul:
				probability := support
				if name == recordTrustQuestion {
					probability = recordTrust
				}

				answers[name] = ai.SystemOneAnswer{Type: ai.SystemOneQuestionTypeNoul, Noul: &probability}
			case ai.SystemOneQuestionTypeChoice:
				choice := enumChoice
				if choice == "" {
					choice = scholarshipStudyModeOnline
				}

				probability := enumProbability
				answers[name] = ai.SystemOneAnswer{
					Type:          ai.SystemOneQuestionTypeChoice,
					Choice:        choice,
					Confidence:    &probability,
					Probabilities: map[string]float64{choice: probability},
				}
			}
		}

		return ai.SystemOneResponse{
			Model:        "jev-test",
			ProviderName: "typesafe-test",
			ProviderRef:  "req-test",
			Answers:      answers,
			Usage:        ai.SystemOneUsage{InputTokens: 123, OutputTokens: 0, TotalTokens: 123},
		}, nil
	}
}

func newAssessor(dispatcher Dispatcher) *Assessor {
	return NewAssessor(dispatcher, assistTestSettings(), nil)
}

func TestAssessPassLeavesConfidenceAndReviewUnchanged(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.91, 0.93, scholarshipStudyModeOnline, 0.88)}
	assessor := newAssessor(dispatcher)

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, scholarshipExtraction())
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	if !out.Assessed {
		t.Fatal("expected assessed outcome")
	}

	if out.RequiresReview {
		t.Fatalf("RequiresReview = true, reasons %v", out.ReviewReasons)
	}

	if got := out.Extraction[scholarshipTitleField].Confidence; got != 0.95 {
		t.Errorf("title confidence = %v, want unchanged 0.95", got)
	}

	if out.ConfidenceOverall != out.OriginalOverall {
		t.Errorf("overall = %v, want original %v", out.ConfidenceOverall, out.OriginalOverall)
	}

	if dispatcher.calls != 1 {
		t.Errorf("dispatcher calls = %d, want 1", dispatcher.calls)
	}
}

func TestAssessContradictedSupportCapsConfidenceAndRequiresReview(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.10, 0.90, scholarshipStudyModeOnline, 0.90)}
	assessor := newAssessor(dispatcher)

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, scholarshipExtraction())
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	if !out.RequiresReview {
		t.Fatal("expected review routing")
	}

	if got := out.Extraction[scholarshipTitleField].Confidence; got != contradictedConfidenceCap {
		t.Errorf("title confidence = %v, want cap %v", got, contradictedConfidenceCap)
	}

	if !containsReason(out.ReviewReasons, "support_contradicted:title") {
		t.Errorf("reasons %v missing support_contradicted:title", out.ReviewReasons)
	}

	if len(out.Assessment.Fields) == 0 || !containsString(out.Assessment.Fields[0].Flags, flagSupportContradicted) {
		t.Errorf("field flags missing contradiction: %+v", out.Assessment.Fields)
	}
}

func TestAssessEvidenceAbsentFromSourceIsDeterministicViolation(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.90, 0.90, scholarshipStudyModeOnline, 0.90)}
	assessor := newAssessor(dispatcher)

	extraction := extriple.Extraction{
		scholarshipTitleField: triple("Example Scholarship", 0.95, "This exact sentence is not in the source"),
	}

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, extraction)
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	if !out.RequiresReview {
		t.Fatal("expected review routing")
	}

	if _, exists := dispatcher.lastRequest.Questions[fieldQuestionName(0, supportQuestionSuffix)]; exists {
		t.Fatal("support question should be omitted when provenance fails deterministically")
	}

	if !containsReason(out.ReviewReasons, "evidence_not_in_source:title") {
		t.Errorf("reasons %v missing evidence_not_in_source:title", out.ReviewReasons)
	}

	if got := out.Extraction[scholarshipTitleField].Confidence; got != contradictedConfidenceCap {
		t.Errorf("confidence = %v, want cap %v", got, contradictedConfidenceCap)
	}
}

func TestAssessUncertainRequiredFieldRequiresReview(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.50, 0.90, scholarshipStudyModeOnline, 0.90)}
	assessor := newAssessor(dispatcher)

	extraction := extriple.Extraction{
		scholarshipTitleField: triple("Example Scholarship", 0.95, "The Example Scholarship is fully funded"),
	}

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, extraction)
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	if !out.RequiresReview {
		t.Fatal("expected required-field uncertainty to route review")
	}

	if got := out.Extraction[scholarshipTitleField].Confidence; got != uncertainConfidenceCap {
		t.Errorf("confidence = %v, want cap %v", got, uncertainConfidenceCap)
	}
}

func TestAssessUncertainOptionalFieldDoesNotForceReview(t *testing.T) {
	t.Parallel()

	// Title support stays decisive while the optional study_mode field is in
	// the uncertain middle. The capped optional field lowers the mean but not
	// below the review threshold, so it does not force review by itself.
	dispatcher := &fakeDispatcher{respond: func(req ai.SystemOneRequest) (ai.SystemOneResponse, error) {
		answers := make(map[string]ai.SystemOneAnswer, len(req.Questions))
		for name, question := range req.Questions {
			switch question.Type {
			case ai.SystemOneQuestionTypeNoul:
				probability := 0.90
				if instructions, ok := question.Instructions.(string); ok && strings.Contains(instructions, `"study_mode"`) {
					probability = 0.50
				}

				answers[name] = ai.SystemOneAnswer{Type: ai.SystemOneQuestionTypeNoul, Noul: &probability}
			case ai.SystemOneQuestionTypeChoice:
				probability := 0.90
				answers[name] = ai.SystemOneAnswer{Type: ai.SystemOneQuestionTypeChoice, Choice: scholarshipStudyModeOnline, Confidence: &probability, Probabilities: map[string]float64{scholarshipStudyModeOnline: probability}}
			}
		}

		return ai.SystemOneResponse{Model: "jev-test", ProviderName: "typesafe-test", Answers: answers, Usage: ai.SystemOneUsage{InputTokens: 10, TotalTokens: 10}}, nil
	}}
	assessor := newAssessor(dispatcher)

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, scholarshipExtraction())
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	if out.RequiresReview {
		t.Fatalf("optional uncertainty forced review: %v", out.ReviewReasons)
	}

	if got := out.Extraction[scholarshipStudyModeField].Confidence; got != uncertainConfidenceCap {
		t.Errorf("confidence = %v, want cap %v", got, uncertainConfidenceCap)
	}
}

func TestAssessOptionalUncertaintyCanCrossConfidenceReviewThreshold(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.50, 0.90, scholarshipStudyModeOnline, 0.90)}
	assessor := newAssessor(dispatcher)
	extraction := extriple.Extraction{
		scholarshipStudyModeField: triple(scholarshipStudyModeOnline, 0.90, "Study mode is online"),
	}

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, extraction)
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	if !out.RequiresReview || !containsReason(out.ReviewReasons, reasonConfidenceCross) {
		t.Fatalf("expected confidence-threshold review, reasons %v", out.ReviewReasons)
	}

	if containsReason(out.ReviewReasons, "support_uncertain:study_mode") {
		t.Fatalf("optional uncertainty created direct review pressure: %v", out.ReviewReasons)
	}
}

func TestAssessNeverRewritesValuesOrEvidence(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.10, 0.10, "part_time", 0.90)}
	assessor := newAssessor(dispatcher)
	extraction := scholarshipExtraction()

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, extraction)
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	for field, original := range extraction {
		adjusted := out.Extraction[field]
		if adjusted.Value != original.Value {
			t.Errorf("%s value rewritten: got %#v want %#v", field, adjusted.Value, original.Value)
		}

		if adjusted.Evidence == nil || original.Evidence == nil || *adjusted.Evidence != *original.Evidence {
			t.Errorf("%s evidence rewritten", field)
		}
	}
}

func TestAssessNeverRaisesExtractorConfidence(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.10, 0.90, scholarshipStudyModeOnline, 0.90)}
	assessor := newAssessor(dispatcher)
	extraction := extriple.Extraction{
		scholarshipTitleField: triple("Example Scholarship", 0.10, "The Example Scholarship is fully funded"),
	}

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, extraction)
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	if got := out.Extraction[scholarshipTitleField].Confidence; got != 0.10 {
		t.Errorf("confidence = %v, want original lower confidence preserved", got)
	}
}

func TestAssessDecisiveEnumMismatchRequiresReview(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.90, 0.90, "part_time", 0.91)}
	assessor := newAssessor(dispatcher)

	extraction := extriple.Extraction{
		scholarshipStudyModeField: triple(scholarshipStudyModeOnline, 0.90, "Study mode is online"),
	}

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, extraction)
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	if !out.RequiresReview {
		t.Fatal("expected enum mismatch to route review")
	}

	if !containsReason(out.ReviewReasons, "enum_mismatch:study_mode") {
		t.Errorf("reasons %v missing enum_mismatch:study_mode", out.ReviewReasons)
	}

	if got := out.Extraction[scholarshipStudyModeField].Confidence; got != contradictedConfidenceCap {
		t.Errorf("confidence = %v, want cap %v", got, contradictedConfidenceCap)
	}
}

func TestAssessUncertainRequiredEnumDoesNotForceReviewByItself(t *testing.T) {
	t.Parallel()

	// pathway_type is a required enum, but an uncertain enum alternative is
	// diagnostic pressure only. It lowers confidence; it must not create a
	// direct review reason unless another contradiction or the overall
	// confidence crossing rule applies.
	dispatcher := &fakeDispatcher{respond: responseForFields(0.90, 0.90, "bridging_exam", 0.50)}
	assessor := newAssessor(dispatcher)
	extraction := extriple.Extraction{
		"regulatory_body": triple("Medical Council", 0.95, "The Medical Council regulates doctors"),
		"pathway_type":    triple("direct", 0.90, "Doctors use direct recognition"),
	}
	source := "The Medical Council regulates doctors. Doctors use direct recognition."

	out, err := assessor.Assess(t.Context(), schemas.CredentialPathway, "https://example.com/pathway", source, extraction)
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	if out.RequiresReview {
		t.Fatalf("uncertain enum forced review by itself: %v", out.ReviewReasons)
	}

	if containsReason(out.ReviewReasons, "enum_uncertain:pathway_type") {
		t.Fatalf("enum_uncertain became a direct review reason: %v", out.ReviewReasons)
	}

	if got := out.Extraction["pathway_type"].Confidence; got != uncertainConfidenceCap {
		t.Errorf("confidence = %v, want cap %v", got, uncertainConfidenceCap)
	}
}

func TestAssessLowRecordTrustRequiresReview(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.90, 0.10, scholarshipStudyModeOnline, 0.90)}
	assessor := newAssessor(dispatcher)

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, scholarshipExtraction())
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	if !out.RequiresReview || !containsReason(out.ReviewReasons, reasonRecordLowTrust) {
		t.Fatalf("expected record_low_trust review, reasons %v", out.ReviewReasons)
	}
}

func TestAssessDisabledDoesNotDispatch(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.10, 0.10, "part_time", 0.90)}
	settings := assistTestSettings()
	settings["intel.extraction_assist_backend"] = BackendOff
	assessor := NewAssessor(dispatcher, settings, nil)

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, scholarshipExtraction())
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	if out.Assessed || dispatcher.calls != 0 {
		t.Fatalf("disabled assessor dispatched or assessed: assessed=%v calls=%d", out.Assessed, dispatcher.calls)
	}
}

func TestAssessProviderFailureReturnsBaselineAndError(t *testing.T) {
	t.Parallel()

	providerErr := errors.New("typed backend down")
	dispatcher := &fakeDispatcher{respond: func(ai.SystemOneRequest) (ai.SystemOneResponse, error) {
		return ai.SystemOneResponse{}, providerErr
	}}
	assessor := newAssessor(dispatcher)

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, scholarshipExtraction())
	if !errors.Is(err, providerErr) {
		t.Fatalf("err = %v, want provider error", err)
	}

	if out.Assessed {
		t.Fatal("failed assessment marked assessed")
	}

	if got := out.Extraction[scholarshipTitleField].Confidence; got != 0.95 {
		t.Errorf("baseline confidence = %v, want unchanged 0.95", got)
	}
}

func TestAssessRejectsUnsupportedEnumChoice(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.90, 0.90, "not_an_enum", 0.90)}
	assessor := newAssessor(dispatcher)

	extraction := extriple.Extraction{
		scholarshipStudyModeField: triple(scholarshipStudyModeOnline, 0.90, "Study mode is online"),
	}

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, extraction)
	if err == nil {
		t.Fatal("unsupported enum choice accepted")
	}

	if out.Assessed {
		t.Fatal("invalid assessment marked assessed")
	}
}

func TestAssessCacheHitAvoidsSecondProviderCall(t *testing.T) {
	t.Parallel()

	mr := miniredis.RunT(t)

	vk, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{mr.Addr()}, DisableCache: true})
	if err != nil {
		t.Fatalf("valkey.NewClient: %v", err)
	}
	defer vk.Close()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.91, 0.93, scholarshipStudyModeOnline, 0.88)}
	assessor := NewAssessor(dispatcher, assistTestSettings(), valkeycompat.NewAdapter(vk))

	first, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, scholarshipExtraction())
	if err != nil {
		t.Fatalf("first Assess: %v", err)
	}

	dispatcher.respond = func(ai.SystemOneRequest) (ai.SystemOneResponse, error) {
		return ai.SystemOneResponse{}, errors.New("must not be called")
	}

	second, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, scholarshipExtraction())
	if err != nil {
		t.Fatalf("second Assess: %v", err)
	}

	if dispatcher.calls != 1 {
		t.Errorf("dispatcher calls = %d, want 1", dispatcher.calls)
	}

	if !first.Assessed || !second.Assessed || !second.Assessment.CacheHit {
		t.Errorf("cache state first=%v second=%v hit=%v", first.Assessed, second.Assessed, second.Assessment.CacheHit)
	}
}

func TestDiagnosticBlobsShape(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.10, 0.90, scholarshipStudyModeOnline, 0.90)}
	assessor := newAssessor(dispatcher)

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, scholarshipExtraction())
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	confidenceBlob, evidenceBlob, err := out.DiagnosticBlobs()
	if err != nil {
		t.Fatalf("DiagnosticBlobs: %v", err)
	}

	var confidence map[string]any
	if err := json.Unmarshal(confidenceBlob, &confidence); err != nil {
		t.Fatalf("confidence JSON: %v", err)
	}

	if confidence["schema"] != MetadataSchemaVersion || confidence["requires_review"] != true {
		t.Errorf("unexpected confidence diagnostic: %v", confidence)
	}

	var evidence map[string]any
	if err := json.Unmarshal(evidenceBlob, &evidence); err != nil {
		t.Fatalf("evidence JSON: %v", err)
	}

	fields, ok := evidence["fields"].(map[string]any)
	if !ok || fields[scholarshipTitleField] == nil {
		t.Fatalf("evidence fields missing title: %v", evidence)
	}
}

func TestNormalizeEvidenceTextMatchesCaseUnicodeAndWhitespace(t *testing.T) {
	t.Parallel()

	source := normalizeEvidenceText("  THE   Example\u00a0Scholarship\nis fully funded  ")
	evidence := normalizeEvidenceText("the example scholarship   is fully funded")

	if !strings.Contains(source, evidence) {
		t.Fatalf("normalized evidence %q not found in source %q", evidence, source)
	}
}

func containsReason(values []string, want string) bool {
	return containsString(values, want)
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}

	return false
}

func TestAssessCacheHitRecomputesThresholdDecisions(t *testing.T) {
	t.Parallel()

	mr := miniredis.RunT(t)

	vk, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{mr.Addr()}, DisableCache: true})
	if err != nil {
		t.Fatalf("valkey.NewClient: %v", err)
	}
	defer vk.Close()

	settings := assistTestSettings()
	settings["intel.extraction_confidence_review"] = 0.40
	settings["intel.extraction_assist_support_threshold"] = 0.65
	settings["intel.extraction_assist_contradict_threshold"] = 0.35

	dispatcher := &fakeDispatcher{respond: responseForFields(0.50, 0.90, scholarshipStudyModeOnline, 0.90)}
	assessor := NewAssessor(dispatcher, settings, valkeycompat.NewAdapter(vk))
	extraction := extriple.Extraction{
		scholarshipStudyModeField: triple(scholarshipStudyModeOnline, 0.90, "Study mode is online"),
	}

	first, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, extraction)
	if err != nil {
		t.Fatalf("first Assess: %v", err)
	}

	if first.RequiresReview {
		t.Fatalf("initial middle-band optional judgment reviewed: %v", first.ReviewReasons)
	}

	// Thresholds are operational controls. A cached raw judgment must be
	// reinterpreted under the current pair rather than freezing the flags
	// from the original assessment.
	settings["intel.extraction_assist_support_threshold"] = 0.90
	settings["intel.extraction_assist_contradict_threshold"] = 0.60

	second, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, extraction)
	if err != nil {
		t.Fatalf("second Assess: %v", err)
	}

	if dispatcher.calls != 1 {
		t.Fatalf("dispatcher calls = %d, want cached single call", dispatcher.calls)
	}

	if !second.Assessment.CacheHit {
		t.Fatal("second assessment did not use cache")
	}

	if !second.RequiresReview || !containsReason(second.ReviewReasons, "support_contradicted:study_mode") {
		t.Errorf("cached threshold recomputation outcome review=%v reasons=%v", second.RequiresReview, second.ReviewReasons)
	}
}

func TestAssessmentBudgetSharesHotReloadableLimit(t *testing.T) {
	t.Parallel()

	budget := NewAssessmentBudget()
	if !budget.TryAcquire(1) {
		t.Fatal("first assessment slot was not acquired")
	}

	if budget.TryAcquire(1) {
		t.Fatal("second assessment slot exceeded limit 1")
	}

	// Limits are evaluated on each acquire so a hot-increased rollout cap can
	// use the remaining room in the same document.
	if !budget.TryAcquire(2) {
		t.Fatal("hot-increased limit did not expose second slot")
	}
}

func TestSelectFieldsHonorsSchemaOrderAndCap(t *testing.T) {
	t.Parallel()

	settings := assistTestSettings()
	settings["intel.extraction_assist_max_fields"] = 1
	assessor := NewAssessor(&fakeDispatcher{}, settings, nil)

	selected := selectFields(schemas.Scholarship, scholarshipExtraction(), normalizeEvidenceText(scholarshipSource), assessor.config(t.Context()))
	if len(selected) != 1 {
		t.Fatalf("selected fields = %d, want 1", len(selected))
	}

	if selected[0].spec.Name != scholarshipTitleField {
		t.Errorf("selected field = %q, want schema-first non-null title", selected[0].spec.Name)
	}
}

func TestInvalidThresholdPairFallsBackTogether(t *testing.T) {
	t.Parallel()

	settings := assistTestSettings()
	settings["intel.extraction_assist_support_threshold"] = 0.20
	settings["intel.extraction_assist_contradict_threshold"] = 0.80
	assessor := NewAssessor(&fakeDispatcher{}, settings, nil)

	cfg := assessor.config(t.Context())
	if cfg.supportThreshold != defaultSupportThresh || cfg.contradictThresh != defaultContradictThresh {
		t.Errorf("invalid pair = %v/%v, want defaults %v/%v", cfg.supportThreshold, cfg.contradictThresh, defaultSupportThresh, defaultContradictThresh)
	}
}

func TestAssessRejectsOutOfRangeSupportProbability(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: responseForFields(1.5, 0.90, scholarshipStudyModeOnline, 0.90)}
	assessor := newAssessor(dispatcher)

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, scholarshipExtraction())
	if err == nil {
		t.Fatal("out-of-range support probability accepted")
	}

	if out.Assessed {
		t.Fatal("malformed judgment marked assessed")
	}
}

func TestAssessRejectsMissingEnumProbability(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: func(req ai.SystemOneRequest) (ai.SystemOneResponse, error) {
		resp, err := responseForFields(0.90, 0.90, scholarshipStudyModeOnline, 0.90)(req)
		if err != nil {
			return resp, err
		}

		for name, answer := range resp.Answers {
			if answer.Type == ai.SystemOneQuestionTypeChoice {
				answer.Probabilities = map[string]float64{"part_time": 0.9}
				resp.Answers[name] = answer
			}
		}

		return resp, nil
	}}
	assessor := newAssessor(dispatcher)

	extraction := extriple.Extraction{
		scholarshipStudyModeField: triple(scholarshipStudyModeOnline, 0.90, "Study mode is online"),
	}

	out, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, extraction)
	if err == nil {
		t.Fatal("missing selected enum probability accepted")
	}

	if out.Assessed {
		t.Fatal("malformed judgment marked assessed")
	}
}

func mutateCachedAssessment(t *testing.T, rdb valkeycompat.Cmdable, key string, mutate func(*judgmentCacheEntry)) {
	t.Helper()

	raw, err := rdb.Get(t.Context(), key).Result()
	if err != nil {
		t.Fatalf("load cached judgment: %v", err)
	}

	var entry judgmentCacheEntry
	if err := json.Unmarshal([]byte(raw), &entry); err != nil {
		t.Fatalf("cached judgment JSON: %v", err)
	}

	mutate(&entry)

	mutated, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("marshal mutated judgment: %v", err)
	}

	if err := rdb.Set(t.Context(), key, string(mutated), 0).Err(); err != nil {
		t.Fatalf("write mutated judgment: %v", err)
	}
}

func TestAssessCacheRejectsStructurallyInvalidJudgments(t *testing.T) {
	t.Parallel()

	mr := miniredis.RunT(t)

	vk, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{mr.Addr()}, DisableCache: true})
	if err != nil {
		t.Fatalf("valkey.NewClient: %v", err)
	}
	defer vk.Close()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.91, 0.93, scholarshipStudyModeOnline, 0.88)}
	assessor := NewAssessor(dispatcher, assistTestSettings(), valkeycompat.NewAdapter(vk))
	extraction := extriple.Extraction{
		scholarshipStudyModeField: triple(scholarshipStudyModeOnline, 0.90, "Study mode is online"),
	}

	if _, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, extraction); err != nil {
		t.Fatalf("seed Assess: %v", err)
	}

	key := assessmentCacheKey(schemas.Scholarship.EntityType, assessor.cacheModelIdentity(runtimeConfig{}), "https://example.com/scholarship", scholarshipSource, extraction)
	rdb := valkeycompat.NewAdapter(vk)

	assertRefetched := func(label string, mutate func(*judgmentCacheEntry)) {
		t.Helper()

		callsBefore := dispatcher.calls

		mutateCachedAssessment(t, rdb, key, mutate)

		out, assessErr := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, extraction)
		if assessErr != nil {
			t.Fatalf("%s: Assess after cache mutation: %v", label, assessErr)
		}

		if dispatcher.calls != callsBefore+1 {
			t.Errorf("%s: dispatcher calls = %d, want %d", label, dispatcher.calls, callsBefore+1)
		}

		if out.Assessment == nil || out.Assessment.CacheHit {
			t.Errorf("%s: invalid cached judgment reused", label)
		}
	}

	assertRefetched("record trust out of range", func(entry *judgmentCacheEntry) {
		invalid := 1.5
		entry.RecordTrustProbability = &invalid
	})
	assertRefetched("support out of range", func(entry *judgmentCacheEntry) {
		invalid := -0.1
		entry.Fields[0].SupportProbability = &invalid
	})
	assertRefetched("enum choice unsupported", func(entry *judgmentCacheEntry) {
		invalid := "not_an_enum"
		entry.Fields[0].EnumChoice = &invalid
	})
	assertRefetched("enum probability out of range", func(entry *judgmentCacheEntry) {
		invalid := 1.5
		entry.Fields[0].EnumChoiceProbability = &invalid
	})
}

func TestAssessCacheDoesNotReuseDifferentBoundedInput(t *testing.T) {
	t.Parallel()

	mr := miniredis.RunT(t)

	vk, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{mr.Addr()}, DisableCache: true})
	if err != nil {
		t.Fatalf("valkey.NewClient: %v", err)
	}
	defer vk.Close()

	settings := assistTestSettings()
	settings["intel.extraction_assist_max_evidence_chars"] = 200
	dispatcher := &fakeDispatcher{respond: responseForFields(0.91, 0.93, scholarshipStudyModeOnline, 0.88)}
	assessor := NewAssessor(dispatcher, settings, valkeycompat.NewAdapter(vk))

	longEvidence := strings.Repeat("Study mode is online. ", 30)
	source := "The Example Scholarship is fully funded. " + longEvidence
	extraction := extriple.Extraction{
		scholarshipStudyModeField: triple(scholarshipStudyModeOnline, 0.90, longEvidence),
	}

	if _, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", source, extraction); err != nil {
		t.Fatalf("first Assess: %v", err)
	}

	// The cache key intentionally stays stable across rollout-cap changes, so
	// structural validation of the cached bounded input is what prevents a
	// judgment made over a different truncation from being reused.
	settings["intel.extraction_assist_max_evidence_chars"] = 400

	second, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", source, extraction)
	if err != nil {
		t.Fatalf("second Assess: %v", err)
	}

	if dispatcher.calls != 2 {
		t.Errorf("dispatcher calls = %d, want 2 after bounded input changed", dispatcher.calls)
	}

	if second.Assessment == nil || second.Assessment.CacheHit {
		t.Error("changed bounded input incorrectly reused cache")
	}
}

func TestAssessCacheDoesNotReuseChangedEnumOptions(t *testing.T) {
	t.Parallel()

	mr := miniredis.RunT(t)

	vk, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{mr.Addr()}, DisableCache: true})
	if err != nil {
		t.Fatalf("valkey.NewClient: %v", err)
	}
	defer vk.Close()

	dispatcher := &fakeDispatcher{respond: responseForFields(0.91, 0.93, scholarshipStudyModeOnline, 0.88)}
	assessor := NewAssessor(dispatcher, assistTestSettings(), valkeycompat.NewAdapter(vk))
	extraction := extriple.Extraction{
		scholarshipStudyModeField: triple(scholarshipStudyModeOnline, 0.90, "Study mode is online"),
	}

	if _, err := assessor.Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, extraction); err != nil {
		t.Fatalf("first Assess: %v", err)
	}

	narrowed := schemas.Scholarship

	narrowed.Fields = append([]schemas.FieldSpec(nil), schemas.Scholarship.Fields...)
	for i := range narrowed.Fields {
		if narrowed.Fields[i].Name == scholarshipStudyModeField {
			narrowed.Fields[i].EnumValues = []string{scholarshipStudyModeOnline, "hybrid"}
		}
	}

	second, err := assessor.Assess(t.Context(), narrowed, "https://example.com/scholarship", scholarshipSource, extraction)
	if err != nil {
		t.Fatalf("second Assess: %v", err)
	}

	if dispatcher.calls != 2 {
		t.Fatalf("dispatcher calls = %d, want refetch after enum option change", dispatcher.calls)
	}

	if second.Assessment == nil || second.Assessment.CacheHit {
		t.Fatal("cached judgment reused despite changed enum options")
	}
}

//nolint:gocyclo // assertion-heavy typed-request contract test.
func TestBuildSystemOneRequestShapeOmitsFullSource(t *testing.T) {
	t.Parallel()

	settings := assistTestSettings()
	assessor := NewAssessor(&fakeDispatcher{}, settings, nil)
	cfg := assessor.config(t.Context())
	fields := selectFields(schemas.Scholarship, scholarshipExtraction(), normalizeEvidenceText(scholarshipSource), cfg)
	req := buildSystemOneRequest(schemas.Scholarship, "https://example.com/scholarship", fields, cfg)

	state, ok := req.State.(map[string]any)
	if !ok {
		t.Fatalf("state type = %T", req.State)
	}

	if _, exists := state["source_text"]; exists {
		t.Fatal("full source text leaked into typed judgment state")
	}

	if state["entity_type"] != schemas.EntityTypeScholarship || state["source_url"] != "https://example.com/scholarship" {
		t.Errorf("unexpected state identity: %v", state)
	}

	stateFields, ok := state["fields"].([]map[string]any)
	if !ok || len(stateFields) != len(fields) {
		t.Fatalf("state fields = %#v", state["fields"])
	}

	if stateFields[0]["name"] != scholarshipTitleField || stateFields[0]["evidence"] == "" || stateFields[0]["value"] == "" {
		t.Errorf("first state field malformed: %#v", stateFields[0])
	}

	if req.Questions[fieldQuestionName(0, supportQuestionSuffix)].Type != ai.SystemOneQuestionTypeNoul {
		t.Error("missing field support noul question")
	}

	var enumQuestion *ai.SystemOneQuestion

	for i := range fields {
		if q, ok := req.Questions[fieldQuestionName(i, enumQuestionSuffix)]; ok {
			enumQuestion = &q
			break
		}
	}

	if enumQuestion == nil || enumQuestion.Type != ai.SystemOneQuestionTypeChoice {
		t.Fatal("missing enum choice question")
	}

	criteria, ok := enumQuestion.Criteria.(map[string]string)
	if !ok || len(criteria) == 0 {
		t.Errorf("enum choice criteria = %#v", enumQuestion.Criteria)
	}

	if req.Questions[recordTrustQuestion].Type != ai.SystemOneQuestionTypeNoul {
		t.Error("missing record trust noul question")
	}
}

type fakeVersionedDispatcher struct {
	fakeDispatcher
	version string
}

func (d *fakeVersionedDispatcher) CategoryCacheVersion(string) string { return d.version }

func extractionAssistTestCache(t *testing.T) (*miniredis.Miniredis, valkeycompat.Cmdable) {
	t.Helper()

	mr := miniredis.RunT(t)

	vk, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{mr.Addr()}, DisableCache: true})
	if err != nil {
		t.Fatalf("valkey.NewClient: %v", err)
	}

	t.Cleanup(vk.Close)

	return mr, valkeycompat.NewAdapter(vk)
}

func TestAssessCacheSourceURLSeparatesMirroredDocuments(t *testing.T) {
	t.Parallel()

	_, cache := extractionAssistTestCache(t)
	dispatcher := &fakeDispatcher{respond: responseForFields(0.91, 0.93, scholarshipStudyModeOnline, 0.88)}
	assessor := NewAssessor(dispatcher, assistTestSettings(), cache)
	extraction := scholarshipExtraction()

	for index, sourceURL := range []string{
		"https://example.com/scholarship",
		"https://mirror.example/scholarship",
		"https://example.com/scholarship",
	} {
		out, err := assessor.Assess(t.Context(), schemas.Scholarship, sourceURL, scholarshipSource, extraction)
		if err != nil {
			t.Fatalf("Assess %d: %v", index, err)
		}

		if !out.Assessed {
			t.Fatalf("Assess %d was not assessed", index)
		}
	}

	if dispatcher.calls != 2 {
		t.Fatalf("dispatcher calls = %d, want 2: mirrored URLs get independent entries and the first entry must survive", dispatcher.calls)
	}
}

func TestAssessCacheInvalidatesOnClassificationChainRevision(t *testing.T) {
	t.Parallel()

	_, cache := extractionAssistTestCache(t)
	dispatcher := &fakeVersionedDispatcher{
		fakeDispatcher: fakeDispatcher{respond: responseForFields(0.91, 0.93, scholarshipStudyModeOnline, 0.88)},
		version:        "chain-v1",
	}
	assessor := NewAssessor(dispatcher, assistTestSettings(), cache)
	extraction := scholarshipExtraction()
	sourceURL := "https://example.com/scholarship"

	assess := func(label string, wantCalls int, wantCacheHit bool) {
		t.Helper()

		out, err := assessor.Assess(t.Context(), schemas.Scholarship, sourceURL, scholarshipSource, extraction)
		if err != nil {
			t.Fatalf("%s: Assess: %v", label, err)
		}

		if dispatcher.calls != wantCalls {
			t.Fatalf("%s: dispatcher calls = %d, want %d", label, dispatcher.calls, wantCalls)
		}

		if out.Assessment == nil || out.Assessment.CacheHit != wantCacheHit {
			t.Fatalf("%s: cache hit = %#v, want %v", label, out.Assessment, wantCacheHit)
		}
	}

	assess("initial", 1, false)
	assess("same chain", 1, true)

	dispatcher.version = "chain-v2"

	assess("changed chain", 2, false)
	assess("changed chain cached", 2, true)
}

func TestAssessAdditionalFactsDoNotInflateSchemaConfidence(t *testing.T) {
	t.Parallel()

	extraction := scholarshipExtraction()
	extraction["dependents_policy"] = triple("Dependents are not covered", 1.0, "Dependents are not covered")

	out, err := NewAssessor(nil, fakeSettings{}, nil).Assess(t.Context(), schemas.Scholarship, "https://example.com/scholarship", scholarshipSource, extraction)
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}

	// The schema fields average (0.95 + 0.90) / 2 = 0.925. The perfect-score
	// additional fact enriches the payload but must not lift the publication
	// confidence gate above that schema-only mean.
	if out.ConfidenceOverall != 0.925 {
		t.Fatalf("schema-only confidence = %v, want 0.925", out.ConfidenceOverall)
	}

	if out.OriginalOverall != out.ConfidenceOverall {
		t.Fatalf("baseline original confidence = %v, want %v", out.OriginalOverall, out.ConfidenceOverall)
	}
}
