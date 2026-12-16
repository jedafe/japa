package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/intelligence/extractor"
	"github.com/jedafe/japa/internal/intelligence/promoter"
	"github.com/jedafe/japa/internal/intelligence/relevance"
	"github.com/jedafe/japa/internal/worker"
)

const (
	relevanceTestJevTestModel         = "jev-test"
	relevanceTestJevPinnedModel       = "jev-1.14.0"
	relevanceTestOnTopicQuestion      = "on_topic"
	relevanceTestTypeSafeProviderName = "typesafe"
	relevanceTestGenerativeProvider   = "generative"
	relevanceTestClassification       = "classification"
	relevanceTestSuccessStatus        = "success"
	relevanceTestContentKey           = "content"
)

// staticGateway is a test double for extractor.AIGateway that always returns
// the configured response content.
type staticGateway struct {
	content string
	calls   int
}

func (g *staticGateway) ChatWithTools(ctx context.Context, category string, req ai.ChatWithToolsRequest) (ai.ChatWithToolsResponse, error) {
	g.calls++
	return ai.ChatWithToolsResponse{Content: g.content}, nil
}

func TestIntelExtractorPortAdapter_Extract_SingleRecord(t *testing.T) {
	body := `{"title":{"value":"DAAD EPOS","confidence":0.95,"evidence":"e"},"country":{"value":["DEU"],"confidence":0.9,"evidence":"e"}}`
	gw := &staticGateway{content: body}
	ext := extractor.NewExtractor(gw)
	adapter := &intelExtractorPortAdapter{ext: ext}

	results, err := adapter.Extract(t.Context(), "scholarship", "https://example.org/daad", "html", "source text")
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	if !strings.Contains(results[0].ExternalKey, "DAAD EPOS") && !strings.HasPrefix(results[0].ExternalKey, "https://example.org/daad|") {
		t.Errorf("unexpected external key: %q", results[0].ExternalKey)
	}

	if results[0].ConfidenceOverall == 0 {
		t.Errorf("expected non-zero confidence overall")
	}
}

func TestIntelExtractorPortAdapter_Extract_MultiRecord(t *testing.T) {
	body := `{"records":[{"title":{"value":"A","confidence":0.9,"evidence":"e"},"country":{"value":["USA"],"confidence":0.9,"evidence":"e"}},{"title":{"value":"B","confidence":0.8,"evidence":"e"},"country":{"value":["CAN"],"confidence":0.8,"evidence":"e"}}]}`
	gw := &staticGateway{content: body}
	ext := extractor.NewExtractor(gw)
	adapter := &intelExtractorPortAdapter{ext: ext}

	results, err := adapter.Extract(t.Context(), "scholarship", "https://example.org/list", "html", "source text")
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}

	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}

	for i, res := range results {
		if res.ExternalKey == "" {
			t.Errorf("result %d: external key empty", i)
		}

		if res.ConfidenceOverall == 0 {
			t.Errorf("result %d: confidence overall zero", i)
		}

		if len(res.RawExtraction) == 0 {
			t.Errorf("result %d: raw extraction empty", i)
		}
	}

	if results[0].ExternalKey == results[1].ExternalKey {
		t.Errorf("expected distinct external keys; got %q and %q", results[0].ExternalKey, results[1].ExternalKey)
	}
}

func TestIntelRecordsToResults_DerivesExternalKeyAndConfidence(t *testing.T) {
	adapter := &intelExtractorPortAdapter{}
	records := []extractor.Extraction{
		{
			"title":   {Value: "MEXT", Confidence: 0.95, Evidence: strPtr("e")},
			"country": {Value: []any{"JP"}, Confidence: 0.9, Evidence: strPtr("e")},
		},
	}

	results, err := adapter.recordsToResults("https://example.org/mext", records)
	if err != nil {
		t.Fatalf("recordsToResults failed: %v", err)
	}

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	if !strings.HasPrefix(results[0].ExternalKey, "https://example.org/mext|") {
		t.Errorf("expected external key to start with source URL, got %q", results[0].ExternalKey)
	}

	want := float32((0.95 + 0.9) / 2)
	if results[0].ConfidenceOverall != want {
		t.Errorf("confidence overall = %v, want %v", results[0].ConfidenceOverall, want)
	}
}

