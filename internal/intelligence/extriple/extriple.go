// Package extriple owns the canonical extraction-triple shape and its
// pure validation/coercion/merge logic.
//
// intel_records.extracted stores per-field {value, confidence, evidence}
// triples. That shape is exercised by three otherwise-disconnected layers:
// the server-side LLM extractor (lenient validation — it nulls hallucinated
// fields because the model cannot correct itself mid-pipeline), the
// deterministic curators, and the external-extraction write path (strict
// validation — the submitting agent CAN correct itself and resubmit). The
// extractor package cannot host this shared logic because it imports the
// §20 AI gateway (internal/ai), which transitively imports the intelligence
// stores — so the shape lives here as a leaf: schemas only, no I/O.
//
// Ref: .jeos/specs/2026-12-14-external-intel-extraction.md
package extriple

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
)

// Triple is the per-field {value, confidence, evidence} shape stored in
// intel_records.extracted. Evidence is a pointer so "absent" and "empty"
// stay distinguishable — the hallucination guard treats both as missing,
// but the lenient repair path needs to tell them apart.
type Triple struct {
	Value      any     `json:"value"`
	Confidence float64 `json:"confidence"`
	Evidence   *string `json:"evidence"`
}

// Extraction is the full extraction payload — a map of field name to Triple.
type Extraction map[string]Triple

// ValidationError describes one validation failure against the entity schema.
type ValidationError struct {
	Field   string
	Message string
}

// MaxAdditionalFacts bounds the non-schema exhaustiveness channel. Facts are
// useful structured evidence, not an unbounded grab bag.
const MaxAdditionalFacts = 30

// ValidAdditionalFactKey reports whether a non-schema extraction key is a
// machine-consumable additional-facts key. Machine provenance keys are
// reserved: model and external-agent output may never mint leading-underscore
// keys such as the composition marker.
func ValidAdditionalFactKey(name string) bool {
	if len(name) < 3 || len(name) > 48 || strings.HasPrefix(name, "_") {
		return false
	}

	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9' && i > 0:
		case r == '_' && i > 0:
		default:
			return false
		}
	}

	return true
}

// ValidAdditionalFactValue bounds additional facts to plain data downstream
// readers can consume: non-empty scalars or arrays of non-empty strings.
// Nested objects are rejected — a stable sub-shape belongs in the schema.
func ValidAdditionalFactValue(v any) bool {
	switch t := v.(type) {
	case []any:
		return validAdditionalAnyStringList(t)
	case []string:
		return validAdditionalStringList(t)
	default:
		return validAdditionalScalar(t)
	}
}

func validAdditionalScalar(v any) bool {
	switch t := v.(type) {
	case string:
		return len(strings.TrimSpace(t)) > 0 && len(t) < 2000
	case bool:
		return true
	case float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, json.Number:
		return true
	default:
		return false
	}
}

func validAdditionalStringList(items []string) bool {
	if len(items) == 0 || len(items) > 40 {
		return false
	}

	for _, item := range items {
		if strings.TrimSpace(item) == "" {
			return false
		}
	}

	return true
}

func validAdditionalAnyStringList(items []any) bool {
	if len(items) == 0 || len(items) > 40 {
		return false
	}

	for _, item := range items {
		s, ok := item.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return false
		}
	}

	return true
}

// ValidateAdditionalFactShape enforces the additional-facts contract beyond
// key/value shape: a fact must be non-null, evidenced, and carry in-range
// confidence. The evidence requirement is the same hallucination guard as
// schema fields — facts are extraction data, not free-form commentary.
func ValidateAdditionalFactShape(name string, field Triple) error {
	if !ValidAdditionalFactKey(name) {
		return fmt.Errorf("additional fact key %q is not valid snake_case or is reserved", name)
	}

	if field.Value == nil {
		return fmt.Errorf("additional fact %q must be non-null", name)
	}

	if !ValidAdditionalFactValue(field.Value) {
		return fmt.Errorf("additional fact %q has an unsupported value shape", name)
	}

	if field.Evidence == nil || strings.TrimSpace(*field.Evidence) == "" {
		return fmt.Errorf("additional fact %q requires non-empty evidence", name)
	}

	if field.Confidence < 0 || field.Confidence > 1 {
		return fmt.Errorf("additional fact %q confidence %f out of [0,1]", name, field.Confidence)
	}

	return nil
}

