package studio

// store_integration_test.go — DB-backed verification of transactional batch
// creation (§104 Concurrency amendment, 2026-12-12): a batch whose job set
// contains one invalid job must commit nothing — no batch row, no job rows —
// so the campaign layer's revert-to-planned never re-exposes a duplicate or
// partial dispatch. Requires JC_TEST_DATABASE_URL; skipped otherwise.

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jedafe/japa/internal/db"
)

func integrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping DB integration test")
	}

	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Skipf("cannot connect to test DB: %v", err)
	}
	t.Cleanup(pool.Close)

	return pool
}

func integrationUser(t *testing.T, ctx context.Context, pool *pgxpool.Pool) pgtype.UUID {
	t.Helper()

	var userID pgtype.UUID
	suffix := time.Now().UnixNano()
	err := pool.QueryRow(ctx,
		`INSERT INTO users (username, email) VALUES ($1, $2) RETURNING id`,
		"studiotest_"+string(rune('a'+suffix%26)), "studio_"+string(rune('a'+suffix%26))+string(rune('0'+suffix%10))+"@test.dev").
		Scan(&userID)
	if err != nil {
		// fall back to any existing user — only a valid FK target is needed
		if err2 := pool.QueryRow(ctx, `SELECT id FROM users LIMIT 1`).Scan(&userID); err2 != nil {
			t.Skipf("no usable user fixture: %v / %v", err, err2)
		}
	}

	return userID
}

func integrationPersona(t *testing.T, ctx context.Context, pool *pgxpool.Pool) pgtype.UUID {
	t.Helper()

	var personaID pgtype.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM ai_personas LIMIT 1`).Scan(&personaID); err != nil {
		t.Skipf("no ai_personas fixture available: %v", err)
	}

	return personaID
}

func TestCreateBatchWithJobsAtomicity(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	userID := integrationUser(t, ctx, pool)
	store := NewStore(&db.DB{Writer: pool, Reader: pool})

	validPersona := integrationPersona(t, ctx, pool)

	// The persona_id column is NOT NULL; whether it carries an FK depends on
	// the schema. The invalid-job lever that works regardless is a malformed
	// content_type over the CHECK constraint only if one exists — safest is a
	// NULL-violating persona. persona_id is NOT NULL, and pgtype.UUID{} scans
	// as NULL — insertion must fail.
	good := CreateJobInput{
		PersonaID:   validPersona,
		ContentType: "discussion",
		TopicPrompt: "integration test job",
	}
	bad := CreateJobInput{
		PersonaID:   pgtype.UUID{}, // NULL into a NOT NULL column — must fail
		ContentType: "discussion",
		TopicPrompt: "integration test bad job",
	}

	batchName := "atomicity-test-" + time.Now().Format("150405.000000")
	_, _, err := store.CreateBatchWithJobs(ctx, userID, batchName, nil, []CreateJobInput{good, bad})
	if err == nil {
		t.Fatal("batch containing a NOT NULL-violating job must fail")
	}

	// Nothing may have committed: no batch row, no job rows.
	var batchCount, jobCount int
	if qerr := pool.QueryRow(ctx, `SELECT count(*) FROM studio_batches WHERE name = $1`, batchName).Scan(&batchCount); qerr != nil {
		t.Fatalf("count batches: %v", qerr)
	}
	if batchCount != 0 {
		t.Fatalf("transactional failure committed the batch row — rollback broken")
	}
	if qerr := pool.QueryRow(ctx, `SELECT count(*) FROM studio_jobs WHERE topic_prompt LIKE 'integration test%'`).Scan(&jobCount); qerr != nil {
		t.Fatalf("count jobs: %v", qerr)
	}
	if jobCount != 0 {
		t.Fatalf("transactional failure committed job rows — rollback broken")
	}
}

func TestCreateBatchWithJobsHappyPath(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	userID := integrationUser(t, ctx, pool)
	store := NewStore(&db.DB{Writer: pool, Reader: pool})

	personaID := integrationPersona(t, ctx, pool)
	jobsIn := []CreateJobInput{
		{PersonaID: personaID, ContentType: "discussion", TopicPrompt: "happy one"},
		{PersonaID: personaID, ContentType: "page", TopicPrompt: "happy two"},
	}

	batch, jobs, err := store.CreateBatchWithJobs(ctx, userID, "happy-"+time.Now().Format("150405.000000"), nil, jobsIn)
	if err != nil {
		t.Fatalf("valid batch must commit: %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("expected 2 jobs, got %d", len(jobs))
	}
	for i, j := range jobs {
		if j.BatchID != batch.ID {
			t.Fatalf("job %d not linked to batch", i)
		}
		if j.TopicPrompt != jobsIn[i].TopicPrompt {
			t.Fatalf("job %d order mismatch: %q vs %q — positional consumers depend on insertion order", i, j.TopicPrompt, jobsIn[i].TopicPrompt)
		}
		if j.Status != "queued" {
			t.Fatalf("job %d must start queued, got %s", i, j.Status)
		}
	}

	// Cleanup — the rows are fixtures in a scratch database.
	_, _ = pool.Exec(ctx, `DELETE FROM studio_jobs WHERE batch_id = $1`, batch.ID)
	_, _ = pool.Exec(ctx, `DELETE FROM studio_batches WHERE id = $1`, batch.ID)
}
