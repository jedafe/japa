package migrate

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestListMigrationFilesSkipsDownMigrations is the AUDIT-BE-003 regression
// anchor: the runner once globbed every .sql file and applied .down.sql
// rollbacks forward (they sort before .up.sql), dropping data. Forward runs
// must include .up.sql and legacy plain .sql files only.
func TestListMigrationFilesSkipsDownMigrations(t *testing.T) {
	dir := t.TempDir()

	for _, name := range []string{
		"000001_first.up.sql",
		"000001_first.down.sql",
		"000002_legacy_plain.sql",
		"000003_second.up.sql",
		"000003_second.down.sql",
		"README.md",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("SELECT 1;"), 0o600); err != nil {
			t.Fatalf("writing fixture %s: %v", name, err)
		}
	}

	if err := os.Mkdir(filepath.Join(dir, "archive"), 0o750); err != nil {
		t.Fatalf("creating fixture subdirectory: %v", err)
	}

	files, err := ListMigrationFiles(dir)
	if err != nil {
		t.Fatalf("ListMigrationFiles: %v", err)
	}

	want := []string{
		filepath.Join(dir, "000001_first.up.sql"),
		filepath.Join(dir, "000002_legacy_plain.sql"),
		filepath.Join(dir, "000003_second.up.sql"),
	}

	if len(files) != len(want) {
		t.Fatalf("got %d files %v, want %d %v", len(files), files, len(want), want)
	}

	for i, f := range files {
		if f != want[i] {
			t.Errorf("files[%d] = %q, want %q (order must be sorted, .down.sql excluded)", i, f, want[i])
		}
	}
}

func TestStripTransactionControlStatements(t *testing.T) {
	input := `-- legacy psql wrapper
BEGIN;
CREATE TABLE example (id int);
INSERT INTO example VALUES (1);
COMMIT;
`

	got := stripTransactionControlStatements(input)
	if strings.Contains(strings.ToUpper(got), "BEGIN;") || strings.Contains(strings.ToUpper(got), "COMMIT;") {
		t.Fatalf("transaction control statements were not stripped: %q", got)
	}
	if !strings.Contains(got, "CREATE TABLE example") || !strings.Contains(got, "INSERT INTO example") {
		t.Fatalf("migration body was not preserved: %q", got)
	}
}

func TestStripTransactionControlStatementsPreservesFunctionBodies(t *testing.T) {
	input := `BEGIN;
CREATE FUNCTION example_trigger() RETURNS trigger AS $$
BEGIN
	RAISE NOTICE 'commit; inside a string;';
	RETURN NEW;
END;
$$ LANGUAGE plpgsql;
COMMIT WORK;
`

	got := stripTransactionControlStatements(input)
	if !strings.Contains(got, "BEGIN\n\tRAISE NOTICE 'commit; inside a string;';") {
		t.Fatalf("plpgsql body was altered: %q", got)
	}
	if !strings.Contains(got, "$$ LANGUAGE plpgsql;") {
		t.Fatalf("function terminator was not preserved: %q", got)
	}
	if strings.HasPrefix(strings.TrimSpace(got), "BEGIN;") {
		t.Fatalf("outer transaction BEGIN was preserved: %q", got)
	}
	if strings.Contains(strings.ToUpper(got), "COMMIT WORK;") {
		t.Fatalf("outer transaction COMMIT was preserved: %q", got)
	}
}

func TestStripTransactionControlStatementsLeavesRollback(t *testing.T) {
	input := "BEGIN;\nROLLBACK;\nCOMMIT;\n"
	got := stripTransactionControlStatements(input)
	if !strings.Contains(got, "ROLLBACK;") {
		t.Fatalf("rollback should remain visible rather than being hidden: %q", got)
	}
}

func TestStripTransactionControlStatementsHandlesCommentsAndStartTransaction(t *testing.T) {
	input := `/* leading comment with BEGIN; text */
START TRANSACTION;
SELECT ';';
-- trailing comment with COMMIT; text
END TRANSACTION;
`

	got := stripTransactionControlStatements(input)
	if !strings.Contains(got, "SELECT ';';") {
		t.Fatalf("body statement missing: %q", got)
	}
	upper := strings.ToUpper(got)
	if strings.Contains(upper, "START TRANSACTION;") || strings.Contains(upper, "END TRANSACTION;") {
		t.Fatalf("transaction control statements were not stripped: %q", got)
	}
}

