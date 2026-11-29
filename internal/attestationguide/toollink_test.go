package attestationguide

import (
	"context"
	"encoding/json"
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

func TestAttestationProjection(t *testing.T) {
	steps := json.RawMessage(`[{"step":1,"fee_estimate":"100"}]`)
	out := attestationProjection(PathwayDTO{
		PathwaySteps:          steps,
		ApostilleRequired:     true,
		CommunityLastVerified: "2025-09-01",
		FieldValues:           map[string]any{"turnaround_days": 14},
	})

	if out["apostille_required"] != true {
		t.Fatalf("apostille_required = %#v", out["apostille_required"])
	}
	if out["last_verified"] != "2025-09-01" {
		t.Fatalf("last_verified = %#v", out["last_verified"])
	}
	if out["turnaround_days"] != 14 {
		t.Fatalf("cfv passthrough = %#v", out["turnaround_days"])
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	arr, ok := decoded["pathway_steps"].([]any)
	if !ok || len(arr) != 1 {
		t.Fatalf("pathway_steps must encode as a JSON array, got %#v", decoded["pathway_steps"])
	}
}

func TestAttestationProjection_NoVerifiedOmitsKey(t *testing.T) {
	out := attestationProjection(PathwayDTO{})
	if _, present := out["last_verified"]; present {
		t.Fatal("last_verified must be omitted when unset")
	}
	if out["apostille_required"] != false {
		t.Fatalf("apostille_required zero value = %#v", out["apostille_required"])
	}
}
