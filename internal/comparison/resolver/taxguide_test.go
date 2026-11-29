package resolver

import (
	"testing"

	"github.com/jedafe/japa/internal/taxcalculator"
)

func TestTaxGuideToResolvedItem(t *testing.T) {
	worldwide := true
	item := taxGuideToResolvedItem(taxcalculator.GuideDTO{
		ID:                   "4f5ec68a-0000-4000-8000-000000000001",
		OriginSpaceID:        "4f5ec68a-0000-4000-8000-000000000002",
		OriginSpaceName:      "Nigeria",
		DestinationSpaceID:   "4f5ec68a-0000-4000-8000-000000000003",
		DestinationSpaceName: "United Kingdom",
		EmploymentStatus:     "employed",
		ResidencyTrigger:     "183 days",
		WorldwideIncomeTaxed: &worldwide,
		Status:               "published",
	})

	if item.Type != "tax_guide" {
		t.Fatalf("type = %q", item.Type)
	}
	if item.Metadata["geo_space_id"] != "4f5ec68a-0000-4000-8000-000000000003" {
		t.Fatalf("geo_space_id = %#v", item.Metadata["geo_space_id"])
	}
	if item.Metadata["worldwide_income_taxed"] != true {
		t.Fatalf("worldwide_income_taxed = %#v", item.Metadata["worldwide_income_taxed"])
	}
	if item.Metadata["employment_status"] != "employed" {
		t.Fatalf("employment_status = %#v", item.Metadata["employment_status"])
	}
}