func TestApplyMigrationEmbeddedCommitIsAtomic(t *testing.T) {
	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping DB integration test")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("test database unreachable: %v", err)
	}
	defer pool.Close()

	if err := EnsureMigrationsTable(ctx, pool); err != nil {
		t.Fatalf("EnsureMigrationsTable: %v", err)
	}

	suffix := time.Now().UnixNano()
	tableName := fmt.Sprintf("migrate_atomic_test_%d", suffix)
	filename := fmt.Sprintf("999999_atomic_test_%d.up.sql", suffix)
	migrationSQL := fmt.Sprintf(`BEGIN;
CREATE TABLE %s (id int);
COMMIT;
SELECT * FROM definitely_missing_migration_table;
`, tableName)

	defer func() {
		_, _ = pool.Exec(context.Background(), fmt.Sprintf("DROP TABLE IF EXISTS %s", tableName))
		_, _ = pool.Exec(context.Background(), "DELETE FROM schema_migrations WHERE filename = $1", filename)
	}()

	if err := ApplyMigration(ctx, pool, filename, migrationSQL); err == nil {
		t.Fatal("ApplyMigration unexpectedly succeeded for a migration with a failing final statement")
	}

	var tableRegclass *string
	if err := pool.QueryRow(ctx, "SELECT to_regclass($1)::text", tableName).Scan(&tableRegclass); err != nil {
		t.Fatalf("checking test table existence: %v", err)
	}
	if tableRegclass != nil {
		t.Fatalf("table %s survived a failed migration; embedded COMMIT split the transaction", tableName)
	}

	var recorded bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE filename = $1)", filename).Scan(&recorded); err != nil {
		t.Fatalf("checking migration record: %v", err)
	}
	if recorded {
		t.Fatalf("failed migration %s was recorded as applied", filename)
	}
}

func TestStripTransactionControlStatementsHandlesEscapeStrings(t *testing.T) {
	input := "BEGIN;\nSELECT E'escaped \\' ; still string';\nCOMMIT;\nSELECT 'ordinary \\' quote end ;';\n"
	got := stripTransactionControlStatements(input)
	if !strings.Contains(got, "SELECT E'escaped \\' ; still string';") {
		t.Fatalf("escape string body was altered: %q", got)
	}
	if !strings.Contains(got, "SELECT 'ordinary \\' quote end ;';") {
		t.Fatalf("ordinary string body was altered: %q", got)
	}
	if strings.Contains(strings.ToUpper(got), "BEGIN;") || strings.Contains(strings.ToUpper(got), "COMMIT;") {
		t.Fatalf("transaction controls remained: %q", got)
	}
}

func TestApplyMigrationNoTransactionConcurrentIndex(t *testing.T) {
	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping DB integration test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Skipf("test database unreachable: %v", err)
	}
	defer pool.Close()
	if err := EnsureMigrationsTable(ctx, pool); err != nil {
		t.Fatalf("EnsureMigrationsTable: %v", err)
	}
	suffix := time.Now().UnixNano()
	tableName := fmt.Sprintf("migrate_nt_test_%d", suffix)
	filename := fmt.Sprintf("999998_nt_test_%d.up.sql", suffix)
	migrationSQL := fmt.Sprintf(`-- +migrate NoTransaction
CREATE TABLE %s (id int);
CREATE INDEX CONCURRENTLY %s_id_idx ON %s (id);
DO $$
BEGIN
    IF false THEN
        RAISE EXCEPTION 'unreachable; semicolon inside body';
    END IF;
END $$;
`, tableName, tableName, tableName)
	defer func() {
		_, _ = pool.Exec(context.Background(), fmt.Sprintf("DROP TABLE IF EXISTS %s", tableName))
		_, _ = pool.Exec(context.Background(), "DELETE FROM schema_migrations WHERE filename = $1", filename)
	}()
	if err := ApplyMigration(ctx, pool, filename, migrationSQL); err != nil {
		t.Fatalf("ApplyMigration no-transaction concurrent index: %v", err)
	}
	var recorded bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE filename = $1)", filename).Scan(&recorded); err != nil {
		t.Fatalf("checking migration record: %v", err)
	}
	if !recorded {
		t.Fatal("successful no-transaction migration was not recorded")
	}
}
