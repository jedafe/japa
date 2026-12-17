package grounding

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/jedafe/japa/internal/ai"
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

func groundingTestSettings() fakeSettings {
	return fakeSettings{
		"content.grounding_verification_backend":    BackendSystemOne,
		"content.grounding_verification_timeout_ms": 1000,
		"content.grounding_verification_max_fields": 8,
	}
}

const (
	testDeadlineField = "deadline"
	testAmountField   = "award_amount"
)

func testInput() Input {
	return Input{
		Title:      "Example Scholarship Guide",
		Body:       "The deadline is March 15, 2027. The award amount is $5,000. Applications open in May.",
		EntityType: "scholarship",
		Fields: []ExtractionField{
			{Name: testDeadlineField, Type: "date", Required: true, Value: "2027-03-15", ValueText: "March 15, 2027", Confidence: 0.95, Evidence: "Deadline: March 15, 2027"},
			{Name: testAmountField, Type: "text", Required: false, Value: "$5,000", ValueText: "$5,000", Confidence: 0.9, Evidence: "The award is $5,000"},
		},
	}
}

// respondTreatments builds a dispatcher response assigning the given
// per-field treatment distributions plus the record-level support noul.
func respondTreatments(support float64, distributions map[string]map[string]float64) func(ai.SystemOneRequest) (ai.SystemOneResponse, error) {
	return func(req ai.SystemOneRequest) (ai.SystemOneResponse, error) {
		answers := make(map[string]ai.SystemOneAnswer, len(req.Questions))

		for name, question := range req.Questions {
			switch question.Type {
			case ai.SystemOneQuestionTypeNoul:
				probability := support

				answers[name] = ai.SystemOneAnswer{Type: ai.SystemOneQuestionTypeNoul, Noul: &probability}
			case ai.SystemOneQuestionTypeChoice:
				dist := distributions[name]
				if dist == nil {
					dist = map[string]float64{TreatmentConsistent: 0.9, TreatmentContradicts: 0.05, TreatmentSilent: 0.05}
				}

				choice := TreatmentConsistent
				best := -1.0

				for option, probability := range dist {
					if probability > best {
						best = probability
						choice = option
					}
				}

				answers[name] = ai.SystemOneAnswer{
					Type:          ai.SystemOneQuestionTypeChoice,
					Choice:        choice,
					Probabilities: dist,
				}
			}
		}

		return ai.SystemOneResponse{
			ProviderName: "typesafe",
			Model:        "jev-1.16.0",
			Answers:      answers,
		}, nil
	}
}

func TestVerify_BackendOffIsUnverified(t *testing.T) {
	t.Parallel()

	verifier := NewVerifier(&fakeDispatcher{}, fakeSettings{}, nil)

	outcome, err := verifier.Verify(context.Background(), testInput())
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}

	if outcome.Verified {
		t.Fatal("backend off must be unverified")
	}
}

func TestVerify_NoDispatcherFailsOpen(t *testing.T) {
	t.Parallel()

	verifier := NewVerifier(nil, groundingTestSettings(), nil)
	outcome, err := verifier.Verify(context.Background(), testInput())

	if !errors.Is(err, errNoDispatcher) {
		t.Fatalf("err = %v, want errNoDispatcher", err)
	}

	if outcome.Verified {
		t.Fatal("missing dispatcher must be unverified")
	}
}

func TestVerify_CleanVerdict(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: respondTreatments(0.92, nil)}
	verifier := NewVerifier(dispatcher, groundingTestSettings(), nil)

	outcome, err := verifier.Verify(context.Background(), testInput())
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}

	if !outcome.Verified {
		t.Fatal("expected verified outcome")
	}

	verdict := outcome.Verdict

	if verdict.Severity != SeverityClean {
		t.Fatalf("severity = %q, want clean", verdict.Severity)
	}

	if len(verdict.Fields) != 2 {
		t.Fatalf("fields = %d, want 2", len(verdict.Fields))
	}

	if verdict.FabricationProbability == nil || *verdict.FabricationProbability > 0.2 {
		t.Fatalf("fabrication probability = %v, want low", verdict.FabricationProbability)
	}

	// Both values appear verbatim in the prose — deterministic presence.
	for _, field := range verdict.Fields {
		if !field.ValuePresentInProse {
			t.Errorf("field %q: expected value_present_in_prose", field.Field)
		}
	}
}

