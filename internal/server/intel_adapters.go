package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/brand"
	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/curator"
	"github.com/jedafe/japa/internal/intelligence/extractassist"
	"github.com/jedafe/japa/internal/intelligence/extractor"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/extriple"
	"github.com/jedafe/japa/internal/intelligence/promoter"
	"github.com/jedafe/japa/internal/intelligence/relevance"
	"github.com/jedafe/japa/internal/intelligence/sources"
	intel_stores "github.com/jedafe/japa/internal/intelligence/stores"
	"github.com/jedafe/japa/internal/studio"
	"github.com/jedafe/japa/internal/worker"
)

// intelSchedulerSourceAdapter wraps *sources.Store so it satisfies the
// scheduler.DueSourceLister and scheduler.DueChannelLister interfaces. The
// sources store exposes ListDue / ListDueChannels (the gen
// ListDueIntelSources / ListDueIntelChannels queries); the adapter passes
// the configured ID through. Per ADR-112 Amendment 2, all intelligence
// queries are platform-scoped.
type intelSchedulerSourceAdapter struct {
	store *sources.Store
}

func (a *intelSchedulerSourceAdapter) ListDue(ctx context.Context, limit int32) ([]gen.IntelSource, error) {
	return a.store.ListDue(ctx, limit)
}

// ListDueChannels satisfies scheduler.DueChannelLister — the intel-channels
// Phase 1 scheduling unit is the channel, not the source.
func (a *intelSchedulerSourceAdapter) ListDueChannels(ctx context.Context, limit int32) ([]gen.IntelSourceChannel, error) {
	return a.store.ListDueChannels(ctx, limit)
}

// intelUsageRecorder meters worker-side AI calls (LLM extraction, relevance
// classification) into ai_usage_log. These calls bypass the HTTP handlers —
// the only place usage was previously recorded — so pipeline spend and
// per-provider failure behaviour were invisible to ops.
// intelAIUsageStore is the narrow insert surface needed for worker-side
// metering. *ai.Store satisfies it in production; tests substitute a fake.
type intelAIUsageStore interface {
	RecordAIUsage(ctx context.Context, userID pgtype.UUID, provider, model, taskType, requestRef string, promptTokens, completionTokens, totalTokens int32, costUSD float64) error
}

type intelUsageRecorder struct {
	store intelAIUsageStore
	costs *ai.CostEstimator
}

// saturateTokenCount clamps a provider-reported token count to the int32
// range so int→int32 conversions can never wrap on 64-bit platforms
// (gosec G115). Provider counts are small in practice; an absurd value
// saturates instead of corrupting the metering row.
func saturateTokenCount(v int) int32 {
	if v < 0 {
		return 0
	}

	if v > math.MaxInt32 {
		return math.MaxInt32
	}

	return int32(v)
}

// record inserts one usage row. Errors are logged and swallowed — metering
// must never break the pipeline it observes.
func (r *intelUsageRecorder) record(ctx context.Context, taskType, provider, model, requestRef string, usage ai.TokenUsage) {
	r.recordMetered(ctx, taskType, provider, model, requestRef, usage, usage.TotalTokens, provider)
}

// recordTypeSafeSystemOne records complete System One token counts but uses
// the provider-type cost key and input tokens as the billable quantity. The
// admin-supplied display name remains in the usage row while cost resolution
// stays stable when a row is named "TypeSafe Production" rather than
// literally "typesafe".
func (r *intelUsageRecorder) recordTypeSafeSystemOne(ctx context.Context, taskType, provider, model, requestRef string, usage ai.TokenUsage) {
	r.recordMetered(ctx, taskType, provider, model, requestRef, usage, usage.PromptTokens, ai.TypeSafeProviderType)
}

// recordMetered inserts one usage row. Errors are logged and swallowed —
// metering must never break the pipeline it observes. costProvider controls
// only price lookup; provider is the value persisted for operator reporting.
func (r *intelUsageRecorder) recordMetered(ctx context.Context, taskType, provider, model, requestRef string, usage ai.TokenUsage, billableTokens int, costProvider string) {
	if r == nil || r.store == nil {
		return
	}

	cost := 0.0
	if r.costs != nil {
		cost = r.costs.Estimate(ctx, costProvider, model, billableTokens)
	}

	if err := r.store.RecordAIUsage(ctx, pgtype.UUID{}, provider, model, taskType, requestRef,
		saturateTokenCount(usage.PromptTokens), saturateTokenCount(usage.CompletionTokens), saturateTokenCount(usage.TotalTokens), cost); err != nil {
		slog.Warn("intel: record ai usage failed", "task_type", taskType, "provider", provider, "error", err)
	}
}

// intelMeteredAIGateway wraps the dispatcher handed to the extractor so every
// successful extraction call is metered. Extraction is the highest-volume AI
// consumer in the platform (one call per crawled document per entity type);
// leaving it unmetered hid the heaviest spend.
type intelMeteredAIGateway struct {
	inner extractor.AIGateway
	usage *intelUsageRecorder
}

func (g *intelMeteredAIGateway) ChatWithTools(ctx context.Context, category string, req ai.ChatWithToolsRequest) (ai.ChatWithToolsResponse, error) {
	resp, err := g.inner.ChatWithTools(ctx, category, req)
	if err == nil {
		model := resp.Model
		if model == "" {
			model = req.Model
		}

		g.usage.record(ctx, "intel_"+category, resp.ProviderName, model, resp.ProviderRef, resp.Usage)
	}

	return resp, err
}

// intelExtractorPortAdapter wraps *extractor.Extractor so it satisfies the
// worker.intelExtractorPort interface without the worker package importing
// internal/intelligence/extractor (which would close the cycle
// extractor → ai → auth → worker). The adapter looks up the entity schema
// by entityType from the schemas registry; the worker derives entityType
// from the source's category via schemas.CategoryToEntityType.
type intelExtractorPortAdapter struct {
	ext    *extractor.Extractor
	assist *extractassist.Assessor
	usage  *intelUsageRecorder
}