func TestIntelDeriveExternalKey_ApplicationURL(t *testing.T) {
	ext := extractor.Extraction{
		"application_url": {Value: "https://apply.example.org/s1", Confidence: 0.9, Evidence: strPtr("e")},
		"title":           {Value: "Title", Confidence: 0.9, Evidence: strPtr("e")},
	}
	key := deriveExternalKey("https://source.example.org", ext, 0)
	want := "https://source.example.org|https://apply.example.org/s1"

	if key != want {
		t.Errorf("deriveExternalKey = %q, want %q", key, want)
	}
}

func TestIntelDeriveExternalKey_TitleDeadlineHash(t *testing.T) {
	ext := extractor.Extraction{
		"title":    {Value: "Title", Confidence: 0.9, Evidence: strPtr("e")},
		"deadline": {Value: "2027-03-15", Confidence: 0.8, Evidence: strPtr("e")},
	}

	key := deriveExternalKey("https://source.example.org", ext, 0)
	if !strings.HasPrefix(key, "https://source.example.org|") {
		t.Errorf("expected source URL prefix, got %q", key)
	}
	// Same inputs must produce the same key.
	key2 := deriveExternalKey("https://source.example.org", ext, 0)
	if key != key2 {
		t.Errorf("external key not stable: %q vs %q", key, key2)
	}
}

func TestIntelDeriveExternalKey_StableFallback(t *testing.T) {
	ext := extractor.Extraction{
		"country": {Value: []any{"USA"}, Confidence: 0.9, Evidence: strPtr("e")},
		"amount":  {Value: 1000.0, Confidence: 0.8, Evidence: strPtr("e")},
	}
	key1 := deriveExternalKey("https://source.example.org", ext, 0)
	key2 := deriveExternalKey("https://source.example.org", ext, 1)

	if key1 != key2 {
		t.Errorf("fallback key depends on index: %q vs %q", key1, key2)
	}

	if !strings.HasPrefix(key1, "https://source.example.org|") {
		t.Errorf("expected source URL prefix, got %q", key1)
	}
}

func TestIntelRecordsToResults_RawExtractionIsValidJSON(t *testing.T) {
	adapter := &intelExtractorPortAdapter{}
	records := []extractor.Extraction{
		{
			"title": {Value: "T", Confidence: 0.9, Evidence: strPtr("e")},
		},
	}

	results, err := adapter.recordsToResults("https://example.org", records)
	if err != nil {
		t.Fatalf("recordsToResults failed: %v", err)
	}

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	var parsed map[string]any
	if err := json.Unmarshal(results[0].RawExtraction, &parsed); err != nil {
		t.Errorf("RawExtraction is not valid JSON: %v", err)
	}
}

func strPtr(s string) *string { return &s }

// stubPromoter returns a fixed error so the adapter's error mapping can be
// exercised without a store.
type stubPromoter struct{ err error }

func (s stubPromoter) Promote(_ context.Context, _ uuid.UUID) (promoter.PromoteResult, error) {
	return promoter.PromoteResult{}, s.err
}

func (s stubPromoter) Entity() string { return "wiki_page" }

func TestIntelPromoterPortAdapter_MapsRouteToReview(t *testing.T) {
	inner := fmt.Errorf("promoter: wiki page requires a resolvable geo space but none matched: %w", promoter.ErrRouteToReview)
	a := &intelPromoterPortAdapter{prom: stubPromoter{err: inner}}

	_, err := a.Promote(t.Context(), uuid.New())

	var rte *worker.RouteToReviewError
	if !errors.As(err, &rte) {
		t.Fatalf("err = %T %v, want *worker.RouteToReviewError", err, err)
	}

	if !errors.Is(err, promoter.ErrRouteToReview) {
		t.Error("wrapped reason should still match promoter.ErrRouteToReview")
	}

	if !strings.Contains(err.Error(), "resolvable geo space") {
		t.Errorf("detail lost in mapping: %v", err)
	}
}

