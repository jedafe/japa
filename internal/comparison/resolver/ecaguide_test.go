package resolver

import (
	"encoding/json"
	"testing"

	"github.com/jedafe/japa/internal/ecaguide"
)

func TestECAGuideToResolvedItem(t *testing.T) {
	steps := json.RawMessage(`[{"step":"Submit transcripts","turnaround_days":20}]`)
	item := ecaGuideToResolvedItem(ecaguide.GuideDTO{
		ID:                   "4f5ec68a-0000-4000-8000-000000000001",
		DestinationSpaceID:   "4f5ec68a-0000-4000-8000-000000000003",
		DestinationSpaceName: "Canada",
		ProviderID:           "4f5ec68a-0000-4000-8000-000000000004",
		ProviderSlug:         "wes",
		ProviderName:         "WES",
		Purpose:              "immigration",
		PathwaySteps:         steps,
		FeeEstimate:          "CAD 258",
		Currency:             "CAD",
		TimelineEstimate:     "7-20 business days",
		Status:               "published",
	}, map[string]any{
		"pathway_steps": []any{map[string]any{"step": "Community step", "turnaround_days": float64(12)}},
	})

	if item.Type != "eca_guide" {
		t.Fatalf("type = %q", item.Type)
	}
	if item.Metadata["geo_space_id"] != "4f5ec68a-0000-4000-8000-000000000003" {
		t.Fatalf("geo_space_id = %#v", item.Metadata["geo_space_id"])
	}
	if item.Metadata["provider_slug"] != "wes" {
		t.Fatalf("provider_slug = %#v", item.Metadata["provider_slug"])
	}
	if item.Metadata["purpose"] != "immigration" {
		t.Fatalf("purpose = %#v", item.Metadata["purpose"])
	}
	fields, ok := item.Metadata["field_values"].(map[string]any)
	if !ok {
		t.Fatalf("field_values missing: %#v", item.Metadata)
	}
	arr, ok := fields["pathway_steps"].([]any)
	if !ok || len(arr) != 1 {
		t.Fatalf("pathway_steps projection = %#v", fields["pathway_steps"])
	}
	if arr[0].(map[string]any)["step"] != "Community step" {
		t.Fatalf("CFV pathway_steps did not win: %#v", arr[0])
	}
	if fields["fee_estimate"] != "CAD 258" || fields["currency"] != "CAD" || fields["timeline_estimate"] != "7-20 business days" {
		t.Fatalf("schema-keyed scalar projection missing: %#v", fields)
	}
}

func TestPaginateResolved_OutOfRangeOffsetIsEmpty(t *testing.T) {
	items := []ResolvedItem{{ID: "1"}, {ID: "2"}}
	if got := paginateResolved(items, 1, 2); len(got) != 0 {
		t.Fatalf("out-of-range page len = %d", len(got))
	}
	if got := paginateResolved(items, 1, 1); len(got) != 1 || got[0].ID != "2" {
		t.Fatalf("second page = %#v", got)
	}
}
