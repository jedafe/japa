package ecaguide

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
)

func ecaTestDB(t *testing.T) *db.DB {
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

// Verifies the §109 CFV contract against real PostgreSQL: creation seeds CFV,
// an approved community update patches effective CFV and the typed projection
// in one transaction, and public reads let a later CFV value win.
func TestGuideStepsCFVContract(t *testing.T) {
	d := ecaTestDB(t)
	ctx := context.Background()

	var fieldID pgtype.UUID
	if err := d.Writer.QueryRow(ctx, `
SELECT f.id
FROM custom_fields f
JOIN custom_field_groups g ON g.id = f.group_id
WHERE g.slug = 'guide_eca_fields' AND f.key = 'pathway_steps'
LIMIT 1`).Scan(&fieldID); err != nil || !fieldID.Valid {
		t.Skip("guide_eca_fields.pathway_steps schema not installed")
	}

	var destID, providerID pgtype.UUID
	if err := d.Writer.QueryRow(ctx, `
SELECT s.id, p.id
FROM spaces s
CROSS JOIN eca_providers p
WHERE s.level = 'country' AND s.deleted_at IS NULL
  AND p.slug = 'wes'
  AND NOT EXISTS (
      SELECT 1 FROM eca_guides g
      WHERE g.destination_space_id = s.id
        AND g.provider_id = p.id
        AND g.purpose = 'immigration'
  )
LIMIT 1`).Scan(&destID, &providerID); err != nil {
		t.Skipf("no unused destination/provider pair available: %v", err)
	}

	store := NewStore(d)
	steps := []byte(`[{"step":"Base step","fee_estimate":"old","turnaround_days":20}]`)
	guideID, err := store.CreateGuide(ctx, GuideRow{
		DestinationSpaceID: destID,
		ProviderID:         providerID,
		Purpose:            "immigration",
		PathwaySteps:       steps,
		Status:             StatusPublished,
	})
	if err != nil {
		t.Fatalf("CreateGuide: %v", err)
	}
	t.Cleanup(func() {
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM custom_field_values WHERE field_id = $1 AND entity_type = 'eca_guide' AND entity_id = $2`, fieldID, guideID)
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM eca_guides WHERE id = $1`, guideID)
	})

	var seedCFV []byte
	if err := d.Writer.QueryRow(ctx, `
SELECT value_json FROM custom_field_values
WHERE field_id = $1 AND entity_type = 'eca_guide' AND entity_id = $2`, fieldID, guideID).Scan(&seedCFV); err != nil {
		t.Fatalf("create did not seed pathway_steps CFV: %v", err)
	}

	idx := pgtype.Int4{Int32: 0, Valid: true}
	fee := "community fee"
	turnaround := pgtype.Int4{Int32: 12, Valid: true}
	if err := store.ApplyApprovedUpdateToGuide(ctx, guideID, "", idx, &fee, turnaround); err != nil {
		t.Fatalf("ApplyApprovedUpdateToGuide: %v", err)
	}

	var cfvSteps []byte
	if err := d.Writer.QueryRow(ctx, `
SELECT value_json FROM custom_field_values
WHERE field_id = $1 AND entity_type = 'eca_guide' AND entity_id = $2`, fieldID, guideID).Scan(&cfvSteps); err != nil {
		t.Fatalf("loading cfv steps: %v", err)
	}
	var arr []map[string]any
	if err := json.Unmarshal(cfvSteps, &arr); err != nil || len(arr) != 1 {
		t.Fatalf("cfv steps malformed: %s (%v)", cfvSteps, err)
	}
	if arr[0]["fee_estimate"] != fee || arr[0]["turnaround_days"] != float64(12) {
		t.Fatalf("community patch missing from cfv: %#v", arr[0])
	}

	// A direct custom-field CFV write must win on the public tool read even
	// when the typed projection still carries the older base.
	override := []byte(`[{"step":"Community corrected step","fee_estimate":"cfv fee","turnaround_days":9}]`)
	if _, err := d.Writer.Exec(ctx, `
UPDATE custom_field_values SET value_json = $3, updated_at = now()
WHERE field_id = $1 AND entity_type = 'eca_guide' AND entity_id = $2`, fieldID, guideID, override); err != nil {
		t.Fatalf("overriding cfv: %v", err)
	}

	svc := NewService(store, nil)
	dto, err := svc.GetGuide(ctx, guideID)
	if err != nil {
		t.Fatalf("GetGuide: %v", err)
	}
	var publicSteps []map[string]any
	if err := json.Unmarshal(dto.Guide.PathwaySteps, &publicSteps); err != nil || len(publicSteps) != 1 {
		t.Fatalf("public steps malformed: %s (%v)", dto.Guide.PathwaySteps, err)
	}
	if publicSteps[0]["step"] != "Community corrected step" {
		t.Fatalf("public read did not overlay CFV: %#v", publicSteps[0])
	}
	if dto.Guide.FieldValues["pathway_steps"] == nil {
		t.Fatalf("schema-keyed field_values missing: %#v", dto.Guide.FieldValues)
	}
}