func TestIntelPromoterPortAdapter_PassesThroughOtherErrors(t *testing.T) {
	a := &intelPromoterPortAdapter{prom: stubPromoter{err: errors.New("db down")}}

	_, err := a.Promote(t.Context(), uuid.New())

	var rte *worker.RouteToReviewError
	if errors.As(err, &rte) {
		t.Fatalf("infra error must not map to RouteToReviewError: %v", err)
	}

	if err == nil || err.Error() != "db down" {
		t.Errorf("err = %v, want passthrough 'db down'", err)
	}
}

// ---------------------------------------------------------------------------
// Intel relevance classifier adapter — System One routing and fallback
// ---------------------------------------------------------------------------

type relevanceAdapterSettings struct {
	strings map[string]string
	floats  map[string]float64
	ints    map[string]int
	bools   map[string]bool
}

func (s relevanceAdapterSettings) GetStringOr(_ context.Context, key, fallback string) string {
	if v, ok := s.strings[key]; ok {
		return v
	}

	return fallback
}

func (s relevanceAdapterSettings) GetFloatOr(_ context.Context, key string, fallback float64) float64 {
	if v, ok := s.floats[key]; ok {
		return v
	}

	return fallback
}

func (s relevanceAdapterSettings) GetIntOr(_ context.Context, key string, fallback int) int {
	if v, ok := s.ints[key]; ok {
		return v
	}

	return fallback
}

func (s relevanceAdapterSettings) GetBoolOr(_ context.Context, key string, fallback bool) bool {
	if v, ok := s.bools[key]; ok {
		return v
	}

	return fallback
}

type relevanceTestProvider struct {
	name      string
	sendFn    func(ctx context.Context, req ai.Request) (ai.Response, error)
	sendCalls int
}

func (p *relevanceTestProvider) Name() string { return p.name }

func (p *relevanceTestProvider) Send(ctx context.Context, req ai.Request) (ai.Response, error) {
	p.sendCalls++
	if p.sendFn != nil {
		return p.sendFn(ctx, req)
	}

	return ai.Response{ProviderRef: p.name + "-ref", Status: relevanceTestSuccessStatus, Raw: map[string]any{}}, nil
}

func (p *relevanceTestProvider) ChatWithTools(context.Context, ai.ChatWithToolsRequest) (ai.ChatWithToolsResponse, error) {
	return ai.ChatWithToolsResponse{}, ai.ErrFunctionCallingUnsupported
}

func (p *relevanceTestProvider) VerifyWebhookSignature([]byte, string) error { return nil }
func (p *relevanceTestProvider) Models() []ai.ModelInfo                      { return nil }
func (p *relevanceTestProvider) FetchModels(context.Context) ([]ai.ModelInfo, error) {
	return nil, nil
}

type relevanceTestSystemOneProvider struct {
	relevanceTestProvider
	judgeFn    func(ctx context.Context, req ai.SystemOneRequest) (ai.SystemOneResponse, error)
	judgeCalls int
}

// Send mirrors the production TypeSafe provider's non-generative behavior:
// prompt-only requests fail before a network call so Dispatcher fallback can
// reach a generative provider. Typed payload adaptation itself is covered in
// the ai package tests.
func (p *relevanceTestSystemOneProvider) Send(_ context.Context, req ai.Request) (ai.Response, error) {
	p.sendCalls++

	if _, ok := req.Payload["systemone"]; !ok {
		if _, ok := req.Payload["state"]; !ok {
			return ai.Response{}, errors.New("typed payload required")
		}
	}

	return ai.Response{ProviderRef: p.name + "-ref", Status: relevanceTestSuccessStatus, Raw: map[string]any{}}, nil
}