func TestVerify_ContradictedFieldRollsUp(t *testing.T) {
	t.Parallel()

	distributions := map[string]map[string]float64{
		"field_0_treatment": {TreatmentConsistent: 0.1, TreatmentContradicts: 0.8, TreatmentSilent: 0.1},
	}

	dispatcher := &fakeDispatcher{respond: respondTreatments(0.9, distributions)}
	verifier := NewVerifier(dispatcher, groundingTestSettings(), nil)

	outcome, err := verifier.Verify(context.Background(), testInput())
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}

	verdict := outcome.Verdict
	if verdict.Severity != SeverityContradicted {
		t.Fatalf("severity = %q, want contradicted", verdict.Severity)
	}

	if len(verdict.ContradictedFields) == 0 {
		t.Fatal("expected contradicted fields listed")
	}
}

func TestVerify_FabricationRiskDominates(t *testing.T) {
	t.Parallel()

	// Low record-support probability → high fabrication probability.
	dispatcher := &fakeDispatcher{respond: respondTreatments(0.2, nil)}
	verifier := NewVerifier(dispatcher, groundingTestSettings(), nil)

	outcome, err := verifier.Verify(context.Background(), testInput())
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}

	verdict := outcome.Verdict
	if verdict.Severity != SeverityFabricationRisk {
		t.Fatalf("severity = %q, want fabrication_risk", verdict.Severity)
	}
}

func TestVerify_SilentTreatmentIsNotViolation(t *testing.T) {
	t.Parallel()

	distributions := map[string]map[string]float64{
		"field_0_treatment": {TreatmentConsistent: 0.1, TreatmentContradicts: 0.1, TreatmentSilent: 0.8},
		"field_1_treatment": {TreatmentConsistent: 0.1, TreatmentContradicts: 0.1, TreatmentSilent: 0.8},
	}

	dispatcher := &fakeDispatcher{respond: respondTreatments(0.9, distributions)}
	verifier := NewVerifier(dispatcher, groundingTestSettings(), nil)

	outcome, err := verifier.Verify(context.Background(), testInput())
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}

	if outcome.Verdict.Severity != SeverityClean {
		t.Fatalf("severity = %q, want clean — silence is legitimate editorial behavior", outcome.Verdict.Severity)
	}
}

func TestVerify_DispatchFailureIsFailOpen(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{
		respond: func(ai.SystemOneRequest) (ai.SystemOneResponse, error) {
			return ai.SystemOneResponse{}, errors.New("transport reset")
		},
	}

	verifier := NewVerifier(dispatcher, groundingTestSettings(), nil)

	outcome, err := verifier.Verify(context.Background(), testInput())
	if err == nil {
		t.Fatal("expected error surfaced for the fail-open log path")
	}

	if outcome.Verified {
		t.Fatal("failure must be unverified — never evidence against the prose")
	}
}

func TestVerify_CacheHitSkipsProvider(t *testing.T) {
	t.Parallel()

	mr := miniredis.RunT(t)

	vk, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{mr.Addr()}, DisableCache: true})
	if err != nil {
		t.Fatalf("valkey client: %v", err)
	}

	defer vk.Close()

	compat := valkeycompat.NewAdapter(vk)
	dispatcher := &fakeDispatcher{respond: respondTreatments(0.92, nil)}
	verifier := NewVerifier(dispatcher, groundingTestSettings(), compat)

	input := testInput()

	first, err := verifier.Verify(context.Background(), input)
	if err != nil {
		t.Fatalf("first verify: %v", err)
	}

	if first.Verdict.CacheHit {
		t.Fatal("first call must miss cache")
	}

	second, err := verifier.Verify(context.Background(), input)
	if err != nil {
		t.Fatalf("second verify: %v", err)
	}

	if !second.Verdict.CacheHit {
		t.Fatal("second identical call must hit cache")
	}

	if dispatcher.calls != 1 {
		t.Fatalf("dispatcher calls = %d, want exactly 1 across both verifications", dispatcher.calls)
	}
}

