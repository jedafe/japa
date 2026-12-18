package templates

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/email"
)

// DB integration coverage for the ADR-055 reset-semantics amendment: reset
// must restore the embedded stock subject/html/plain text for ANY seeded
// slug — not just the three with compiled fallbacks — while preserving the
// operator's is_active choice.
func testDB(t *testing.T) *db.DB {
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

type templateRowSnapshot struct {
	id       pgtype.UUID
	subject  string
	html     string
	plain    string
	isActive bool
}

func snapshotTemplate(t *testing.T, ctx context.Context, d *db.DB, slug string) templateRowSnapshot {
	t.Helper()
	var s templateRowSnapshot
	if err := d.Reader.QueryRow(ctx,
		`SELECT id, subject, html_body, plain_text_body, is_active FROM email_templates WHERE slug = $1`, slug).
		Scan(&s.id, &s.subject, &s.html, &s.plain, &s.isActive); err != nil {
		t.Fatalf("snapshotting %s: %v — is the database migrated?", slug, err)
	}
	return s
}

func restoreTemplate(t *testing.T, ctx context.Context, d *db.DB, s templateRowSnapshot) {
	t.Helper()
	if _, err := d.Writer.Exec(ctx,
		`UPDATE email_templates SET subject=$1, html_body=$2, plain_text_body=$3, is_active=$4 WHERE id=$5`,
		s.subject, s.html, s.plain, s.isActive, s.id); err != nil {
		t.Fatalf("restoring template row: %v", err)
	}
}

func TestResetTemplateRestoresStock(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	svc := NewService(d)

	for _, slug := range []string{"password_reset", "service_booking_new"} {
		original := snapshotTemplate(t, ctx, d, slug)
		t.Cleanup(func() { restoreTemplate(t, ctx, d, original) })

		// Simulate an admin customization: rewritten content + flipped
		// activation state.
		if _, err := d.Writer.Exec(ctx,
			`UPDATE email_templates SET subject='custom subject', html_body='<p>custom</p>', plain_text_body='custom', is_active = NOT is_active WHERE id=$1`,
			original.id); err != nil {
			t.Fatalf("customizing %s: %v", slug, err)
		}

		if err := svc.ResetTemplate(ctx, original.id); err != nil {
			t.Fatalf("%s: reset: %v", slug, err)
		}

		stock, ok := email.LookupStockTemplate(slug)
		if !ok {
			t.Fatalf("%s: no embedded stock — catalog drift", slug)
		}

		got := snapshotTemplate(t, ctx, d, slug)
		if got.subject != stock.Subject {
			t.Errorf("%s: subject not restored to stock", slug)
		}
		if got.html != stock.HTMLBody {
			t.Errorf("%s: html_body not restored to stock", slug)
		}
		if got.plain != stock.PlainTextBody {
			t.Errorf("%s: plain_text_body not restored to stock", slug)
		}
		// is_active is operator state, not content — the flipped value must
		// survive the reset untouched.
		if got.isActive != !original.isActive {
			t.Errorf("%s: is_active mutated by reset — got %v, want preserved %v", slug, got.isActive, !original.isActive)
		}
	}
}

func TestResetTemplateNonexistentRow(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	svc := NewService(d)

	var missing pgtype.UUID
	if err := missing.Scan("00000000-0000-0000-0000-0000000000ff"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResetTemplate(ctx, missing); err == nil {
		t.Fatal("resetting a nonexistent template must error")
	}
}
