package promoter

// Exported update-params builders for the enrichment backfill
// (spec 2026-12-20-intel-enrichment-backfill). The pipeline-internal builders
// are the single source of extraction→column mapping truth per entity type;
// the backfill reuses them rather than drifting a copy. Fill-empty-only
// semantics are achieved caller-side by unioning already-filled field names
// into the overrides skip-list — the applicators treat them exactly like
// editorial pins.

import (
	"context"
	"time"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor"
)

// BuildScholarshipUpdateParams exposes buildUpdateParams for backfill reuse.
func BuildScholarshipUpdateParams(existing gen.Scholarship, ext extractor.Extraction, overrides map[string]struct{}) (gen.UpdateScholarshipParams, []string) {
	return buildUpdateParams(existing, ext, overrides)
}

// BuildVisaRouteUpdateParams exposes buildVisaUpdateParams for backfill reuse.
func BuildVisaRouteUpdateParams(ctx context.Context, existing gen.VisaRoute, ext extractor.Extraction, overrides map[string]struct{}, now time.Time) (gen.UpdateVisaRouteIntelParams, []string) {
	return buildVisaUpdateParams(ctx, existing, ext, overrides, now)
}

// ParseOverrideKeys exposes the editorial-overrides key parser — the
// backfill unions these into its fill-empty skip-list so pinned fields are
// never written even when the column is empty.
func ParseOverrideKeys(raw []byte) (map[string]struct{}, error) {
	return parseOverrideKeys(raw)
}