// URLLikeFieldValueSafe reports whether a URL/link/website-shaped extraction
// value is safe to persist into renderable field_values. Extraction type
// validation proves shape, not scheme safety; hostile feeds must not smuggle
// javascript:/data: URLs into downstream hrefs. Non-URL field names are
// unconstrained here.
func URLLikeFieldValueSafe(name string, value any) bool {
	if !urlLikeExtractionField(name) {
		return true
	}

	switch v := value.(type) {
	case string:
		return validHTTPURLString(v)
	case []string:
		return validHTTPURLStringList(v)
	case []any:
		return validHTTPURLAnyList(v)
	default:
		return false
	}
}

func urlLikeExtractionField(name string) bool {
	return strings.Contains(name, "url") || strings.Contains(name, "link") || strings.Contains(name, "website")
}

func validHTTPURLString(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && parsed.Host != "" && (parsed.Scheme == "http" || parsed.Scheme == "https")
}

func validHTTPURLStringList(items []string) bool {
	for _, item := range items {
		if !validHTTPURLString(item) {
			return false
		}
	}

	return true
}

func validHTTPURLAnyList(items []any) bool {
	for _, item := range items {
		raw, ok := item.(string)
		if !ok || !validHTTPURLString(raw) {
			return false
		}
	}

	return true
}

// ---------------------------------------------------------------------------
// Type coercion (shared by lenient server validation and strict external
// validation — the canonical type rules live exactly here)
// ---------------------------------------------------------------------------

// coercer coerces a raw value into the Go representation expected for the
// field's declared type, or returns an error describing why it cannot be.
type coercer func(value any, spec schemas.FieldSpec) (any, error)

// typeCoercers dispatches on FieldSpec.Type; unlisted types pass through
// unchanged.
var typeCoercers = map[string]coercer{
	"date":          coerceDate,
	"country_array": stringArrayCoercer("country_array"),
	"text_array":    stringArrayCoercer("text_array"),
	"numeric":       coerceNumeric,
	"string":        coerceString,
	"jsonb_object":  coerceJSONBObject,
}

// CoerceType performs basic type coercion/validation for the field's
// declared type. It returns the coerced value, or an error describing why
// the value could not be coerced.
func CoerceType(value any, spec schemas.FieldSpec) (any, error) {
	if c, ok := typeCoercers[spec.Type]; ok {
		return c(value, spec)
	}

	return value, nil
}

// coerceDate validates an ISO 8601 date string.
func coerceDate(value any, spec schemas.FieldSpec) (any, error) {
	s, ok := value.(string)
	if !ok {
		return nil, fmt.Errorf("date field %q: expected ISO 8601 string, got %T", spec.Name, value)
	}

	if _, err := time.Parse("2006-01-02", s); err != nil {
		return nil, fmt.Errorf("date field %q: %q is not a valid ISO 8601 date", spec.Name, s)
	}

	return s, nil
}

// stringArrayCoercer returns a coercer for array-of-string field types. Some
// producers emit a single string instead of an array; it is accepted and
// wrapped.
func stringArrayCoercer(label string) coercer {
	return func(value any, spec schemas.FieldSpec) (any, error) {
		arr, ok := value.([]any)
		if !ok {
			if s, ok2 := value.(string); ok2 {
				return []string{s}, nil
			}

			return nil, fmt.Errorf("%s field %q: expected array, got %T", label, spec.Name, value)
		}

		out := make([]string, 0, len(arr))

		for _, el := range arr {
			s, ok := el.(string)
			if !ok {
				return nil, fmt.Errorf("%s field %q: element is not a string (%T)", label, spec.Name, el)
			}

			out = append(out, s)
		}

		return out, nil
	}
}

// coerceNumeric coerces numeric JSON values (and numeric strings) to float64.
func coerceNumeric(value any, spec schemas.FieldSpec) (any, error) {
	switch v := value.(type) {
	case float64:
		return v, nil
	case float32:
		return float64(v), nil
	case int:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return nil, fmt.Errorf("numeric field %q: %w", spec.Name, err)
		}

		return f, nil
	case string:
		var f float64
		if _, err := fmt.Sscanf(v, "%g", &f); err != nil {
			return nil, fmt.Errorf("numeric field %q: %q is not a number", spec.Name, v)
		}

		return f, nil
	default:
		return nil, fmt.Errorf("numeric field %q: unsupported type %T", spec.Name, value)
	}
}

// coerceString validates a plain string field, enforcing EnumValues when the
// schema declares them.
func coerceString(value any, spec schemas.FieldSpec) (any, error) {
	if len(spec.EnumValues) > 0 {
		s, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("enum field %q: expected string, got %T", spec.Name, value)
		}

		valid := false

		for _, ev := range spec.EnumValues {
			if s == ev {
				valid = true
				break
			}
		}

		if !valid {
			return nil, fmt.Errorf("enum field %q: %q not in allowed values %v", spec.Name, s, spec.EnumValues)
		}

		return s, nil
	}

	if _, ok := value.(string); !ok {
		return nil, fmt.Errorf("string field %q: expected string, got %T", spec.Name, value)
	}

	return value, nil
}

