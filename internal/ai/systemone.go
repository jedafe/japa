// Package ai — systemone.go defines the provider-neutral typed-judgment
// contract for System One decision models (ADR-145). System One providers
// answer typed questions about caller-supplied state with probabilities; they
// do not generate prose, serve embeddings, or participate in function-calling
// agent loops.
package ai

import (
	"context"
	"errors"
	"fmt"
	"math"
)

// ErrNoSystemOneProviders marks typed-judgment dispatch failures caused by
// no provider in the category implementing SystemOneJudge. Callers that
// maintain a legacy generative fallback can use errors.Is to distinguish
// absence of the capability from a provider failure.
var ErrNoSystemOneProviders = errors.New("ai: no systemone providers registered")

// System One question types. Box is part of the wire contract but is not
// used by the initial Intel relevance pilot.
const (
	SystemOneQuestionTypeNoul   = "noul"
	SystemOneQuestionTypeChoice = "choice"
	SystemOneQuestionTypeScore  = "score"
	SystemOneQuestionTypeBox    = "box"
)

// SystemOneQuestion is one typed question about the request state.
// Instructions and criteria intentionally remain JSON-shaped values: the
// System One API accepts strings, objects, arrays, or nulls depending on the
// question type.
type SystemOneQuestion struct {
	Type         string `json:"type"`
	Instructions any    `json:"instructions,omitempty"`
	Criteria     any    `json:"criteria,omitempty"`
}

// SystemOneAsset is an image asset referenced by placeholders in state,
// instructions, or criteria. The initial pilot is text-only; the type is
// included so the abstraction does not need a breaking shape change when an
// approved image use case arrives.
type SystemOneAsset struct {
	Type       string `json:"type"`
	Format     string `json:"format,omitempty"`
	DataBase64 string `json:"data_base64,omitempty"`
	Part       string `json:"part,omitempty"`
}

// SystemOneRequest is the provider-neutral typed-judgment request. Model is
// optional; an empty value means the selected provider's configured default.
// Images and LongContext map to provider danger-zone headers where the wire
// protocol requires explicit opt-in.
type SystemOneRequest struct {
	Model       string                       `json:"model,omitempty"`
	State       any                          `json:"state"`
	Questions   map[string]SystemOneQuestion `json:"questions"`
	Assets      map[string]SystemOneAsset    `json:"assets,omitempty"`
	Images      bool                         `json:"-"`
	LongContext bool                         `json:"-"`
}

// SystemOneBox is a normalized bounding-box answer.
type SystemOneBox struct {
	Top    float64 `json:"top"`
	Bottom float64 `json:"bottom"`
	Left   float64 `json:"left"`
	Right  float64 `json:"right"`
}

// SystemOneAnswer is the union of the typed answer shapes. Which fields are
// populated is determined by Type. Pointer fields distinguish a legitimate
// zero probability/score from a missing required value.
type SystemOneAnswer struct {
	Type          string             `json:"type"`
	Noul          *float64           `json:"noul,omitempty"`
	Choice        string             `json:"choice,omitempty"`
	Confidence    *float64           `json:"confidence,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Score         *float64           `json:"score,omitempty"`
	Legend        map[string]any     `json:"legend,omitempty"`
	Box           *SystemOneBox      `json:"box,omitempty"`
}

// SystemOneUsage is the token accounting returned by a System One backend.
// TotalTokens is optional on the wire; TokenUsage derives input+output when
// the backend omits it.
type SystemOneUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens,omitempty"`
}

// TokenUsage normalizes System One usage to the gateway's common shape.
func (u SystemOneUsage) TokenUsage() TokenUsage {
	total := u.TotalTokens
	if total == 0 {
		total = u.InputTokens + u.OutputTokens
	}

	return TokenUsage{
		PromptTokens:     u.InputTokens,
		CompletionTokens: u.OutputTokens,
		TotalTokens:      total,
	}
}

// SystemOneResponse is the typed judgment result. ProviderName is filled by
// the dispatcher from the winning provider; ProviderRef is the backend's
// request identifier when one is returned.
type SystemOneResponse struct {
	Model        string                     `json:"model"`
	Answers      map[string]SystemOneAnswer `json:"answers"`
	Usage        SystemOneUsage             `json:"usage"`
	ProviderRef  string                     `json:"provider_ref,omitempty"`
	ProviderName string                     `json:"provider_name,omitempty"`
}

// SystemOneJudge is the optional typed-judgment capability a Provider may
// implement. It is deliberately separate from Send and ChatWithTools so a
// decision-model provider is not forced into a generative interface.
type SystemOneJudge interface {
	JudgeSystemOne(ctx context.Context, req SystemOneRequest) (SystemOneResponse, error)
}

// ValidateSystemOneRequest performs client-side structural validation before
// spending a network call. It intentionally validates only invariants common
// to all System One backends; backend-specific context, cardinality, and
// content limits remain server-enforced.
func ValidateSystemOneRequest(req SystemOneRequest) error {
	if req.State == nil {
		return errors.New("ai: systemone state is required")
	}

	if len(req.Questions) == 0 {
		return errors.New("ai: systemone requires at least one question")
	}

	for name, q := range req.Questions {
		if name == "" {
			return errors.New("ai: systemone question names must be non-empty")
		}

		switch q.Type {
		case SystemOneQuestionTypeNoul:
			// Instructions and criteria are optional for noul.
		case SystemOneQuestionTypeChoice, SystemOneQuestionTypeScore:
			if q.Criteria == nil {
				return fmt.Errorf("ai: systemone %s question %q requires criteria", q.Type, name)
			}
		case SystemOneQuestionTypeBox:
			// Box instructions are optional on the wire, though callers
			// should normally supply them.
		default:
			return fmt.Errorf("ai: unsupported systemone question type %q for %q", q.Type, name)
		}
	}

	return nil
}

