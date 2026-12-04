package resolver

import (
	"encoding/json"
	"testing"

	"github.com/jedafe/japa/internal/attestationguide"
)

func TestAttestationPathwayToResolvedItem(t *testing.T) {
	steps := json.RawMessage(`[{"step":"Notarize","turnaround_days":3}]`)
	item := attestationPathwayToResolvedItem(attestationguide.PathwayDTO{
		ID:                   "4f5ec68a-0000-4000-8000-000000000001",
		DocumentType:         "birth_certificate",
		IssuingSpaceID:       "4f5ec68a-0000-4000-8000-000000000002",
		IssuingSpaceName:     "Nigeria",
		IssuingSpaceCode:     "NG",
		DestinationSpaceID:   "4f5ec68a-0000-4000-8000-000000000003",
		DestinationSpaceName: "United Kingdom",
		DestinationSpaceCode: "GB",
		ApostilleRequired:    true,
		PathwaySteps:         steps,
		Status:               "published",
	}, map[string]any{
		"pathway_steps": []any{map[string]any{"step": "Community step", "turnaround_days": float64(1)}},
	})

	if item.Type != "attestation_guide" {
		t.Fatalf("type = %q", item.Type)
	}
	if item.Metadata["geo_space_id"] != "4f5ec68a-0000-4000-8000-000000000003" {
		t.Fatalf("geo_space_id = %#v", item.Metadata["geo_space_id"])
	}
	if item.Metadata["document_type"] != "birth_certificate" {
		t.Fatalf("document_type = %#v", item.Metadata["document_type"])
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
