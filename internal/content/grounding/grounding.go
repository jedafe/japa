// Package grounding implements the bounded System One fidelity-verification
// layer for intel-grounded content (ADR-145,
// specs/2026-12-18-content-grounding-verification.md). The verifier judges
// whether prose is consistent with the structured intel extraction it claims
// to be grounded in: it never writes or rewrites prose, never blocks a
// write, and never participates in publication decisions. Verdicts are
// reviewer-facing signals plus a deterministic severity rollup.
package grounding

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
	"time"
	"unicode"

	"github.com/jedafe/japa/internal/ai"
	"github.com/valkey-io/valkey-go/valkeycompat"
	"golang.org/x/text/unicode/norm"
)

const (
	// BackendOff disables grounding verification.
	BackendOff = "off"
	// BackendSystemOne is the only implemented typed backend; unknown setting
	// values deliberately fail closed to off.
	BackendSystemOne = "systemone"

	classificationCategory = "classification"
	cacheSchemaVersion     = "v1"
	// SchemaVersion is the version marker written into persisted verdicts so
	// consumers can reject stale shapes.
	SchemaVersion = "content.grounding_verification/v1"

	// SeverityClean means no field contradicts the reference data and the
	// fabrication risk is below threshold.
	SeverityClean = "clean"
	// SeverityUncertain means at least one signal sits in the uncertainty
	// band below the decisive thresholds.
	SeverityUncertain = "uncertain"
	// SeverityContradicted means at least one field contradicts the reference
	// value at or above the contradict threshold.
	SeverityContradicted = "contradicted"
	// SeverityFabricationRisk means the record-level fabrication probability
	// meets the fabrication threshold.
	SeverityFabricationRisk = "fabrication_risk"

	// TreatmentConsistent marks prose that states or directly implies the
	// reference value.
	TreatmentConsistent = "consistent"
	// TreatmentContradicts marks prose that states a materially different
	// value than the reference.
	TreatmentContradicts = "contradicts"
	// TreatmentSilent marks prose that does not speak to the field. Silence
	// is legitimate editorial behavior and never a violation.
	TreatmentSilent = "silent"

	defaultTimeoutMS           = 8000
	minTimeoutMS               = 1000
	maxTimeoutMS               = 30000
	defaultMaxFields           = 8
	minMaxFields               = 1
	maxMaxFields               = 20
	defaultMaxProseChars       = 12000
	minMaxProseChars           = 1000
	maxMaxProseChars           = 60000
	defaultContradictThreshold = 0.6
	defaultFabricationThresh   = 0.5

	treatmentQuestionSuffix = "_treatment"
	recordCleanQuestion     = "record_claims_supported"
	fieldQuestionPrefix     = "field_"

	flagValueContradicted = "value_contradicted"
	flagValueUncertain    = "value_uncertain"
	flagValuePresent      = "value_present_in_prose"
)

var errNoDispatcher = errors.New("grounding: systemone dispatcher not wired")

// Dispatcher is the narrow typed-judgment surface the verifier needs. The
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

// Verifier evaluates prose fidelity against one intel extraction per call.
// It is safe for concurrent use; all rollout settings are read per call.
type Verifier struct {
	dispatcher Dispatcher
	settings   SettingsReader
	rdb        valkeycompat.Cmdable
}

// NewVerifier constructs a System One grounding verifier. rdb is optional;
// when nil, provider calls are not cached.
func NewVerifier(dispatcher Dispatcher, settings SettingsReader, rdb valkeycompat.Cmdable) *Verifier {
	return &Verifier{dispatcher: dispatcher, settings: settings, rdb: rdb}
}

// ExtractionField is one reference field from the grounding intel record.
// The caller loads it server-side from the intel record extraction payload —
// the writing agent cannot substitute its own view of the reference data.
type ExtractionField struct {
	Name       string
	Type       string
	Required   bool
	Value      any
	ValueText  string
	Confidence float64
	Evidence   string
}