// Extract calls the underlying extractor with the schema for the given
// entityType and returns a slice of worker.IntelExtractResult values, one
// per extracted record, with per-record aggregate confidence and a stable
// external_key. If the extractor returns ErrExtractionRetriesExhausted, the
// error is wrapped with the worker's port-level sentinel so HandleIntelExtract
// can detect it via errors.Is and route the record to REVIEW_REQUIRED instead
// of failing the task (BUG-16 fix).
//
// For RSS-sourced news records, a rule-based extractor is tried first —
// it parses the RSS XML directly and maps feed item fields to the news
// schema without an LLM call. This ensures news records get structured
// data even when no AI provider is configured (or the provider returns
// auth errors). When rule-based extraction succeeds, its result is used
// directly; otherwise the flow falls through to the LLM extractor.
func (a *intelExtractorPortAdapter) Extract(ctx context.Context, entityType, sourceURL, sourceType, sourceText string) ([]worker.IntelExtractResult, error) {
	schema, ok := schemas.ForEntityType(entityType)
	if !ok {
		return nil, fmt.Errorf("intel: no schema registered for entity type %q", entityType)
	}

	// Curate-only entity types (article, event, dataset) have no prompt
	// template and must never reach the LLM — a dispatch here is a
	// pipeline routing bug. The worker pre-checks via schemas.IsCurateOnly;
	// this is the defense-in-depth guard at the port boundary.
	if schemas.IsCurateOnly(entityType) {
		return nil, fmt.Errorf("%w: %q", schemas.ErrCurateOnlyEntityType, entityType)
	}

	// Try rule-based extraction first (RSS news feeds). This avoids an
	// LLM call for structured XML content that can be parsed directly.
	if rbResult, rbOK := extractor.RuleBasedExtract(schema, sourceURL, sourceType, sourceText); rbOK {
		return a.recordsToResults(schema, sourceURL, rbResult.Records)
	}

	result, err := a.ext.Extract(ctx, schema, sourceURL, sourceType, sourceText)
	if err != nil {
		if errors.Is(err, extractor.ErrExtractionRetriesExhausted) {
			return nil, fmt.Errorf("%w: %w", worker.ErrIntelExtractionRetriesExhausted, err)
		}

		return nil, err
	}

	return a.recordsToResultsWithAssist(ctx, schema, sourceURL, sourceText, result.Records)
}

// WithExtractionAssistBudget attaches one per-document assessment budget to
// the worker context. A mixed source can run several entity-type extraction
// passes; without a shared budget each pass would receive the configured
// record cap independently. The method is deliberately optional at the worker
// port level so test adapters do not need to implement it.
func (a *intelExtractorPortAdapter) WithExtractionAssistBudget(ctx context.Context) context.Context {
	if a.assist == nil || extractassist.AssessmentBudgetFromContext(ctx) != nil {
		return ctx
	}

	return extractassist.WithAssessmentBudget(ctx, extractassist.NewAssessmentBudget())
}

// SupportsPrompt reports whether the extractor has a prompt template
// registered for entityType — the worker consults it before dispatching so
// a schema-registered type with no template degrades to a review stub
// (no_prompt_template) instead of failing the whole task on buildPrompt's
// deterministic error.
func (a *intelExtractorPortAdapter) SupportsPrompt(entityType string) bool {
	return extractor.HasPromptTemplate(entityType)
}

// intelPromoterPortAdapter wraps a promoter.Promoter so it satisfies the
// worker.intelPromoterPort interface without the worker package importing
// internal/intelligence/promoter. One adapter is registered per domain
// (scholarship, job, visa, housing, remittance, cost_of_living, and the
// 7 guide content types), keyed by Entity() in the promoter map.
type intelPromoterPortAdapter struct {
	prom promoter.Promoter
}

func (a *intelPromoterPortAdapter) Promote(ctx context.Context, recordID uuid.UUID) (worker.IntelPromoteResult, error) {
	result, err := a.prom.Promote(ctx, recordID)
	if err != nil {
		// Map the domain-level "data can't be promoted" sentinel onto the
		// worker-side type so HandleIntelPromote can route the record to the
		// review queue (the worker can't import promoter — import cycle).
		if errors.Is(err, promoter.ErrRouteToReview) {
			return worker.IntelPromoteResult{}, &worker.RouteToReviewError{Reason: err}
		}

		return worker.IntelPromoteResult{}, err
	}

	return worker.IntelPromoteResult{
		DomainID:      result.DomainID,
		ContentID:     result.ContentID,
		Action:        result.Action,
		ChangedFields: result.ChangedFields,
	}, nil
}

func (a *intelPromoterPortAdapter) Entity() string {
	return a.prom.Entity()
}

// intelCuratorPortAdapter wraps *curator.Registry so it satisfies the
// worker.intelCuratorPort interface without the worker package importing
// internal/intelligence/curator (which would close the cycle
// worker → curator → extractor → ai → auth → worker). The registry
// dispatches on the channel's crawl_method; a method with no curator maps
// curator.ErrNoCurator onto the worker's ErrIntelNoCurator sentinel so
// HandleIntelCurateChannel falls back to intel:extract.
type intelCuratorPortAdapter struct {
	reg *curator.Registry
}

func (a *intelCuratorPortAdapter) Curate(ctx context.Context, body []byte, contentType string, ch sources.Channel) ([]worker.IntelCuratedRecord, error) {
	recs, err := a.reg.Curate(ctx, body, contentType, ch)
	if err != nil {
		if errors.Is(err, curator.ErrNoCurator) {
			return nil, fmt.Errorf("%w: %w", worker.ErrIntelNoCurator, err)
		}

		return nil, err
	}

	out := make([]worker.IntelCuratedRecord, 0, len(recs))

	for i, rec := range recs {
		raw, err := json.Marshal(rec.Extraction)
		if err != nil {
			return nil, fmt.Errorf("intel: marshal curated record %d: %w", i, err)
		}

		// Schema-only mean per the high-quality-composition spec: non-schema
		// keys must never contribute to the gating confidence, whichever
		// pipeline surface produced them. Curators emit schema fields only
		// today, so this is identical in practice — the constraint is
		// structural, not behavioral. Unknown entity types fall back to the
		// all-fields mean (they carry no schema to mean against).
		conf := extractor.ConfidenceOverall(rec.Extraction)
		if schema, ok := schemas.ForEntityType(rec.EntityType); ok {
			conf = extriple.MeanSchemaConfidenceExtraction(rec.Extraction, schema)
		}

		if conf <= 0 {
			conf = 1.0 // curated fields are deterministic — full confidence
		}

		out = append(out, worker.IntelCuratedRecord{
			RawExtraction:     raw,
			ConfidenceOverall: conf,
			ExternalKey:       rec.ExternalKey,
			EntityType:        rec.EntityType,
		})
	}

	return out, nil
}

