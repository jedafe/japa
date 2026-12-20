package enrich

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/promoter"
)

// scholarshipFilledKeys returns the canonical field names whose columns
// already carry a value on this row — they join the skip-list so the merge
// can never overwrite existing content (fill-empty-only contract).
func scholarshipFilledKeys(row gen.Scholarship) map[string]struct{} {
	filled := map[string]struct{}{}
	mark := func(key string, has bool) {
		if has {
			filled[key] = struct{}{}
		}
	}
	strPtr := func(p *string) bool { return p != nil && *p != "" }
	jsonVal := func(j json.RawMessage) bool {
		return len(j) > 0 && string(j) != "null" && string(j) != "{}"
	}

	mark("title", row.Title != "")
	mark("description", strPtr(row.Description))
	mark("country", row.Country != "")
	mark("university", strPtr(row.University))
	mark("degree_level", strPtr(row.DegreeLevel))
	mark("fields_of_study", len(row.FieldsOfStudy) > 0)
	mark("eligible_countries", len(row.EligibleCountries) > 0)
	mark("funding", jsonVal(row.Funding))
	mark("deadline", row.Deadline.Valid)
	mark("application_url", strPtr(row.ApplicationUrl))
	mark("required_documents", len(row.RequiredDocuments) > 0)
	mark("minimum_gpa", row.MinimumGpa.Valid)
	mark("language_requirements", jsonVal(row.LanguageRequirements))
	mark("scholarship_type", strPtr(row.ScholarshipType))
	mark("study_mode", strPtr(row.StudyMode))
	mark("number_of_awards", row.NumberOfAwards != nil)
	mark("application_fee", strPtr(row.ApplicationFee))
	mark("renewable", row.Renewable != nil)
	mark("duration_years", row.DurationYears.Valid)
	mark("start_date", row.StartDate.Valid)
	mark("open_to_international_students", row.OpenToInternationalStudents != nil)
	mark("contact_email", strPtr(row.ContactEmail))
	return filled
}

// EnrichScholarship runs one scholarship row through the backfill pipeline.
// store is the write dependency — gen.Queries-shaped so tests can fake it.
func (e *Enricher) EnrichScholarship(ctx context.Context, store ScholarshipStore, row gen.Scholarship, dryRun bool) RowOutcome {
	start := time.Now()
	out := RowOutcome{
		Type:      "scholarship",
		ID:        row.ID.String(),
		Label:     row.Title,
		SourceURL: row.SourceUrl,
	}
	finish := func() RowOutcome {
		out.DurationMs = time.Since(start).Milliseconds()
		logline(out)
		return out
	}

	if row.SourceUrl == "" {
		out.Status = StatusNoSource
		return finish()
	}

	text, status, err := e.fetchSource(ctx, row.SourceUrl)
	if err != nil {
		out.Status = status
		out.Error = err.Error()
		return finish()
	}

	ext, warnings, status, err := e.extract(ctx, schemas.EntityTypeScholarship, row.SourceUrl, text, row.Title)
	if err != nil {
		out.Status = status
		out.Error = err.Error()
		out.Warnings = warnings
		return finish()
	}
	out.Warnings = warnings

	// Fill-empty-only: already-filled columns and editorial pins both join
	// the applicator skip-list. The applicators treat them identically —
	// a skipped key can never be written, by construction. A malformed
	// override blob fails CLOSED (the row errors out rather than risking a
	// pinned field) — jsonb validity makes this near-impossible, so the
	// failure is loud rather than silent either way.
	skip := scholarshipFilledKeys(row)
	overrideKeys, err := promoter.ParseOverrideKeys(row.EditorialOverrides)
	if err != nil {
		out.Status = StatusValidateFailed
		out.Error = "malformed editorial_overrides: " + err.Error()
		return finish()
	}
	for key := range overrideKeys {
		skip[key] = struct{}{}
	}

	params, changed := promoter.BuildScholarshipUpdateParams(row, ext, skip)
	if len(changed) == 0 {
		out.Status = StatusNoop
		return finish()
	}

	if dryRun {
		out.Status = StatusDryRun
		out.WouldFill = changed
		return finish()
	}

	if err := store.UpdateScholarship(ctx, params); err != nil {
		out.Status = StatusUpdateFailed
		out.Error = err.Error()
		return finish()
	}
	out.Status = StatusEnriched
	out.Filled = changed
	return finish()
}

// ScholarshipStore is the write dependency subset.
type ScholarshipStore interface {
	UpdateScholarship(ctx context.Context, arg gen.UpdateScholarshipParams) error
}
