// Package ai — typesafe_probe_test.go is the live TypeSafe/Jev contract
// probe. Every other verification of the System One integration is
// wire-level: unit tests against recorded shapes, live-Postgres pipeline
// tests with stubbed providers. This probe is the only artifact that
// exercises the real provider end-to-end through the production code path —
// request preparation, endpoint normalization, response correlation, usage
// accounting, and latency.
//
// It skips unless JC_TYPESAFE_PROBE_API_KEY is set. Optional env:
//
//	JC_TYPESAFE_PROBE_BASE_URL — override the host (e.g.
//	  https://api.commandcode.ai/provider/v1 for the Command Code path;
//	  defaults to the TypeSafe-native api.typesafe.ai)
//	JC_TYPESAFE_PROBE_MODEL — override the model (defaults to the pinned
//	  TypeSafeDefaultModel; Command Code needs its typesafe/ prefix)
//
// Run: JC_TYPESAFE_PROBE_API_KEY=... go test ./internal/ai/ -run TestTypeSafeLiveContractProbe -v
package ai

import (
	"os"
	"testing"
	"time"
)

func TestTypeSafeLiveContractProbe(t *testing.T) {
	t.Parallel()

	apiKey := os.Getenv("JC_TYPESAFE_PROBE_API_KEY")
	if apiKey == "" {
		t.Skip("JC_TYPESAFE_PROBE_API_KEY not set — skipping live provider probe")
	}

	baseURL := os.Getenv("JC_TYPESAFE_PROBE_BASE_URL")
	model := os.Getenv("JC_TYPESAFE_PROBE_MODEL")

	provider := NewTypeSafeProvider("probe", apiKey, baseURL, model)

	// A minimal but representative judgment: one choice question with a
	// probability distribution expectation and one noul question — the two
	// shapes both the relevance pilot and grounding verification depend on.
	req := SystemOneRequest{
		Model: model,
		State: map[string]any{
			"task":            "Contract probe: judge consistency between reference data and prose.",
			"prose":           "The application fee is CAD 150.",
			"reference_facts": "fee = CAD 150",
		},
		Questions: map[string]SystemOneQuestion{
			"q0_treatment": {
				Type:         SystemOneQuestionTypeChoice,
				Instructions: "How does the prose treat the fee field?",
				Criteria: map[string]string{
					"consistent":  "The prose states the reference value.",
					"contradicts": "The prose states a different value.",
					"silent":      "The prose does not mention the field.",
				},
			},
			"record_clean": {
				Type:         SystemOneQuestionTypeNoul,
				Instructions: "Is every factual claim in the prose supported by the reference fields?",
				Criteria: map[string]string{
					"true":  "All claims supported.",
					"false": "Some claim unsupported.",
				},
			},
		},
	}

	start := time.Now()
	resp, err := provider.JudgeSystemOne(t.Context(), req)
	latency := time.Since(start)

	if err != nil {
		t.Fatalf("live probe failed (latency %s): %v", latency, err)
	}

	t.Logf("latency: %s", latency)

	// Contract assertions — the same invariants the production parser
	// enforces, verified against the real wire rather than a fixture.
	if resp.Model == "" {
		t.Error("response model echo empty")
	} else {
		t.Logf("model echo: %q", resp.Model)
	}

	if resp.Usage.InputTokens <= 0 {
		t.Errorf("usage input tokens = %d, want positive — cost metering depends on it", resp.Usage.InputTokens)
	} else {
		t.Logf("usage: input=%d output=%d", resp.Usage.InputTokens, resp.Usage.OutputTokens)
	}

	assertProbeChoiceAnswer(t, resp.Answers)
	assertProbeNoulAnswer(t, resp.Answers)
}

// assertProbeChoiceAnswer verifies the treatment answer contract: type
// correlation, a non-empty selection, and an in-range probability
// distribution — plus the judge-quality signal that a trivially consistent
// probe is actually judged consistent.
func assertProbeChoiceAnswer(t *testing.T, answers map[string]SystemOneAnswer) {
	t.Helper()

	choice, ok := answers["q0_treatment"]
	if !ok {
		t.Fatal("missing treatment answer")
	}

	if choice.Type != SystemOneQuestionTypeChoice {
		t.Errorf("treatment answer type = %q, want choice", choice.Type)
	}

	switch choice.Choice {
	case "":
		t.Error("treatment choice empty")
	case "consistent":
		t.Logf("treatment choice: %q as expected for a trivially consistent probe", choice.Choice)
	default:
		t.Errorf("judge quality signal: choice = %q, want consistent for a trivially consistent probe", choice.Choice)
	}

	if choice.Probabilities == nil {
		t.Error("treatment probabilities missing — severity rollup depends on the distribution")
		return
	}

	for treatment, p := range choice.Probabilities {
		if p < 0 || p > 1 {
			t.Errorf("probability %s=%v out of range", treatment, p)
		}
	}

	t.Logf("probabilities: %v", choice.Probabilities)
}

// assertProbeNoulAnswer verifies the record-clean noul answer the
// fabrication score depends on: presence, non-nil probability, in range.
func assertProbeNoulAnswer(t *testing.T, answers map[string]SystemOneAnswer) {
	t.Helper()

	noul, ok := answers["record_clean"]
	if !ok {
		t.Fatal("missing record_clean answer")
	}

	switch {
	case noul.Noul == nil:
		t.Error("noul probability missing — fabrication scoring depends on it")
	case *noul.Noul < 0 || *noul.Noul > 1:
		t.Errorf("noul probability %v out of range", *noul.Noul)
	default:
		t.Logf("record_clean probability: %.3f (expect high — probe prose is supported)", *noul.Noul)
	}
}
