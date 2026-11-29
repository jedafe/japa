package ecaguide

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestGuideToolLinks_ForeignCategoryReturnsNil(t *testing.T) {
	s := &Service{}
	links, err := s.GuideToolLinks(context.Background(), pgtype.UUID{}, "attestation", nil)
	if err != nil || links != nil {
		t.Fatalf("foreign category: links=%v err=%v", links, err)
	}
}

func TestEcaProjection(t *testing.T) {
	out := Projection(GuideDTO{
		PathwaySteps:     []byte(`[{"step":1}]`),
		FeeEstimate:      "200 CAD",
		TimelineEstimate: "8 weeks",
		FieldValues:      map[string]any{"documents_required": "transcript", "fee_estimate": "225 CAD"},
	})
	if out["fee_estimate"] != "225 CAD" {
		t.Fatalf("fee_estimate = %#v", out["fee_estimate"])
	}
	if out["timeline_estimate"] != "8 weeks" {
		t.Fatalf("timeline_estimate = %#v", out["timeline_estimate"])
	}
	if out["documents_required"] != "transcript" {
		t.Fatalf("cfv passthrough = %#v", out["documents_required"])
	}
	if _, ok := out["pathway_steps"]; !ok {
		t.Fatal("pathway_steps missing")
	}
}

func TestEcaProjection_EmptyScalarsOmitted(t *testing.T) {
	out := Projection(GuideDTO{})
	if _, present := out["fee_estimate"]; present {
		t.Fatal("empty fee_estimate must be omitted")
	}
	if _, present := out["pathway_steps"]; present {
		t.Fatal("empty pathway_steps must be omitted")
	}
}
