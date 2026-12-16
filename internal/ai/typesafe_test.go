package ai

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	systemOneTestQuestionOnTopic        = "on_topic"
	systemOneTestJevModel               = "jev-1.14.0"
	systemOneTestProviderName           = "typesafe"
	systemOneTestClassificationCategory = "classification"
	systemOneTestKeyText                = "text"
	systemOneTestKeyType                = "type"
	systemOneTestKeyTitle               = "title"
	systemOneTestQuestionKind           = "kind"
	systemOneTestPromptKey              = "prompt"
	systemOneTestCategoryBoundaryError  = "systemone providers support classification and moderation only"
)

func systemOneTestRequest() SystemOneRequest {
	return SystemOneRequest{
		State: map[string]any{
			"item": map[string]any{systemOneTestKeyTitle: "New student visa rules"},
		},
		Questions: map[string]SystemOneQuestion{
			systemOneTestQuestionOnTopic: {
				Type:         SystemOneQuestionTypeNoul,
				Instructions: "Is this item about migration or studying abroad?",
			},
		},
	}
}

//nolint:gocyclo // assertion-heavy end-to-end contract test.
func TestTypeSafeJudgeSystemOneSuccess(t *testing.T) {
	t.Parallel()

	var (
		calls                   atomic.Int32
		gotAuth, gotContentType string
		gotBody                 map[string]any
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if r.URL.Path != "/v1/systemone" {
			t.Errorf("path = %q, want /v1/systemone", r.URL.Path)
		}

		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")

		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("x-typesafe-request-id", "req-test-1")
		_, _ = w.Write([]byte(`{
			"model":"jev-1.14.0",
			"answers":{"on_topic":{"type":"noul","noul":0.91}},
			"usage":{"input_tokens":123,"output_tokens":0}
		}`))
	}))
	defer server.Close()

	p := NewTypeSafeProvider(systemOneTestProviderName, "ts-key", server.URL, "")

	resp, err := p.JudgeSystemOne(t.Context(), systemOneTestRequest())
	if err != nil {
		t.Fatalf("JudgeSystemOne: %v", err)
	}

	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}

	if gotAuth != "Bearer ts-key" {
		t.Errorf("Authorization = %q", gotAuth)
	}

	if gotContentType != "application/json" {
		t.Errorf("Content-Type = %q", gotContentType)
	}

	if gotBody["model"] != TypeSafeDefaultModel {
		t.Errorf("request model = %v, want pinned default %q", gotBody["model"], TypeSafeDefaultModel)
	}

	if _, ok := gotBody["state"].(map[string]any); !ok {
		t.Errorf("request state missing or wrong type: %#v", gotBody["state"])
	}

	questions, ok := gotBody["questions"].(map[string]any)
	if !ok || questions[systemOneTestQuestionOnTopic] == nil {
		t.Errorf("request questions missing on_topic: %#v", gotBody["questions"])
	}

	if resp.Model != systemOneTestJevModel {
		t.Errorf("response model = %q", resp.Model)
	}

	answer := resp.Answers[systemOneTestQuestionOnTopic]
	if answer.Noul == nil || *answer.Noul != 0.91 {
		t.Errorf("noul = %+v, want 0.91", answer.Noul)
	}

	if resp.ProviderRef != "req-test-1" {
		t.Errorf("ProviderRef = %q", resp.ProviderRef)
	}

	usage := resp.Usage.TokenUsage()
	if usage.PromptTokens != 123 || usage.CompletionTokens != 0 || usage.TotalTokens != 123 {
		t.Errorf("usage = %+v, want prompt=123 completion=0 total=123", usage)
	}
}

