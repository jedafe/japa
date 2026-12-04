// Package migrate contains the shared forward-only database migration
// runner used by cmd/migrate (the production migrator) and internal/testdb
// (the integration-test harness).
//
// ADR-061 requires the integration-test harness to reuse the migrator's
// forward-only apply logic rather than reimplement it, so the two paths
// can never drift. Both callers go through ApplyPending (or the individual
// primitives it composes), which is the single source of truth for:
//
//   - the schema_migrations tracking table shape,
//   - the forward-only file selection rule (apply "NNNNNN_name.sql" and
//     "NNNNNN_name.up.sql"; skip "NNNNNN_name.down.sql" rollbacks —
//     AUDIT-BE-003), and
//   - the per-migration transactional apply + record sequence, except for
//     explicitly marked no-transaction migrations (for example,
//     CREATE INDEX CONCURRENTLY), which execute statements independently.
//
// All functions are safe to call more than once against the same database:
// already-applied filenames are skipped, so re-running is idempotent.
package migrate

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// EnsureMigrationsTable creates the schema_migrations tracking table if it
// does not already exist. The table records the filename of every applied
// migration so re-running the migrator is safe.
func EnsureMigrationsTable(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			filename     text PRIMARY KEY,
			applied_at   timestamptz NOT NULL DEFAULT now()
		)
	`)
	if err != nil {
		return fmt.Errorf("creating schema_migrations: %w", err)
	}

	return nil
}

// GetAppliedMigrations returns the set of filenames already recorded as
// applied in schema_migrations.
func GetAppliedMigrations(ctx context.Context, pool *pgxpool.Pool) (map[string]bool, error) {
	rows, err := pool.Query(ctx, "SELECT filename FROM schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("querying schema_migrations: %w", err)
	}
	defer rows.Close()

	applied := make(map[string]bool)

	for rows.Next() {
		var filename string
		if err := rows.Scan(&filename); err != nil {
			return nil, fmt.Errorf("scanning migration row: %w", err)
		}

		applied[filename] = true
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating migration rows: %w", err)
	}

	return applied, nil
}

type sqlStatementSpan struct {
	start int
	end   int
	text  string
}

// stripTransactionControlStatements removes top-level BEGIN/START
// TRANSACTION/COMMIT/END statements from migration SQL. The runner owns the
// transaction boundary; leaving these statements in place would let a legacy
// file commit early and split the migration body from its schema_migrations
// row. The splitter understands SQL strings, quoted identifiers, comments,
// and dollar-quoted function bodies, so a PL/pgSQL BEGIN inside a function is
// not mistaken for transaction control.
func stripTransactionControlStatements(sql string) string {
	statements := splitSQLStatements(sql)
	if len(statements) == 0 {
		return sql
	}

	var out strings.Builder
	last := 0
	changed := false

	for _, stmt := range statements {
		if !isTransactionControlStatement(stmt.text) {
			continue
		}
		out.WriteString(sql[last:stmt.start])
		last = stmt.end
		changed = true
	}

	if !changed {
		return sql
	}

	out.WriteString(sql[last:])
	return out.String()
}

// splitSQLStatements returns byte spans for semicolon-terminated SQL
// statements plus any trailing unterminated statement. It is a lexer, not a
// full parser; its purpose is only to avoid treating semicolons inside
// strings/comments/dollar-quoted bodies as statement boundaries.
func splitSQLStatements(sql string) []sqlStatementSpan {
	const (
		stateNormal = iota
		stateSingleQuote
		stateDoubleQuote
		stateLineComment
		stateBlockComment
		stateDollarQuote
	)

	var statements []sqlStatementSpan
	state := stateNormal
	blockDepth := 0
	dollarTag := ""
	escapeString := false
	stmtStart := 0

	for i := 0; i < len(sql); i++ {
		switch state {
		case stateNormal:
			switch {
			case sql[i] == '\'':
				state = stateSingleQuote
				escapeString = isEscapeStringStart(sql, i)
			case sql[i] == '"':
				state = stateDoubleQuote
			case sql[i] == '-' && i+1 < len(sql) && sql[i+1] == '-':
				state = stateLineComment
				i++
			case sql[i] == '/' && i+1 < len(sql) && sql[i+1] == '*':
				state = stateBlockComment
				blockDepth = 1
				i++
			case sql[i] == '$':
				if tag, ok := readDollarQuoteTag(sql, i); ok {
					state = stateDollarQuote
					dollarTag = tag
					i += len(tag) - 1
				}
			case sql[i] == ';':
				statements = append(statements, sqlStatementSpan{start: stmtStart, end: i + 1, text: sql[stmtStart : i+1]})
				stmtStart = i + 1
			}

		case stateSingleQuote:
			if escapeString && sql[i] == '\\' && i+1 < len(sql) {
				i++ // backslash escape inside PostgreSQL E'...' strings
			} else if sql[i] == '\'' {
				if i+1 < len(sql) && sql[i+1] == '\'' {
					i++ // escaped SQL string quote ('')
				} else {
					state = stateNormal
					escapeString = false
				}
			}

		case stateDoubleQuote:
			if sql[i] == '"' {
				if i+1 < len(sql) && sql[i+1] == '"' {
					i++ // escaped quoted-identifier quote ("")
				} else {
					state = stateNormal
				}
			}

		case stateLineComment:
			if sql[i] == '\n' {
				state = stateNormal
			}

		case stateBlockComment:
			if sql[i] == '/' && i+1 < len(sql) && sql[i+1] == '*' {
				blockDepth++
				i++
			} else if sql[i] == '*' && i+1 < len(sql) && sql[i+1] == '/' {
				blockDepth--
				i++
				if blockDepth == 0 {
					state = stateNormal
				}
			}

		case stateDollarQuote:
			if strings.HasPrefix(sql[i:], dollarTag) {
				i += len(dollarTag) - 1
				state = stateNormal
				dollarTag = ""
			}
		}
	}

	if stmtStart < len(sql) {
		statements = append(statements, sqlStatementSpan{start: stmtStart, end: len(sql), text: sql[stmtStart:]})
	}

	return statements
}

// isEscapeStringStart reports whether the quote at pos opens a PostgreSQL
// escape string literal (E'...'), where backslash escapes the following byte.
func isEscapeStringStart(sql string, pos int) bool {
	if pos == 0 || (sql[pos-1] != 'E' && sql[pos-1] != 'e') {
		return false
	}
	if pos == 1 {
		return true
	}
	c := sql[pos-2]
	return !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_')
}

// readDollarQuoteTag reads a PostgreSQL dollar-quote delimiter such as $$ or
// $function$ at pos. The second return value is false when the dollar sign is
// ordinary SQL text (for example a parameter placeholder).
func readDollarQuoteTag(sql string, pos int) (string, bool) {
	if pos >= len(sql) || sql[pos] != '$' {
		return "", false
	}

	end := pos + 1
	for end < len(sql) {
		c := sql[end]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			end++
			continue
		}
		break
	}

	if end < len(sql) && sql[end] == '$' {
		return sql[pos : end+1], true
	}

	return "", false
}

// isTransactionControlStatement reports whether a complete SQL statement is
// only BEGIN, START TRANSACTION, COMMIT, or END, with optional WORK /
// TRANSACTION noise words. Comments are masked before comparison. Strings and
// dollar-quoted content remain present, so statements containing them cannot
// match accidentally.
func isTransactionControlStatement(stmt string) bool {
	code := strings.TrimSpace(maskSQLComments(stmt))
	if !strings.HasSuffix(code, ";") {
		return false
	}

	code = strings.TrimSpace(strings.TrimSuffix(code, ";"))
	fields := strings.Fields(strings.ToUpper(code))
	if len(fields) == 0 {
		return false
	}

	switch fields[0] {
	case "BEGIN":
		return len(fields) == 1 || (len(fields) == 2 && (fields[1] == "WORK" || fields[1] == "TRANSACTION"))
	case "START":
		return len(fields) == 2 && fields[1] == "TRANSACTION"
	case "COMMIT", "END":
		return len(fields) == 1 || (len(fields) == 2 && (fields[1] == "WORK" || fields[1] == "TRANSACTION"))
	default:
		return false
	}
}

// maskSQLComments replaces SQL line/block comment characters with spaces
// while preserving newlines, strings, quoted identifiers, and dollar-quoted
// bodies. Keeping newlines makes diagnostics easier to map back to the
// original file.
func maskSQLComments(sql string) string {
	const (
		stateNormal = iota
		stateSingleQuote
		stateDoubleQuote
		stateLineComment
		stateBlockComment
		stateDollarQuote
	)

	var out strings.Builder
	out.Grow(len(sql))
	state := stateNormal
	blockDepth := 0
	dollarTag := ""
	escapeString := false

	for i := 0; i < len(sql); i++ {
		c := sql[i]

		switch state {
		case stateNormal:
			switch {
			case c == '\'':
				state = stateSingleQuote
				escapeString = isEscapeStringStart(sql, i)
				out.WriteByte(c)
			case c == '"':
				state = stateDoubleQuote
				out.WriteByte(c)
			case c == '-' && i+1 < len(sql) && sql[i+1] == '-':
				state = stateLineComment
				out.WriteByte(' ')
				out.WriteByte(' ')
				i++
			case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
				state = stateBlockComment
				blockDepth = 1
				out.WriteByte(' ')
				out.WriteByte(' ')
				i++
			case c == '$':
				if tag, ok := readDollarQuoteTag(sql, i); ok {
					state = stateDollarQuote
					dollarTag = tag
					out.WriteString(tag)
					i += len(tag) - 1
				} else {
					out.WriteByte(c)
				}
			default:
				out.WriteByte(c)
			}

		case stateSingleQuote:
			out.WriteByte(c)
			if escapeString && c == '\\' && i+1 < len(sql) {
				out.WriteByte(sql[i+1])
				i++
			} else if c == '\'' {
				if i+1 < len(sql) && sql[i+1] == '\'' {
					out.WriteByte(sql[i+1])
					i++
				} else {
					state = stateNormal
					escapeString = false
				}
			}

		case stateDoubleQuote:
			out.WriteByte(c)
			if c == '"' {
				if i+1 < len(sql) && sql[i+1] == '"' {
					out.WriteByte(sql[i+1])
					i++
				} else {
					state = stateNormal
				}
			}

		case stateLineComment:
			if c == '\n' {
				state = stateNormal
				out.WriteByte(c)
			} else {
				out.WriteByte(' ')
			}

		case stateBlockComment:
			if c == '/' && i+1 < len(sql) && sql[i+1] == '*' {
				blockDepth++
				out.WriteByte(' ')
				out.WriteByte(' ')
				i++
			} else if c == '*' && i+1 < len(sql) && sql[i+1] == '/' {
				blockDepth--
				out.WriteByte(' ')
				out.WriteByte(' ')
				i++
				if blockDepth == 0 {
					state = stateNormal
				}
			} else if c == '\n' {
				out.WriteByte(c)
			} else {
				out.WriteByte(' ')
			}

		case stateDollarQuote:
			if strings.HasPrefix(sql[i:], dollarTag) {
				out.WriteString(dollarTag)
				i += len(dollarTag) - 1
				state = stateNormal
				dollarTag = ""
			} else {
				out.WriteByte(c)
			}
		}
	}

	return out.String()
}

// migrationUsesNoTransaction marks migrations containing statements such as
// CREATE INDEX CONCURRENTLY that PostgreSQL forbids inside a transaction.
// The marker must appear before the first executable statement.
func migrationUsesNoTransaction(sql string) bool {
	for _, line := range strings.Split(sql, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.EqualFold(line, "-- +migrate NoTransaction") {
			return true
		}
		if strings.HasPrefix(line, "--") {
			continue
		}
		break
	}
	return false
}

// applyMigrationNoTransaction executes each statement independently for the
// rare migration that cannot run transactionally. Such migrations must be
// idempotent/repairable because SQL execution and schema_migrations recording
// cannot be atomic; the marker is never a general escape hatch.
func applyMigrationNoTransaction(ctx context.Context, pool *pgxpool.Pool, filename, sql string) error {
	var alreadyApplied bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE filename = $1)", filename).Scan(&alreadyApplied); err != nil {
		return fmt.Errorf("checking applied state: %w", err)
	}
	if alreadyApplied {
		return nil
	}
	for _, stmt := range splitSQLStatements(sql) {
		text := strings.TrimSpace(stmt.text)
		if text == "" {
			continue
		}
		if _, err := pool.Exec(ctx, text); err != nil {
			return fmt.Errorf("executing SQL: %w", err)
		}
	}
	if _, err := pool.Exec(ctx, "INSERT INTO schema_migrations (filename) VALUES ($1)", filename); err != nil {
		return fmt.Errorf("recording migration: %w", err)
	}
	return nil
}

// ApplyMigration executes a single migration's SQL in a transaction and
// records it as applied. If the SQL fails, the transaction rolls back and
// the filename is not recorded, so a retry will apply it again.
//
// The filename is re-checked inside the transaction before the body runs:
// ApplyPending snapshots the applied set once, so a filename registered
// mid-run (e.g. by 000000_register_renumbered_migrations.sql marking a
// renumbered file as applied) or by a concurrent migrator process must not
// execute its body again.
func ApplyMigration(ctx context.Context, pool *pgxpool.Pool, filename, sql string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	var alreadyApplied bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE filename = $1)", filename).Scan(&alreadyApplied); err != nil {
		return fmt.Errorf("checking applied state: %w", err)
	}

	if alreadyApplied {
		return nil
	}

	// Many legacy migration files wrap their bodies in BEGIN/COMMIT because
	// they were authored for psql. ApplyMigration already supplies the
	// transaction; if those control statements execute inside it, COMMIT
	// finalizes the migration body before schema_migrations is recorded.
	// Strip top-level transaction-control statements so the body and its
	// tracking row commit atomically. Function bodies and string literals are
	// preserved by the SQL-aware splitter.
	sql = stripTransactionControlStatements(sql)
	if migrationUsesNoTransaction(sql) {
		if err := tx.Rollback(ctx); err != nil {
			return fmt.Errorf("abandoning transaction before no-transaction migration: %w", err)
		}
		return applyMigrationNoTransaction(ctx, pool, filename, sql)
	}

	if _, err := tx.Exec(ctx, sql); err != nil {
		return fmt.Errorf("executing SQL: %w", err)
	}

	if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations (filename) VALUES ($1)", filename); err != nil {
		return fmt.Errorf("recording migration: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("committing transaction: %w", err)
	}

	return nil
}

// ListMigrationFiles returns the full paths of all forward migration files
// in dir, sorted so they apply in order. Both "NNNNNN_name.sql" and
// "NNNNNN_name.up.sql" are forward migrations; "NNNNNN_name.down.sql"
// files are rollbacks and are excluded (AUDIT-BE-003).
func ListMigrationFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading directory %s: %w", dir, err)
	}

	var files []string

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		if !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}

		// Never apply teardown migrations forward. Both ".up.sql" and plain
		// "NNNNNN_name.sql" files are forward migrations; ".down.sql" files
		// are rollbacks and must be excluded here. Previously every ".sql"
		// file was globbed and applied in alphabetical order, so ".down.sql"
		// (which sorts before ".up.sql") ran forward — dropping/deleting
		// data and polluting schema_migrations. See AUDIT-BE-003.
		if strings.HasSuffix(entry.Name(), ".down.sql") {
			continue
		}

		files = append(files, filepath.Join(dir, entry.Name()))
	}

	sort.Strings(files)

	return files, nil
}

// FindMigrationsDir locates the migrations directory relative to the
// current working directory, checking ./migrations, ../migrations, and
// ../../migrations so the runner resolves correctly whether the binary
// runs from the repo root, cmd/migrate, or internal/testdb.
func FindMigrationsDir() string {
	candidates := []string{"migrations", "../migrations", "../../migrations"}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && info.IsDir() {
			return c
		}
	}
	// Fall back to the default — the error will surface when we try to
	// read the directory.
	return "migrations"
}

// duplicatePrefixFiles returns a human-readable list of migration files that
// share the same numeric prefix (e.g. two files numbered 000958). The 000735
// baseline schema/seed pair is intentionally exempt — it is a designed pair,
// not an authoring collision.
func duplicatePrefixFiles(files []string) []string {
	seen := map[string]string{}

	var dups []string

	for _, f := range files {
		name := filepath.Base(f)
		prefix, _, ok := strings.Cut(name, "_")
		if !ok || prefix == "000735" {
			continue
		}

		if prev, dup := seen[prefix]; dup {
			dups = append(dups, fmt.Sprintf("%s (%s, %s)", prefix, prev, name))
			continue
		}

		seen[prefix] = name
	}

	return dups
}

// ApplyPending ensures the schema_migrations table exists, lists the
// forward migration files in dir, and applies every one not yet recorded,
// in alphabetical (i.e. numeric-prefix) order. It returns the filenames
// of the migrations it newly applied. Already-applied files are skipped,
// so this is safe to call more than once against the same database.
//
// This is the single forward-only apply path reused by cmd/migrate and
// the integration-test harness (ADR-061).
func ApplyPending(ctx context.Context, pool *pgxpool.Pool, dir string) ([]string, error) {
	// Serialize concurrent migrators: rolling deploys and multi-replica
	// boots can run ApplyPending simultaneously. The loser waits on the
	// lock instead of racing the winner's in-flight transaction.
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquiring migration lock connection: %w", err)
	}
	defer conn.Release()

	// The key folds in current_database(): pg advisory locks are
	// cluster-wide, and parallel test databases on one Postgres server
	// must not serialize against each other.
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock(hashtext(current_database() || ':japa:migrate'))"); err != nil {
		return nil, fmt.Errorf("acquiring migration lock: %w", err)
	}
	defer func() {
		if _, err := conn.Exec(context.Background(), "SELECT pg_advisory_unlock(hashtext(current_database() || ':japa:migrate'))"); err != nil {
			slog.Warn("releasing migration advisory lock failed", "error", err)
		}
	}()

	if err := EnsureMigrationsTable(ctx, pool); err != nil {
		return nil, fmt.Errorf("ensuring schema_migrations table: %w", err)
	}

	files, err := ListMigrationFiles(dir)
	if err != nil {
		return nil, fmt.Errorf("listing migration files: %w", err)
	}

	// Duplicate numeric prefixes are almost always an authoring accident:
	// apply order between same-numbered files falls back to lexical sort
	// rather than intent, and the filename-keyed tracker makes later renames
	// painful. Fail fast so the collision is caught at migrate time instead
	// of silently interleaving on fresh environments. The 000735 baseline
	// pair (schema + seed) is the one intentional exception.
	if dups := duplicatePrefixFiles(files); len(dups) > 0 {
		return nil, fmt.Errorf("duplicate migration number prefixes: %s", strings.Join(dups, ", "))
	}

	applied, err := GetAppliedMigrations(ctx, pool)
	if err != nil {
		return nil, fmt.Errorf("reading applied migrations: %w", err)
	}

	var newlyApplied []string

	for _, file := range files {
		name := filepath.Base(file)

		if applied[name] {
			continue
		}

		// #nosec G304 // migration files are loaded from a trusted, configured repo directory.
		content, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("reading migration %s: %w", name, err)
		}

		if err := ApplyMigration(ctx, pool, name, string(content)); err != nil {
			return nil, fmt.Errorf("applying migration %s: %w", name, err)
		}

		newlyApplied = append(newlyApplied, name)
	}

	return newlyApplied, nil
}