// Intel relevance classifier routing values and defaults. The live values
// are system_settings; these constants are only the spec'd fallbacks and
// clamps (specs/2026-12-16-intel-systemone-relevance.md).
const (
	intelRelevanceBackendAuto       = "auto"
	intelRelevanceBackendSystemOne  = "systemone"
	intelRelevanceBackendGenerative = "generative"

	intelSystemOneDefaultOnThreshold     = 0.65
	intelSystemOneDefaultOffThreshold    = 0.35
	intelSystemOneDefaultTimeoutMS       = 8000
	intelSystemOneMinTimeoutMS           = 1000
	intelSystemOneMaxTimeoutMS           = 30000
	intelClassifierSummaryMaxRunes       = 500
	intelSystemOneTitleKey               = "title"
	intelSystemOneOnTopicQuestion        = "on_topic"
	intelRelevanceClassificationCategory = "classification"
)

// intelRelevanceClassifierAdapter adapts the §20 AI dispatcher to the
// worker's relevance.Classifier port for the borderline band. In auto mode
// it prefers a typed System One noul judgment and falls back to the legacy
// generative JSON prompt when the typed capability is absent or errors.
// Uncertain probabilities and provider failures remain fail-open in the
// relevance gate; they are never interpreted as off-topic.
//
// Ref: japaconnect-engineering/specs/2026-12-16-intel-systemone-relevance.md.
// intelRelevanceSettingsReader is the narrow hot-reloadable settings surface
// the relevance classifier needs. *config.Settings satisfies it in production;
// tests can substitute a small fake without a database.
type intelRelevanceSettingsReader interface {
	GetStringOr(ctx context.Context, key, fallback string) string
	GetFloatOr(ctx context.Context, key string, fallback float64) float64
	GetIntOr(ctx context.Context, key string, fallback int) int
}

type intelRelevanceClassifierAdapter struct {
	d        *ai.Dispatcher
	settings intelRelevanceSettingsReader
	usage    *intelUsageRecorder
}

// classifierBackend resolves the hot-reloadable backend mode using the
// spec's unknown-value-as-auto rule.
func (a *intelRelevanceClassifierAdapter) classifierBackend(ctx context.Context) string {
	backend := intelRelevanceBackendAuto
	if a.settings != nil {
		backend = strings.ToLower(strings.TrimSpace(a.settings.GetStringOr(ctx, "intel.relevance.classifier_backend", intelRelevanceBackendAuto)))
	}

	switch backend {
	case intelRelevanceBackendSystemOne, intelRelevanceBackendGenerative:
		return backend
	default:
		return intelRelevanceBackendAuto
	}
}

func (a *intelRelevanceClassifierAdapter) systemOneModel(ctx context.Context) string {
	if a.settings == nil {
		return ""
	}

	return strings.TrimSpace(a.settings.GetStringOr(ctx, "intel.relevance.systemone_model", ""))
}

func (a *intelRelevanceClassifierAdapter) generativeModel(ctx context.Context) string {
	if a.settings == nil {
		return ""
	}

	return strings.TrimSpace(a.settings.GetStringOr(ctx, "intel.relevance.classifier_model", ""))
}

func (a *intelRelevanceClassifierAdapter) classificationChainVersion() string {
	if a.d == nil {
		return "unversioned"
	}

	if version := a.d.CategoryCacheVersion(intelRelevanceClassificationCategory); version != "" {
		return version
	}

	return "unversioned"
}

func (a *intelRelevanceClassifierAdapter) systemOneCacheIdentity(ctx context.Context) string {
	onThreshold, offThreshold := intelSystemOneThresholds(ctx, a.settings)

	return "systemone|model=" + a.systemOneModel(ctx) +
		"|on=" + strconv.FormatFloat(onThreshold, 'f', -1, 64) +
		"|off=" + strconv.FormatFloat(offThreshold, 'f', -1, 64) +
		"|chain=" + a.classificationChainVersion()
}

func (a *intelRelevanceClassifierAdapter) generativeCacheIdentity(ctx context.Context) string {
	return "generative|model=" + a.generativeModel(ctx) +
		"|chain=" + a.classificationChainVersion()
}

// ClassifierCacheReadIdentities implements relevance.CacheIdentityProvider.
// Auto mode deliberately does not read generative entries while a typed
// provider is registered: a transient fallback outcome must not suppress the
// preferred typed backend for the seven-day cache lifetime.
func (a *intelRelevanceClassifierAdapter) ClassifierCacheReadIdentities(ctx context.Context) []string {
	systemOneIdentity := a.systemOneCacheIdentity(ctx)
	generativeIdentity := a.generativeCacheIdentity(ctx)

	switch a.classifierBackend(ctx) {
	case intelRelevanceBackendSystemOne:
		return []string{systemOneIdentity}
	case intelRelevanceBackendGenerative:
		return []string{generativeIdentity}
	default:
		if a.d != nil && a.d.HasSystemOneProvider(intelRelevanceClassificationCategory) {
			return []string{systemOneIdentity}
		}

		return []string{generativeIdentity}
	}
}

// ClassifierCacheWriteIdentity implements relevance.CacheIdentityProvider.
// A generative result is cacheable in explicit generative mode, or in auto
// mode only when no typed provider exists at decision time. A fallback caused
// by a typed-provider outage returns an empty identity and is not cached.
func (a *intelRelevanceClassifierAdapter) ClassifierCacheWriteIdentity(ctx context.Context, result relevance.ClassifierResult) string {
	switch result.Engine {
	case intelRelevanceBackendSystemOne:
		return a.systemOneCacheIdentity(ctx)
	case intelRelevanceBackendGenerative:
		backend := a.classifierBackend(ctx)
		if backend == intelRelevanceBackendGenerative {
			return a.generativeCacheIdentity(ctx)
		}

		if backend == intelRelevanceBackendAuto && (a.d == nil || !a.d.HasSystemOneProvider(intelRelevanceClassificationCategory)) {
			return a.generativeCacheIdentity(ctx)
		}
	}

	return ""
}