func TestTypeSafeEndpointDoesNotDoubleV1(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/systemone" {
			t.Errorf("path = %q, want /v1/systemone", r.URL.Path)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"jev-1.14.0","answers":{"on_topic":{"type":"noul","noul":0.5}},"usage":{"input_tokens":1,"output_tokens":0}}`))
	}))
	defer server.Close()

	p := NewTypeSafeProvider(systemOneTestProviderName, "ts-key", server.URL+"/v1", "")
	if _, err := p.JudgeSystemOne(t.Context(), systemOneTestRequest()); err != nil {
		t.Fatalf("JudgeSystemOne: %v", err)
	}
}

func TestTypeSafeRetriesRetryableStatusAndHonorsRetryAfterMS(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		call := calls.Add(1)
		if call == 1 {
			w.Header().Set("retry-after-ms", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"type":"https://typesafe.ai/errors/rate-limited","title":"Rate Limited","status":429}`))

			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"jev-1.14.0","answers":{"on_topic":{"type":"noul","noul":0.8}},"usage":{"input_tokens":2,"output_tokens":0}}`))
	}))
	defer server.Close()

	p := NewTypeSafeProvider(systemOneTestProviderName, "ts-key", server.URL, "")

	resp, err := p.JudgeSystemOne(t.Context(), systemOneTestRequest())
	if err != nil {
		t.Fatalf("JudgeSystemOne: %v", err)
	}

	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}

	if *resp.Answers[systemOneTestQuestionOnTopic].Noul != 0.8 {
		t.Errorf("noul = %v, want 0.8", *resp.Answers[systemOneTestQuestionOnTopic].Noul)
	}
}

func TestTypeSafeDoesNotRetryPermanentStatus(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"detail":"bad request"}`))
	}))
	defer server.Close()

	p := NewTypeSafeProvider(systemOneTestProviderName, "ts-key", server.URL, "")

	_, err := p.JudgeSystemOne(t.Context(), systemOneTestRequest())
	if err == nil {
		t.Fatal("JudgeSystemOne expected error")
	}

	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1 (no retry)", calls.Load())
	}

	var httpErr *HTTPStatusError
	if !errors.As(err, &httpErr) {
		t.Fatalf("error does not expose HTTPStatusError: %T %v", err, err)
	}

	if httpErr.Status != http.StatusBadRequest {
		t.Errorf("HTTP status = %d, want 400", httpErr.Status)
	}
}

func TestTypeSafeMalformedNoulAnswerIsError(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"jev-1.14.0","answers":{"on_topic":{"type":"noul"}},"usage":{"input_tokens":1,"output_tokens":0}}`))
	}))
	defer server.Close()

	p := NewTypeSafeProvider(systemOneTestProviderName, "ts-key", server.URL, "")
	if _, err := p.JudgeSystemOne(t.Context(), systemOneTestRequest()); err == nil {
		t.Fatal("JudgeSystemOne expected malformed answer error")
	}
}

func TestTypeSafeMissingRequestedAnswerIsError(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"jev-1.14.0","answers":{"other":{"type":"noul","noul":0.5}},"usage":{"input_tokens":1,"output_tokens":0}}`))
	}))
	defer server.Close()

	p := NewTypeSafeProvider(systemOneTestProviderName, "ts-key", server.URL, "")

	_, err := p.JudgeSystemOne(t.Context(), systemOneTestRequest())
	if err == nil || !strings.Contains(err.Error(), "missing answer") {
		t.Fatalf("JudgeSystemOne error = %v, want missing requested answer", err)
	}
}

func TestTypeSafeRequestedAnswerTypeMismatchIsError(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"jev-1.14.0","answers":{"on_topic":{"type":"choice","choice":"yes","confidence":0.9,"probabilities":{"yes":1}}},"usage":{"input_tokens":1,"output_tokens":0}}`))
	}))
	defer server.Close()

	p := NewTypeSafeProvider(systemOneTestProviderName, "ts-key", server.URL, "")

	_, err := p.JudgeSystemOne(t.Context(), systemOneTestRequest())
	if err == nil || !strings.Contains(err.Error(), "has type") {
		t.Fatalf("JudgeSystemOne error = %v, want answer type mismatch", err)
	}
}

func TestTypeSafeDangerZoneHeaders(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("TypeSafe-Danger-Zone-Images"); got != "true" {
			t.Errorf("images header = %q", got)
		}

		if got := r.Header.Get("TypeSafe-Danger-Zone-Long-Context"); got != "true" {
			t.Errorf("long-context header = %q", got)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"jev-1.14.0","answers":{"on_topic":{"type":"noul","noul":0.5}},"usage":{"input_tokens":1,"output_tokens":0}}`))
	}))
	defer server.Close()

	req := systemOneTestRequest()
	req.LongContext = true
	req.Assets = map[string]SystemOneAsset{
		"img1": {Type: "image", Format: "png", DataBase64: "aGVsbG8=", Part: "full"},
	}

	p := NewTypeSafeProvider(systemOneTestProviderName, "ts-key", server.URL, "")
	if _, err := p.JudgeSystemOne(t.Context(), req); err != nil {
		t.Fatalf("JudgeSystemOne: %v", err)
	}
}

func TestSystemOneRequestUsesImagesForBoxQuestion(t *testing.T) {
	t.Parallel()

	req := systemOneTestRequest()
	if systemOneRequestUsesImages(req) {
		t.Fatal("text-only noul request unexpectedly requires images opt-in")
	}

	req.Questions["where"] = SystemOneQuestion{Type: SystemOneQuestionTypeBox, Instructions: "locate the object"}
	if !systemOneRequestUsesImages(req) {
		t.Fatal("box question does not require images opt-in")
	}
}

func TestTypeSafeSendRequiresTypedPayload(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
	}))
	defer server.Close()

	p := NewTypeSafeProvider(systemOneTestProviderName, "ts-key", server.URL, "")

	_, err := p.Send(t.Context(), Request{Category: systemOneTestClassificationCategory, Payload: map[string]any{systemOneTestPromptKey: "classify this"}})
	if err == nil {
		t.Fatal("Send expected typed-payload error")
	}

	if calls.Load() != 0 {
		t.Fatalf("network calls = %d, want 0", calls.Load())
	}
}