// Input is one verification unit: the proposed prose plus the reference
// extraction fields.
type Input struct {
	Title         string
	Body          string
	EntityType    string
	IntelRecordID string
	Fields        []ExtractionField
}

// FieldVerdict is the reviewer-visible outcome for one reference field.
type FieldVerdict struct {
	Field                  string   `json:"field"`
	ValueText              string   `json:"value_text,omitempty"`
	Treatment              string   `json:"treatment"`
	ConsistentProbability  *float64 `json:"consistent_probability,omitempty"`
	ContradictsProbability *float64 `json:"contradicts_probability,omitempty"`
	SilentProbability      *float64 `json:"silent_probability,omitempty"`
	ValuePresentInProse    bool     `json:"value_present_in_prose"`
	Flags                  []string `json:"flags,omitempty"`
}

// Verdict is the raw typed judgment plus the deterministic severity rollup
// and provider provenance. The body hash makes staleness detectable: any
// consumer can recompute the prose hash and treat mismatches as unverified.
type Verdict struct {
	SchemaVersion          string            `json:"schema_version"`
	Severity               string            `json:"severity"`
	Fields                 []FieldVerdict    `json:"fields"`
	ContradictedFields     []string          `json:"contradicted_fields,omitempty"`
	FabricationProbability *float64          `json:"fabrication_probability,omitempty"`
	SupportProbability     *float64          `json:"support_probability,omitempty"`
	BodySHA256             string            `json:"body_sha256"`
	IntelRecordID          string            `json:"intel_record_id,omitempty"`
	EntityType             string            `json:"entity_type,omitempty"`
	Provider               string            `json:"provider"`
	Model                  string            `json:"model"`
	ProviderRef            string            `json:"provider_ref,omitempty"`
	CacheHit               bool              `json:"cache_hit"`
	AssessedAt             time.Time         `json:"assessed_at"`
	Usage                  ai.SystemOneUsage `json:"-"`
}

// Outcome is the verification decision for one write. Verified is false when
// the rollout is off, the input is unverifiable, or verification failed open
// — in every case the write proceeds exactly as it would without
// verification.
type Outcome struct {
	Verified bool
	Verdict  *Verdict
}

type runtimeConfig struct {
	backend           string
	model             string
	timeout           time.Duration
	maxFields         int
	maxProseRunes     int
	contradictThresh  float64
	fabricationThresh float64
}

type selectedField struct {
	field        ExtractionField
	index        int
	valuePresent bool
}

// judgmentCacheEntry is the threshold-independent payload stored in Valkey.
// Severity rollups are recomputed after every cache read so operators can
// tune thresholds without waiting for cache expiry.
type judgmentCacheEntry struct {
	Provider           string                `json:"provider"`
	Model              string                `json:"model"`
	ProviderRef        string                `json:"provider_ref,omitempty"`
	EntityType         string                `json:"entity_type"`
	BodySHA256         string                `json:"body_sha256"`
	AssessedAt         time.Time             `json:"assessed_at"`
	SupportProbability *float64              `json:"support_probability"`
	Fields             []cachedFieldJudgment `json:"fields"`
	Usage              ai.SystemOneUsage     `json:"usage"`
}

type cachedFieldJudgment struct {
	Field         string             `json:"field"`
	Type          string             `json:"type"`
	Required      bool               `json:"required"`
	ValueText     string             `json:"value_text"`
	ValuePresent  bool               `json:"value_present"`
	Treatment     string             `json:"treatment"`
	Probabilities map[string]float64 `json:"probabilities"`
}

// Enabled reports whether the rollout backend is actively set to System One.
// It lets callers avoid per-write work entirely in the default off state.
func (v *Verifier) Enabled(ctx context.Context) bool {
	return v != nil && v.config(ctx).backend == BackendSystemOne
}

