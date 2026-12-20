package enrich

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/promoter"
)

// visaRouteFilledKeys mirrors scholarshipFilledKeys for visa routes. The
// fillable surface is the promoter applicator set; gov_source_url is
// excluded deliberately — it IS the source, never a fill target.
func visaRouteFilledKeys(row gen.VisaRoute) map[string]struct{} {
	filled := map[string]struct{}{}
	mark := func(key string, has bool) {
		if has {
			filled[key] = struct{}{}
		}
	}
	strPtr := func(p *string) bool { return p != nil && *p != "" }

	// gov_source_url is protected unconditionally: it IS the extraction
	// source, never a fill target — and since candidate rows always carry
	// it, any write would be an overwrite, never a fill. Without this the
	// extracted value (e.g. a canonical/redirect URL the page references)
	// could silently repoint the row's source and drift future reruns.
	filled["gov_source_url"] = struct{}{}

	mark("name", row.Name != "")
	mark("visa_category", row.VisaCategory != "")
	mark("eligibility_summary", strPtr(row.EligibilitySummary))
	mark("requirements", len(row.RequirementsJson) > 0 && string(row.RequirementsJson) != "null" && string(row.RequirementsJson) != "{}")
	mark("typical_fee_usd", row.TypicalFeeUsd.Valid)
	mark("path_to_pr", strPtr(row.PathToPr))
	mark("renewal_terms", strPtr(row.RenewalTerms))
	mark("restrictions", strPtr(row.Restrictions))
	return filled
}

// EnrichVisaRoute runs one visa route row through the backfill pipeline.
func (e *Enricher) EnrichVisaRoute(ctx context.Context, store VisaRouteStore, row gen.VisaRoute, dryRun bool) RowOutcome {
	start := time.Now()
	out := RowOutcome{
		Type:      "visa_route",
		ID:        row.ID.String(),
		Label:     row.Name,
		SourceURL: row.GovSourceUrl,
	}
	finish := func() RowOutcome {
		out.DurationMs = time.Since(start).Milliseconds()
		logline(out)
		return out
	}

	if row.GovSourceUrl == "" {
		out.Status = StatusNoSource
		return finish()
	}

	text, status, err := e.fetchSource(ctx, row.GovSourceUrl)
	if err != nil {
		out.Status = status
		out.Error = err.Error()
		return finish()
	}

	ext, warnings, status, err := e.extract(ctx, schemas.EntityTypeVisa, row.GovSourceUrl, text, row.Name)
	if err != nil {
		out.Status = status
		out.Error = err.Error()
		out.Warnings = warnings
		return finish()
	}
	out.Warnings = warnings

	skip := visaRouteFilledKeys(row)
	overrideKeys, err := promoter.ParseOverrideKeys(row.EditorialOverrides)
	if err != nil {
		out.Status = StatusValidateFailed
		out.Error = "malformed editorial_overrides: " + err.Error()
		return finish()
	}
	for key := range overrideKeys {
		skip[key] = struct{}{}
	}

	params, changed := promoter.BuildVisaRouteUpdateParams(ctx, row, ext, skip, time.Now())
	if len(changed) == 0 {
		out.Status = StatusNoop
		return finish()
	}

	if dryRun {
		out.Status = StatusDryRun
		out.WouldFill = changed
		return finish()
	}

	if err := store.UpdateVisaRouteIntel(ctx, params); err != nil {
		out.Status = StatusUpdateFailed
		out.Error = err.Error()
		return finish()
	}
	out.Status = StatusEnriched
	out.Filled = changed
	return finish()
}

// VisaRouteStore is the write dependency subset.
type VisaRouteStore interface {
	UpdateVisaRouteIntel(ctx context.Context, arg gen.UpdateVisaRouteIntelParams) error
}

var _ = json.RawMessage{} // json import stable across adapter evolution