// Classify preserves the original boolean port for compatibility. The
// relevance gate prefers ClassifyDetailed; this wrapper treats the uncertain
// middle band as pass-through-positive rather than manufacturing a negative.
func (a *intelRelevanceClassifierAdapter) Classify(ctx context.Context, item relevance.ItemInput, topics []string) (bool, error) {
	result, err := a.ClassifyDetailed(ctx, item, topics)
	if err != nil {
		return false, err
	}

	return result.OnTopic, nil
}

// ClassifyDetailed routes the judgment according to
// intel.relevance.classifier_backend. auto is typed-first with a generative
// fallback; systemone disables that fallback; generative preserves the legacy
// prompt-and-parse behavior exactly.
func (a *intelRelevanceClassifierAdapter) ClassifyDetailed(ctx context.Context, item relevance.ItemInput, topics []string) (relevance.ClassifierResult, error) {
	if a.d == nil || !a.d.HasCategory(intelRelevanceClassificationCategory) {
		return relevance.ClassifierResult{}, errors.New(`intel: no AI provider registered for category "classification"`)
	}

	backend := a.classifierBackend(ctx)

	if backend != intelRelevanceBackendGenerative {
		result, err := a.classifySystemOne(ctx, item, topics)
		if err == nil {
			return result, nil
		}

		if backend == intelRelevanceBackendSystemOne {
			return relevance.ClassifierResult{}, err
		}

		// Absence of a typed provider is an expected configuration state in
		// auto mode, not a provider incident. Log only real call failures.
		if !errors.Is(err, ai.ErrNoSystemOneProviders) && !errors.Is(err, ai.ErrNoProviders) {
			slog.Warn("intel: systemone relevance classification failed, falling back to generative", "error", err)
		}
	}

	return a.classifyGenerative(ctx, item, topics)
}

// classifySystemOne performs the typed noul judgment specified for the
// relevance pilot. It sends structured state — not a prompt — and applies
// the hot-reloadable probability decision table in code.
func (a *intelRelevanceClassifierAdapter) classifySystemOne(ctx context.Context, item relevance.ItemInput, topics []string) (relevance.ClassifierResult, error) {
	model := ""
	if a.settings != nil {
		model = a.systemOneModel(ctx)
	}

	onThreshold, offThreshold := intelSystemOneThresholds(ctx, a.settings)
	timeout := intelSystemOneTimeout(ctx, a.settings)

	judgeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	state := map[string]any{
		"platform_context": brand.Get() + " serves Nigerians/Africans researching migration, relocation, study abroad, work abroad, settlement, and diaspora life.",
		"channel_topics":   topics,
		"item": map[string]any{
			intelSystemOneTitleKey: item.Title,
			"url":                  item.URL,
			"summary":              truncateRunes(item.Summary, intelClassifierSummaryMaxRunes),
		},
	}

	req := ai.SystemOneRequest{
		Model: model,
		State: state,
		Questions: map[string]ai.SystemOneQuestion{
			intelSystemOneOnTopicQuestion: {
				Type:         ai.SystemOneQuestionTypeNoul,
				Instructions: "Is the item primarily relevant to migration, relocation, travel, study abroad, work abroad, jobs, scholarships, settlement, diaspora life, visas, or one of the channel topics?",
				Criteria: map[string]string{
					"true":  "The item's principal subject helps the platform audience research, decide, prepare, move, work, study, or settle abroad, or it is directly about a channel topic.",
					"false": "The item only mentions a relevant keyword incidentally, or its principal subject is local news, sport, entertainment, general politics, or another unrelated topic.",
				},
			},
		},
	}

	resp, err := a.d.DispatchSystemOne(judgeCtx, intelRelevanceClassificationCategory, req)
	if err != nil {
		return relevance.ClassifierResult{}, fmt.Errorf("intel: systemone relevance classification dispatch: %w", err)
	}

	answer, ok := resp.Answers[intelSystemOneOnTopicQuestion]
	if !ok || answer.Type != ai.SystemOneQuestionTypeNoul || answer.Noul == nil {
		return relevance.ClassifierResult{}, errors.New("intel: systemone relevance response missing typed on_topic noul answer")
	}

	probability := *answer.Noul
	if probability < 0 || probability > 1 {
		return relevance.ClassifierResult{}, fmt.Errorf("intel: systemone relevance probability %.4f out of range", probability)
	}

	usage := resp.Usage.TokenUsage()
	a.usage.recordTypeSafeSystemOne(ctx, "intel_classification", resp.ProviderName, resp.Model, resp.ProviderRef, usage)

	result := relevance.ClassifierResult{
		Probability:    probability,
		HasProbability: true,
		Engine:         intelRelevanceBackendSystemOne,
		Model:          resp.Model,
	}

	switch {
	case probability >= onThreshold:
		result.OnTopic = true
		return result, nil
	case probability <= offThreshold:
		result.OnTopic = false
		return result, nil
	default:
		// The uncertain middle is deliberately not forced into a boolean;
		// the gate returns borderline and the caller passes the item through.
		result.OnTopic = true
		result.Uncertain = true

		return result, nil
	}
}

// intelSystemOneThresholds resolves the decision-table cutoffs. Invalid or
// inverted values fall back as a pair so a partial bad override cannot
// silently invert the semantics.
func intelSystemOneThresholds(ctx context.Context, settings intelRelevanceSettingsReader) (on, off float64) {
	on, off = intelSystemOneDefaultOnThreshold, intelSystemOneDefaultOffThreshold
	if settings == nil {
		return on, off
	}

	configuredOn := settings.GetFloatOr(ctx, "intel.relevance.systemone_on_threshold", on)
	configuredOff := settings.GetFloatOr(ctx, "intel.relevance.systemone_off_threshold", off)

	if !intelFiniteUnitInterval(configuredOn) || !intelFiniteUnitInterval(configuredOff) || configuredOff >= configuredOn {
		return on, off
	}

	return configuredOn, configuredOff
}

// intelFiniteUnitInterval validates operator-configured probabilities.
// ParseFloat accepts NaN and ±Inf, and the ordinary <0||>1 range test fails
// to reject NaN because every comparison against NaN is false.
func intelFiniteUnitInterval(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
}

