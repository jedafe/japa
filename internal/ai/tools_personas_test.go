package ai

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

type stubPersonaProvisioner struct {
	defs []PersonaDefinition
}

func (s *stubPersonaProvisioner) ProvisionPersonas(ctx context.Context, adminUserID pgtype.UUID, defs []PersonaDefinition) ([]ProvisionedPersona, error) {
	s.defs = append([]PersonaDefinition(nil), defs...)
	out := make([]ProvisionedPersona, 0, len(defs))
	for _, d := range defs {
		out = append(out, ProvisionedPersona{ID: "11111111-1111-1111-1111-111111111111", Name: d.Name, Slug: d.Slug})
	}
	return out, nil
}

func TestPersonasCreateHandlerAcceptsSharedVoiceWithoutPrompt(t *testing.T) {
	t.Parallel()

	prov := &stubPersonaProvisioner{}
	deps := &ToolDeps{PersonaProvisioner: prov}
	args := json.RawMessage(`{"personas":[{"name":"Amina Balogun","slug":"amina-balogun","voice_id":"22222222-2222-2222-2222-222222222222","geo_space":"canada"}]}`)
	tr, err := PersonasCreateHandler(deps)(t.Context(), args, pgtype.UUID{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusSuccess {
		t.Fatalf("status = %q, result=%v", tr.Status, parseToolResult(t, tr))
	}
	if len(prov.defs) != 1 {
		t.Fatalf("defs len = %d, want 1", len(prov.defs))
	}
	if prov.defs[0].VoiceID == "" || prov.defs[0].GeoSpace != "canada" {
		t.Fatalf("voice/geo were not preserved: %#v", prov.defs[0])
	}
}

func TestPersonasCreateHandlerRejectsMissingVoiceInput(t *testing.T) {
	t.Parallel()

	prov := &stubPersonaProvisioner{}
	deps := &ToolDeps{PersonaProvisioner: prov}
	args := json.RawMessage(`{"personas":[{"name":"Amina Balogun","slug":"amina-balogun"}]}`)
	tr, err := PersonasCreateHandler(deps)(t.Context(), args, pgtype.UUID{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusError {
		t.Fatalf("status = %q, want error", tr.Status)
	}
	m := parseToolResult(t, tr)
	if m["code"] != "invalid_persona" {
		t.Fatalf("code = %v, want invalid_persona", m["code"])
	}
	if len(prov.defs) != 0 {
		t.Fatal("provisioner called despite missing voice input")
	}
}
