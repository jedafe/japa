package resolver

import (
	"encoding/json"
	"testing"

	"github.com/jedafe/japa/internal/pofcalculator"
)

func TestPOFRequirementToResolvedItem(t *testing.T) {
	item := pofRequirementToResolvedItem(pofcalculator.RequirementDTO{
		ID:                   "4f5ec68a-0000-4000-8000-000000000001",
		DestinationSpaceID:   "4f5ec68a-0000-4000-8000-000000000003",
		DestinationSpaceName: "Canada",
		DestinationSpaceCode: "CA",
		VisaType:             "express_entry",
		ProgramLabel:         "Express Entry",
		Currency:             "CAD",
		AmountSchedule:       json.RawMessage(`[{"household":1,"amount":15285}]`),
		AcceptedProof:        json.RawMessage(`["bank_statement"]`),
		FundsMustBeLiquid:    true,
		EffectiveDate:        "2025-07-01",
		Status:               "published",
	})

	if item.Type != "pof_requirement" {
		t.Fatalf("type = %q", item.Type)
	}
	if item.Metadata["geo_space_id"] != "4f5ec68a-0000-4000-8000-000000000003" {
		t.Fatalf("geo_space_id = %#v", item.Metadata["geo_space_id"])
	}
	if item.Metadata["visa_type"] != "express_entry" {
		t.Fatalf("visa_type = %#v", item.Metadata["visa_type"])
	}
	if item.Metadata["country"] != "CA" {
		t.Fatalf("country = %#v", item.Metadata["country"])
	}
	if item.Title != "Express Entry — Canada" {
		t.Fatalf("title = %q", item.Title)
	}
	fields, ok := item.Metadata["field_values"].(map[string]any)
	if !ok || fields["amount_schedule"] == nil || fields["accepted_proof"] == nil {
		t.Fatalf("comparison field_values incomplete: %#v", item.Metadata["field_values"])
	}
}
