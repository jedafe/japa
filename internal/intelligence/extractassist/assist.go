// Package extractassist implements the bounded System One quality-assessment
// layer for server-side Intel extraction (ADR-145,
// specs/2026-12-16-intel-systemone-extraction-assist.md). The assistant never
// produces or rewrites extraction values: it validates evidence support and
// bounded enum classifications, lowers confidence when support is weak, and
// supplies review-routing signals to the extraction worker.
package extractassist

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/extriple"
	"github.com/valkey-io/valkey-go/valkeycompat"
	"golang.org/x/text/unicode/norm"
)

const (
	// BackendOff disables extraction assist.
	BackendOff = "off"
	// BackendSystemOne is the only implemented typed backend; unknown setting
	// values deliberately fail closed to off.
	BackendSystemOne = "systemone"

	classificationCategory = "classification"
	cacheSchemaVersion     = "v2"
	// MetadataSchemaVersion is the version marker written to the diagnostic
	// confidence/evidence JSON envelopes on assisted intel_records.
	MetadataSchemaVersion = "intel.systemone_extraction_assist/v1"

	defaultTimeoutMS        = 8000
	minTimeoutMS            = 1000
	maxTimeoutMS            = 30000
	defaultMaxRecords       = 3
	minMaxRecords           = 1
	maxMaxRecords           = 20
	defaultMaxFields        = 8
	minMaxFields            = 1
	maxMaxFields            = 20
	defaultMaxEvidenceChar  = 1200
	minMaxEvidenceChars     = 200
	maxMaxEvidenceChars     = 10000
	defaultSupportThresh    = 0.65
	defaultContradictThresh = 0.35

	contradictedConfidenceCap = 0.25
	uncertainConfidenceCap    = 0.49

	supportQuestionSuffix = "_support"
	enumQuestionSuffix    = "_enum"
	recordTrustQuestion   = "record_trustworthy"
	fieldQuestionPrefix   = "field_"
	reasonConfidenceCross = "confidence_crossed_review_threshold"
	reasonRecordLowTrust  = "record_low_trust"

	flagEvidenceNotInSource = "evidence_not_in_source"
	flagSupportContradicted = "support_contradicted"
	flagSupportUncertain    = "support_uncertain"
	flagEnumMismatch        = "enum_mismatch"
	flagEnumUncertain       = "enum_uncertain"
)

var errNoDispatcher = errors.New("extractassist: systemone dispatcher not wired")

// Dispatcher is the narrow typed-judgment surface the assessor needs. The
// concrete *ai.Dispatcher satisfies it in production.
type Dispatcher interface {
	DispatchSystemOne(ctx context.Context, category string, req ai.SystemOneRequest) (ai.SystemOneResponse, error)
}

// SettingsReader is the hot-reloadable settings surface used by the rollout
// controls. *config.Settings satisfies it in production.
type SettingsReader interface {
	GetStringOr(ctx context.Context, key, fallback string) string
	GetFloatOr(ctx context.Context, key string, fallback float64) float64
	GetIntOr(ctx context.Context, key string, fallback int) int
}

// Assessor evaluates one extracted record at a time. It is safe for concurrent
// use; all rollout settings are read per call.
type Assessor struct {
	dispatcher Dispatcher
	settings   SettingsReader
	rdb        valkeycompat.Cmdable
}

// NewAssessor constructs a System One extraction assessor. rdb is optional;
// when nil, provider calls are not cached.
func NewAssessor(dispatcher Dispatcher, settings SettingsReader, rdb valkeycompat.Cmdable) *Assessor {
	return &Assessor{dispatcher: dispatcher, settings: settings, rdb: rdb}
}

// FieldAssessment is the reviewer-visible outcome for one selected field.
type FieldAssessment struct {
	Field                 string   `json:"field"`
	OriginalConfidence    float64  `json:"original_confidence"`
	AdjustedConfidence    float64  `json:"adjusted_confidence"`
	EvidenceExcerpt       string   `json:"evidence_excerpt"`
	EvidenceInSource      bool     `json:"evidence_in_source"`
	SupportProbability    *float64 `json:"support_probability"`
	EnumChoice            *string  `json:"enum_choice"`
	EnumChoiceProbability *float64 `json:"enum_choice_probability"`
	Flags                 []string `json:"flags"`
}

