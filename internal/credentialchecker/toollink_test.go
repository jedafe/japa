package credentialchecker

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestGuideToolLinks_ForeignCategoryReturnsNil(t *testing.T) {
	s := &Service{}
	links, err := s.GuideToolLinks(context.Background(), pgtype.UUID{}, "eca", nil)
	if err != nil || links != nil {
		t.Fatalf("foreign category: links=%v err=%v", links, err)
	}
}

func TestCredentialProjection(t *testing.T) {
	out := Projection(PathwayDTO{
		PathwaySteps:     []byte(`[{"step":1}]`),
		TimelineEstimate: "12 months",
		CostEstimateUSD:  "450",
		FieldValues:      map[string]any{"regulatory_body": "NMC", "cost_estimate": "525"},
	})
	if out["timeline_estimate"] != "12 months" {
		t.Fatalf("timeline_estimate = %#v", out["timeline_estimate"])
	}
	if out["cost_estimate"] != "525" {
		t.Fatalf("cost_estimate = %#v", out["cost_estimate"])
	}
	if _, wrong := out["cost_estimate_usd"]; wrong {
		t.Fatal("typed storage key must not be projected")
	}
	if out["regulatory_body"] != "NMC" {
		t.Fatalf("cfv passthrough = %#v", out["regulatory_body"])
	}
}

func TestCredentialProjection_EmptyScalarsOmitted(t *testing.T) {
	out := Projection(PathwayDTO{})
	if _, present := out["cost_estimate"]; present {
		t.Fatal("empty cost_estimate must be omitted")
	}
	if _, present := out["timeline_estimate"]; present {
		t.Fatal("empty timeline_estimate must be omitted")
	}
}