// Verify evaluates one prose write against its reference extraction. On
// provider/cache/validation failure it returns an unverified outcome
// together with the error so callers can log the failure and continue the
// pre-existing write path — failure is never evidence against the prose.
func (v *Verifier) Verify(ctx context.Context, input Input) (Outcome, error) {
	cfg := v.config(ctx)

	if cfg.backend != BackendSystemOne {
		return Outcome{}, nil
	}

	if v.dispatcher == nil {
		return Outcome{}, errNoDispatcher
	}

	body := strings.TrimSpace(input.Title + "\n\n" + input.Body)
	if body == "" || len(input.Fields) == 0 {
		return Outcome{}, nil
	}

	bodyHash := sha256Hex(body)
	fields := selectFields(input.Fields, body, cfg)

	if len(fields) == 0 {
		return Outcome{}, nil
	}

	cacheKey := verificationCacheKey(input.EntityType, v.cacheModelIdentity(cfg), bodyHash, input.IntelRecordID, fields)

	judgmentCtx, cancel := context.WithTimeout(ctx, cfg.timeout)
	judgment, cacheHit, err := v.judgment(judgmentCtx, cacheKey, input, body, bodyHash, fields, cfg)

	cancel()

	if err != nil {
		return Outcome{}, err
	}

	verdict := verdictFromJudgment(judgment, cacheHit, input.IntelRecordID)
	applySeverityRollup(verdict, cfg)

	return Outcome{Verified: true, Verdict: verdict}, nil
}

func (v *Verifier) config(ctx context.Context) runtimeConfig {
	cfg := runtimeConfig{
		backend:           BackendOff,
		model:             "",
		timeout:           time.Duration(defaultTimeoutMS) * time.Millisecond,
		maxFields:         defaultMaxFields,
		maxProseRunes:     defaultMaxProseChars,
		contradictThresh:  defaultContradictThreshold,
		fabricationThresh: defaultFabricationThresh,
	}

	if v.settings == nil {
		return cfg
	}

	cfg.backend = strings.ToLower(strings.TrimSpace(v.settings.GetStringOr(ctx, "content.grounding_verification_backend", BackendOff)))
	if cfg.backend != BackendSystemOne {
		cfg.backend = BackendOff
	}

	cfg.model = strings.TrimSpace(v.settings.GetStringOr(ctx, "content.grounding_verification_model", ""))
	cfg.timeout = time.Duration(clampInt(v.settings.GetIntOr(ctx, "content.grounding_verification_timeout_ms", defaultTimeoutMS), minTimeoutMS, maxTimeoutMS)) * time.Millisecond
	cfg.maxFields = clampInt(v.settings.GetIntOr(ctx, "content.grounding_verification_max_fields", defaultMaxFields), minMaxFields, maxMaxFields)
	cfg.maxProseRunes = clampInt(v.settings.GetIntOr(ctx, "content.grounding_verification_max_prose_chars", defaultMaxProseChars), minMaxProseChars, maxMaxProseChars)
	cfg.contradictThresh = clampProbability(v.settings.GetFloatOr(ctx, "content.grounding_verification_contradict_threshold", defaultContradictThreshold), defaultContradictThreshold)
	cfg.fabricationThresh = clampProbability(v.settings.GetFloatOr(ctx, "content.grounding_verification_fabrication_threshold", defaultFabricationThresh), defaultFabricationThresh)

	return cfg
}

type categoryCacheVersioner interface {
	CategoryCacheVersion(category string) string
}

// cacheModelIdentity combines the explicit model override with the
// classification provider-chain revision, mirroring the extraction-assist
// cache-identity contract.
func (v *Verifier) cacheModelIdentity(cfg runtimeConfig) string {
	chainVersion := "unversioned"

	if versioner, ok := v.dispatcher.(categoryCacheVersioner); ok {
		if version := versioner.CategoryCacheVersion(classificationCategory); version != "" {
			chainVersion = version
		}
	}

	return "model=" + cfg.model + "|chain=" + chainVersion
}