// coerceJSONBObject accepts any non-nil value as a JSON object; the storage
// layer serializes it to JSONB.
func coerceJSONBObject(value any, _ schemas.FieldSpec) (any, error) {
	return value, nil
}

// ---------------------------------------------------------------------------
// Strict external validation
// ---------------------------------------------------------------------------

// ValidateExternal strictly checks an externally produced extraction against
// the entity schema. Unlike the server-side lenient validation it never
// repairs: every violation is returned as an error and the caller rejects
// the submission — the submitting agent reads the error and resubmits.
//
// Rules:
//   - Unknown fields (not in the schema)        -> error.
//   - Non-null value without non-empty evidence -> error (the hallucination
//     guard, enforced rather than repaired — evidence discipline is the
//     point of the extraction contract).
//   - Null value carrying evidence              -> error (inconsistent).
//   - Confidence outside [0,1]                  -> error.
//   - Type/enum coercion failure                -> error.
//   - Required fields                           -> NOT enforced: extraction
//     is partial-by-design under merge semantics and the human review queue
//     is the completeness gate.
//
// Returns the coerced extraction (canonical types) ready to merge. When the
// error list is non-empty the cleaned output must be discarded.
func ValidateExternal(ext Extraction, schema schemas.EntitySchema) (Extraction, []ValidationError) {
	var errs []ValidationError

	known := make(map[string]schemas.FieldSpec, len(schema.Fields))
	for _, spec := range schema.Fields {
		known[spec.Name] = spec
	}

	cleaned := make(Extraction, len(ext))

	names := make([]string, 0, len(ext))
	for name := range ext {
		names = append(names, name)
	}

	sort.Strings(names)

	factCount := 0

	for _, name := range names {
		field := ext[name]
		spec, ok := known[name]
		if !ok {
			// Non-schema keys are the additional-facts exhaustiveness
			// channel. They are accepted only in the canonical evidenced,
			// snake_case, scalar/string-array shape; schema typos remain
			// indistinguishable from deliberate facts, so the strict contract
			// is shape-based rather than intent-based.
			if err := ValidateAdditionalFactShape(name, field); err != nil {
				errs = append(errs, ValidationError{name, err.Error()})
				continue
			}

			if factCount >= MaxAdditionalFacts {
				errs = append(errs, ValidationError{name, fmt.Sprintf("additional fact exceeds the %d-fact cap", MaxAdditionalFacts)})
				continue
			}

			cleaned[name] = field
			factCount++
			continue
		}

		// Hallucination guard, enforced: a non-null value without evidence
		// rejects the submission instead of nulling the field.
		if field.Value != nil {
			if field.Evidence == nil || strings.TrimSpace(*field.Evidence) == "" {
				errs = append(errs, ValidationError{name, "non-null value requires non-empty evidence"})
				continue
			}
		} else if field.Evidence != nil && strings.TrimSpace(*field.Evidence) != "" {
			errs = append(errs, ValidationError{name, "null value must not carry evidence"})
			continue
		}

		if field.Confidence < 0 || field.Confidence > 1 {
			errs = append(errs, ValidationError{name, fmt.Sprintf("confidence %f out of [0,1]", field.Confidence)})
			continue
		}

		if field.Value != nil {
			coerced, coerceErr := CoerceType(field.Value, spec)
			if coerceErr != nil {
				errs = append(errs, ValidationError{name, coerceErr.Error()})
				continue
			}

			field.Value = coerced
		}

		cleaned[name] = field
	}

	return cleaned, errs
}

// ParseExternal decodes a submitted extraction payload into the canonical
// Extraction shape. It is strict where the LLM-side parsing is lenient:
// every field must be an object carrying the triple keys — flat
// {field: raw_value} submissions are rejected because the triple shape is
// what forces evidence discipline.
func ParseExternal(raw json.RawMessage) (Extraction, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("extracted must be a JSON object: %w", err)
	}

	if len(fields) == 0 {
		return nil, fmt.Errorf("extracted must not be empty")
	}

	ext := make(Extraction, len(fields))

	for name, rawField := range fields {
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(rawField, &probe); err != nil || probe == nil {
			return nil, fmt.Errorf("field %q must be an object {value, confidence, evidence} — flat values are not accepted", name)
		}

		if _, hasValue := probe["value"]; !hasValue {
			return nil, fmt.Errorf("field %q is missing the value key", name)
		}

		var fe Triple
		if err := json.Unmarshal(rawField, &fe); err != nil {
			return nil, fmt.Errorf("field %q is not a valid extraction triple: %w", name, err)
		}

		ext[name] = fe
	}

	return ext, nil
}

