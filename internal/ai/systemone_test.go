package ai

import (
	"context"
	"errors"
	"math"
	"testing"
)

const (
	systemOneTestProviderNameB  = "typesafe-b"
	systemOneTestChoiceVisa     = "visa"
	systemOneTestScoreSeverity  = "severity"
	systemOneTestBoxLocation    = "location"
	systemOneTestScoreLevelZero = "0"
	systemOneTestScoreLevelOne  = "1"
)

type mockSystemOneProvider struct {
	*mockProvider
	judgeFn    func(ctx context.Context, req SystemOneRequest) (SystemOneResponse, error)
	judgeCount int
}

func (m *mockSystemOneProvider) JudgeSystemOne(ctx context.Context, req SystemOneRequest) (SystemOneResponse, error) {
	m.judgeCount++
	if m.judgeFn != nil {
		return m.judgeFn(ctx, req)
	}

	prob := 0.9

	return SystemOneResponse{
		Model:   "mock-jev",
		Answers: map[string]SystemOneAnswer{systemOneTestQuestionOnTopic: {Type: SystemOneQuestionTypeNoul, Noul: &prob}},
		Usage:   SystemOneUsage{InputTokens: 10},
	}, nil
}

func TestDispatchSystemOneSkipsGenerativeProviders(t *testing.T) {
	t.Parallel()

	d := NewDispatcher()
	generative := &mockProvider{name: "generative"}
	judge := &mockSystemOneProvider{mockProvider: &mockProvider{name: systemOneTestProviderName}}

	// Register the generative provider first: typed dispatch must not ask it
	// to emulate System One merely because it is higher priority.
	d.RegisterProvider(systemOneTestClassificationCategory, generative)
	d.RegisterProvider(systemOneTestClassificationCategory, judge)

	resp, err := d.DispatchSystemOne(t.Context(), systemOneTestClassificationCategory, systemOneTestRequest())
	if err != nil {
		t.Fatalf("DispatchSystemOne: %v", err)
	}

	if resp.ProviderName != systemOneTestProviderName {
		t.Errorf("ProviderName = %q, want typesafe", resp.ProviderName)
	}

	if generative.sendCallCount != 0 || generative.chatWithToolsCount != 0 {
		t.Errorf("generative provider was invoked: send=%d tools=%d", generative.sendCallCount, generative.chatWithToolsCount)
	}

	if judge.judgeCount != 1 {
		t.Errorf("judge calls = %d, want 1", judge.judgeCount)
	}
}

func TestDispatchSystemOneFallsBackWithinTypedProviders(t *testing.T) {
	t.Parallel()

	d := NewDispatcher()
	failingErr := errors.New("typed backend down")
	failing := &mockSystemOneProvider{
		mockProvider: &mockProvider{name: "typesafe-a"},
		judgeFn: func(context.Context, SystemOneRequest) (SystemOneResponse, error) {
			return SystemOneResponse{}, failingErr
		},
	}
	working := &mockSystemOneProvider{mockProvider: &mockProvider{name: systemOneTestProviderNameB}}

	d.RegisterProvider(systemOneTestClassificationCategory, failing)
	d.RegisterProvider(systemOneTestClassificationCategory, working)

	resp, err := d.DispatchSystemOne(t.Context(), systemOneTestClassificationCategory, systemOneTestRequest())
	if err != nil {
		t.Fatalf("DispatchSystemOne: %v", err)
	}

	if resp.ProviderName != systemOneTestProviderNameB {
		t.Errorf("ProviderName = %q, want typesafe-b", resp.ProviderName)
	}

	if failing.judgeCount != 1 || working.judgeCount != 1 {
		t.Errorf("judge counts = %d/%d, want 1/1", failing.judgeCount, working.judgeCount)
	}
}

func TestDispatchSystemOneNoCapableProvider(t *testing.T) {
	t.Parallel()

	d := NewDispatcher()
	d.RegisterProvider(systemOneTestClassificationCategory, &mockProvider{name: "generative"})

	_, err := d.DispatchSystemOne(t.Context(), systemOneTestClassificationCategory, systemOneTestRequest())
	if !errors.Is(err, ErrNoSystemOneProviders) {
		t.Fatalf("error = %v, want ErrNoSystemOneProviders", err)
	}
}

func TestDispatchSystemOneNoProviders(t *testing.T) {
	t.Parallel()

	d := NewDispatcher()

	_, err := d.DispatchSystemOne(t.Context(), systemOneTestClassificationCategory, systemOneTestRequest())
	if !errors.Is(err, ErrNoProviders) {
		t.Fatalf("error = %v, want ErrNoProviders", err)
	}
}

func TestDispatchSystemOneAllProvidersFail(t *testing.T) {
	t.Parallel()

	d := NewDispatcher()
	lastErr := errors.New("last typed failure")

	for _, name := range []string{"typesafe-a", systemOneTestProviderNameB} {
		errToReturn := errors.New(name + " failure")
		if name == systemOneTestProviderNameB {
			errToReturn = lastErr
		}

		d.RegisterProvider(systemOneTestClassificationCategory, &mockSystemOneProvider{
			mockProvider: &mockProvider{name: name},
			judgeFn: func(context.Context, SystemOneRequest) (SystemOneResponse, error) {
				return SystemOneResponse{}, errToReturn
			},
		})
	}

	_, err := d.DispatchSystemOne(t.Context(), systemOneTestClassificationCategory, systemOneTestRequest())
	if !errors.Is(err, lastErr) {
		t.Fatalf("error = %v, want wrapped last error", err)
	}
}