func (p *relevanceTestSystemOneProvider) JudgeSystemOne(ctx context.Context, req ai.SystemOneRequest) (ai.SystemOneResponse, error) {
	p.judgeCalls++
	if p.judgeFn != nil {
		return p.judgeFn(ctx, req)
	}

	prob := 0.9

	return ai.SystemOneResponse{
		Model:   relevanceTestJevTestModel,
		Answers: map[string]ai.SystemOneAnswer{relevanceTestOnTopicQuestion: {Type: ai.SystemOneQuestionTypeNoul, Noul: &prob}},
		Usage:   ai.SystemOneUsage{InputTokens: 10},
	}, nil
}

func relevanceAdapterItem() (item relevanceItemInput, topics []string) {
	return relevanceItemInput{
		Title:   "Weekly ministry roundup",
		Summary: "New guidance covers permits and the visa bulletin plus routine notices for residents.",
		URL:     "https://news.example.com/policy/weekly",
	}, []string{"visa", "immigration"}
}

// relevanceItemInput aliases the relevance package input solely to keep the
// test helper signatures compact without hiding the production type.
type relevanceItemInput = relevance.ItemInput

func generativeClassifierResponse(onTopic bool) ai.Response {
	return ai.Response{
		ProviderRef: "generative-ref",
		Status:      relevanceTestSuccessStatus,
		Raw: map[string]any{
			"model": "generative-test",
			"usage": map[string]any{"total_tokens": float64(12)},
			"choices": []any{
				map[string]any{
					"message": map[string]any{
						relevanceTestContentKey: fmt.Sprintf(`{"on_topic": %t}`, onTopic),
					},
				},
			},
		},
	}
}

//nolint:gocyclo // assertion-heavy typed-request contract test.
func TestIntelRelevanceClassifierAdapter_SystemOnePreferred(t *testing.T) {
	t.Parallel()

	var captured ai.SystemOneRequest

	prob := 0.91
	judge := &relevanceTestSystemOneProvider{
		relevanceTestProvider: relevanceTestProvider{name: relevanceTestTypeSafeProviderName},
		judgeFn: func(_ context.Context, req ai.SystemOneRequest) (ai.SystemOneResponse, error) {
			captured = req

			return ai.SystemOneResponse{
				Model:       relevanceTestJevPinnedModel,
				Answers:     map[string]ai.SystemOneAnswer{relevanceTestOnTopicQuestion: {Type: ai.SystemOneQuestionTypeNoul, Noul: &prob}},
				Usage:       ai.SystemOneUsage{InputTokens: 20},
				ProviderRef: "jev-req-1",
			}, nil
		},
	}
	generative := &relevanceTestProvider{name: relevanceTestGenerativeProvider, sendFn: func(context.Context, ai.Request) (ai.Response, error) {
		return generativeClassifierResponse(false), nil
	}}

	d := ai.NewDispatcher()
	d.RegisterProvider(relevanceTestClassification, generative)
	d.RegisterProvider(relevanceTestClassification, judge)

	adapter := &intelRelevanceClassifierAdapter{d: d, settings: relevanceAdapterSettings{}}
	item, topics := relevanceAdapterItem()
	item.Summary = strings.Repeat("x", 600)

	result, err := adapter.ClassifyDetailed(t.Context(), item, topics)
	if err != nil {
		t.Fatalf("ClassifyDetailed: %v", err)
	}

	if !result.OnTopic || result.Uncertain || result.Engine != intelRelevanceBackendSystemOne || result.Model != relevanceTestJevPinnedModel {
		t.Errorf("result = %+v", result)
	}

	if !result.HasProbability || result.Probability != 0.91 {
		t.Errorf("probability = %v/%v", result.Probability, result.HasProbability)
	}

	if judge.judgeCalls != 1 {
		t.Errorf("judge calls = %d, want 1", judge.judgeCalls)
	}

	if generative.sendCalls != 0 {
		t.Errorf("generative fallback calls = %d, want 0", generative.sendCalls)
	}

	state, ok := captured.State.(map[string]any)
	if !ok {
		t.Fatalf("state type = %T", captured.State)
	}

	if _, ok := state["platform_context"].(string); !ok {
		t.Error("state missing platform_context")
	}

	if got, ok := state["channel_topics"].([]string); !ok || len(got) != 2 {
		t.Errorf("channel_topics = %#v", state["channel_topics"])
	}

	stateItem, ok := state["item"].(map[string]any)
	if !ok {
		t.Fatalf("state item = %#v", state["item"])
	}

	summary, ok := stateItem["summary"].(string)
	if !ok {
		t.Fatalf("state summary = %#v", stateItem["summary"])
	}

	if got := len([]rune(summary)); got != intelClassifierSummaryMaxRunes {
		t.Errorf("summary runes = %d, want %d", got, intelClassifierSummaryMaxRunes)
	}

	question := captured.Questions[relevanceTestOnTopicQuestion]
	if question.Type != ai.SystemOneQuestionTypeNoul {
		t.Errorf("question type = %q", question.Type)
	}
}