// Assessment is the raw typed judgment plus provider provenance. Usage is not
// persisted on intel_records; the adapter meters non-cached calls into
// ai_usage_log.
type Assessment struct {
	Provider               string            `json:"provider"`
	Model                  string            `json:"model"`
	ProviderRef            string            `json:"provider_ref,omitempty"`
	CacheHit               bool              `json:"cache_hit"`
	AssessedAt             time.Time         `json:"assessed_at"`
	RecordTrustProbability *float64          `json:"record_trust_probability"`
	Fields                 []FieldAssessment `json:"fields"`
	Usage                  ai.SystemOneUsage `json:"-"`
}

// Outcome is the extraction-assist decision for one record. Extraction is a
// copy of the input with at most confidence values lowered; values and
// evidence are never rewritten.
type Outcome struct {
	Assessed          bool
	Extraction        extriple.Extraction
	OriginalOverall   float32
	ConfidenceOverall float32
	RequiresReview    bool
	ReviewReasons     []string
	Assessment        *Assessment
}

// AssessmentBudget shares the per-document record cap across all entity-type
// extraction passes in one worker task. The worker performs those passes
// sequentially, but the mutex keeps the budget safe if a future caller runs
// them concurrently.
type AssessmentBudget struct {
	mu   sync.Mutex
	used int
}

type assessmentBudgetContextKey struct{}

// NewAssessmentBudget creates an empty per-document assessment budget.
func NewAssessmentBudget() *AssessmentBudget {
	return &AssessmentBudget{}
}

// WithAssessmentBudget attaches a shared budget to ctx. The server extraction
// adapter installs one at the start of a raw-document task so mixed sources
// cannot multiply the configured record cap by their entity-type count.
func WithAssessmentBudget(ctx context.Context, budget *AssessmentBudget) context.Context {
	if budget == nil {
		return ctx
	}

	return context.WithValue(ctx, assessmentBudgetContextKey{}, budget)
}

// AssessmentBudgetFromContext returns the shared budget attached by
// WithAssessmentBudget, or nil for callers outside a multi-type worker task.
func AssessmentBudgetFromContext(ctx context.Context) *AssessmentBudget {
	budget, _ := ctx.Value(assessmentBudgetContextKey{}).(*AssessmentBudget)

	return budget
}