// selectFields bounds the reference fields, preferring required and
// higher-confidence non-null values, and runs the deterministic exact-value
// precheck against the full prose.
func selectFields(fields []ExtractionField, prose string, cfg runtimeConfig) []selectedField {
	candidates := make([]selectedField, 0, len(fields))

	for i, field := range fields {
		if field.Value == nil || strings.TrimSpace(field.ValueText) == "" {
			continue
		}

		candidates = append(candidates, selectedField{
			field:        field,
			index:        i,
			valuePresent: deterministicValuePresent(field.ValueText, prose),
		})
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].field.Required != candidates[j].field.Required {
			return candidates[i].field.Required
		}

		return candidates[i].field.Confidence > candidates[j].field.Confidence
	})

	if len(candidates) > cfg.maxFields {
		candidates = candidates[:cfg.maxFields]
	}

	// Schema-order-stable question naming: re-sort by original index after
	// bounding so cache keys are deterministic across identical inputs.
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].index < candidates[j].index
	})

	return candidates
}

// deterministicValuePresent reports whether the exact reference value text
// appears in the prose in normalized form. Absence is inconclusive, never a
// violation: prose may reformat dates or paraphrase amounts, so only exact
// presence is a deterministic signal — the typed layer owns every semantic
// judgment, and a cleverer substring heuristic here produced false positives
// (a token like "1" matching inside "15") that a deterministic layer must
// never emit.
func deterministicValuePresent(valueText, prose string) bool {
	normalizedValue := normalizeProseText(valueText)
	if normalizedValue == "" {
		return false
	}

	return strings.Contains(normalizeProseText(prose), normalizedValue)
}

// normalizeProseText mirrors the extraction-assist evidence normalization:
// unicode-folded, whitespace-collapsed, case-insensitive comparison text.
func normalizeProseText(s string) string {
	folded := norm.NFKD.String(s)

	var out strings.Builder
	out.Grow(len(folded))

	lastSpace := true

	for _, r := range folded {
		switch {
		case unicode.IsSpace(r) || r == 0x00A0:
			if !lastSpace {
				out.WriteByte(' ')
			}

			lastSpace = true
		case unicode.Is(unicode.Mn, r):
			// drop combining marks — accents must not defeat exact-value matching
		default:
			out.WriteRune(unicode.ToLower(r))

			lastSpace = false
		}
	}

	return strings.TrimSpace(out.String())
}

func verificationCacheKey(entityType, modelIdentity, bodyHash, intelRecordID string, fields []selectedField) string {
	parts := make([]string, 0, len(fields)+5)
	parts = append(parts, cacheSchemaVersion, entityType, modelIdentity, bodyHash, intelRecordID)

	for _, field := range fields {
		parts = append(parts, field.field.Name+"="+canonicalJSONString(field.field.Value))
	}

	h := sha256.Sum256([]byte(strings.Join(parts, "|")))

	return "jc:content:grounding_verification:" + hex.EncodeToString(h[:])
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func canonicalJSONString(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return ""
	}

	return string(raw)
}

func clampInt(value, lo, hi int) int {
	if value < lo {
		return lo
	}

	if value > hi {
		return hi
	}

	return value
}

func clampProbability(value, fallback float64) float64 {
	if invalidProbability(value) {
		return fallback
	}

	return value
}

func invalidProbability(p float64) bool {
	return math.IsNaN(p) || math.IsInf(p, 0) || p < 0 || p > 1
}

func boundedRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}

	return string(runes[:maxRunes])
}