func TestIntelRelevanceClassifierAdapter_SystemOneUncertain(t *testing.T) {
	t.Parallel()

	prob := 0.5
	judge := &relevanceTestSystemOneProvider{
		relevanceTestProvider: relevanceTestProvider{name: relevanceTestTypeSafeProviderName},
		judgeFn: func(context.Context, ai.SystemOneRequest) (ai.SystemOneResponse, error) {
			return ai.SystemOneResponse{
				Model:   relevanceTestJevTestModel,
				Answers: map[string]ai.SystemOneAnswer{relevanceTestOnTopicQuestion: {Type: ai.SystemOneQuestionTypeNoul, Noul: &prob}},
				Usage:   ai.SystemOneUsage{InputTokens: 5},
			}, nil
		},
	}

	d := ai.NewDispatcher()
	d.RegisterProvider(relevanceTestClassification, judge)

	adapter := &intelRelevanceClassifierAdapter{d: d, settings: relevanceAdapterSettings{}}
	item, topics := relevanceAdapterItem()

	result, err := adapter.ClassifyDetailed(t.Context(), item, topics)
	if err != nil {
		t.Fatalf("ClassifyDetailed: %v", err)
	}

	if !result.Uncertain {
		t.Errorf("result = %+v, want uncertain middle band", result)
	}
}

func TestIntelRelevanceClassifierAdapter_AutoFallsBackToGenerative(t *testing.T) {
	t.Parallel()

	judge := &relevanceTestSystemOneProvider{
		relevanceTestProvider: relevanceTestProvider{name: relevanceTestTypeSafeProviderName},
		judgeFn: func(context.Context, ai.SystemOneRequest) (ai.SystemOneResponse, error) {
			return ai.SystemOneResponse{}, errors.New("typesafe unavailable")
		},
	}
	generative := &relevanceTestProvider{name: relevanceTestGenerativeProvider, sendFn: func(context.Context, ai.Request) (ai.Response, error) {
		return generativeClassifierResponse(false), nil
	}}

	d := ai.NewDispatcher()
	d.RegisterProvider(relevanceTestClassification, judge)
	d.RegisterProvider(relevanceTestClassification, generative)

	adapter := &intelRelevanceClassifierAdapter{d: d, settings: relevanceAdapterSettings{}}
	item, topics := relevanceAdapterItem()

	result, err := adapter.ClassifyDetailed(t.Context(), item, topics)
	if err != nil {
		t.Fatalf("ClassifyDetailed: %v", err)
	}

	if result.OnTopic || result.Engine != intelRelevanceBackendGenerative {
		t.Errorf("result = %+v, want generative off-topic", result)
	}

	if judge.judgeCalls != 1 || generative.sendCalls != 1 {
		t.Errorf("calls judge/generative = %d/%d, want 1/1", judge.judgeCalls, generative.sendCalls)
	}
}