// TryAcquire consumes one assessment slot when fewer than limit records have
// been selected in this document. The limit is supplied on each call so the
// hot-reloadable setting remains authoritative even mid-task.
func (b *AssessmentBudget) TryAcquire(limit int) bool {
	if b == nil {
		return false
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if b.used >= limit {
		return false
	}

	b.used++

	return true
}

// Release returns one slot acquired for a record that proved unassessable
// (for example because validation had already nulled every evidence-bearing
// field). It is deliberately tolerant of misuse; budgets never go negative.
func (b *AssessmentBudget) Release() {
	if b == nil {
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if b.used > 0 {
		b.used--
	}
}

type runtimeConfig struct {
	backend          string
	model            string
	timeout          time.Duration
	maxRecords       int
	maxFields        int
	maxEvidenceRunes int
	supportThreshold float64
	contradictThresh float64
	reviewThreshold  float64
}

type selectedField struct {
	spec             schemas.FieldSpec
	triple           extriple.Triple
	evidenceExcerpt  string
	evidenceInSource bool
	stateValue       any
}

// judgmentCacheEntry is the threshold-independent payload stored in Valkey.
// Decision flags are recomputed after every cache read so operators can tune
// thresholds without waiting for cache expiry.
type judgmentCacheEntry struct {
	Provider               string                `json:"provider"`
	Model                  string                `json:"model"`
	ProviderRef            string                `json:"provider_ref,omitempty"`
	SourceURL              string                `json:"source_url"`
	AssessedAt             time.Time             `json:"assessed_at"`
	RecordTrustProbability *float64              `json:"record_trust_probability"`
	Fields                 []cachedFieldJudgment `json:"fields"`
	Usage                  ai.SystemOneUsage     `json:"usage"`
}

type cachedFieldJudgment struct {
	Field                 string   `json:"field"`
	Type                  string   `json:"type"`
	Required              bool     `json:"required"`
	EnumOptionsJSON       string   `json:"enum_options_json,omitempty"`
	EvidenceExcerpt       string   `json:"evidence_excerpt"`
	StateValueJSON        string   `json:"state_value_json"`
	EvidenceInSource      bool     `json:"evidence_in_source"`
	SupportProbability    *float64 `json:"support_probability"`
	EnumChoice            *string  `json:"enum_choice"`
	EnumChoiceProbability *float64 `json:"enum_choice_probability"`
}

// MaxRecords returns the configured per-document assessment cap used by the
// server adapter when a document yields multiple records.
func (a *Assessor) MaxRecords(ctx context.Context) int {
	return a.config(ctx).maxRecords
}

// Enabled reports whether the rollout backend is actively set to System One.
// It lets callers avoid per-record work entirely in the default off state.
func (a *Assessor) Enabled(ctx context.Context) bool {
	return a != nil && a.config(ctx).backend == BackendSystemOne
}

// Assess evaluates one extraction. On provider/cache/validation failure it
// returns the unchanged baseline outcome together with the error so callers
// can log the assist failure and continue the pre-existing extraction path.
func (a *Assessor) Assess(ctx context.Context, schema schemas.EntitySchema, sourceURL, sourceText string, extraction extriple.Extraction) (Outcome, error) {
	out := baselineOutcome(extraction)
	cfg := a.config(ctx)

	if cfg.backend != BackendSystemOne {
		return out, nil
	}

	if a.dispatcher == nil {
		return out, errNoDispatcher
	}

	normalizedSource := normalizeEvidenceText(sourceText)
	fields := selectFields(schema, extraction, normalizedSource, cfg)

	if len(fields) == 0 {
		return out, nil
	}

	cacheKey := assessmentCacheKey(schema.EntityType, a.cacheModelIdentity(cfg), sourceURL, sourceText, extraction)

	// The rollout timeout bounds the whole cache+provider judgment for one
	// record, not merely the upstream HTTP call. A slow cache must not be able
	// to multiply worker latency before the typed call even begins.
	judgmentCtx, cancel := context.WithTimeout(ctx, cfg.timeout)
	judgment, cacheHit, cacheErr := a.judgment(judgmentCtx, cacheKey, schema, sourceURL, fields, cfg)

	cancel()

	if cacheErr != nil {
		return out, cacheErr
	}

	assessment := assessmentFromJudgment(judgment, cacheHit)
	out.Assessed = true
	out.Assessment = assessment

	applyDecision(&out, schema, fields, assessment, cfg)

	return out, nil
}

func baselineOutcome(extraction extriple.Extraction) Outcome {
	copied := copyExtraction(extraction)
	overall := meanConfidence(copied)

	return Outcome{
		Extraction:        copied,
		OriginalOverall:   overall,
		ConfidenceOverall: overall,
	}
}

func copyExtraction(extraction extriple.Extraction) extriple.Extraction {
	out := make(extriple.Extraction, len(extraction))
	for name, triple := range extraction {
		out[name] = triple
	}

	return out
}

func meanConfidence(extraction extriple.Extraction) float32 {
	var (
		sum   float64
		count int
	)

	for _, triple := range extraction {
		if triple.Value == nil {
			continue
		}

		sum += triple.Confidence
		count++
	}

	if count == 0 {
		return 0
	}

	return float32(sum / float64(count))
}

type categoryCacheVersioner interface {
	CategoryCacheVersion(category string) string
}

// cacheModelIdentity combines the explicit model override with the
// classification provider-chain revision. The override alone is not a cache
// identity when empty because the effective model then lives on the provider
// row; chain revisions make Control Plane model/endpoint/priority edits
// invalidate older judgments without carrying any secret material in the key.
func (a *Assessor) cacheModelIdentity(cfg runtimeConfig) string {
	chainVersion := "unversioned"

	if versioner, ok := a.dispatcher.(categoryCacheVersioner); ok {
		if version := versioner.CategoryCacheVersion(classificationCategory); version != "" {
			chainVersion = version
		}
	}

	return "model=" + cfg.model + "|chain=" + chainVersion
}

func (a *Assessor) config(ctx context.Context) runtimeConfig {
	cfg := runtimeConfig{
		backend:          BackendOff,
		model:            "",
		timeout:          time.Duration(defaultTimeoutMS) * time.Millisecond,
		maxRecords:       defaultMaxRecords,
		maxFields:        defaultMaxFields,
		maxEvidenceRunes: defaultMaxEvidenceChar,
		supportThreshold: defaultSupportThresh,
		contradictThresh: defaultContradictThresh,
		reviewThreshold:  0.50,
	}

	if a.settings == nil {
		return cfg
	}

	cfg.backend = strings.ToLower(strings.TrimSpace(a.settings.GetStringOr(ctx, "intel.extraction_assist_backend", BackendOff)))
	if cfg.backend != BackendSystemOne {
		cfg.backend = BackendOff
	}

	cfg.model = strings.TrimSpace(a.settings.GetStringOr(ctx, "intel.extraction_assist_model", ""))
	cfg.timeout = time.Duration(clampInt(a.settings.GetIntOr(ctx, "intel.extraction_assist_timeout_ms", defaultTimeoutMS), minTimeoutMS, maxTimeoutMS)) * time.Millisecond
	cfg.maxRecords = clampInt(a.settings.GetIntOr(ctx, "intel.extraction_assist_max_records", defaultMaxRecords), minMaxRecords, maxMaxRecords)
	cfg.maxFields = clampInt(a.settings.GetIntOr(ctx, "intel.extraction_assist_max_fields", defaultMaxFields), minMaxFields, maxMaxFields)
	cfg.maxEvidenceRunes = clampInt(a.settings.GetIntOr(ctx, "intel.extraction_assist_max_evidence_chars", defaultMaxEvidenceChar), minMaxEvidenceChars, maxMaxEvidenceChars)
	cfg.reviewThreshold = a.settings.GetFloatOr(ctx, "intel.extraction_confidence_review", 0.50)

	support := a.settings.GetFloatOr(ctx, "intel.extraction_assist_support_threshold", defaultSupportThresh)
	contradict := a.settings.GetFloatOr(ctx, "intel.extraction_assist_contradict_threshold", defaultContradictThresh)

	if support >= 0 && support <= 1 && contradict >= 0 && contradict <= 1 && contradict < support {
		cfg.supportThreshold = support
		cfg.contradictThresh = contradict
	}

	return cfg
}

func clampInt(v, minValue, maxValue int) int {
	if v < minValue {
		return minValue
	}

	if v > maxValue {
		return maxValue
	}

	return v
}

func selectFields(schema schemas.EntitySchema, extraction extriple.Extraction, normalizedSource string, cfg runtimeConfig) []selectedField {
	selected := make([]selectedField, 0, cfg.maxFields)

	for _, spec := range schema.Fields {
		if len(selected) >= cfg.maxFields {
			break
		}

		triple, ok := extraction[spec.Name]
		if !ok || triple.Value == nil || triple.Evidence == nil {
			continue
		}

		evidence := strings.TrimSpace(*triple.Evidence)
		if evidence == "" {
			continue
		}

		normalizedEvidence := normalizeEvidenceText(evidence)
		inSource := normalizedEvidence != "" && strings.Contains(normalizedSource, normalizedEvidence)

		selected = append(selected, selectedField{
			spec:             spec,
			triple:           triple,
			evidenceExcerpt:  truncateRunes(evidence, cfg.maxEvidenceRunes),
			evidenceInSource: inSource,
			stateValue:       boundedStateValue(triple.Value, cfg.maxEvidenceRunes),
		})
	}

	return selected
}

// normalizeEvidenceText implements the spec's provenance comparison:
// Unicode NFKC, lowercase folding, and whitespace collapse. Punctuation is
// deliberately preserved because the extraction contract requires verbatim evidence.
func normalizeEvidenceText(s string) string {
	s = norm.NFKC.String(s)
	s = strings.ToLower(s)

	return strings.Join(strings.Fields(s), " ")
}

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

func boundedStateValue(value any, maxRunes int) any {
	switch v := value.(type) {
	case string:
		return truncateRunes(v, maxRunes)
	case []string, []any, map[string]any:
		raw, err := json.Marshal(v)
		if err == nil && len([]rune(string(raw))) <= maxRunes {
			return value
		}

		if err == nil {
			return truncateRunes(string(raw), maxRunes)
		}
	}

	return value
}

func assessmentCacheKey(entityType, modelIdentity, sourceURL, sourceText string, extraction extriple.Extraction) string {
	extractionJSON, err := json.Marshal(extraction)
	if err != nil {
		extractionJSON = []byte{}
	}

	// Serialize the logical tuple as JSON before hashing so fields containing
	// separators cannot collide. sourceURL is part of the key because it is
	// part of the typed judgment state; mirrored pages receive independent
	// entries rather than alternately overwriting one shared entry.
	material, err := json.Marshal([]string{
		entityType,
		cacheSchemaVersion,
		modelIdentity,
		sourceURL,
		sourceText,
		string(extractionJSON),
	})
	if err != nil {
		material = []byte(entityType + "\x00" + cacheSchemaVersion + "\x00" + modelIdentity + "\x00" + sourceURL + "\x00" + sourceText + "\x00" + string(extractionJSON))
	}

	h := sha256.Sum256(material)

	return "jc:intel:extraction_assist:" + hex.EncodeToString(h[:])
}

func (a *Assessor) judgment(ctx context.Context, cacheKey string, schema schemas.EntitySchema, sourceURL string, fields []selectedField, cfg runtimeConfig) (judgmentCacheEntry, bool, error) {
	if cached, ok := a.cachedJudgment(ctx, cacheKey); ok && validCachedJudgment(cached, fields, sourceURL) {
		return cached, true, nil
	}

	req := buildSystemOneRequest(schema, sourceURL, fields, cfg)

	resp, err := a.dispatcher.DispatchSystemOne(ctx, classificationCategory, req)
	if err != nil {
		return judgmentCacheEntry{}, false, fmt.Errorf("extractassist: dispatch systemone: %w", err)
	}

	judgment, err := judgmentFromResponse(resp, fields, sourceURL)
	if err != nil {
		return judgmentCacheEntry{}, false, err
	}

	a.cacheJudgment(ctx, cacheKey, judgment)

	return judgment, false, nil
}

func (a *Assessor) cachedJudgment(ctx context.Context, key string) (judgmentCacheEntry, bool) {
	if a.rdb == nil {
		return judgmentCacheEntry{}, false
	}

	raw, err := a.rdb.Get(ctx, key).Result()
	if err != nil {
		return judgmentCacheEntry{}, false
	}

	var entry judgmentCacheEntry
	if err := json.Unmarshal([]byte(raw), &entry); err != nil {
		return judgmentCacheEntry{}, false
	}

	return entry, true
}

// validCachedJudgment rejects stale or structurally incomplete cache entries
// instead of letting a missing probability masquerade as a neutral judgment.
func validCachedJudgment(entry judgmentCacheEntry, fields []selectedField, sourceURL string) bool {
	if entry.Provider == "" || entry.Model == "" || entry.AssessedAt.IsZero() || entry.RecordTrustProbability == nil || invalidProbability(*entry.RecordTrustProbability) || entry.SourceURL != sourceURL || len(entry.Fields) != len(fields) {
		return false
	}

	for i, field := range fields {
		if !validCachedFieldJudgment(entry.Fields[i], field) {
			return false
		}
	}

	return true
}

func validCachedFieldJudgment(cached cachedFieldJudgment, field selectedField) bool {
	if cached.Field != field.spec.Name || cached.Type != field.spec.Type || cached.Required != field.spec.Required || cached.EvidenceInSource != field.evidenceInSource || cached.EvidenceExcerpt != field.evidenceExcerpt || cached.StateValueJSON != canonicalJSONString(field.stateValue) {
		return false
	}

	return validCachedSupportJudgment(cached, field) && validCachedEnumJudgment(cached, field)
}

func validCachedSupportJudgment(cached cachedFieldJudgment, field selectedField) bool {
	if !field.evidenceInSource {
		return cached.SupportProbability == nil
	}

	return cached.SupportProbability != nil && !invalidProbability(*cached.SupportProbability)
}

func validCachedEnumJudgment(cached cachedFieldJudgment, field selectedField) bool {
	if !enumFieldApplies(field) {
		return cached.EnumChoice == nil && cached.EnumChoiceProbability == nil && cached.EnumOptionsJSON == ""
	}

	if cached.EnumOptionsJSON != canonicalJSONString(uniqueStrings(field.spec.EnumValues)) {
		return false
	}

	return cached.EnumChoice != nil &&
		cached.EnumChoiceProbability != nil &&
		enumOptionAllowed(field.spec.EnumValues, *cached.EnumChoice) &&
		!invalidProbability(*cached.EnumChoiceProbability)
}

func (a *Assessor) cacheJudgment(ctx context.Context, key string, entry judgmentCacheEntry) {
	if a.rdb == nil {
		return
	}

	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}

	a.rdb.Set(ctx, key, string(raw), 24*time.Hour)
}

func buildSystemOneRequest(schema schemas.EntitySchema, sourceURL string, fields []selectedField, cfg runtimeConfig) ai.SystemOneRequest {
	stateFields := make([]map[string]any, 0, len(fields))
	for i, field := range fields {
		stateFields = append(stateFields, map[string]any{
			"index":    i,
			"name":     field.spec.Name,
			"type":     field.spec.Type,
			"required": field.spec.Required,
			"value":    field.stateValue,
			"evidence": field.evidenceExcerpt,
		})
	}

	state := map[string]any{
		"task":        "Validate extraction fields. Each evidence string is claimed to be a verbatim quote from a public source document.",
		"entity_type": schema.EntityType,
		"source_url":  sourceURL,
		"fields":      stateFields,
	}

	questions := make(map[string]ai.SystemOneQuestion, len(fields)*2+1)
	for i, field := range fields {
		if field.evidenceInSource {
			questions[fieldQuestionName(i, supportQuestionSuffix)] = ai.SystemOneQuestion{
				Type:         ai.SystemOneQuestionTypeNoul,
				Instructions: fmt.Sprintf("For fields[%d] (%q), does the evidence explicitly support the extracted value? Answer true only when the evidence directly substantiates that value; answer false when it is irrelevant, contradictory, too indirect, or merely topically related.", i, field.spec.Name),
				Criteria: map[string]string{
					"true":  "The evidence explicitly states or directly entails the extracted value for this field; formatting or unit normalization is acceptable when the meaning is direct.",
					"false": "The evidence is missing, only topically related, too indirect, supports a different value, or contradicts the extracted value.",
				},
			}
		}

		if enumFieldApplies(field) {
			criteria := make(map[string]string, len(field.spec.EnumValues))
			for _, option := range uniqueStrings(field.spec.EnumValues) {
				criteria[option] = fmt.Sprintf("Choose this when the evidence supports %q as the correct value for %q.", option, field.spec.Name)
			}

			questions[fieldQuestionName(i, enumQuestionSuffix)] = ai.SystemOneQuestion{
				Type:         ai.SystemOneQuestionTypeChoice,
				Instructions: fmt.Sprintf("Using only the evidence in fields[%d], which allowed value best fits %q? This is an independent semantic classification; uncertainty should be reflected in the probabilities.", i, field.spec.Name),
				Criteria:     criteria,
			}
		}
	}

	questions[recordTrustQuestion] = ai.SystemOneQuestion{
		Type:         ai.SystemOneQuestionTypeNoul,
		Instructions: "Considering all listed extraction fields together, are the extracted values explicitly supported by their evidence and internally coherent?",
		Criteria: map[string]string{
			"true":  "The evidence directly supports the important values and the record is internally coherent.",
			"false": "One or more important values are unsupported, contradictory, or mutually inconsistent.",
		},
	}

	return ai.SystemOneRequest{
		Model:     cfg.model,
		State:     state,
		Questions: questions,
	}
}

func enumFieldApplies(field selectedField) bool {
	if len(field.spec.EnumValues) == 0 {
		return false
	}

	value, ok := field.triple.Value.(string)

	return ok && value != ""
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))

	for _, value := range in {
		if value == "" {
			continue
		}

		if _, ok := seen[value]; ok {
			continue
		}

		seen[value] = struct{}{}
		out = append(out, value)
	}

	return out
}

