package scholarships

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
)

func projectionTestDB(t *testing.T) *db.DB {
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

// Regression coverage for ADR-076 Amendment 1: a scholarship projection can
// be public in Radar before Studio links an editorial contents row, and users
// must still be able to track it. The canonical save target is scholarships.id;
// guide_id remains only a compatibility/editorial link.
func TestProjectionOnlyScholarshipCanBeTracked(t *testing.T) {
	d := projectionTestDB(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())

	var userID, scholarshipID pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO users (username, email) VALUES ($1, $2) RETURNING id`,
		"schproj_"+suffix, "schproj_"+suffix+"@test.dev").Scan(&userID); err != nil {
		t.Fatalf("inserting user: %v", err)
	}

	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO scholarships (source_url, source_type, trust_level, title, country, confidence_overall, slug)
		 VALUES ($1, 'api', 0, $2, 'Testland', 80, $3) RETURNING id`,
		"https://example.test/scholarship-"+suffix,
		"Projection-only scholarship "+suffix,
		"projection-only-"+suffix).Scan(&scholarshipID); err != nil {
		t.Fatalf("inserting projection scholarship: %v", err)
	}

	t.Cleanup(func() {
		_, _ = d.Writer.Exec(ctx, `DELETE FROM saved_scholarships WHERE user_id = $1`, userID)
		_, _ = d.Writer.Exec(ctx, `DELETE FROM scholarships WHERE id = $1`, scholarshipID)
		_, _ = d.Writer.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	svc := NewService(NewStore(d), nil)

	saved, err := svc.SaveScholarship(ctx, userID, scholarshipID)
	if err != nil {
		t.Fatalf("SaveScholarship projection target: %v", err)
	}
	if !saved.ScholarshipID.Valid || saved.ScholarshipID.Bytes != scholarshipID.Bytes {
		t.Fatalf("expected canonical scholarship_id %v, got %#v", scholarshipID, saved.ScholarshipID)
	}
	if saved.GuideID.Valid {
		t.Fatalf("projection-only save unexpectedly gained guide_id %v", saved.GuideID)
	}

	// Repeated saves are idempotent and reuse the same tracker row.
	again, err := svc.SaveScholarship(ctx, userID, scholarshipID)
	if err != nil {
		t.Fatalf("repeat SaveScholarship: %v", err)
	}
	if again.ID.Bytes != saved.ID.Bytes {
		t.Fatalf("repeat save created a different tracker row: first=%v second=%v", saved.ID, again.ID)
	}

	notes := "integration regression"
	updated, err := svc.UpdateSavedScholarship(ctx, userID, scholarshipID, "researching", &notes, nil)
	if err != nil {
		t.Fatalf("UpdateSavedScholarship projection target: %v", err)
	}
	if updated.Status != "researching" || updated.Notes == nil || *updated.Notes != notes {
		t.Fatalf("unexpected updated row: %#v", updated)
	}

	isSaved, err := svc.IsSavedScholarship(ctx, userID, scholarshipID)
	if err != nil || !isSaved {
		t.Fatalf("IsSavedScholarship = %v, %v; want true, nil", isSaved, err)
	}

	rows, total, err := svc.ListSavedScholarships(ctx, userID, "", scholarshipID.String(), 1, 10)
	if err != nil {
		t.Fatalf("ListSavedScholarships projection filter: %v", err)
	}
	if total != 1 || len(rows) != 1 {
		t.Fatalf("expected one saved row, total=%d len=%d", total, len(rows))
	}
	if rows[0].Scholarship.ID != scholarshipID.String() || rows[0].Scholarship.GuideID != "" {
		t.Fatalf("unexpected nested scholarship: %#v", rows[0].Scholarship)
	}

	if err := svc.DeleteSavedScholarship(ctx, userID, scholarshipID); err != nil {
		t.Fatalf("DeleteSavedScholarship projection target: %v", err)
	}
	isSaved, err = svc.IsSavedScholarship(ctx, userID, scholarshipID)
	if err != nil || isSaved {
		t.Fatalf("after delete IsSavedScholarship = %v, %v; want false, nil", isSaved, err)
	}
}