func TestIntelRelevanceClassifierBackendModes(t *testing.T) {
	t.Parallel()

	newJudge := func(err error) *relevanceTestSystemOneProvider {
		return &relevanceTestSystemOneProvider{
			relevanceTestProvider: relevanceTestProvider{name: relevanceTestTypeSafeProviderName},
			judgeFn: func(context.Context, ai.SystemOneRequest) (ai.SystemOneResponse, error) {
				if err != nil {
					return ai.SystemOneResponse{}, err
				}

				prob := 0.9

				return ai.SystemOneResponse{
					Model:   relevanceTestJevTestModel,
					Answers: map[string]ai.SystemOneAnswer{relevanceTestOnTopicQuestion: {Type: ai.SystemOneQuestionTypeNoul, Noul: &prob}},
					Usage:   ai.SystemOneUsage{InputTokens: 5},
				}, nil
			},
		}
	}

	t.Run("systemone mode disables generative fallback", func(t *testing.T) {
		t.Parallel()

		judge := newJudge(errors.New("typed backend down"))
		generative := &relevanceTestProvider{name: relevanceTestGenerativeProvider, sendFn: func(context.Context, ai.Request) (ai.Response, error) {
			return generativeClassifierResponse(true), nil
		}}

		d := ai.NewDispatcher()
		d.RegisterProvider(relevanceTestClassification, judge)
		d.RegisterProvider(relevanceTestClassification, generative)

		adapter := &intelRelevanceClassifierAdapter{
			d: d,
			settings: relevanceAdapterSettings{strings: map[string]string{
				"intel.relevance.classifier_backend": intelRelevanceBackendSystemOne,
			}},
		}
		item, topics := relevanceAdapterItem()

		_, err := adapter.ClassifyDetailed(t.Context(), item, topics)
		if err == nil {
			t.Fatal("expected systemone error")
		}

		if generative.sendCalls != 0 {
			t.Errorf("generative calls = %d, want 0", generative.sendCalls)
		}
	})

	t.Run("generative mode skips systemone", func(t *testing.T) {
		t.Parallel()

		judge := newJudge(nil)
		generative := &relevanceTestProvider{name: relevanceTestGenerativeProvider, sendFn: func(context.Context, ai.Request) (ai.Response, error) {
			return generativeClassifierResponse(true), nil
		}}

		d := ai.NewDispatcher()
		d.RegisterProvider(relevanceTestClassification, judge)
		d.RegisterProvider(relevanceTestClassification, generative)

		adapter := &intelRelevanceClassifierAdapter{
			d: d,
			settings: relevanceAdapterSettings{strings: map[string]string{
				"intel.relevance.classifier_backend": intelRelevanceBackendGenerative,
			}},
		}
		item, topics := relevanceAdapterItem()

		result, err := adapter.ClassifyDetailed(t.Context(), item, topics)
		if err != nil {
			t.Fatalf("ClassifyDetailed: %v", err)
		}

		if !result.OnTopic || result.Engine != intelRelevanceBackendGenerative {
			t.Errorf("result = %+v", result)
		}

		if judge.judgeCalls != 0 || generative.sendCalls != 1 {
			t.Errorf("calls judge/generative = %d/%d, want 0/1", judge.judgeCalls, generative.sendCalls)
		}
	})
}