func (v *Verifier) judgment(ctx context.Context, cacheKey string, input Input, body, bodyHash string, fields []selectedField, cfg runtimeConfig) (judgmentCacheEntry, bool, error) {
	if v.rdb != nil {
		if entry, ok := v.cachedJudgment(ctx, cacheKey); ok && validCachedJudgment(entry, fields, bodyHash, input.EntityType) {
			return entry, true, nil
		}
	}

	req := buildSystemOneRequest(input, body, fields, cfg)

	resp, err := v.dispatcher.DispatchSystemOne(ctx, classificationCategory, req)
	if err != nil {
		return judgmentCacheEntry{}, false, fmt.Errorf("grounding: systemone dispatch: %w", err)
	}

	entry, err := judgmentFromResponse(resp, fields, bodyHash, input.EntityType)
	if err != nil {
		return judgmentCacheEntry{}, false, err
	}

	v.cacheJudgment(ctx, cacheKey, entry)

	return entry, false, nil
}

func (v *Verifier) cachedJudgment(ctx context.Context, key string) (judgmentCacheEntry, bool) {
	if v.rdb == nil {
		return judgmentCacheEntry{}, false
	}

	raw, err := v.rdb.Get(ctx, key).Result()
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
func validCachedJudgment(entry judgmentCacheEntry, fields []selectedField, bodyHash, entityType string) bool {
	if entry.Provider == "" || entry.Model == "" || entry.AssessedAt.IsZero() || entry.SupportProbability == nil || invalidProbability(*entry.SupportProbability) || entry.BodySHA256 != bodyHash || entry.EntityType != entityType || len(entry.Fields) != len(fields) {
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
	if cached.Field != field.field.Name || cached.Type != field.field.Type || cached.Required != field.field.Required || cached.ValueText != field.field.ValueText || cached.ValuePresent != field.valuePresent {
		return false
	}

	if cached.Treatment != TreatmentConsistent && cached.Treatment != TreatmentContradicts && cached.Treatment != TreatmentSilent {
		return false
	}

	for _, treatment := range []string{TreatmentConsistent, TreatmentContradicts, TreatmentSilent} {
		probability, ok := cached.Probabilities[treatment]
		if !ok || invalidProbability(probability) {
			return false
		}
	}

	return true
}

func (v *Verifier) cacheJudgment(ctx context.Context, key string, entry judgmentCacheEntry) {
	if v.rdb == nil {
		return
	}

	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}

	v.rdb.Set(ctx, key, string(raw), 24*time.Hour)
}

func buildSystemOneRequest(input Input, body string, fields []selectedField, cfg runtimeConfig) ai.SystemOneRequest {
	referenceFields := make([]map[string]any, 0, len(fields))
	for i, field := range fields {
		referenceFields = append(referenceFields, map[string]any{
			"index":    i,
			"name":     field.field.Name,
			"type":     field.field.Type,
			"required": field.field.Required,
			"value":    field.field.Value,
			"evidence": field.field.Evidence,
		})
	}

	state := map[string]any{
		"task":             "Verify prose fidelity against reference data. The prose is a draft article claimed to be grounded in the reference fields; each reference value is a fact extracted from a public source document.",
		"entity_type":      input.EntityType,
		"reference_fields": referenceFields,
		"prose":            boundedRunes(body, cfg.maxProseRunes),
	}

	questions := make(map[string]ai.SystemOneQuestion, len(fields)+1)
	for i, field := range fields {
		questions[fieldQuestionName(i)] = ai.SystemOneQuestion{
			Type:         ai.SystemOneQuestionTypeChoice,
			Instructions: fmt.Sprintf("How does the prose treat reference_fields[%d] (%q, reference value %q)? Judge semantic consistency, not wording: formatting differences, unit normalization, and faithful paraphrase are consistent. Silence means the prose says nothing material about this field.", i, field.field.Name, field.field.ValueText),
			Criteria: map[string]string{
				TreatmentConsistent:  "The prose states or directly implies the reference value for this field, allowing formatting, unit, and faithful-paraphrase differences.",
				TreatmentContradicts: "The prose states a materially different value for this field — a different date, amount, deadline, requirement, or status than the reference.",
				TreatmentSilent:      "The prose does not speak to this field at all, or mentions the topic without asserting any value.",
			},
		}
	}

	questions[recordCleanQuestion] = ai.SystemOneQuestion{
		Type:         ai.SystemOneQuestionTypeNoul,
		Instructions: "Considering the prose as a whole: is every specific factual claim it makes about the subject — dates, amounts, deadlines, fees, requirements, names, figures — either supported by the reference fields or explicitly hedged as uncertain in the prose itself? Answer false when the prose asserts specific facts absent from the reference data without hedging, even if those facts sound plausible.",
		Criteria: map[string]string{
			"true":  "Every specific factual claim is supported by the reference fields or explicitly hedged as uncertain; general background context and clearly non-factual prose are acceptable.",
			"false": "The prose asserts one or more specific facts — concrete dates, amounts, deadlines, fees, requirements, statistics, or names — that the reference data does not support and the prose does not hedge.",
		},
	}

	return ai.SystemOneRequest{
		Model:     cfg.model,
		State:     state,
		Questions: questions,
	}
}

func fieldQuestionName(index int) string {
	return fmt.Sprintf("%s%d%s", fieldQuestionPrefix, index, treatmentQuestionSuffix)
}

func judgmentFromResponse(resp ai.SystemOneResponse, fields []selectedField, bodyHash, entityType string) (judgmentCacheEntry, error) {
	entry := judgmentCacheEntry{
		Provider:    resp.ProviderName,
		Model:       resp.Model,
		ProviderRef: resp.ProviderRef,
		EntityType:  entityType,
		BodySHA256:  bodyHash,
		AssessedAt:  time.Now().UTC(),
		Usage:       resp.Usage,
		Fields:      make([]cachedFieldJudgment, 0, len(fields)),
	}

	support, err := supportProbabilityFromAnswers(resp.Answers)
	if err != nil {
		return judgmentCacheEntry{}, err
	}

	entry.SupportProbability = support

	for i, field := range fields {
		cached, err := fieldJudgmentFromResponse(resp.Answers, i, field)
		if err != nil {
			return judgmentCacheEntry{}, err
		}

		entry.Fields = append(entry.Fields, cached)
	}

	return entry, nil
}

func supportProbabilityFromAnswers(answers map[string]ai.SystemOneAnswer) (*float64, error) {
	answer, ok := answers[recordCleanQuestion]
	if !ok || answer.Type != ai.SystemOneQuestionTypeNoul || answer.Noul == nil {
		return nil, errors.New("grounding: response missing record support noul answer")
	}

	if invalidProbability(*answer.Noul) {
		return nil, fmt.Errorf("grounding: record support probability %v out of range", *answer.Noul)
	}

	return answer.Noul, nil
}

func fieldJudgmentFromResponse(answers map[string]ai.SystemOneAnswer, index int, field selectedField) (cachedFieldJudgment, error) {
	cached := cachedFieldJudgment{
		Field:         field.field.Name,
		Type:          field.field.Type,
		Required:      field.field.Required,
		ValueText:     field.field.ValueText,
		ValuePresent:  field.valuePresent,
		Probabilities: map[string]float64{},
	}

	answerName := fieldQuestionName(index)
	answer, ok := answers[answerName]

	if !ok || answer.Type != ai.SystemOneQuestionTypeChoice {
		return cachedFieldJudgment{}, fmt.Errorf("grounding: response missing treatment answer %q", answerName)
	}

	if answer.Choice != TreatmentConsistent && answer.Choice != TreatmentContradicts && answer.Choice != TreatmentSilent {
		return cachedFieldJudgment{}, fmt.Errorf("grounding: treatment answer %q selected unsupported option %q", answerName, answer.Choice)
	}

	if answer.Probabilities == nil {
		return cachedFieldJudgment{}, fmt.Errorf("grounding: treatment answer %q missing probability distribution", answerName)
	}

	for _, treatment := range []string{TreatmentConsistent, TreatmentContradicts, TreatmentSilent} {
		probability, ok := answer.Probabilities[treatment]
		if !ok {
			return cachedFieldJudgment{}, fmt.Errorf("grounding: treatment answer %q missing %q probability", answerName, treatment)
		}

		if invalidProbability(probability) {
			return cachedFieldJudgment{}, fmt.Errorf("grounding: treatment probability %v out of range for %q", probability, answerName)
		}

		cached.Probabilities[treatment] = probability
	}

	cached.Treatment = answer.Choice

	return cached, nil
}

func verdictFromJudgment(judgment judgmentCacheEntry, cacheHit bool, intelRecordID string) *Verdict {
	verdict := &Verdict{
		SchemaVersion: SchemaVersion,
		IntelRecordID: intelRecordID,
		EntityType:    judgment.EntityType,
		BodySHA256:    judgment.BodySHA256,
		Provider:      judgment.Provider,
		Model:         judgment.Model,
		ProviderRef:   judgment.ProviderRef,
		CacheHit:      cacheHit,
		AssessedAt:    judgment.AssessedAt,
		Usage:         judgment.Usage,
		Fields:        make([]FieldVerdict, 0, len(judgment.Fields)),
	}

	if judgment.SupportProbability != nil {
		support := *judgment.SupportProbability
		fabrication := 1 - support
		verdict.SupportProbability = &support
		verdict.FabricationProbability = &fabrication
	}

	for _, cached := range judgment.Fields {
		fieldVerdict := FieldVerdict{
			Field:               cached.Field,
			ValueText:           cached.ValueText,
			Treatment:           cached.Treatment,
			ValuePresentInProse: cached.ValuePresent,
		}

		if probability, ok := cached.Probabilities[TreatmentConsistent]; ok {
			p := probability
			fieldVerdict.ConsistentProbability = &p
		}

		if probability, ok := cached.Probabilities[TreatmentContradicts]; ok {
			p := probability
			fieldVerdict.ContradictsProbability = &p
		}

		if probability, ok := cached.Probabilities[TreatmentSilent]; ok {
			p := probability
			fieldVerdict.SilentProbability = &p
		}

		verdict.Fields = append(verdict.Fields, fieldVerdict)
	}

	return verdict
}

// applySeverityRollup computes the deterministic severity from raw typed
// judgments. It runs after every cache read so threshold tuning takes effect
// immediately rather than after cache expiry.
func applySeverityRollup(verdict *Verdict, cfg runtimeConfig) {
	severity := SeverityClean
	contradicted := make([]string, 0, len(verdict.Fields))

	for i := range verdict.Fields {
		field := &verdict.Fields[i]

		if field.ContradictsProbability == nil {
			continue
		}

		contradicts := *field.ContradictsProbability

		switch {
		case contradicts >= cfg.contradictThresh:
			field.Flags = append(field.Flags, flagValueContradicted)
			contradicted = append(contradicted, field.Field)

			if severity == SeverityClean || severity == SeverityUncertain {
				severity = SeverityContradicted
			}
		case contradicts >= cfg.contradictThresh/2:
			field.Flags = append(field.Flags, flagValueUncertain)

			if severity == SeverityClean {
				severity = SeverityUncertain
			}
		}

		if field.ValuePresentInProse {
			field.Flags = append(field.Flags, flagValuePresent)
		}
	}

	if verdict.FabricationProbability != nil {
		fabrication := *verdict.FabricationProbability

		switch {
		case fabrication >= cfg.fabricationThresh:
			severity = SeverityFabricationRisk
		case fabrication >= cfg.fabricationThresh/2 && severity == SeverityClean:
			severity = SeverityUncertain
		}
	}

	verdict.Severity = severity
	verdict.ContradictedFields = contradicted
}