func fieldQuestionName(index int, suffix string) string {
	return fmt.Sprintf("%s%d%s", fieldQuestionPrefix, index, suffix)
}

func judgmentFromResponse(resp ai.SystemOneResponse, fields []selectedField, sourceURL string) (judgmentCacheEntry, error) {
	entry := judgmentCacheEntry{
		Provider:    resp.ProviderName,
		Model:       resp.Model,
		ProviderRef: resp.ProviderRef,
		SourceURL:   sourceURL,
		AssessedAt:  time.Now().UTC(),
		Usage:       resp.Usage,
		Fields:      make([]cachedFieldJudgment, 0, len(fields)),
	}

	recordTrust, err := recordTrustProbability(resp.Answers)
	if err != nil {
		return judgmentCacheEntry{}, err
	}

	entry.RecordTrustProbability = recordTrust

	for i, field := range fields {
		cached, err := fieldJudgmentFromResponse(resp.Answers, i, field)
		if err != nil {
			return judgmentCacheEntry{}, err
		}

		entry.Fields = append(entry.Fields, cached)
	}

	return entry, nil
}

func recordTrustProbability(answers map[string]ai.SystemOneAnswer) (*float64, error) {
	answer, ok := answers[recordTrustQuestion]
	if !ok || answer.Type != ai.SystemOneQuestionTypeNoul || answer.Noul == nil {
		return nil, errors.New("extractassist: response missing record trust noul answer")
	}

	if invalidProbability(*answer.Noul) {
		return nil, fmt.Errorf("extractassist: record trust probability %v out of range", *answer.Noul)
	}

	return answer.Noul, nil
}