func TestIntelSystemOneThresholdAndTimeoutSettings(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	on, off := intelSystemOneThresholds(ctx, relevanceAdapterSettings{})
	if on != intelSystemOneDefaultOnThreshold || off != intelSystemOneDefaultOffThreshold {
		t.Errorf("defaults = %v/%v", on, off)
	}

	on, off = intelSystemOneThresholds(ctx, relevanceAdapterSettings{floats: map[string]float64{
		"intel.relevance.systemone_on_threshold":  0.8,
		"intel.relevance.systemone_off_threshold": 0.2,
	}})
	if on != 0.8 || off != 0.2 {
		t.Errorf("configured = %v/%v, want 0.8/0.2", on, off)
	}

	// Inverted values are rejected as a pair.
	on, off = intelSystemOneThresholds(ctx, relevanceAdapterSettings{floats: map[string]float64{
		"intel.relevance.systemone_on_threshold":  0.2,
		"intel.relevance.systemone_off_threshold": 0.8,
	}})
	if on != intelSystemOneDefaultOnThreshold || off != intelSystemOneDefaultOffThreshold {
		t.Errorf("inverted values should reset to defaults, got %v/%v", on, off)
	}

	if got := intelSystemOneTimeout(ctx, relevanceAdapterSettings{ints: map[string]int{"intel.relevance.systemone_timeout_ms": 1}}); got != time.Duration(intelSystemOneMinTimeoutMS)*time.Millisecond {
		t.Errorf("min clamp = %v", got)
	}

	if got := intelSystemOneTimeout(ctx, relevanceAdapterSettings{ints: map[string]int{"intel.relevance.systemone_timeout_ms": 99999}}); got != time.Duration(intelSystemOneMaxTimeoutMS)*time.Millisecond {
		t.Errorf("max clamp = %v", got)
	}
}

type relevanceUsageRow struct {
	provider         string
	model            string
	taskType         string
	requestRef       string
	promptTokens     int32
	completionTokens int32
	totalTokens      int32
	costUSD          float64
}

type relevanceUsageStoreFake struct {
	rows []relevanceUsageRow
}

func (s *relevanceUsageStoreFake) RecordAIUsage(_ context.Context, _ pgtype.UUID, provider, model, taskType, requestRef string, promptTokens, completionTokens, totalTokens int32, costUSD float64) error {
	s.rows = append(s.rows, relevanceUsageRow{
		provider:         provider,
		model:            model,
		taskType:         taskType,
		requestRef:       requestRef,
		promptTokens:     promptTokens,
		completionTokens: completionTokens,
		totalTokens:      totalTokens,
		costUSD:          costUSD,
	})

	return nil
}

func TestIntelRelevanceClassifierAdapter_SystemOneUsageMetering(t *testing.T) {
	t.Parallel()

	prob := 0.9
	judge := &relevanceTestSystemOneProvider{
		relevanceTestProvider: relevanceTestProvider{name: "TypeSafe Production"},
		judgeFn: func(context.Context, ai.SystemOneRequest) (ai.SystemOneResponse, error) {
			return ai.SystemOneResponse{
				Model:       relevanceTestJevPinnedModel,
				Answers:     map[string]ai.SystemOneAnswer{relevanceTestOnTopicQuestion: {Type: ai.SystemOneQuestionTypeNoul, Noul: &prob}},
				Usage:       ai.SystemOneUsage{InputTokens: 20, OutputTokens: 3},
				ProviderRef: "jev-req-metered",
			}, nil
		},
	}

	d := ai.NewDispatcher()
	d.RegisterProvider(relevanceTestClassification, judge)

	store := &relevanceUsageStoreFake{}
	settings := relevanceAdapterSettings{floats: map[string]float64{
		"ai.provider.typesafe.cost_per_1k_tokens_usd": 0.000042,
	}}
	adapter := &intelRelevanceClassifierAdapter{
		d:        d,
		settings: settings,
		usage: &intelUsageRecorder{
			store: store,
			costs: ai.NewCostEstimator(settings),
		},
	}
	item, topics := relevanceAdapterItem()

	if _, err := adapter.ClassifyDetailed(t.Context(), item, topics); err != nil {
		t.Fatalf("ClassifyDetailed: %v", err)
	}

	if len(store.rows) != 1 {
		t.Fatalf("usage rows = %d, want 1", len(store.rows))
	}

	row := store.rows[0]
	if row.provider != "TypeSafe Production" || row.model != relevanceTestJevPinnedModel || row.taskType != "intel_classification" || row.requestRef != "jev-req-metered" {
		t.Errorf("usage identity row = %+v", row)
	}

	if row.promptTokens != 20 || row.completionTokens != 3 || row.totalTokens != 23 {
		t.Errorf("usage token row = %+v, want 20/3/23", row)
	}

	// TypeSafe bills input tokens only: 20 tokens at $0.000042 per 1k.
	wantCost := 20 * 0.000042 / 1000
	if math.Abs(row.costUSD-wantCost) > 1e-12 {
		t.Errorf("cost = %.12f, want %.12f", row.costUSD, wantCost)
	}
}

