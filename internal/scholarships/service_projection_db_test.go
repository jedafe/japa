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

// Regression coverage for pre-migration guide-only tracker rows: they have no
// scholarships projection target, but their application_deadline custom field
// must still feed the reminder/admin-deadline pipeline until the guide sync
// creates a canonical projection.
func TestGuideOnlySavedScholarshipRetainsDeadlineReminders(t *testing.T) {
	d := projectionTestDB(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())

	var userID, guideID, groupID, fieldID, savedID pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO users (username, email) VALUES ($1, $2) RETURNING id`,
		"schlegacy_"+suffix, "schlegacy_"+suffix+"@test.dev").Scan(&userID); err != nil {
		t.Fatalf("inserting user: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO contents (author_id, content_type, guide_category, title, slug, status, visibility)
		 VALUES ($1, 'guide', 'scholarship', $2, $3, 'published', 'public') RETURNING id`,
		userID, "Legacy scholarship "+suffix, "legacy-scholarship-"+suffix).Scan(&guideID); err != nil {
		t.Fatalf("inserting legacy guide: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO custom_field_groups (name, slug) VALUES ($1, $1) RETURNING id`,
		"schlegacy-"+suffix).Scan(&groupID); err != nil {
		t.Fatalf("inserting custom field group: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO custom_fields (group_id, label, key, field_type) VALUES ($1, 'Application deadline', 'application_deadline', 'date') RETURNING id`,
		groupID).Scan(&fieldID); err != nil {
		t.Fatalf("inserting custom field: %v", err)
	}
	if _, err := d.Writer.Exec(ctx,
		`INSERT INTO custom_field_values (field_id, entity_type, entity_id, value_date)
		 VALUES ($1, 'content', $2, (CURRENT_DATE + 7)::timestamptz)`,
		fieldID, guideID); err != nil {
		t.Fatalf("inserting deadline field value: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO saved_scholarships (user_id, guide_id, status, remind_before_days)
		 VALUES ($1, $2, 'saved', 14) RETURNING id`,
		userID, guideID).Scan(&savedID); err != nil {
		t.Fatalf("inserting legacy saved scholarship: %v", err)
	}

	t.Cleanup(func() {
		_, _ = d.Writer.Exec(ctx, `DELETE FROM saved_scholarships WHERE id = $1`, savedID)
		_, _ = d.Writer.Exec(ctx, `DELETE FROM custom_field_values WHERE entity_id = $1 AND entity_type = 'content'`, guideID)
		_, _ = d.Writer.Exec(ctx, `DELETE FROM custom_fields WHERE id = $1`, fieldID)
		_, _ = d.Writer.Exec(ctx, `DELETE FROM custom_field_groups WHERE id = $1`, groupID)
		_, _ = d.Writer.Exec(ctx, `DELETE FROM contents WHERE id = $1`, guideID)
		_, _ = d.Writer.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	svc := NewService(NewStore(d), nil)
	rows, err := svc.FindNeedingReminders(ctx, 100)
	if err != nil {
		t.Fatalf("FindNeedingReminders: %v", err)
	}

	found := false
	for _, row := range rows {
		if row.ID.Bytes == savedID.Bytes {
			found = true
			if row.ScholarshipID.Valid {
				t.Fatalf("legacy row unexpectedly gained scholarship_id %v", row.ScholarshipID)
			}
			if row.GuideID.Bytes != guideID.Bytes {
				t.Fatalf("guide_id = %v, want %v", row.GuideID, guideID)
			}
			if row.DeadlineValue == "" {
				t.Fatal("legacy custom-field deadline was not projected into reminder row")
			}
		}
	}
	if !found {
		t.Fatalf("legacy guide-only saved scholarship %v missing from reminder candidates", savedID)
	}

	adminRows, err := svc.AdminDeadlines(ctx, 1, 100)
	if err != nil {
		t.Fatalf("AdminDeadlines: %v", err)
	}
	adminFound := false
	for _, row := range adminRows {
		if row.ID == savedID.String() {
			adminFound = true
			if row.Deadline == "" || row.GuideID != guideID.String() {
				t.Fatalf("unexpected admin deadline row: %#v", row)
			}
		}
	}
	if !adminFound {
		t.Fatalf("legacy guide-only saved scholarship %v missing from admin deadlines", savedID)
	}

	if _, err := svc.AdminStats(ctx); err != nil {
		t.Fatalf("AdminStats with legacy custom-field deadline fallback: %v", err)
	}
}

// Regression coverage for the legacy guide-keyed client contract: a published
// scholarship guide id still saves successfully, but the row is written with
// the canonical projection id. Saving the same opportunity through either id
// must converge on one tracker row.
func TestGuideKeyedSaveConvergesOnProjectionRow(t *testing.T) {
	d := projectionTestDB(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())

	var userID, guideID, scholarshipID pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO users (username, email) VALUES ($1, $2) RETURNING id`,
		"schguide_"+suffix, "schguide_"+suffix+"@test.dev").Scan(&userID); err != nil {
		t.Fatalf("inserting user: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO contents (author_id, content_type, guide_category, title, slug, status, visibility)
		 VALUES ($1, 'guide', 'scholarship', $2, $3, 'published', 'public') RETURNING id`,
		userID, "Guide-backed scholarship "+suffix, "guide-backed-scholarship-"+suffix).Scan(&guideID); err != nil {
		t.Fatalf("inserting guide: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO scholarships (guide_id, source_url, source_type, trust_level, title, country, confidence_overall, slug)
		 VALUES ($1, $2, 'api', 0, $3, 'Testland', 80, $4) RETURNING id`,
		guideID,
		"https://example.test/guide-scholarship-"+suffix,
		"Guide-backed scholarship "+suffix,
		"guide-backed-"+suffix).Scan(&scholarshipID); err != nil {
		t.Fatalf("inserting linked projection: %v", err)
	}

	t.Cleanup(func() {
		_, _ = d.Writer.Exec(ctx, `DELETE FROM saved_scholarships WHERE user_id = $1`, userID)
		_, _ = d.Writer.Exec(ctx, `DELETE FROM scholarships WHERE id = $1`, scholarshipID)
		_, _ = d.Writer.Exec(ctx, `DELETE FROM contents WHERE id = $1`, guideID)
		_, _ = d.Writer.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	svc := NewService(NewStore(d), nil)
	saved, err := svc.SaveScholarship(ctx, userID, guideID)
	if err != nil {
		t.Fatalf("SaveScholarship guide target: %v", err)
	}
	if !saved.ScholarshipID.Valid || saved.ScholarshipID.Bytes != scholarshipID.Bytes {
		t.Fatalf("guide save did not write canonical scholarship_id: %#v", saved)
	}
	if !saved.GuideID.Valid || saved.GuideID.Bytes != guideID.Bytes {
		t.Fatalf("guide save did not retain compatibility guide_id: %#v", saved)
	}

	again, err := svc.SaveScholarship(ctx, userID, scholarshipID)
	if err != nil {
		t.Fatalf("SaveScholarship projection target after guide save: %v", err)
	}
	if again.ID.Bytes != saved.ID.Bytes {
		t.Fatalf("guide/projection saves diverged: first=%v second=%v", saved.ID, again.ID)
	}

	isSaved, err := svc.IsSavedScholarship(ctx, userID, guideID)
	if err != nil || !isSaved {
		t.Fatalf("IsSavedScholarship guide target = %v, %v; want true, nil", isSaved, err)
	}
	if err := svc.DeleteSavedScholarship(ctx, userID, guideID); err != nil {
		t.Fatalf("DeleteSavedScholarship guide target: %v", err)
	}
}

// Regression coverage for editorial privacy: a draft contents row may already
// be linked to a public projection, but tracker responses must not expose its
// editorial slug/metadata/field values or route users to an inaccessible
// guide. The projection remains visible through Radar until the guide is
// published. The projection slug itself is NOT editorial data: since the
// canonical /scholarship/[slug] pages (73a3ef46e) it is the public routing
// key present on every projection row, and the detail endpoint serves
// projection data with editorial fields guarded either way — suppressing it
// here would not unpublish anything and would break canonical tracker links.
func TestDraftGuideDoesNotLeakThroughSavedProjection(t *testing.T) {
	d := projectionTestDB(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())

	var userID, guideID, scholarshipID pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO users (username, email) VALUES ($1, $2) RETURNING id`,
		"schdraft_"+suffix, "schdraft_"+suffix+"@test.dev").Scan(&userID); err != nil {
		t.Fatalf("inserting user: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO contents (author_id, content_type, guide_category, title, slug, status, visibility, meta_description, field_values)
		 VALUES ($1, 'guide', 'scholarship', $2, $3, 'draft', 'public', 'draft editorial summary', '{"editorial_secret":"draft-only"}'::jsonb) RETURNING id`,
		userID, "Draft editorial scholarship "+suffix, "draft-editorial-"+suffix).Scan(&guideID); err != nil {
		t.Fatalf("inserting draft guide: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO scholarships (guide_id, source_url, source_type, trust_level, title, country, confidence_overall, slug, description)
		 VALUES ($1, $2, 'api', 0, $3, 'Testland', 80, $4, 'public projection summary') RETURNING id`,
		guideID,
		"https://example.test/draft-linked-scholarship-"+suffix,
		"Public projection scholarship "+suffix,
		"draft-linked-"+suffix).Scan(&scholarshipID); err != nil {
		t.Fatalf("inserting draft-linked projection: %v", err)
	}

	t.Cleanup(func() {
		_, _ = d.Writer.Exec(ctx, `DELETE FROM saved_scholarships WHERE user_id = $1`, userID)
		_, _ = d.Writer.Exec(ctx, `DELETE FROM scholarships WHERE id = $1`, scholarshipID)
		_, _ = d.Writer.Exec(ctx, `DELETE FROM contents WHERE id = $1`, guideID)
		_, _ = d.Writer.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	svc := NewService(NewStore(d), nil)
	if _, err := svc.SaveScholarship(ctx, userID, scholarshipID); err != nil {
		t.Fatalf("SaveScholarship draft-linked projection: %v", err)
	}

	rows, total, err := svc.ListSavedScholarships(ctx, userID, "", scholarshipID.String(), 1, 10)
	if err != nil {
		t.Fatalf("ListSavedScholarships draft-linked projection: %v", err)
	}
	if total != 1 || len(rows) != 1 {
		t.Fatalf("expected one saved row, total=%d len=%d", total, len(rows))
	}
	sch := rows[0].Scholarship
	if sch.GuideID != "" || sch.GuideSlug != "" {
		t.Fatalf("draft guide linkage leaked through tracker: %#v", sch)
	}
	if sch.ID != scholarshipID.String() || sch.Title != "Public projection scholarship "+suffix {
		t.Fatalf("projection identity/title incorrect: %#v", sch)
	}

	if sch.Slug != "draft-linked-"+suffix {
		t.Fatalf("canonical projection slug missing from tracker row: %#v", sch)
	}
	if sch.Summary == "draft editorial summary" {
		t.Fatalf("draft editorial metadata leaked through tracker: %#v", sch)
	}

	if _, leaked := sch.FieldValues["editorial_secret"]; leaked {
		t.Fatalf("draft editorial field values leaked through tracker: %#v", sch)
	}
}
