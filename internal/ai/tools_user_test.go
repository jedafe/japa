package ai

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
)

type stubUsersService struct {
	profile   *UserProfile
	profileID pgtype.UUID
	err       error
}

func (s *stubUsersService) GetProfile(context.Context, pgtype.UUID) (*UserProfile, error) {
	return s.profile, s.err
}

func (s *stubUsersService) GetProfileID(context.Context, pgtype.UUID) (pgtype.UUID, error) {
	return s.profileID, s.err
}

func (s *stubUsersService) UpdateProfile(context.Context, pgtype.UUID, *UserProfileUpdateRequest) error {
	return s.err
}

func TestUserReadOwnFieldsResolvesProfileAndFiltersExempt(t *testing.T) {
	t.Parallel()

	userID := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	profileID := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	visibleValue := "Canada"
	exemptValue := "secret"
	cfvs := &stubCustomFieldsService{cfvs: []gen.CustomFieldValue{
		{FieldID: pgtype.UUID{Bytes: [16]byte{3}, Valid: true}, EntityType: "user_profile", EntityID: profileID, ValueText: &visibleValue},
		{FieldID: pgtype.UUID{Bytes: [16]byte{4}, Valid: true}, EntityType: "user_profile", EntityID: profileID, ValueText: &exemptValue, AiExempt: true},
		{FieldID: pgtype.UUID{Bytes: [16]byte{5}, Valid: true}, EntityType: "user", EntityID: userID, ValueText: &visibleValue},
	}}
	deps := &ToolDeps{
		Users:        &stubUsersService{profileID: profileID},
		CustomFields: cfvs,
	}

	res, err := UserReadOwnFieldsHandler(deps)(t.Context(), json.RawMessage(`{"user_id":"`+userID.String()+`"}`), userID)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if res.Status != ToolCallStatusSuccess {
		t.Fatalf("status %s: %s", res.Status, res.Content)
	}

	var payload struct {
		Total       int `json:"total"`
		FieldValues []struct {
			EntityID  string  `json:"entity_id"`
			ValueText *string `json:"value_text"`
		} `json:"field_values"`
	}
	if err := json.Unmarshal([]byte(res.Content), &payload); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if payload.Total != 2 || len(payload.FieldValues) != 2 {
		t.Fatalf("unexpected visible field count: %+v", payload)
	}
	if payload.FieldValues[0].EntityID != profileID.String() {
		t.Errorf("entity_id = %q, want profile id %q", payload.FieldValues[0].EntityID, profileID.String())
	}
	if payload.FieldValues[0].ValueText == nil || *payload.FieldValues[0].ValueText != visibleValue {
		t.Errorf("visible value missing: %+v", payload.FieldValues[0])
	}
}

func TestUserReadOwnFieldsRequiresSelf(t *testing.T) {
	t.Parallel()

	callerID := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	otherID := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	deps := &ToolDeps{
		Users:        &stubUsersService{profileID: callerID},
		CustomFields: &stubCustomFieldsService{},
	}

	res, err := UserReadOwnFieldsHandler(deps)(t.Context(), json.RawMessage(`{"user_id":"`+otherID.String()+`"}`), callerID)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if res.Status != ToolCallStatusError || !json.Valid([]byte(res.Content)) {
		t.Fatalf("status %s content %s", res.Status, res.Content)
	}
	var payload map[string]string
	_ = json.Unmarshal([]byte(res.Content), &payload)
	if payload["code"] != "not_self" {
		t.Errorf("code = %q, want not_self", payload["code"])
	}
}

func TestUserReadOwnFieldsRegistersPrivacyTarget(t *testing.T) {
	t.Parallel()

	registry := NewToolHandlerRegistry()
	RegisterPhase9Tools(registry, &ToolDeps{})
	if registry.privacyTargetFor("user.read_own_fields") == nil {
		t.Fatal("user.read_own_fields must have an executor privacy target")
	}
}