func TestIntelRelevanceClassifierAdapter_SystemOneDecisionTableAndTimeout(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		probability   float64
		wantOnTopic   bool
		wantUncertain bool
	}{
		{name: "high decisive on", probability: 0.65, wantOnTopic: true},
		{name: "low decisive off", probability: 0.35, wantOnTopic: false},
		{name: "middle uncertain", probability: 0.5, wantOnTopic: true, wantUncertain: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			prob := tt.probability
			judge := &relevanceTestSystemOneProvider{
				relevanceTestProvider: relevanceTestProvider{name: relevanceTestTypeSafeProviderName},
				judgeFn: func(ctx context.Context, _ ai.SystemOneRequest) (ai.SystemOneResponse, error) {
					if _, ok := ctx.Deadline(); !ok {
						t.Error("systemone judgment context has no deadline")
					}

					return ai.SystemOneResponse{
						Model:   relevanceTestJevTestModel,
						Answers: map[string]ai.SystemOneAnswer{relevanceTestOnTopicQuestion: {Type: ai.SystemOneQuestionTypeNoul, Noul: &prob}},
						Usage:   ai.SystemOneUsage{InputTokens: 1},
					}, nil
				},
			}

			d := ai.NewDispatcher()
			d.RegisterProvider(relevanceTestClassification, judge)

			adapter := &intelRelevanceClassifierAdapter{
				d: d,
				settings: relevanceAdapterSettings{ints: map[string]int{
					"intel.relevance.systemone_timeout_ms": intelSystemOneMinTimeoutMS,
				}},
			}
			item, topics := relevanceAdapterItem()

			result, err := adapter.ClassifyDetailed(t.Context(), item, topics)
			if err != nil {
				t.Fatalf("ClassifyDetailed: %v", err)
			}

			if result.OnTopic != tt.wantOnTopic || result.Uncertain != tt.wantUncertain {
				t.Errorf("result = %+v, want on=%v uncertain=%v", result, tt.wantOnTopic, tt.wantUncertain)
			}
		})
	}
}

func TestIntelRelevanceClassifierAdapter_MalformedTypedAnswerFallsBackInAuto(t *testing.T) {
	t.Parallel()

	judge := &relevanceTestSystemOneProvider{
		relevanceTestProvider: relevanceTestProvider{name: relevanceTestTypeSafeProviderName},
		judgeFn: func(context.Context, ai.SystemOneRequest) (ai.SystemOneResponse, error) {
			// Simulate a compatible backend that violates the typed contract:
			// the required noul answer is absent. This must not become a
			// false off-topic verdict.
			return ai.SystemOneResponse{Model: "bad-systemone", Answers: map[string]ai.SystemOneAnswer{}}, nil
		},
	}
	generative := &relevanceTestProvider{name: relevanceTestGenerativeProvider, sendFn: func(context.Context, ai.Request) (ai.Response, error) {
		return generativeClassifierResponse(true), nil
	}}

	d := ai.NewDispatcher()
	d.RegisterProvider(relevanceTestClassification, judge)
	d.RegisterProvider(relevanceTestClassification, generative)

	adapter := &intelRelevanceClassifierAdapter{d: d, settings: relevanceAdapterSettings{}}
	item, topics := relevanceAdapterItem()

	result, err := adapter.ClassifyDetailed(t.Context(), item, topics)
	if err != nil {
		t.Fatalf("ClassifyDetailed: %v", err)
	}

	if !result.OnTopic || result.Engine != intelRelevanceBackendGenerative {
		t.Errorf("result = %+v, want generative on-topic fallback", result)
	}

	if judge.judgeCalls != 1 || generative.sendCalls != 1 {
		t.Errorf("calls judge/generative = %d/%d, want 1/1", judge.judgeCalls, generative.sendCalls)
	}
}