func TestTypeSafeSendAcceptsTypedPayload(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"jev-1.14.0","answers":{"on_topic":{"type":"noul","noul":0.7}},"usage":{"input_tokens":5,"output_tokens":0},"request_id":"req-send"}`))
	}))
	defer server.Close()

	p := NewTypeSafeProvider(systemOneTestProviderName, "ts-key", server.URL, "")

	resp, err := p.Send(t.Context(), Request{Category: systemOneTestClassificationCategory, Payload: map[string]any{
		"systemone": map[string]any{
			"state":     map[string]any{systemOneTestKeyText: "visa guidance"},
			"questions": map[string]any{systemOneTestQuestionOnTopic: map[string]any{systemOneTestKeyType: "noul"}},
		},
	}})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	if resp.ProviderRef != "req-send" || resp.Status != typeSafeResponseStatusSuccess {
		t.Errorf("response = %+v", resp)
	}
}

func TestTypeSafeChatWithToolsUnsupported(t *testing.T) {
	t.Parallel()

	p := NewTypeSafeProvider(systemOneTestProviderName, "ts-key", "", "")

	_, err := p.ChatWithTools(t.Context(), ChatWithToolsRequest{})
	if !errors.Is(err, ErrFunctionCallingUnsupported) {
		t.Fatalf("ChatWithTools error = %v, want ErrFunctionCallingUnsupported", err)
	}
}

func TestTypeSafeFetchModels(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path = %q, want /v1/models", r.URL.Path)
		}

		if got := r.Header.Get("Authorization"); got != "Bearer ts-key" {
			t.Errorf("Authorization = %q", got)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"name":"jev-1.14.0","description":"System One","release_date":"2026-01-15"},{"name":"jev-latest","description":"Latest stable","release_date":""}]}`))
	}))
	defer server.Close()

	p := NewTypeSafeProvider(systemOneTestProviderName, "ts-key", server.URL, "")

	models, err := p.FetchModels(t.Context())
	if err != nil {
		t.Fatalf("FetchModels: %v", err)
	}

	if len(models) != 2 || models[0].ID != systemOneTestJevModel || models[1].ID != "jev-latest" {
		t.Fatalf("models = %+v", models)
	}

	if !strings.Contains(models[0].Label, "System One") {
		t.Errorf("model label = %q", models[0].Label)
	}
}

func TestValidateSystemOneRequest(t *testing.T) {
	t.Parallel()

	valid := systemOneTestRequest()
	if err := ValidateSystemOneRequest(valid); err != nil {
		t.Fatalf("valid request: %v", err)
	}

	missingState := valid

	missingState.State = nil
	if err := ValidateSystemOneRequest(missingState); err == nil {
		t.Fatal("missing state accepted")
	}

	missingQuestions := valid

	missingQuestions.Questions = nil
	if err := ValidateSystemOneRequest(missingQuestions); err == nil {
		t.Fatal("missing questions accepted")
	}

	choiceNoCriteria := valid

	choiceNoCriteria.Questions = map[string]SystemOneQuestion{systemOneTestQuestionKind: {Type: SystemOneQuestionTypeChoice}}
	if err := ValidateSystemOneRequest(choiceNoCriteria); err == nil {
		t.Fatal("choice without criteria accepted")
	}

	badType := valid

	badType.Questions = map[string]SystemOneQuestion{"bad": {Type: "freeform"}}
	if err := ValidateSystemOneRequest(badType); err == nil {
		t.Fatal("unsupported type accepted")
	}
}

func TestTypeSafeRetriesTruncatedSuccessfulResponseBody(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		call := calls.Add(1)
		if call == 1 {
			// Declare a larger body than the server actually writes. The client
			// observes unexpected EOF while reading a 200 response; that is a
			// transport-class truncation and must be retryable.
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", "256")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"model":"jev-1.14.0"`))

			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"jev-1.14.0","answers":{"on_topic":{"type":"noul","noul":0.8}},"usage":{"input_tokens":2,"output_tokens":0}}`))
	}))
	defer server.Close()

	p := NewTypeSafeProvider(systemOneTestProviderName, "ts-key", server.URL, "")

	resp, err := p.JudgeSystemOne(t.Context(), systemOneTestRequest())
	if err != nil {
		t.Fatalf("JudgeSystemOne: %v", err)
	}

	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}

	if answer := resp.Answers[systemOneTestQuestionOnTopic]; answer.Noul == nil || *answer.Noul != 0.8 {
		t.Errorf("noul = %+v, want 0.8", answer.Noul)
	}
}
