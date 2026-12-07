package server

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/db/gen"
)

type fakePersonaFormStore struct {
	validateCalled bool
	actor          pgtype.UUID
	storedValues   map[string]any
}

func (f *fakePersonaFormStore) GetForm(context.Context, pgtype.UUID) (gen.GetFormByIDRow, error) {
	return gen.GetFormByIDRow{}, nil
}

func (f *fakePersonaFormStore) ValidateFormSubmission(ctx context.Context, _ gen.GetFormByIDRow, values map[string]any) (string, bool, error) {
	f.validateCalled = true
	if user := auth.FromContext(ctx); user != nil {
		f.actor = user.UserID
	}
	// Emulate the canonical pipeline mutating choice values to their stored form.
	values["category"] = "general"
	return "", true, nil
}

func (f *fakePersonaFormStore) CreateFormSubmission(_ context.Context, params gen.CreateFormSubmissionParams) (gen.CreateFormSubmissionRow, error) {
	_ = json.Unmarshal(params.FieldValues, &f.storedValues)
	var id pgtype.UUID
	_ = id.Scan("00000000-0000-0000-0000-000000000099")
	return gen.CreateFormSubmissionRow{ID: id}, nil
}

func TestPersonaSubmitFormUsesSharedValidationBeforePersistence(t *testing.T) {
	t.Parallel()

	store := &fakePersonaFormStore{}
	d := &personaActionDispatcher{cf: store}
	var personaID pgtype.UUID
	if err := personaID.Scan("00000000-0000-0000-0000-000000000042"); err != nil {
		t.Fatal(err)
	}
	var formID pgtype.UUID
	if err := formID.Scan("00000000-0000-0000-0000-000000000043"); err != nil {
		t.Fatal(err)
	}
	values := map[string]any{"category": "General"}

	id, err := d.SubmitForm(context.Background(), personaID, formID, values)
	if err != nil {
		t.Fatalf("SubmitForm: %v", err)
	}
	if !id.Valid {
		t.Fatal("SubmitForm returned invalid submission id")
	}
	if !store.validateCalled {
		t.Fatal("shared form validation was not invoked")
	}
	if store.actor != personaID {
		t.Fatalf("validation actor = %v, want persona backing user %v", store.actor, personaID)
	}
	if store.storedValues["category"] != "general" {
		t.Fatalf("canonical validated values were not persisted: %#v", store.storedValues)
	}
}
