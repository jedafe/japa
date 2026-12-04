package attestationguide

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
)

func attestationTestDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping DB integration test")
	}
	d, err := db.New(context.Background(), dsn)
	if err != nil {
		t.Skipf("cannot connect to test DB: %v", err)
	}
	t.Cleanup(func() { d.Writer.Close(); d.Reader.Close() })
	return d
}

// Verifies the §97 CFV contract against real PostgreSQL: an approved
// community update patches effective CFV and the typed projection in one
// transaction, and public reads let a later CFV value win.
func TestPathwayStepsCFVContract(t *testing.T) {
	d := attestationTestDB(t)
	ctx := context.Background()

	var fieldID pgtype.UUID
	if err := d.Writer.QueryRow(ctx, `
SELECT f.id
FROM custom_fields f
JOIN custom_field_groups g ON g.id = f.group_id
WHERE g.slug = 'guide_attestation_fields' AND f.key = 'pathway_steps'
LIMIT 1`).Scan(&fieldID); err != nil || !fieldID.Valid {
		t.Skip("guide_attestation_fields.pathway_steps schema not installed")
	}

	var issuingID, destID pgtype.UUID
	if err := d.Writer.QueryRow(ctx, `
SELECT a.id, b.id
FROM spaces a
JOIN spaces b ON b.level = 'country' AND b.id <> a.id AND b.deleted_at IS NULL
WHERE a.level = 'country' AND a.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM attestation_pathways p
      WHERE p.document_type = 'other'
        AND p.issuing_space_id = a.id
        AND p.destination_space_id = b.id
  )
LIMIT 1`).Scan(&issuingID, &destID); err != nil {
		t.Skipf("no unused country pair available: %v", err)
	}

	store := NewStore(d)
	steps := []byte(`[{"step":"Base step","fee_estimate":"old","turnaround_days":10}]`)
	pathway, err := store.CreatePathway(ctx, Pathway{
		DocumentType:       "other",
		IssuingSpaceID:     issuingID,
		DestinationSpaceID: destID,
		ApostilleRequired:  false,
		PathwaySteps:       steps,
		Status:             PathwayStatusPublished,
		IsActive:           true,
	})
	if err != nil {
		t.Fatalf("CreatePathway: %v", err)
	}
	t.Cleanup(func() {
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM custom_field_values WHERE field_id = $1 AND entity_type = 'attestation_guide' AND entity_id = $2`, fieldID, pathway.ID)
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM attestation_pathways WHERE id = $1`, pathway.ID)
	})

	var seedCFV []byte
	if err := d.Writer.QueryRow(ctx, `
SELECT value_json FROM custom_field_values
WHERE field_id = $1 AND entity_type = 'attestation_guide' AND entity_id = $2`, fieldID, pathway.ID).Scan(&seedCFV); err != nil {
		t.Fatalf("create did not seed pathway_steps CFV: %v", err)
	}

	idx := int32(0)
	fee := "community fee"
	turnaround := int32(4)
	if err := store.ApplyApprovedUpdateToPathway(ctx, pathway.ID, "", &idx, &fee, &turnaround); err != nil {
		t.Fatalf("ApplyApprovedUpdateToPathway: %v", err)
	}

	var cfvSteps []byte
	if err := d.Writer.QueryRow(ctx, `
SELECT value_json FROM custom_field_values
WHERE field_id = $1 AND entity_type = 'attestation_guide' AND entity_id = $2`, fieldID, pathway.ID).Scan(&cfvSteps); err != nil {
		t.Fatalf("loading cfv steps: %v", err)
	}
	var arr []map[string]any
	if err := json.Unmarshal(cfvSteps, &arr); err != nil || len(arr) != 1 {
		t.Fatalf("cfv steps malformed: %s (%v)", cfvSteps, err)
	}
	if arr[0]["fee_estimate"] != fee || arr[0]["turnaround_days"] != float64(turnaround) {
		t.Fatalf("community patch missing from cfv: %#v", arr[0])
	}

	// A direct wiki/field-ops CFV write must win on the public tool read even
	// when the typed projection still carries the older base.
	override := []byte(`[{"step":"Wiki corrected step","fee_estimate":"wiki fee","turnaround_days":2}]`)
	if _, err := d.Writer.Exec(ctx, `
UPDATE custom_field_values SET value_json = $3, updated_at = now()
WHERE field_id = $1 AND entity_type = 'attestation_guide' AND entity_id = $2`, fieldID, pathway.ID, override); err != nil {
		t.Fatalf("overriding cfv: %v", err)
	}

	svc := NewService(store, nil)
	dto, err := svc.GetByID(ctx, pathway.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	var publicSteps []map[string]any
	if err := json.Unmarshal(dto.PathwaySteps, &publicSteps); err != nil || len(publicSteps) != 1 {
		t.Fatalf("public steps malformed: %s (%v)", dto.PathwaySteps, err)
	}
	if publicSteps[0]["step"] != "Wiki corrected step" {
		t.Fatalf("public read did not overlay CFV: %#v", publicSteps[0])
	}
	if dto.FieldValues["pathway_steps"] == nil {
		t.Fatalf("schema-keyed field_values missing: %#v", dto.FieldValues)
	}
}

