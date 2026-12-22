// Package extractor implements the AI extraction pipeline: it calls the
// §20 AI gateway to extract structured scholarship fields from source text,
// parses the LLM JSON output, and validates it against the entity schema.
//
// The validation step is the hallucination guard: any non-null value that
// lacks supporting evidence is treated as a hallucination and reset to null.
package extractor

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/extriple"
)

// FieldExtraction is the per-field {value, confidence, evidence} triple
// returned by the LLM and checked by Validate. It aliases extriple.Triple —
// the canonical shape lives in the leaf extriple package so the intelligence
// stores and agent-tool layers can share it without importing the §20
// gateway-dependent extractor package (import cycle).
type FieldExtraction = extriple.Triple

// Extraction is the full LLM output — a map of field name to FieldExtraction.
type Extraction = extriple.Extraction

// ValidationError describes a validation failure produced by the
// hallucination guard or schema checks.
type ValidationError = extriple.ValidationError

// Validate checks an LLM extraction against the entity schema and enforces
// the hallucination guard. It returns the cleaned extraction (hallucinated
// fields reset to null) and any validation errors.
//
// Rules:
//   - Non-null value with nil/empty evidence  -> reset to null, record error.
//   - Null value with non-empty evidence      -> clear evidence, record error.
//   - Confidence outside [0,1]                -> clamp to 0, record error.
//   - Required field missing                  -> record error.
//   - Type coercion per spec.Type (date, country_array, enum, numeric).
func Validate(ext Extraction, schema schemas.EntitySchema) (Extraction, []ValidationError) {
	var errs []ValidationError

	cleaned := make(Extraction, len(schema.Fields))

	for _, spec := range schema.Fields {
		field, ok := ext[spec.Name]
		if !ok {
			cleaned[spec.Name] = FieldExtraction{Value: nil, Confidence: 0, Evidence: nil}

			if spec.Required {
				errs = append(errs, ValidationError{Field: spec.Name, Message: "required field missing"})
			}

			continue
		}

		// Hallucination guard: non-null value MUST have non-empty evidence.
		if field.Value != nil {
			if field.Evidence == nil || strings.TrimSpace(*field.Evidence) == "" {
				errs = append(errs, ValidationError{Field: spec.Name, Message: "non-null value without evidence — treated as hallucination, reset to null"})
				cleaned[spec.Name] = FieldExtraction{Value: nil, Confidence: 0, Evidence: nil}

				continue
			}
		} else {
			// value is null -> evidence MUST be null (consistency).
			if field.Evidence != nil && strings.TrimSpace(*field.Evidence) != "" {
				errs = append(errs, ValidationError{Field: spec.Name, Message: "null value with non-empty evidence — inconsistent, evidence cleared"})
				field.Evidence = nil
			}
		}

		// Confidence sanity: out-of-range confidence is clamped to 0.
		if field.Confidence < 0 || field.Confidence > 1 {
			errs = append(errs, ValidationError{Field: spec.Name, Message: fmt.Sprintf("confidence %f out of [0,1] — clamped to 0", field.Confidence)})
			field.Confidence = 0
		}

		// Type coercion / validation per spec.Type.
		if field.Value != nil {
			coerced, coerceErr := extriple.CoerceType(field.Value, spec)
			if coerceErr != nil {
				errs = append(errs, ValidationError{Field: spec.Name, Message: coerceErr.Error()})
				cleaned[spec.Name] = FieldExtraction{Value: nil, Confidence: 0, Evidence: nil}

				continue
			}

			field.Value = coerced
		}

		cleaned[spec.Name] = field
	}

	// Additional facts are the exhaustiveness channel: reader-relevant,
	// evidenced non-schema keys survive validation instead of being silently
	// dropped. Ordering is deterministic so the 30-fact cap cannot depend on
	// Go map iteration. Invalid facts are dropped leniently, exactly like
	// hallucinated schema fields — the model cannot correct itself mid-run.
	schemaNames := make(map[string]struct{}, len(schema.Fields))
	for _, spec := range schema.Fields {
		schemaNames[spec.Name] = struct{}{}
	}

	extraNames := make([]string, 0)

	for name := range ext {
		if _, ok := schemaNames[name]; !ok {
			extraNames = append(extraNames, name)
		}
	}

	sort.Strings(extraNames)

	factCount := 0
	for _, name := range extraNames {
		if factCount >= extriple.MaxAdditionalFacts {
			errs = append(errs, ValidationError{Field: name, Message: fmt.Sprintf("additional fact exceeds the %d-fact cap — dropped", extriple.MaxAdditionalFacts)})
			continue
		}

		field := ext[name]
		if err := extriple.ValidateAdditionalFactShape(name, field); err != nil {
			errs = append(errs, ValidationError{Field: name, Message: err.Error() + " — dropped"})
			continue
		}

		cleaned[name] = field
		factCount++
	}

	return cleaned, errs
}

// extractionFromMap converts a parsed JSON object (map[string]any) into an
// Extraction. It accepts top-level nil values and maps them to
// FieldExtraction{Value: nil} so that fields emitted as {"field": null} are
// not silently dropped. This helper is shared by ParseExtraction and
// splitRecords.
func extractionFromMap(m map[string]any) Extraction {
	if m == nil {
		return nil
	}

	ext := make(Extraction, len(m))

	for k, v := range m {
		if v == nil {
			ext[k] = FieldExtraction{Value: nil}
			continue
		}

		fm, ok := v.(map[string]any)
		if !ok {
			continue
		}

		conf, _ := fm["confidence"].(float64)

		var ev *string
		if e, ok := fm["evidence"].(string); ok {
			ev = &e
		}

		ext[k] = FieldExtraction{Value: fm["value"], Confidence: conf, Evidence: ev}
	}

	return ext
}

// ParseExtraction parses raw LLM JSON output into an Extraction. It supports
// both a single record object and a top-level "records" array containing one
// or more record objects.
func ParseExtraction(raw []byte) (Extraction, error) {
	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, fmt.Errorf("extractor: parse: %w", err)
	}

	// Multi-record wrapper: {"records": [...]}.
	if rawRecords, ok := top["records"].([]any); ok {
		return Extraction{"records": FieldExtraction{Value: rawRecords}}, nil
	}

	ext := extractionFromMap(top)

	return ext, nil
}