func TestValidateSystemOneAnswers(t *testing.T) {
	t.Parallel()

	prob := 0.5
	if err := ValidateSystemOneAnswers(map[string]SystemOneAnswer{
		systemOneTestQuestionOnTopic: {Type: SystemOneQuestionTypeNoul, Noul: &prob},
	}); err != nil {
		t.Fatalf("valid noul: %v", err)
	}

	if err := ValidateSystemOneAnswers(nil); err == nil {
		t.Fatal("empty answers accepted")
	}

	if err := ValidateSystemOneAnswers(map[string]SystemOneAnswer{
		systemOneTestQuestionOnTopic: {Type: SystemOneQuestionTypeNoul},
	}); err == nil {
		t.Fatal("noul missing probability accepted")
	}

	outOfRange := 1.2
	if err := ValidateSystemOneAnswers(map[string]SystemOneAnswer{
		systemOneTestQuestionOnTopic: {Type: SystemOneQuestionTypeNoul, Noul: &outOfRange},
	}); err == nil {
		t.Fatal("out-of-range noul accepted")
	}

	nanProbability := math.NaN()
	if err := ValidateSystemOneAnswers(map[string]SystemOneAnswer{
		systemOneTestQuestionOnTopic: {Type: SystemOneQuestionTypeNoul, Noul: &nanProbability},
	}); err == nil {
		t.Fatal("NaN noul probability accepted")
	}

	choiceConfidence := 0.9
	validChoice := SystemOneAnswer{
		Type:          SystemOneQuestionTypeChoice,
		Choice:        systemOneTestChoiceVisa,
		Confidence:    &choiceConfidence,
		Probabilities: map[string]float64{systemOneTestChoiceVisa: 1},
	}
	if err := ValidateSystemOneAnswers(map[string]SystemOneAnswer{
		systemOneTestQuestionKind: validChoice,
	}); err != nil {
		t.Fatalf("valid choice: %v", err)
	}

	missingChoiceConfidence := validChoice
	missingChoiceConfidence.Confidence = nil
	if err := ValidateSystemOneAnswers(map[string]SystemOneAnswer{
		systemOneTestQuestionKind: missingChoiceConfidence,
	}); err == nil {
		t.Fatal("choice missing confidence accepted")
	}

	missingSelectedProbability := validChoice
	missingSelectedProbability.Probabilities = map[string]float64{"other": 1}
	if err := ValidateSystemOneAnswers(map[string]SystemOneAnswer{
		systemOneTestQuestionKind: missingSelectedProbability,
	}); err == nil {
		t.Fatal("choice missing selected probability accepted")
	}

	if err := ValidateSystemOneAnswers(map[string]SystemOneAnswer{
		systemOneTestQuestionKind: {
			Type:          SystemOneQuestionTypeChoice,
			Choice:        systemOneTestChoiceVisa,
			Confidence:    &choiceConfidence,
			Probabilities: map[string]float64{systemOneTestChoiceVisa: 1.01},
		},
	}); err == nil {
		t.Fatal("out-of-range choice probability accepted")
	}

	badConfidence := -0.01
	if err := ValidateSystemOneAnswers(map[string]SystemOneAnswer{
		systemOneTestQuestionKind: {
			Type:          SystemOneQuestionTypeChoice,
			Choice:        systemOneTestChoiceVisa,
			Confidence:    &badConfidence,
			Probabilities: map[string]float64{systemOneTestChoiceVisa: 1},
		},
	}); err == nil {
		t.Fatal("out-of-range confidence accepted")
	}

	score := 1.0
	validScore := SystemOneAnswer{
		Type:          SystemOneQuestionTypeScore,
		Score:         &score,
		Confidence:    &choiceConfidence,
		Legend:        map[string]any{systemOneTestScoreLevelZero: ConfidenceLow, systemOneTestScoreLevelOne: ConfidenceHigh},
		Probabilities: map[string]float64{systemOneTestScoreLevelZero: 0.25, systemOneTestScoreLevelOne: 0.75},
	}
	if err := ValidateSystemOneAnswers(map[string]SystemOneAnswer{systemOneTestScoreSeverity: validScore}); err != nil {
		t.Fatalf("valid score: %v", err)
	}

	mismatchedScore := validScore
	mismatchedScore.Probabilities = map[string]float64{systemOneTestScoreLevelZero: 1}
	if err := ValidateSystemOneAnswers(map[string]SystemOneAnswer{systemOneTestScoreSeverity: mismatchedScore}); err == nil {
		t.Fatal("score with mismatched legend/probabilities accepted")
	}

	validBox := SystemOneAnswer{
		Type: SystemOneQuestionTypeBox,
		Box:  &SystemOneBox{Top: 0.1, Bottom: 0.8, Left: 0.2, Right: 0.7},
	}
	if err := ValidateSystemOneAnswers(map[string]SystemOneAnswer{systemOneTestBoxLocation: validBox}); err != nil {
		t.Fatalf("valid box: %v", err)
	}

	outOfRangeBox := validBox
	outOfRangeBox.Box = &SystemOneBox{Top: -0.1, Bottom: 0.8, Left: 0.2, Right: 0.7}
	if err := ValidateSystemOneAnswers(map[string]SystemOneAnswer{systemOneTestBoxLocation: outOfRangeBox}); err == nil {
		t.Fatal("out-of-range box coordinate accepted")
	}

	nanBox := validBox
	nanBox.Box = &SystemOneBox{Top: math.NaN(), Bottom: 0.8, Left: 0.2, Right: 0.7}

	if err := ValidateSystemOneAnswers(map[string]SystemOneAnswer{systemOneTestBoxLocation: nanBox}); err == nil {
		t.Fatal("NaN box coordinate accepted")
	}
}