// MergeExtracted merges validated extraction triples into a record's stored
// extracted payload. Per-field overwrite: submitted fields replace
// same-named stored fields; stored fields absent from the submission are
// preserved — the same merge semantics as the human review-edit path, so
// external and manual passes compose.
//
// The stored payload is tolerated in both canonical triple shape and the
// flat legacy shape human edits produce; either way the merge operates on
// top-level keys only. An unparseable stored payload is treated as empty
// rather than failing the write — external extraction is the repair path
// for exactly such rows.
// IsEmptyExtraction reports whether a stored extracted payload carries no
// fields at all — the extraction-failure stub shape (spec
// 2026-12-14-external-intel-extraction.md step 6). Null bytes, empty input,
// and "{}" all count as empty; an unparseable payload does not (corrupt
// data must not masquerade as a stub).
func IsEmptyExtraction(extractedJSON []byte) bool {
	trimmed := len(extractedJSON) == 0 || string(extractedJSON) == "null"
	if trimmed {
		return true
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(extractedJSON, &fields); err != nil {
		return false
	}

	return len(fields) == 0
}

// HasNonNullValue reports whether a stored extracted payload carries at
// least one triple-shaped field with a non-null value — "real extraction
// data" in the sense of the external-extraction spec's advancement rule.
// An all-null submission is honest nothing-to-extract signal, not data.
func HasNonNullValue(extractedJSON []byte) bool {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(extractedJSON, &fields); err != nil {
		return false
	}

	for _, rawField := range fields {
		var fe Triple
		if err := json.Unmarshal(rawField, &fe); err != nil {
			continue
		}

		if fe.Value != nil {
			return true
		}
	}

	return false
}

func MergeExtracted(stored []byte, submitted Extraction) ([]byte, error) {
	merged := make(map[string]json.RawMessage)
	if len(stored) > 0 {
		if err := json.Unmarshal(stored, &merged); err != nil {
			merged = make(map[string]json.RawMessage)
		}
	}

	for name, field := range submitted {
		b, err := json.Marshal(field)
		if err != nil {
			return nil, fmt.Errorf("marshal field %q: %w", name, err)
		}

		merged[name] = b
	}

	out, err := json.Marshal(merged)
	if err != nil {
		return nil, fmt.Errorf("marshal merged extraction: %w", err)
	}

	return out, nil
}

// MeanConfidence recomputes confidence_overall across a merged extraction
// payload: the mean of per-field confidences over triple-shaped entries
// with non-null values. Flat legacy entries (human review edits carry no
// confidence) and null-valued fields are skipped; when no confident triples
// exist the result is 0.
func MeanConfidence(extractedJSON []byte) float32 {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(extractedJSON, &fields); err != nil {
		return 0
	}

	var sum float64

	var count int

	for _, rawField := range fields {
		var fe Triple
		if err := json.Unmarshal(rawField, &fe); err != nil {
			continue
		}

		if fe.Value == nil {
			continue
		}

		sum += fe.Confidence
		count++
	}

	if count == 0 {
		return 0
	}

	return float32(sum / float64(count))
}

// MeanSchemaConfidence recomputes confidence over schema fields only.
// Additional facts deliberately do not participate: they enrich the record,
// but a pile of easy supporting facts must not inflate the auto-publish gate
// when the schema's identity/eligibility/deadline fields are still empty.
func MeanSchemaConfidence(extractedJSON []byte, schema schemas.EntitySchema) float32 {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(extractedJSON, &fields); err != nil {
		return 0
	}

	var sum float64

	var count int

	for _, spec := range schema.Fields {
		rawField, ok := fields[spec.Name]
		if !ok {
			continue
		}

		var fe Triple
		if err := json.Unmarshal(rawField, &fe); err != nil {
			continue
		}

		if fe.Value == nil {
			continue
		}

		sum += fe.Confidence
		count++
	}

	if count == 0 {
		return 0
	}

	return float32(sum / float64(count))
}

// MeanSchemaConfidenceExtraction is the in-memory counterpart of
// MeanSchemaConfidence for freshly validated extraction maps.
func MeanSchemaConfidenceExtraction(ext Extraction, schema schemas.EntitySchema) float32 {
	var sum float64

	var count int

	for _, spec := range schema.Fields {
		field, ok := ext[spec.Name]
		if !ok || field.Value == nil {
			continue
		}

		sum += field.Confidence
		count++
	}

	if count == 0 {
		return 0
	}

	return float32(sum / float64(count))
}