func fieldJudgmentFromResponse(answers map[string]ai.SystemOneAnswer, index int, field selectedField) (cachedFieldJudgment, error) {
	cached := cachedFieldJudgment{
		Field:            field.spec.Name,
		Type:             field.spec.Type,
		Required:         field.spec.Required,
		EvidenceExcerpt:  field.evidenceExcerpt,
		StateValueJSON:   canonicalJSONString(field.stateValue),
		EvidenceInSource: field.evidenceInSource,
	}

	if enumFieldApplies(field) {
		cached.EnumOptionsJSON = canonicalJSONString(uniqueStrings(field.spec.EnumValues))
	}

	if field.evidenceInSource {
		probability, err := supportProbabilityFromAnswers(answers, index)
		if err != nil {
			return cachedFieldJudgment{}, err
		}

		cached.SupportProbability = probability
	}

	if enumFieldApplies(field) {
		choice, probability, err := enumJudgmentFromAnswers(answers, index, field.spec.EnumValues)
		if err != nil {
			return cachedFieldJudgment{}, err
		}

		cached.EnumChoice = &choice
		cached.EnumChoiceProbability = &probability
	}

	return cached, nil
}

func supportProbabilityFromAnswers(answers map[string]ai.SystemOneAnswer, index int) (*float64, error) {
	answerName := fieldQuestionName(index, supportQuestionSuffix)
	answer, ok := answers[answerName]

	if !ok || answer.Type != ai.SystemOneQuestionTypeNoul || answer.Noul == nil {
		return nil, fmt.Errorf("extractassist: response missing support answer %q", answerName)
	}

	if invalidProbability(*answer.Noul) {
		return nil, fmt.Errorf("extractassist: support probability %v out of range for %q", *answer.Noul, answerName)
	}

	return answer.Noul, nil
}