// intelSystemOneTimeout resolves and clamps the typed-classification deadline.
func intelSystemOneTimeout(ctx context.Context, settings intelRelevanceSettingsReader) time.Duration {
	ms := intelSystemOneDefaultTimeoutMS
	if settings != nil {
		ms = settings.GetIntOr(ctx, "intel.relevance.systemone_timeout_ms", ms)
	}

	if ms < intelSystemOneMinTimeoutMS {
		ms = intelSystemOneMinTimeoutMS
	}

	if ms > intelSystemOneMaxTimeoutMS {
		ms = intelSystemOneMaxTimeoutMS
	}

	return time.Duration(ms) * time.Millisecond
}

// classifyGenerative is the legacy cheap yes/no prompt path retained as the
// fallback and as an explicit operator-selectable backend for evaluation.
func (a *intelRelevanceClassifierAdapter) classifyGenerative(ctx context.Context, item relevance.ItemInput, topics []string) (relevance.ClassifierResult, error) {
	model := ""
	if a.settings != nil {
		model = a.generativeModel(ctx)
	}

	var b strings.Builder

	b.WriteString("You are a topical relevance classifier for " + brand.Get() + ", a platform for ")
	b.WriteString("Nigerians/Africans migrating, relocating, studying abroad, working abroad, or settling overseas.\n")

	if len(topics) > 0 {
		b.WriteString("The channel's topic vocabulary is: ")
		b.WriteString(strings.Join(topics, ", "))
		b.WriteString(".\n")
	}

	b.WriteString("Decide whether this item is topically relevant (migration, relocation, travel, study abroad, jobs, scholarships, settlement, diaspora, visas, or the channel topics above).\n\n")
	b.WriteString("Title: ")
	b.WriteString(item.Title)
	b.WriteString("\nURL: ")
	b.WriteString(item.URL)

	if item.Summary != "" {
		b.WriteString("\nSummary: ")
		b.WriteString(truncateRunes(item.Summary, intelClassifierSummaryMaxRunes))
	}

	b.WriteString("\n\nRespond with ONLY a JSON object (no markdown, no explanation): {\"on_topic\": true} or {\"on_topic\": false}")

	resp, err := a.d.Dispatch(ctx, intelRelevanceClassificationCategory, ai.Request{
		Category: intelRelevanceClassificationCategory,
		Payload: map[string]any{
			"prompt":     b.String(),
			"model":      model,
			"max_tokens": 32,
		},
	})
	if err != nil {
		return relevance.ClassifierResult{}, fmt.Errorf("intel: relevance classification dispatch: %w", err)
	}

	// Provider Raw shapes don't split prompt/completion tokens uniformly —
	// record the total so the call is at least visible in ai_usage_log.
	total := ai.ExtractTokens(resp)
	a.usage.record(ctx, "intel_classification", resp.ProviderName, ai.ExtractModel(resp), resp.ProviderRef,
		ai.TokenUsage{TotalTokens: total})

	onTopic, err := parseClassifierVerdict(intelClassifierText(resp.Raw))
	if err != nil {
		return relevance.ClassifierResult{}, err
	}

	responseModel := ai.ExtractModel(resp)
	if responseModel == "" {
		responseModel = model
	}

	return relevance.ClassifierResult{OnTopic: onTopic, Engine: intelRelevanceBackendGenerative, Model: responseModel}, nil
}

// truncateRunes bounds s by runes rather than bytes so multibyte text is
// never split inside a UTF-8 sequence.
func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}

	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}

	return string(runes[:maxRunes])
}

// intelClassifierText pulls the assistant message text out of an
// OpenAI-compatible choices array in the dispatch Response.Raw map.
// Mirrors spam.extractChoiceText (private to that package).
func intelClassifierText(raw map[string]any) string {
	choices, ok := raw["choices"].([]any)
	if !ok || len(choices) == 0 {
		return ""
	}

	first, ok := choices[0].(map[string]any)
	if !ok {
		return ""
	}

	msg, ok := first["message"].(map[string]any)
	if !ok {
		return ""
	}

	content, _ := msg["content"].(string)

	return content
}

// parseClassifierVerdict decodes the classifier's answer: the JSON shape
// {"on_topic": bool} first, then a lenient substring fallback for
// providers that answer "on_topic"/"off_topic"/"yes"/"no" bare.
func parseClassifierVerdict(text string) (bool, error) {
	cleaned := strings.TrimSpace(text)
	cleaned = strings.TrimPrefix(cleaned, "```json")
	cleaned = strings.TrimPrefix(cleaned, "```")
	cleaned = strings.TrimSuffix(cleaned, "```")
	cleaned = strings.TrimSpace(cleaned)

	var out struct {
		OnTopic  *bool `json:"on_topic"`
		Relevant *bool `json:"relevant"`
	}

	if err := json.Unmarshal([]byte(cleaned), &out); err == nil {
		if out.OnTopic != nil {
			return *out.OnTopic, nil
		}

		if out.Relevant != nil {
			return *out.Relevant, nil
		}
	}

	switch strings.ToLower(cleaned) {
	case "on_topic", "yes", "true", "relevant":
		return true, nil
	case "off_topic", "no", "false", "irrelevant", "not relevant":
		return false, nil
	}

	return false, fmt.Errorf("intel: unparseable classifier response: %q", cleaned)
}

// recordsToResultsWithAssist converts LLM-extracted records and then applies
// the optional System One extraction-assist pilot. Assist is deliberately
// fail-open: a typed-provider failure logs and leaves that record exactly as
// the extraction provider produced it. Rule-based and deterministic
// extractions bypass this method because they are not LLM output.
func (a *intelExtractorPortAdapter) recordsToResultsWithAssist(ctx context.Context, schema schemas.EntitySchema, sourceURL, sourceText string, records []extractor.Extraction) ([]worker.IntelExtractResult, error) {
	results, err := a.recordsToResults(schema, sourceURL, records)
	if err != nil || a.assist == nil || !a.assist.Enabled(ctx) {
		return results, err
	}

	maxRecords := a.assist.MaxRecords(ctx)
	budget := extractassist.AssessmentBudgetFromContext(ctx)
	assessedInPass := 0

	for i := range results {
		if !acquireExtractionAssistSlot(budget, maxRecords, assessedInPass) {
			break
		}

		outcome, assessErr := a.assist.Assess(ctx, schema, sourceURL, sourceText, records[i])
		if assessErr != nil {
			slog.Warn("intel: extraction assist failed, using baseline extraction", "entity_type", schema.EntityType, "record_index", i, "error", assessErr)
			// A typed-provider outage must not multiply worker latency or spend by
			// the per-document record cap. Later records keep baseline behavior;
			// the next document/crawl gets its own opportunity.
			break
		}

		if !outcome.Assessed {
			// Records with no non-null evidence-bearing fields cost no typed
			// judgment and do not consume the per-document assessment budget.
			if budget != nil {
				budget.Release()
			}

			continue
		}

		assessedInPass++

		if err := a.applyExtractionAssistOutcome(ctx, schema, i, outcome, &results[i]); err != nil {
			return nil, err
		}
	}

	return results, nil
}

