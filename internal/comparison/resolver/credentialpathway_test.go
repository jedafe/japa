package resolver

import (
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/credentialchecker"
)

func TestCredentialPathwayToResolvedItem(t *testing.T) {
	steps := json.RawMessage(`[{"step":"Pass bridging exam","duration":"6 months"}]`)
	profID := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	item := credentialPathwayToResolvedItem(credentialchecker.PathwayDTO{
		ID:                   "4f5ec68a-0000-4000-8000-000000000001",
		ProfessionID:         profID,
		ProfessionSlug:       "nursing",
		ProfessionName:       "Nursing",
		IssuingSpaceID:       "4f5ec68a-0000-4000-8000-000000000002",
		IssuingSpaceName:     "Nigeria",
		IssuingSpaceCode:     "NG",
		DestinationSpaceID:   "4f5ec68a-0000-4000-8000-000000000003",
		DestinationSpaceName: "United Kingdom",
		DestinationSpaceCode: "GB",
		RegulatoryBody:       "NMC",
		PathwayType:          "bridging_exam",
		PathwaySteps:         steps,
		Status:               "published",
	}, map[string]any{
		"pathway_steps": []any{map[string]any{"step": "Community step", "duration": "4 months"}},
	})

	if item.Type != "credential_pathway" {
		t.Fatalf("type = %q", item.Type)
	}
	if item.Metadata["geo_space_id"] != "4f5ec68a-0000-4000-8000-000000000003" {
		t.Fatalf("geo_space_id = %#v", item.Metadata["geo_space_id"])
	}
	if item.Metadata["issuing_country"] != "NG" {
		t.Fatalf("issuing_country = %#v", item.Metadata["issuing_country"])
	}
	if item.Metadata["pathway_type"] != "bridging_exam" {
		t.Fatalf("pathway_type = %#v", item.Metadata["pathway_type"])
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
}
