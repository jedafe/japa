package guideprop

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
)

// DB-backed coverage for the mirror-heal path: when a key's typed value
// already agrees with the editorial value, propagation must still repair a
// missing or divergent provenance mirror — subject to the same protection
// as propagation itself. Skips without a test DSN, per repo convention.

func testDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("JC_DATABASE_URL")
	}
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

// seedHealfield inserts a throwaway group+field pair and returns the field id.
func seedHealField(t *testing.T, ctx context.Context, d *db.DB) pgtype.UUID {
	t.Helper()
	var groupID, fieldID pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO custom_field_groups (name, slug) VALUES ('healtest', 'healtest') RETURNING id`).Scan(&groupID); err != nil {
		t.Fatalf("insert group: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO custom_fields (group_id, label, key, field_type) VALUES ($1, 'heal', 'heal_key', 'text') RETURNING id`,
		groupID).Scan(&fieldID); err != nil {
		t.Fatalf("insert field: %v", err)
	}
	t.Cleanup(func() {
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM custom_field_values WHERE field_id = $1`, fieldID)
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM custom_fields WHERE id = $1`, fieldID)
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM custom_field_groups WHERE id = $1`, groupID)
	})
	return fieldID
}

func TestHealMirror_DB(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	fieldID := seedHealField(t, ctx, d)

	want := "healed"
	val := scalarValue{text: &want}
	entityID := pgtype.UUID{Bytes: [16]byte{1, 2, 3}, Valid: true}

	readRow := func() (text *string, source *string, updatedAt time.Time) {
		t.Helper()
		err := d.Reader.QueryRow(ctx,
			`SELECT value_text, source, updated_at FROM custom_field_values
             WHERE field_id = $1 AND entity_type = 'healtest_entity' AND entity_id = $2`,
			fieldID, entityID).Scan(&text, &source, &updatedAt)
		if err != nil {
			t.Fatalf("reading mirror row: %v", err)
		}
		return text, source, updatedAt
	}

	heal := func() error {
		tx, err := d.Writer.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if err := healMirror(ctx, tx, "healtest_entity", entityID, fieldID, val, "editorial"); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}

	insertRow := func(text, source string, stamp time.Time) {
		t.Helper()
		_, err := d.Writer.Exec(ctx,
			`INSERT INTO custom_field_values (field_id, entity_type, entity_id, value_text, source, created_at, updated_at)
             VALUES ($1, 'healtest_entity', $2, $3, NULLIF($4, ''), $5, $5)`,
			fieldID, entityID, text, source, stamp)
		if err != nil {
			t.Fatalf("inserting mirror fixture: %v", err)
		}
	}
	clearRows := func() {
		t.Helper()
		if _, err := d.Writer.Exec(ctx,
			`DELETE FROM custom_field_values WHERE field_id = $1 AND entity_type = 'healtest_entity'`, fieldID); err != nil {
			t.Fatalf("clearing rows: %v", err)
		}
	}

	// 1. Missing row → inserted with the value and editorial source.
	clearRows()
	if err := heal(); err != nil {
		t.Fatalf("heal missing: %v", err)
	}
	if text, source, _ := readRow(); text == nil || *text != want || source == nil || *source != "editorial" {
		t.Errorf("missing heal: text=%v source=%v, want %q/editorial", text, source, want)
	}

	// 2. Divergent value + overwritable source → healed to the agreed value.
	clearRows()
	insertRow("stale", "editorial", time.Now().Add(-time.Hour))
	if err := heal(); err != nil {
		t.Fatalf("heal divergent: %v", err)
	}
	if text, source, _ := readRow(); text == nil || *text != want || source == nil || *source != "editorial" {
		t.Errorf("divergent heal: text=%v source=%v, want %q/editorial", text, source, want)
	}

	// 3. Divergent value + protected source → untouched: the divergence is
	// intentional tool-side truth and the heal must respect protection
	// exactly as propagation does.
	clearRows()
	insertRow("admin-corrected", "admin", time.Now().Add(-time.Hour))
	if err := heal(); err != nil {
		t.Fatalf("heal protected: %v", err)
	}
	if text, source, _ := readRow(); text == nil || *text != "admin-corrected" || source == nil || *source != "admin" {
		t.Errorf("protected heal: text=%v source=%v, want admin-corrected/admin untouched", text, source)
	}

	// 4. Agreeing row → no write at all: updated_at must not move (echo
	// heals would churn row versions and steal freshness semantics).
	clearRows()
	stamp := time.Now().Add(-time.Hour).Truncate(time.Microsecond)
	insertRow(want, "editorial", stamp)
	if err := heal(); err != nil {
		t.Fatalf("heal agreeing: %v", err)
	}
	if _, _, updatedAt := readRow(); !updatedAt.Equal(stamp) {
		t.Errorf("agreeing heal rewrote the row: updated_at %v, want unchanged %v", updatedAt, stamp)
	}
}