func enumJudgmentFromAnswers(answers map[string]ai.SystemOneAnswer, index int, options []string) (string, float64, error) {
	answerName := fieldQuestionName(index, enumQuestionSuffix)
	answer, ok := answers[answerName]

	if !ok || answer.Type != ai.SystemOneQuestionTypeChoice {
		return "", 0, fmt.Errorf("extractassist: response missing enum choice answer %q", answerName)
	}

	if !enumOptionAllowed(options, answer.Choice) {
		return "", 0, fmt.Errorf("extractassist: enum answer %q selected unsupported option %q", answerName, answer.Choice)
	}

	if answer.Probabilities == nil {
		return "", 0, fmt.Errorf("extractassist: enum answer %q missing probability distribution", answerName)
	}

	probability, ok := answer.Probabilities[answer.Choice]
	if !ok {
		return "", 0, fmt.Errorf("extractassist: enum answer %q missing selected choice probability", answerName)
	}

	if invalidProbability(probability) {
		return "", 0, fmt.Errorf("extractassist: enum probability %v out of range for %q", probability, answerName)
	}

	return answer.Choice, probability, nil
}

func canonicalJSONString(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%#v", value)
	}

	return string(raw)
}

func invalidProbability(value float64) bool {
	return math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1
}

func enumOptionAllowed(options []string, choice string) bool {
	for _, option := range options {
		if option == choice {
			return true
		}
	}

	return false
}