func TestVerify_CacheRollupUsesCurrentThresholds(t *testing.T) {
	t.Parallel()

	mr := miniredis.RunT(t)

	vk, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{mr.Addr()}, DisableCache: true})
	if err != nil {
		t.Fatalf("valkey client: %v", err)
	}

	defer vk.Close()

	compat := valkeycompat.NewAdapter(vk)

	// Contradicts probability 0.5 — below the default 0.6 threshold.
	distributions := map[string]map[string]float64{
		"field_0_treatment": {TreatmentConsistent: 0.2, TreatmentContradicts: 0.5, TreatmentSilent: 0.3},
	}

	dispatcher := &fakeDispatcher{respond: respondTreatments(0.9, distributions)}
	settings := groundingTestSettings()
	verifier := NewVerifier(dispatcher, settings, compat)

	first, err := verifier.Verify(context.Background(), testInput())
	if err != nil {
		t.Fatalf("first verify: %v", err)
	}

	if first.Verdict.Severity == SeverityContradicted {
		t.Fatal("0.5 contradicts must not trip the default 0.6 threshold")
	}

	// Operator lowers the threshold — the cached judgment must roll up with
	// the NEW threshold, not the one in effect when the provider was called.
	// Settings read per call, so mutating the shared map is the hot-reload.
	settings["content.grounding_verification_contradict_threshold"] = 0.4

	second, err := verifier.Verify(context.Background(), testInput())
	if err != nil {
		t.Fatalf("second verify: %v", err)
	}

	if !second.Verdict.CacheHit {
		t.Fatal("threshold change must not bust the cache")
	}

	if second.Verdict.Severity != SeverityContradicted {
		t.Fatalf("severity = %q, want contradicted under the lowered threshold", second.Verdict.Severity)
	}
}

func TestVerify_MissingProbabilityDistributionFailsOpen(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{
		respond: func(req ai.SystemOneRequest) (ai.SystemOneResponse, error) {
			answers := make(map[string]ai.SystemOneAnswer, len(req.Questions))

			for name, question := range req.Questions {
				if question.Type == ai.SystemOneQuestionTypeNoul {
					probability := 0.9
					answers[name] = ai.SystemOneAnswer{Type: ai.SystemOneQuestionTypeNoul, Noul: &probability}
				} else {
					// Partial distribution — contradicts missing.
					answers[name] = ai.SystemOneAnswer{
						Type:          ai.SystemOneQuestionTypeChoice,
						Choice:        TreatmentConsistent,
						Probabilities: map[string]float64{TreatmentConsistent: 0.9},
					}
				}
			}

			return ai.SystemOneResponse{ProviderName: "typesafe", Model: "jev-1.16.0", Answers: answers}, nil
		},
	}

	verifier := NewVerifier(dispatcher, groundingTestSettings(), nil)

	outcome, err := verifier.Verify(context.Background(), testInput())
	if err == nil {
		t.Fatal("structurally incomplete judgment must surface an error")
	}

	if outcome.Verified {
		t.Fatal("incomplete judgment must be unverified — a missing probability must never masquerade as neutral")
	}
}

func TestDeterministicValuePresent(t *testing.T) {
	t.Parallel()

	prose := "The deadline is March 15, 2027 and the fee is $5,000."

	if !deterministicValuePresent("March 15, 2027", prose) {
		t.Error("verbatim value must be detected")
	}

	if !deterministicValuePresent("march 15, 2027", prose) {
		t.Error("case-insensitive match must be detected")
	}

	if deterministicValuePresent("April 1, 2027", prose) {
		t.Error("absent value must not match")
	}

	// Reformatted values are deliberately inconclusive — the typed layer owns
	// semantic matching; deterministic absence must never be a violation.
	if deterministicValuePresent("2027-03-15", prose) {
		t.Error("reformatted iso date must be inconclusive, not a deterministic match")
	}
}

func TestVerify_EmptyInputsUnverified(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: respondTreatments(0.9, nil)}
	verifier := NewVerifier(dispatcher, groundingTestSettings(), nil)

	outcome, err := verifier.Verify(context.Background(), Input{Title: "t", Body: "b", EntityType: "scholarship"})
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}

	if outcome.Verified {
		t.Fatal("no extraction fields must be unverified")
	}

	input := testInput()
	input.Body = ""
	input.Title = ""

	outcome, err = verifier.Verify(context.Background(), input)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}

	if outcome.Verified {
		t.Fatal("empty prose must be unverified")
	}
}

func TestVerify_ProseBudgetBounded(t *testing.T) {
	t.Parallel()

	dispatcher := &fakeDispatcher{respond: respondTreatments(0.9, nil)}
	settings := groundingTestSettings()
	settings["content.grounding_verification_max_prose_chars"] = 1000

	verifier := NewVerifier(dispatcher, settings, nil)

	input := testInput()
	input.Body = strings.Repeat("word ", 5000)

	_, err := verifier.Verify(context.Background(), input)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}

	state, ok := dispatcher.lastRequest.State.(map[string]any)
	if !ok {
		t.Fatal("state is not an object")
	}

	prose, ok := state["prose"].(string)
	if !ok {
		t.Fatal("state missing prose")
	}

	if len([]rune(prose)) > 1000 {
		t.Fatalf("prose in state = %d runes, want <= 1000", len([]rune(prose)))
	}
}