// acquireExtractionAssistSlot consumes one shared per-document slot when the
// worker attached a budget. Without that context (direct/tests), the per-pass
// fallback compares the number of records already assessed in this pass.
func acquireExtractionAssistSlot(budget *extractassist.AssessmentBudget, maxRecords, assessedInPass int) bool {
	if budget != nil {
		return budget.TryAcquire(maxRecords)
	}

	return assessedInPass < maxRecords
}

// applyExtractionAssistOutcome meters and copies one successful assessment
// into its extraction result. Values and evidence remain untouched; only
// confidence, routing metadata, and diagnostics change.
func (a *intelExtractorPortAdapter) applyExtractionAssistOutcome(ctx context.Context, schema schemas.EntitySchema, index int, outcome extractassist.Outcome, result *worker.IntelExtractResult) error {
	if outcome.Assessment != nil && !outcome.Assessment.CacheHit && a.usage != nil {
		usage := outcome.Assessment.Usage.TokenUsage()
		a.usage.recordTypeSafeSystemOne(ctx, "intel_extraction_assist", outcome.Assessment.Provider, outcome.Assessment.Model, outcome.Assessment.ProviderRef, usage)
	}

	raw, marshalErr := json.Marshal(outcome.Extraction)
	if marshalErr != nil {
		return fmt.Errorf("intel: marshal assisted record %d: %w", index, marshalErr)
	}

	result.RawExtraction = raw
	result.ConfidenceOverall = outcome.ConfidenceOverall
	result.RequiresReview = outcome.RequiresReview
	result.ReviewReason = strings.Join(outcome.ReviewReasons, ",")

	confidenceBlob, evidenceBlob, diagnosticErr := outcome.DiagnosticBlobs()
	if diagnosticErr != nil {
		slog.Warn("intel: extraction assist diagnostics failed", "entity_type", schema.EntityType, "record_index", index, "error", diagnosticErr)
		return nil
	}

	result.Confidence = confidenceBlob
	result.Evidence = evidenceBlob

	return nil
}

// recordsToResults converts validated extractor records into the worker's
// IntelExtractResult slice, deriving a stable external_key and per-record
// aggregate confidence for each. An empty input yields an empty slice (not
// an error): a mixed-entity-type source legitimately extracts nothing for
// some of its declared types on a given document — the worker only fails
// the task when every type produced nothing. It returns an error if any
// record cannot be marshalled to JSON.
func (a *intelExtractorPortAdapter) recordsToResults(schema schemas.EntitySchema, sourceURL string, records []extractor.Extraction) ([]worker.IntelExtractResult, error) {
	if len(records) == 0 {
		return nil, nil
	}

	out := make([]worker.IntelExtractResult, 0, len(records))

	for i, rec := range records {
		raw, err := json.Marshal(rec)
		if err != nil {
			return nil, fmt.Errorf("intel: marshal record %d: %w", i, err)
		}

		out = append(out, worker.IntelExtractResult{
			RawExtraction:     raw,
			ConfidenceOverall: extriple.MeanSchemaConfidenceExtraction(rec, schema),
			ExternalKey:       deriveExternalKey(sourceURL, rec, i),
		})
	}

	return out, nil
}