func assessmentFromJudgment(entry judgmentCacheEntry, cacheHit bool) *Assessment {
	fields := make([]FieldAssessment, 0, len(entry.Fields))
	for _, cached := range entry.Fields {
		fields = append(fields, FieldAssessment{
			Field:                 cached.Field,
			EvidenceExcerpt:       cached.EvidenceExcerpt,
			EvidenceInSource:      cached.EvidenceInSource,
			SupportProbability:    cached.SupportProbability,
			EnumChoice:            cached.EnumChoice,
			EnumChoiceProbability: cached.EnumChoiceProbability,
			Flags:                 []string{},
		})
	}

	return &Assessment{
		Provider:               entry.Provider,
		Model:                  entry.Model,
		ProviderRef:            entry.ProviderRef,
		CacheHit:               cacheHit,
		AssessedAt:             entry.AssessedAt,
		RecordTrustProbability: entry.RecordTrustProbability,
		Fields:                 fields,
		Usage:                  entry.Usage,
	}
}

func applyDecision(out *Outcome, schema schemas.EntitySchema, selected []selectedField, assessment *Assessment, cfg runtimeConfig) {
	if out == nil || assessment == nil {
		return
	}

	selectedByName := make(map[string]selectedField, len(selected))
	for _, field := range selected {
		selectedByName[field.spec.Name] = field
	}

	requiredByName := make(map[string]bool, len(schema.Fields))
	for _, spec := range schema.Fields {
		requiredByName[spec.Name] = spec.Required
	}

	reviewReasons := make([]string, 0)

	for i := range assessment.Fields {
		fieldAssessment := &assessment.Fields[i]
		field, ok := selectedByName[fieldAssessment.Field]

		if !ok {
			continue
		}

		reviewReasons = append(reviewReasons, applyFieldDecision(out, field, fieldAssessment, requiredByName[fieldAssessment.Field], cfg)...)
	}

	if assessment.RecordTrustProbability != nil && *assessment.RecordTrustProbability <= cfg.contradictThresh {
		reviewReasons = append(reviewReasons, reasonRecordLowTrust)
	}

	out.ConfidenceOverall = meanConfidence(out.Extraction)

	if out.OriginalOverall >= float32(cfg.reviewThreshold) && out.ConfidenceOverall < float32(cfg.reviewThreshold) {
		reviewReasons = append(reviewReasons, reasonConfidenceCross)
	}

	reviewReasons = dedupeStrings(reviewReasons)
	out.ReviewReasons = reviewReasons
	out.RequiresReview = len(reviewReasons) > 0
}