// Regression coverage for the 001248-era locator mismatch: the typed
// compatibility column and the CFV copy carried different random step_ids for
// the same logical step, while the public page renders the CFV copy.
// Submission validation must accept the CFV locator the user actually saw
// (and must not resolve the shadowed typed-only locator). Simulates the
// pre-reconciliation state by diverging the typed column after creation.
func TestCommunityUpdateValidation_LegacyStepIDMismatch(t *testing.T) {
	d := attestationTestDB(t)
	ctx := context.Background()

	var issuingID, destID pgtype.UUID
	if err := d.Writer.QueryRow(ctx, `
SELECT a.id, b.id
FROM spaces a
JOIN spaces b ON b.level = 'country' AND b.id <> a.id AND b.deleted_at IS NULL
WHERE a.level = 'country' AND a.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM attestation_pathways p
      WHERE p.document_type = 'other'
        AND p.issuing_space_id = a.id
        AND p.destination_space_id = b.id
  )
LIMIT 1`).Scan(&issuingID, &destID); err != nil {
		t.Skipf("no unused country pair available: %v", err)
	}

	var userID pgtype.UUID
	if err := d.Writer.QueryRow(ctx, `SELECT id FROM users WHERE status != 'deleted' LIMIT 1`).Scan(&userID); err != nil {
		t.Skipf("no user row available: %v", err)
	}

	store := NewStore(d)
	pathway, err := store.CreatePathway(ctx, Pathway{
		DocumentType:       "other",
		IssuingSpaceID:     issuingID,
		DestinationSpaceID: destID,
		ApostilleRequired:  false,
		PathwaySteps:       []byte(`[{"step":"Base step","step_id":"cfv-visible-id"}]`),
		Status:             PathwayStatusPublished,
		IsActive:           true,
	})
	if err != nil {
		t.Fatalf("CreatePathway: %v", err)
	}
	t.Cleanup(func() {
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM attestation_community_updates WHERE pathway_id = $1`, pathway.ID)
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM custom_field_values WHERE entity_type = 'attestation_guide' AND entity_id = $1`, pathway.ID)
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM attestation_pathways WHERE id = $1`, pathway.ID)
	})

	// Diverge the typed column: the CFV copy keeps the converged id written at
	// creation while the typed projection now carries a different legacy id —
	// exactly the mismatch 001248 produced and 001254 reconciles.
	if _, err := d.Writer.Exec(ctx, `
UPDATE attestation_pathways SET pathway_steps = '[{"step":"Base step","step_id":"legacy-typed-id"}]'::jsonb
WHERE id = $1`, pathway.ID); err != nil {
		t.Fatalf("diverging typed steps: %v", err)
	}

	// The public read must show the CFV copy — the id the user will submit.
	svc := NewService(store, nil)
	dto, err := svc.GetByID(ctx, pathway.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	var publicSteps []map[string]any
	if err := json.Unmarshal(dto.PathwaySteps, &publicSteps); err != nil || len(publicSteps) != 1 {
		t.Fatalf("public steps malformed: %s (%v)", dto.PathwaySteps, err)
	}
	visibleID, _ := publicSteps[0]["step_id"].(string)
	if visibleID == "" || visibleID == "legacy-typed-id" {
		t.Fatalf("public read did not render the CFV copy: %#v", publicSteps[0])
	}

	// Submitting the user-visible CFV locator must pass validation.
	if _, err := svc.SubmitCommunityUpdate(ctx, pathway.ID, userID, CreateCommunityUpdateInput{
		StepID:      visibleID,
		FeeEstimate: "CAD 40",
	}); err != nil {
		t.Fatalf("CFV-visible step_id rejected: %v", err)
	}

	// The shadowed typed-only locator must NOT resolve — it is invisible to
	// users, so accepting it would mean validating against the raw column.
	if _, err := svc.SubmitCommunityUpdate(ctx, pathway.ID, userID, CreateCommunityUpdateInput{
		StepID:      "legacy-typed-id",
		FeeEstimate: "CAD 40",
	}); err == nil {
		t.Fatal("shadowed typed-only step_id must not validate")
	}
}