// deriveExternalKey returns a stable external key for one extracted record.
// It prefers the record's own application_url, then falls back to a hash of
// the source URL + title + deadline, and finally to a content-derived hash
// of all non-null field values sorted by key. The index placeholder is only
// used when the record contains no usable values at all.
func deriveExternalKey(sourceURL string, ext extractor.Extraction, index int) string {
	if u, ok := stringField(ext, "application_url"); ok && u != "" {
		return sourceURL + "|" + u
	}

	title, _ := stringField(ext, "title")
	deadline, _ := stringField(ext, "deadline")

	if title != "" {
		h := sha256.Sum256([]byte(sourceURL + "|" + title + "|" + deadline))
		return sourceURL + "|" + hex.EncodeToString(h[:])
	}

	// Worst case: build a deterministic key from all non-null field values.
	keys := make([]string, 0, len(ext))
	for k := range ext {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	var b strings.Builder

	for _, k := range keys {
		f := ext[k]
		if f.Value == nil {
			continue
		}

		v, err := json.Marshal(f.Value)
		if err != nil {
			continue
		}

		if b.Len() > 0 {
			b.WriteByte('&')
		}

		b.WriteString(k)
		b.WriteByte('=')
		b.Write(v)
	}

	if b.Len() == 0 {
		return fmt.Sprintf("%s|idx:%d", sourceURL, index)
	}

	h := sha256.Sum256([]byte(sourceURL + "|" + b.String()))

	return sourceURL + "|" + hex.EncodeToString(h[:])
}

// stringField returns a string value from an extraction record when the field
// is present, non-null, and of string type.
func stringField(ext extractor.Extraction, key string) (string, bool) {
	f, ok := ext[key]
	if !ok || f.Value == nil {
		return "", false
	}

	s, ok := f.Value.(string)

	return s, ok
}

// intelPromoterStoreAdapter wraps *stores.Store so it satisfies the
// promoter.Store interface, including the WithTx method whose callback
// type differs between the two packages. The embedded *stores.Store
// provides all CRUD methods via promotion; the adapter only overrides
// WithTx to bridge func(*stores.Store) error → func(promoter.TxStore) error
// (BUG-01/02 fix: §6.2 transaction boundary).
type intelPromoterStoreAdapter struct {
	*intel_stores.Store
}

func (a *intelPromoterStoreAdapter) WithTx(ctx context.Context, fn func(promoter.TxStore) error) error {
	return a.Store.WithTx(ctx, func(s *intel_stores.Store) error {
		return fn(s)
	})
}

// intelJobPromoterStoreAdapter wraps *stores.Store for the JobPromoter's
// JobStore interface. The WithTx bridges func(*stores.Store) error →
// func(promoter.JobTxStore) error.
type intelJobPromoterStoreAdapter struct {
	*intel_stores.Store
}

func (a *intelJobPromoterStoreAdapter) WithTx(ctx context.Context, fn func(promoter.JobTxStore) error) error {
	return a.Store.WithTx(ctx, func(s *intel_stores.Store) error {
		return fn(s)
	})
}

// intelVisaPromoterStoreAdapter wraps *stores.Store for the VisaPromoter's
// VisaStore interface.
type intelVisaPromoterStoreAdapter struct {
	*intel_stores.Store
}

func (a *intelVisaPromoterStoreAdapter) WithTx(ctx context.Context, fn func(promoter.VisaTxStore) error) error {
	return a.Store.WithTx(ctx, func(s *intel_stores.Store) error {
		return fn(s)
	})
}

// intelHousingPromoterStoreAdapter wraps *stores.Store for the
// HousingPromoter's HousingStore interface.
type intelHousingPromoterStoreAdapter struct {
	*intel_stores.Store
}

func (a *intelHousingPromoterStoreAdapter) WithTx(ctx context.Context, fn func(promoter.HousingTxStore) error) error {
	return a.Store.WithTx(ctx, func(s *intel_stores.Store) error {
		return fn(s)
	})
}

// intelRemittancePromoterStoreAdapter wraps *stores.Store for the
// RemittancePromoter's RemittanceStore interface.
type intelRemittancePromoterStoreAdapter struct {
	*intel_stores.Store
}

func (a *intelRemittancePromoterStoreAdapter) WithTx(ctx context.Context, fn func(promoter.RemittanceTxStore) error) error {
	return a.Store.WithTx(ctx, func(s *intel_stores.Store) error {
		return fn(s)
	})
}

// intelCostOfLivingPromoterStoreAdapter wraps *stores.Store for the
// CostOfLivingPromoter's CostOfLivingStore interface.
type intelCostOfLivingPromoterStoreAdapter struct {
	*intel_stores.Store
}

func (a *intelCostOfLivingPromoterStoreAdapter) WithTx(ctx context.Context, fn func(promoter.CostOfLivingTxStore) error) error {
	return a.Store.WithTx(ctx, func(s *intel_stores.Store) error {
		return fn(s)
	})
}

// intelGuidePromoterStoreAdapter wraps *stores.Store for the
// GuideContentPromoter's GuideContentStore interface (used by the 7 pure
// guide content type domains).
type intelGuidePromoterStoreAdapter struct {
	*intel_stores.Store
}

func (a *intelGuidePromoterStoreAdapter) WithTx(ctx context.Context, fn func(promoter.GuideContentTxStore) error) error {
	return a.Store.WithTx(ctx, func(s *intel_stores.Store) error {
		return fn(s)
	})
}

// intelWikiPromoterStoreAdapter wraps *stores.Store for the WikiPromoter's
// WikiStore interface.
type intelWikiPromoterStoreAdapter struct {
	*intel_stores.Store
}

func (a *intelWikiPromoterStoreAdapter) WithTx(ctx context.Context, fn func(promoter.WikiTxStore) error) error {
	return a.Store.WithTx(ctx, func(s *intel_stores.Store) error {
		return fn(s)
	})
}

// intelLanguageTestPromoterStoreAdapter wraps *stores.Store for the
// LanguageTestPromoter's LanguageTestStore interface.
type intelLanguageTestPromoterStoreAdapter struct {
	*intel_stores.Store
}

func (a *intelLanguageTestPromoterStoreAdapter) WithTx(ctx context.Context, fn func(promoter.LanguageTestTxStore) error) error {
	return a.Store.WithTx(ctx, func(s *intel_stores.Store) error {
		return fn(s)
	})
}

// intelTaxPromoterStoreAdapter wraps *stores.Store for the TaxPromoter's
// TaxStore interface.
type intelTaxPromoterStoreAdapter struct {
	*intel_stores.Store
}

func (a *intelTaxPromoterStoreAdapter) WithTx(ctx context.Context, fn func(promoter.TaxTxStore) error) error {
	return a.Store.WithTx(ctx, func(s *intel_stores.Store) error {
		return fn(s)
	})
}

// intelCommunityOrgPromoterStoreAdapter wraps *stores.Store for the
// CommunityOrgPromoter's CommunityOrgStore interface.
type intelCommunityOrgPromoterStoreAdapter struct {
	*intel_stores.Store
}

func (a *intelCommunityOrgPromoterStoreAdapter) WithTx(ctx context.Context, fn func(promoter.CommunityOrgTxStore) error) error {
	return a.Store.WithTx(ctx, func(s *intel_stores.Store) error {
		return fn(s)
	})
}

// ---------------------------------------------------------------------------
// Studio auto-promote adapter (ADR-076 Amendment 1)
// ---------------------------------------------------------------------------

// intelEntityTypeToStudioContentType maps an intel_records.entity_type to
// the Studio content_type used when auto-promoting a high-confidence
// extracted record. Mirrors the ENTITY_TO_CONTENT_TYPE map in the admin
// review page. Entity types that map to "" are skipped (no Studio content
// type — e.g. guide_content types whose promoter already wrote contents).
// #nosec G101 — entity type → content type mapping, not credentials.
var intelEntityTypeToStudioContentType = map[string]string{
	"scholarship":               "guide",
	"job":                       "job_listing",
	"visa":                      "visa_route",
	"housing":                   "housing_guide",
	"wiki_page":                 "wiki_page",
	"language_test_requirement": "language_test_requirement",
	"tax_obligation_guide":      "tax_obligation_guide",
	"community_organisation":    "community_organisation",
	"cost_of_living":            "comparison",
	"remittance":                "guide",
	"credential_pathway":        "credential_pathway",
	// guide_content entity types are intentionally omitted: their promoter
	// writes the contents row directly and returns a real ContentID, so
	// the worker's auto-promote gate (ContentID == uuid.Nil) already skips
	// them before reaching the adapter.
}

// intelCredentialPromoterStoreAdapter wraps *stores.Store for the
// CredentialPromoter's CredentialStore interface.
type intelCredentialPromoterStoreAdapter struct {
	*intel_stores.Store
}

func (a *intelCredentialPromoterStoreAdapter) WithTx(ctx context.Context, fn func(promoter.CredentialTxStore) error) error {
	return a.Store.WithTx(ctx, func(s *intel_stores.Store) error {
		return fn(s)
	})
}

// studioAutoPromoterAdapter wraps *studio.Service so it satisfies the
// worker.IntelStudioAutoPromoter port without the worker package importing
// internal/studio (which would close the cycle
// worker → studio → config → ... → worker). The adapter resolves the
// default persona from studio.default_persona_id, maps the entity_type to
// a Studio content_type, derives a topic prompt from the extracted JSON,
// and calls CreateJob with the intel_record_id set for grounding.
type studioAutoPromoterAdapter struct {
	svc      *studio.Service
	settings *config.Settings
	authorID pgtype.UUID // system user stamped as created_by
}

// AutoPromoteIntelRecord creates a Studio job grounded by the given
// intel_record_id. It is called by HandleIntelPromote when
// studio.auto_promote_intel_records is true and the record's confidence
// meets the intel.extraction_confidence_auto threshold.
func (a *studioAutoPromoterAdapter) AutoPromoteIntelRecord(ctx context.Context, recordID pgtype.UUID, entityType string, extractedJSON []byte) error {
	contentType, ok := intelEntityTypeToStudioContentType[entityType]
	if !ok || contentType == "" {
		return nil // unmapped entity type — skip silently
	}

	topic := deriveTopicFromExtraction(extractedJSON)
	if topic == "" {
		topic = fmt.Sprintf("Auto-promoted %s from intelligence", entityType)
	}

	// Resolve the default persona (studio.default_persona_id, §75).
	var personaID pgtype.UUID

	if a.settings != nil {
		if pidStr := a.settings.GetStringOr(ctx, "studio.default_persona_id", ""); pidStr != "" {
			_ = personaID.Scan(pidStr)
		}
	}

	_, err := a.svc.CreateJob(ctx, a.authorID, studio.CreateJobInput{
		PersonaID:     personaID,
		ContentType:   contentType,
		TopicPrompt:   topic,
		IntelRecordID: recordID,
	})

	return err
}

// deriveTopicFromExtraction parses the extracted JSON payload and returns
// a human-readable topic prompt. It prefers "title", then "name", then
// falls back to "" (the caller substitutes a default). Mirrors the
// topicPromptForRecord logic in the admin review page.
func deriveTopicFromExtraction(extractedJSON []byte) string {
	if len(extractedJSON) == 0 {
		return ""
	}
	// The extracted payload is a map of field_name → {value, confidence,
	// evidence}. We only need the "value" of "title" or "name".
	var fields map[string]struct {
		Value any `json:"value"`
	}

	if err := json.Unmarshal(extractedJSON, &fields); err != nil {
		return ""
	}

	if f, ok := fields["title"]; ok {
		if s, ok := f.Value.(string); ok && s != "" {
			return s
		}
	}

	if f, ok := fields["name"]; ok {
		if s, ok := f.Value.(string); ok && s != "" {
			return s
		}
	}

	return ""
}

// intelUniversityPromoterStoreAdapter wraps *stores.Store for the
// UniversityPromoter's UniversityStore interface.
type intelUniversityPromoterStoreAdapter struct {
	*intel_stores.Store
}

func (a *intelUniversityPromoterStoreAdapter) WithTx(ctx context.Context, fn func(promoter.UniversityTxStore) error) error {
	return a.Store.WithTx(ctx, func(s *intel_stores.Store) error {
		return fn(s)
	})
}

// intelUniversityCoursePromoterStoreAdapter wraps *stores.Store for the
// UniversityCoursePromoter's UniversityCourseStore interface.
type intelUniversityCoursePromoterStoreAdapter struct {
	*intel_stores.Store
}

func (a *intelUniversityCoursePromoterStoreAdapter) WithTx(ctx context.Context, fn func(promoter.UniversityCourseTxStore) error) error {
	return a.Store.WithTx(ctx, func(s *intel_stores.Store) error {
		return fn(s)
	})
}

// intelOverrideMarker implements customfields.IntelOverrideMarker over the
// intel store: when a university space's CFV is edited by a human, the
// field key is merged into the space's university_intel_links
// editorial_overrides set so the next crawl leaves it alone.
type intelOverrideMarker struct {
	store *intel_stores.Store
}

func (m *intelOverrideMarker) MarkIntelOverride(ctx context.Context, entityType string, entityID pgtype.UUID, fieldKey string) {
	if entityType != "space" || !entityID.Valid || fieldKey == "" {
		return
	}

	link, err := m.store.GetUniversityIntelLinkBySpace(ctx, entityID)
	if err != nil || !link.SpaceID.Valid {
		return // not an intel-managed university — nothing to mark
	}

	overrides, err := json.Marshal(map[string]bool{fieldKey: true})
	if err != nil {
		return
	}

	if err := m.store.AddUniversityIntelOverrides(ctx, gen.AddUniversityIntelOverridesParams{
		SpaceID:   entityID,
		Overrides: overrides,
	}); err != nil {
		slog.Warn("intel: mark university override failed", "space_id", entityID.String(), "field", fieldKey, "error", err)
	}
}

// ReleaseIntelOverrides removes field keys from an intel-linked entity's
// editorial_overrides set — the admin path for "a re-crawl may write this
// field again". entityType "space" targets university_intel_links;
// "course_offering" targets university_course_offerings.
func (m *intelOverrideMarker) ReleaseIntelOverrides(ctx context.Context, entityType string, entityID pgtype.UUID, keys []string) {
	if !entityID.Valid || len(keys) == 0 {
		return
	}

	var err error
	switch entityType {
	case "space":
		err = m.store.RemoveUniversityIntelOverrides(ctx, gen.RemoveUniversityIntelOverridesParams{SpaceID: entityID, Column2: keys})
	case "course_offering":
		err = m.store.RemoveCourseOfferingIntelOverrides(ctx, gen.RemoveCourseOfferingIntelOverridesParams{ID: entityID, Column2: keys})
	default:
		return
	}

	if err != nil {
		slog.Warn("intel: release overrides failed", "entity_type", entityType, "entity_id", entityID.String(), "keys", keys, "error", err)
	}
}