// applyFieldDecision applies the spec's per-field decision table. It mutates
// only confidence in the copied extraction and returns stable review reasons
// when the field produces decisive review pressure.
func applyFieldDecision(out *Outcome, field selectedField, fieldAssessment *FieldAssessment, required bool, cfg runtimeConfig) []string {
	flags, capValue, decisiveContradiction, decisiveUncertainty := evidenceSupportDecision(fieldAssessment, cfg)

	if enumFlag, enumCap := enumDecision(field, fieldAssessment, cfg); enumFlag != "" {
		flags = append(flags, enumFlag)
		capValue = minFloat(capValue, enumCap)

		if enumFlag == flagEnumMismatch {
			decisiveContradiction = true
		}
	}

	fieldAssessment.Flags = flags
	fieldAssessment.OriginalConfidence = field.triple.Confidence

	if capValue < 1.0 {
		triple := out.Extraction[fieldAssessment.Field]
		if triple.Confidence > capValue {
			triple.Confidence = capValue
			out.Extraction[fieldAssessment.Field] = triple
		}
	}

	fieldAssessment.AdjustedConfidence = out.Extraction[fieldAssessment.Field].Confidence

	if !decisiveContradiction && (!decisiveUncertainty || !required) {
		return nil
	}

	reasons := make([]string, 0, len(flags))
	for _, flag := range flags {
		reasons = append(reasons, flag+":"+fieldAssessment.Field)
	}

	return reasons
}

func evidenceSupportDecision(fieldAssessment *FieldAssessment, cfg runtimeConfig) (flags []string, capValue float64, contradiction, uncertainty bool) {
	capValue = 1.0

	if !fieldAssessment.EvidenceInSource {
		return []string{flagEvidenceNotInSource}, contradictedConfidenceCap, true, false
	}

	if fieldAssessment.SupportProbability == nil {
		return nil, capValue, false, false
	}

	support := *fieldAssessment.SupportProbability

	switch {
	case support <= cfg.contradictThresh:
		return []string{flagSupportContradicted}, contradictedConfidenceCap, true, false
	case support < cfg.supportThreshold:
		return []string{flagSupportUncertain}, uncertainConfidenceCap, false, true
	default:
		return nil, capValue, false, false
	}
}

func enumDecision(field selectedField, assessment *FieldAssessment, cfg runtimeConfig) (string, float64) {
	if assessment.EnumChoice == nil || assessment.EnumChoiceProbability == nil {
		return "", 1.0
	}

	extracted, ok := field.triple.Value.(string)
	if !ok || extracted == "" || *assessment.EnumChoice == extracted {
		return "", 1.0
	}

	// The independent enum choice is actionable only when the evidence itself
	// is present and decisive support says the evidence is usable. Otherwise
	// the support flags own the routing decision.
	if !assessment.EvidenceInSource || assessment.SupportProbability == nil || *assessment.SupportProbability < cfg.supportThreshold {
		return "", 1.0
	}

	if *assessment.EnumChoiceProbability >= cfg.supportThreshold {
		return flagEnumMismatch, contradictedConfidenceCap
	}

	return flagEnumUncertain, uncertainConfidenceCap
}

func minFloat(a, b float64) float64 {
	if b < a {
		return b
	}

	return a
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))

	for _, value := range in {
		if value == "" {
			continue
		}

		if _, ok := seen[value]; ok {
			continue
		}

		seen[value] = struct{}{}
		out = append(out, value)
	}

	sort.Strings(out)

	return out
}
