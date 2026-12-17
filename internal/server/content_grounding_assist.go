// Package server — content_grounding_assist.go is the server-side bridge
// between the agent-tool content write lane and the System One grounding
// verifier. The ai tool package cannot import the verifier directly (the
// verifier's dispatcher interface references ai types — a direct dependency
// would be circular), so this adapter resolves the reference extraction,
// performs the conversion, and meters usage behind the lane-neutral
// ai.ContentGroundingVerifier interface.
//
// Ref: .jeos/specs/2026-12-18-content-grounding-verification.md
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/content/grounding"
	gen "github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/extriple"
)

// intelRecordGroundingLoader is the narrow read surface the adapter needs.
// gen.Queries satisfies it in production.
type intelRecordGroundingLoader interface {
	GetIntelRecord(ctx context.Context, id pgtype.UUID) (gen.IntelRecord, error)
}

// contentGroundingVerifier adapts the shared grounding verifier to the
// agent-tool write lane. Metering mirrors the extraction-assist lanes
// exactly: non-cached verifications record input tokens as the billable
// quantity under the lane-specific task type; cache hits are never metered.
type contentGroundingVerifier struct {
	verifier *grounding.Verifier
	records  intelRecordGroundingLoader
	usage    *intelUsageRecorder
}

func (v *contentGroundingVerifier) VerifyContentGrounding(ctx context.Context, input ai.ContentGroundingInput) (*ai.ContentGroundingVerdict, error) {
	if v.verifier == nil || v.records == nil || !input.IntelRecordID.Valid {
		return &ai.ContentGroundingVerdict{}, nil
	}

	if !v.verifier.Enabled(ctx) {
		return &ai.ContentGroundingVerdict{}, nil
	}

	verifyInput, verifiable, err := v.resolveVerificationInput(ctx, input)
	if err != nil {
		return nil, err
	}

	if !verifiable {
		return &ai.ContentGroundingVerdict{}, nil
	}

	outcome, err := v.verifier.Verify(ctx, verifyInput)
	if err != nil {
		return nil, fmt.Errorf("grounding verification: %w", err)
	}

	if !outcome.Verified || outcome.Verdict == nil {
		return &ai.ContentGroundingVerdict{}, nil
	}

	return v.adaptVerdict(ctx, outcome.Verdict)
}

// resolveVerificationInput loads the intel record server-side and converts
// its stored extraction into verifier reference fields. verifiable is false
// for inputs the lane deliberately treats as unverifiable rather than failed
// — a missing record or an extraction with no assessable fields.
func (v *contentGroundingVerifier) resolveVerificationInput(ctx context.Context, input ai.ContentGroundingInput) (grounding.Input, bool, error) {
	record, err := v.records.GetIntelRecord(ctx, input.IntelRecordID)
	if err != nil {
		// A missing or unresolvable record is an unverifiable input, not a
		// verification failure — the write proceeds unverified, matching the
		// fail-open invariant for provider absence.
		if errors.Is(err, pgx.ErrNoRows) {
			return grounding.Input{}, false, nil
		}

		return grounding.Input{}, false, fmt.Errorf("grounding: load intel record: %w", err)
	}

	fields := groundingFieldsFromRecord(record)
	if len(fields) == 0 {
		return grounding.Input{}, false, nil
	}

	return grounding.Input{
		Title:         input.Title,
		Body:          input.Body,
		EntityType:    record.EntityType,
		IntelRecordID: input.IntelRecordID.String(),
		Fields:        fields,
	}, true, nil
}

// adaptVerdict meters non-cached verifications and converts the verifier
// output into the lane-neutral shape. Metering mirrors the extraction-assist
// lanes exactly: input tokens as the billable quantity under the
// lane-specific task type; cache hits are never metered.
func (v *contentGroundingVerifier) adaptVerdict(ctx context.Context, verdict *grounding.Verdict) (*ai.ContentGroundingVerdict, error) {
	if !verdict.CacheHit && v.usage != nil {
		usage := verdict.Usage.TokenUsage()
		v.usage.recordTypeSafeSystemOne(ctx, "content_grounding_verification", verdict.Provider, verdict.Model, verdict.ProviderRef, usage)
	}

	verdictJSON, err := json.Marshal(verdict)
	if err != nil {
		return nil, fmt.Errorf("grounding: encode verdict: %w", err)
	}

	return &ai.ContentGroundingVerdict{
		Verified:               true,
		Severity:               verdict.Severity,
		ContradictedFields:     verdict.ContradictedFields,
		FabricationProbability: verdict.FabricationProbability,
		CacheHit:               verdict.CacheHit,
		Provider:               verdict.Provider,
		Model:                  verdict.Model,
		VerdictJSON:            verdictJSON,
	}, nil
}

// groundingFieldsFromRecord converts the stored extraction triples into
// verifier reference fields. Schema metadata (type, required) comes from the
// entity schema when resolvable; unresolvable fields still verify with their
// stored shape because the triple values carry the semantic content.
func groundingFieldsFromRecord(record gen.IntelRecord) []grounding.ExtractionField {
	var extraction extriple.Extraction
	if err := json.Unmarshal(record.Extracted, &extraction); err != nil || len(extraction) == 0 {
		return nil
	}

	var schemaFields map[string]schemas.FieldSpec

	if schema, ok := schemas.ForEntityType(record.EntityType); ok {
		schemaFields = make(map[string]schemas.FieldSpec, len(schema.Fields))
		for _, spec := range schema.Fields {
			schemaFields[spec.Name] = spec
		}
	}

	names := make([]string, 0, len(extraction))
	for name := range extraction {
		names = append(names, name)
	}

	sort.Strings(names)

	fields := make([]grounding.ExtractionField, 0, len(names))

	for _, name := range names {
		triple := extraction[name]
		if triple.Value == nil {
			continue
		}

		field := grounding.ExtractionField{
			Name:       name,
			Value:      triple.Value,
			ValueText:  groundingValueText(triple.Value),
			Confidence: triple.Confidence,
		}

		if spec, ok := schemaFields[name]; ok {
			field.Type = spec.Type
			field.Required = spec.Required
		}

		if triple.Evidence != nil {
			field.Evidence = *triple.Evidence
		}

		fields = append(fields, field)
	}

	return fields
}

// groundingValueText renders a triple value in the human-readable form used
// for deterministic exact-value matching and question phrasing.
func groundingValueText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case nil:
		return ""
	default:
		raw, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprintf("%v", typed)
		}

		return string(raw)
	}
}