// ValidateSystemOneAnswers validates the response invariants callers depend
// on. It is intentionally strict about required type-specific fields: a
// malformed answer must surface as an error rather than collapse into a
// false negative decision.
func ValidateSystemOneAnswers(answers map[string]SystemOneAnswer) error {
	if len(answers) == 0 {
		return errors.New("ai: systemone response contains no answers")
	}

	for name, answer := range answers {
		if name == "" {
			return errors.New("ai: systemone response contains an empty answer name")
		}

		if err := validateSystemOneAnswerType(name, answer); err != nil {
			return err
		}

		if err := validateSystemOneAnswerProbabilities(name, answer); err != nil {
			return err
		}
	}

	return nil
}

// validateSystemOneAnswerType validates the required fields for one typed
// answer. Probability metadata shared by choice and score answers is checked
// separately so each branch stays small and explicit.
func validateSystemOneAnswerType(name string, answer SystemOneAnswer) error {
	switch answer.Type {
	case SystemOneQuestionTypeNoul:
		return validateSystemOneNoulAnswer(name, answer.Noul)
	case SystemOneQuestionTypeChoice:
		return validateSystemOneChoiceAnswer(name, answer)
	case SystemOneQuestionTypeScore:
		return validateSystemOneScoreAnswer(name, answer)
	case SystemOneQuestionTypeBox:
		return validateSystemOneBoxAnswer(name, answer)
	default:
		return fmt.Errorf("ai: unsupported systemone answer type %q for %q", answer.Type, name)
	}
}

// validateSystemOneChoiceAnswer validates a selected option and its
// distribution. Confidence is required for choice answers on the wire.
func validateSystemOneChoiceAnswer(name string, answer SystemOneAnswer) error {
	if answer.Choice == "" || answer.Probabilities == nil || answer.Confidence == nil {
		return fmt.Errorf("ai: systemone choice answer %q is incomplete", name)
	}

	if _, ok := answer.Probabilities[answer.Choice]; !ok {
		return fmt.Errorf("ai: systemone choice answer %q is missing the selected choice probability", name)
	}

	return nil
}

// validateSystemOneScoreAnswer validates a rubric score and requires the
// legend and probability distribution to describe the same levels.
func validateSystemOneScoreAnswer(name string, answer SystemOneAnswer) error {
	if answer.Score == nil || answer.Probabilities == nil || answer.Legend == nil || answer.Confidence == nil {
		return fmt.Errorf("ai: systemone score answer %q is incomplete", name)
	}

	return validateSystemOneScoreDistribution(name, answer.Legend, answer.Probabilities)
}

// validateSystemOneBoxAnswer validates normalized image coordinates.
// Confidence is nullable for box answers on the wire.
func validateSystemOneBoxAnswer(name string, answer SystemOneAnswer) error {
	if answer.Box == nil {
		return fmt.Errorf("ai: systemone box answer %q is missing coordinates", name)
	}

	return validateSystemOneBoxCoordinates(name, answer.Box)
}

// systemOneUnitInterval reports whether value is a finite number inside the
// wire contract's inclusive [0,1] probability/coordinate range. The explicit
// NaN rejection matters because every floating-point comparison against NaN
// is false.
func systemOneUnitInterval(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
}

// validateSystemOneNoulAnswer validates the scalar yes/no probability.
func validateSystemOneNoulAnswer(name string, probability *float64) error {
	if probability == nil {
		return fmt.Errorf("ai: systemone noul answer %q is missing probability", name)
	}

	if !systemOneUnitInterval(*probability) {
		return fmt.Errorf("ai: systemone noul answer %q is out of range", name)
	}

	return nil
}

// validateSystemOneScoreDistribution enforces the wire contract that score
// probabilities use exactly the same level keys as the returned legend.
func validateSystemOneScoreDistribution(name string, legend map[string]any, probabilities map[string]float64) error {
	if len(legend) != len(probabilities) {
		return fmt.Errorf("ai: systemone score answer %q legend and probabilities differ", name)
	}

	for level := range legend {
		if _, ok := probabilities[level]; !ok {
			return fmt.Errorf("ai: systemone score answer %q is missing probability for level %q", name, level)
		}
	}

	return nil
}

// validateSystemOneBoxCoordinates enforces the normalized-coordinate range
// promised by the wire contract. Confidence remains nullable for box answers.
func validateSystemOneBoxCoordinates(name string, box *SystemOneBox) error {
	edges := []struct {
		name  string
		value float64
	}{
		{"top", box.Top},
		{"bottom", box.Bottom},
		{"left", box.Left},
		{"right", box.Right},
	}

	for _, edge := range edges {
		if !systemOneUnitInterval(edge.value) {
			return fmt.Errorf("ai: systemone box answer %q %s coordinate is out of range", name, edge.name)
		}
	}

	return nil
}

// validateSystemOneAnswerProbabilities validates optional confidence and
// every distribution entry shared by the structured answer types.
func validateSystemOneAnswerProbabilities(name string, answer SystemOneAnswer) error {
	if answer.Confidence != nil && !systemOneUnitInterval(*answer.Confidence) {
		return fmt.Errorf("ai: systemone answer %q confidence is out of range", name)
	}

	for option, probability := range answer.Probabilities {
		if !systemOneUnitInterval(probability) {
			return fmt.Errorf("ai: systemone answer %q probability for %q is out of range", name, option)
		}
	}

	return nil
}
