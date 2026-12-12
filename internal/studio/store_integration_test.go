package studio

// store_integration_test.go — DB-backed verification of transactional batch
// creation (§104 Concurrency amendment, 2026-12-12): a batch whose job set
// contains one invalid job must commit nothing — no batch row, no job rows —
// so the campaign layer's revert-to-planned never re-exposes a duplicate or
// partial dispatch. Requires JC_TEST_DATABASE_URL; skipped otherwise.

import (
	"context"
	"errors"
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

// TestListJobsFilters verifies the narg-guarded optional-filter conversion:
// each nil filter must disable its predicate, and non-nil filters must
// combine conjunctively — the pre-sqlc dynamic query semantics.
func TestListJobsFilters(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	userID := integrationUser(t, ctx, pool)
	personaID := integrationPersona(t, ctx, pool)
	store := NewStore(&db.DB{Writer: pool, Reader: pool})

	batch, jobs, err := store.CreateBatchWithJobs(ctx, userID, "filter-"+time.Now().Format("150405.000000"), nil, []CreateJobInput{
		{PersonaID: personaID, ContentType: "discussion", TopicPrompt: "filter-a"},
		{PersonaID: personaID, ContentType: "page", TopicPrompt: "filter-b"},
	})
	if err != nil {
		t.Fatalf("seed batch: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM studio_jobs WHERE batch_id = $1`, batch.ID)
		_, _ = pool.Exec(ctx, `DELETE FROM studio_batches WHERE id = $1`, batch.ID)
	})

	ct := "discussion"
	batchID := batch.ID
	limit := int32(1)

	cases := []struct {
		name      string
		filter    JobListFilter
		wantCount int // jobs expected from THIS batch in the result set
	}{
		{"no filters returns at least the seeded jobs", JobListFilter{}, 2},
		{"content_type match", JobListFilter{ContentType: &ct, BatchID: &batchID}, 1},
		{"batch filter", JobListFilter{BatchID: &batchID}, 2},
		{"impossible combination", JobListFilter{ContentType: strPtr("blog_post"), BatchID: &batchID}, 0},
		{"limit caps results", JobListFilter{BatchID: &batchID, Limit: limit}, 1},
	}

	for _, tc := range cases {
		got, _, err := store.ListJobs(ctx, tc.filter)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}

		fromBatch := 0
		for _, j := range got {
			if j.BatchID == batch.ID {
				fromBatch++
			}
		}
		// batch-scoped cases must match exactly; the unscoped case must
		// include the seeded jobs but other rows may exist in the database.
		if tc.filter.BatchID != nil {
			if len(got) != tc.wantCount {
				t.Fatalf("%s: expected %d rows, got %d", tc.name, tc.wantCount, len(got))
			}
		} else if fromBatch < tc.wantCount {
			t.Fatalf("%s: expected at least %d seeded rows, got %d", tc.name, tc.wantCount, fromBatch)
		}
	}

	// Count must agree with the row listing for a batch-scoped filter.
	got, total, err := store.ListJobs(ctx, JobListFilter{BatchID: &batchID})
	if err != nil {
		t.Fatalf("count path: %v", err)
	}
	if total != int64(len(got)) || total != 2 {
		t.Fatalf("count/list mismatch: total %d vs %d rows", total, len(got))
	}

	_ = jobs
}

// recordingEnqueuer captures enqueued tasks for assertion.
type recordingEnqueuer struct {
	types []string
}

func (r *recordingEnqueuer) Enqueue(taskType string, _ []byte, _ ...interface{}) error {
	r.types = append(r.types, taskType)
	return nil
}

// TestRetryBatchFailedRoutesThroughRunBatch pins the ADR-076 refill-amendment
// retry semantics: batch retry must reset failed jobs to 'queued' and trigger
// exactly one studio:run_batch — the windowed fan-out — instead of directly
// enqueueing generation per job, which bypassed studio.max_concurrent_jobs
// entirely.
func TestRetryBatchFailedRoutesThroughRunBatch(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	userID := integrationUser(t, ctx, pool)
	store := NewStore(&db.DB{Writer: pool, Reader: pool})

	personaID := integrationPersona(t, ctx, pool)
	jobsIn := []CreateJobInput{
		{PersonaID: personaID, ContentType: "discussion", TopicPrompt: "retry-route one"},
		{PersonaID: personaID, ContentType: "discussion", TopicPrompt: "retry-route two"},
	}

	batchName := "retry-route-test-" + time.Now().Format("150405.000000")
	batch, jobs, err := store.CreateBatchWithJobs(ctx, userID, batchName, nil, jobsIn)
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM studio_jobs WHERE batch_id = $1`, batch.ID)
		_, _ = pool.Exec(ctx, `DELETE FROM studio_batches WHERE id = $1`, batch.ID)
	}()

	// Move both jobs to 'failed' — the only retryable state.
	for _, j := range jobs {
		if err := store.UpdateJobStatus(ctx, j.ID, "failed", nil); err != nil {
			t.Fatalf("fail job: %v", err)
		}
	}

	rec := &recordingEnqueuer{}
	svc := NewService(store, nil)
	svc.SetEnqueuer(rec)

	count, err := svc.RetryBatchFailed(ctx, batch.ID)
	if err != nil {
		t.Fatalf("retry batch: %v", err)
	}
	if count != 2 {
		t.Fatalf("re-queued count = %d, want 2", count)
	}

	// Both jobs must be queued again.
	var queued int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM studio_jobs WHERE batch_id = $1 AND status = 'queued'`, batch.ID).Scan(&queued); err != nil {
		t.Fatalf("count queued: %v", err)
	}
	if queued != 2 {
		t.Fatalf("queued jobs = %d, want 2", queued)
	}

	// Exactly one run_batch trigger, and crucially NO direct generation
	// enqueue — the windowed fan-out owns dispatch now.
	var runBatch, generate int
	for _, typ := range rec.types {
		switch typ {
		case "studio:run_batch":
			runBatch++
		case "content:generate_draft":
			generate++
		}
	}
	if generate != 0 {
		t.Fatalf("direct generation enqueues = %d, want 0 — window bypass regression", generate)
	}
	if runBatch != 1 {
		t.Fatalf("run_batch enqueues = %d, want exactly 1", runBatch)
	}
}

// TestOwnershipClaimCAS pins the ADR-076 ownership-claim semantics against
// real PostgreSQL — the fix for generation retries never being able to
// re-claim: the claim stamps the executing task's ID, and only the owning
// chain may re-claim a 'generating' job.
func TestOwnershipClaimCAS(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	userID := integrationUser(t, ctx, pool)
	store := NewStore(&db.DB{Writer: pool, Reader: pool})

	personaID := integrationPersona(t, ctx, pool)
	batch, jobs, err := store.CreateBatchWithJobs(ctx, userID,
		"claim-test-"+time.Now().Format("150405.000000"), nil,
		[]CreateJobInput{{PersonaID: personaID, ContentType: "discussion", TopicPrompt: "claim test"}})
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM studio_jobs WHERE batch_id = $1`, batch.ID)
		_, _ = pool.Exec(ctx, `DELETE FROM studio_batches WHERE id = $1`, batch.ID)
	}()
	jobID := jobs[0].ID

	attemptA := pgtype.UUID{Bytes: [16]byte{9}, Valid: true}
	attemptB := pgtype.UUID{Bytes: [16]byte{8}, Valid: true}

	// 1. First claim from 'queued' with task A succeeds.
	if err := store.MarkJobGeneratingCAS(ctx, jobID, "task-a", attemptA); err != nil {
		t.Fatalf("first claim must succeed: %v", err)
	}

	// 2. The owning chain (task A) re-claims — the error-retry /
	// crash-redelivery path. Must succeed: this is the regression pin for
	// generation retries never working.
	if err := store.MarkJobGeneratingCAS(ctx, jobID, "task-a", attemptA); err != nil {
		t.Fatalf("owning chain re-claim must succeed: %v", err)
	}

	// 3. A foreign chain (task B) must lose — duplicate protection intact.
	err = store.MarkJobGeneratingCAS(ctx, jobID, "task-b", attemptB)
	if err == nil {
		t.Fatal("foreign chain re-claim must fail")
	}

	// 4. The row must carry the original owner's stamp — the failed foreign
	// attempt must not have overwritten it.
	var stamped string
	if qerr := pool.QueryRow(ctx, `SELECT generation_task_id FROM studio_jobs WHERE id = $1`, jobID).Scan(&stamped); qerr != nil {
		t.Fatalf("read stamp: %v", qerr)
	}
	if stamped != "task-a" {
		t.Fatalf("generation_task_id = %q, want task-a — foreign claim overwrote ownership", stamped)
	}

	// 5. Terminal states reject every claim, owner included.
	if err := store.UpdateJobStatus(ctx, jobID, "failed", nil); err != nil {
		t.Fatalf("fail job: %v", err)
	}
	if err := store.MarkJobGeneratingCAS(ctx, jobID, "task-a", attemptA); err == nil {
		t.Fatal("claim on a terminal job must fail")
	}
}

// TestCancelJobIsTransitionNotDelete pins the ADR-076 cancellation
// amendment: cancellation moves the job to 'failed' with the row intact —
// never deletes it — and the generation ownership CAS can never claim a
// cancelled job.
func TestCancelJobIsTransitionNotDelete(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	userID := integrationUser(t, ctx, pool)
	store := NewStore(&db.DB{Writer: pool, Reader: pool})

	personaID := integrationPersona(t, ctx, pool)
	batch, jobs, err := store.CreateBatchWithJobs(ctx, userID,
		"cancel-test-"+time.Now().Format("150405.000000"), nil,
		[]CreateJobInput{{PersonaID: personaID, ContentType: "discussion", TopicPrompt: "cancel test"}})
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM studio_jobs WHERE batch_id = $1`, batch.ID)
		_, _ = pool.Exec(ctx, `DELETE FROM studio_batches WHERE id = $1`, batch.ID)
	}()
	jobID := jobs[0].ID

	if err := store.CancelJobIfCancellable(ctx, jobID); err != nil {
		t.Fatalf("cancel queued job must succeed: %v", err)
	}

	// The row must SURVIVE as failed/cancelled — deletion was the FK-breaking
	// behavior the amendment replaced.
	var status, msg string
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*), max(status), max(error_message) FROM studio_jobs WHERE id = $1`, jobID).Scan(&count, &status, &msg); err != nil {
		t.Fatalf("read job: %v", err)
	}
	if count != 1 {
		t.Fatal("cancelled job row was deleted — amendment regression")
	}
	if status != "failed" || msg != "cancelled" {
		t.Fatalf("cancelled job = %q/%q, want failed/cancelled", status, msg)
	}

	// The generation CAS must never claim it — this is what actually stops
	// generation of cancelled work.
	if err := store.MarkJobGeneratingCAS(ctx, jobID, "any-task", pgtype.UUID{Bytes: [16]byte{7}, Valid: true}); err == nil {
		t.Fatal("generation CAS claimed a cancelled job")
	}

	// A generating job is not cancellable.
	if err := store.UpdateJobStatus(ctx, jobID, "queued", nil); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if err := store.MarkJobGeneratingCAS(ctx, jobID, "owner", pgtype.UUID{Bytes: [16]byte{6}, Valid: true}); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := store.CancelJobIfCancellable(ctx, jobID); err == nil {
		t.Fatal("cancel of a generating job must fail")
	}
}

// TestDispatchOrderIsFIFO pins the ADR-076 FIFO amendment: dispatch must
// drain queued jobs oldest-first, not in the admin list's display order.
func TestDispatchOrderIsFIFO(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	userID := integrationUser(t, ctx, pool)
	store := NewStore(&db.DB{Writer: pool, Reader: pool})

	personaID := integrationPersona(t, ctx, pool)
	jobsIn := []CreateJobInput{
		{PersonaID: personaID, ContentType: "discussion", TopicPrompt: "fifo-first"},
		{PersonaID: personaID, ContentType: "discussion", TopicPrompt: "fifo-second"},
		{PersonaID: personaID, ContentType: "discussion", TopicPrompt: "fifo-third"},
	}
	batch, _, err := store.CreateBatchWithJobs(ctx, userID,
		"fifo-test-"+time.Now().Format("150405.000000"), nil, jobsIn)
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM studio_jobs WHERE batch_id = $1`, batch.ID)
		_, _ = pool.Exec(ctx, `DELETE FROM studio_batches WHERE id = $1`, batch.ID)
	}()

	// Jobs inserted in one batch share the transaction timestamp, so pin
	// distinct created_at values to make the ordering assertion deterministic
	// — ties within a single batch are truly simultaneous work either way.
	if _, err := pool.Exec(ctx, `
		UPDATE studio_jobs SET created_at = now() - make_interval(mins => CASE topic_prompt
			WHEN 'fifo-first' THEN 30 WHEN 'fifo-second' THEN 20 ELSE 10 END)
		WHERE batch_id = $1`, batch.ID); err != nil {
		t.Fatalf("pin ts: %v", err)
	}

	dispatch, err := store.ListQueuedJobsForDispatch(ctx, batch.ID, 100)
	if err != nil {
		t.Fatalf("list dispatch: %v", err)
	}
	if len(dispatch) != 3 {
		t.Fatalf("dispatch count = %d, want 3", len(dispatch))
	}
	for i, want := range []string{"fifo-first", "fifo-second", "fifo-third"} {
		if dispatch[i].TopicPrompt != want {
			t.Fatalf("dispatch position %d = %q, want %q — drain order is not FIFO", i, dispatch[i].TopicPrompt, want)
		}
	}
}

// TestReclaimStaleGenerations pins the ADR-076 final-hardening sweep: a job
// whose claim is older than the threshold resets to queued with ownership
// stamps cleared, and the fan-out is re-triggered for its batch — while a
// fresh claim stays untouched.
func TestReclaimStaleGenerations(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	userID := integrationUser(t, ctx, pool)
	store := NewStore(&db.DB{Writer: pool, Reader: pool})

	personaID := integrationPersona(t, ctx, pool)
	batch, jobs, err := store.CreateBatchWithJobs(ctx, userID,
		"reclaim-test-"+time.Now().Format("150405.000000"), nil,
		[]CreateJobInput{
			{PersonaID: personaID, ContentType: "discussion", TopicPrompt: "reclaim-stale"},
			{PersonaID: personaID, ContentType: "discussion", TopicPrompt: "reclaim-fresh"},
		})
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM studio_jobs WHERE batch_id = $1`, batch.ID)
		_, _ = pool.Exec(ctx, `DELETE FROM studio_batches WHERE id = $1`, batch.ID)
	}()

	attempt := pgtype.UUID{Bytes: [16]byte{5}, Valid: true}
	for _, j := range jobs {
		if err := store.MarkJobGeneratingCAS(ctx, j.ID, "owner", attempt); err != nil {
			t.Fatalf("claim: %v", err)
		}
	}

	// Backdate only the first job's claim beyond the threshold.
	if _, err := pool.Exec(ctx,
		`UPDATE studio_jobs SET generation_started_at = now() - make_interval(mins => 45) WHERE id = $1`,
		jobs[0].ID); err != nil {
		t.Fatalf("backdate: %v", err)
	}

	rec := &recordingEnqueuer{}
	svc := NewService(store, nil)
	svc.SetEnqueuer(rec)

	reclaimed, err := svc.ReclaimStaleGenerations(ctx)
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if reclaimed != 1 {
		t.Fatalf("reclaimed = %d, want exactly 1 (the stale job only)", reclaimed)
	}

	// The stale job is queued again with ownership stamps cleared.
	var status, taskID, startedAt interface{}
	var attemptID interface{}
	if err := pool.QueryRow(ctx,
		`SELECT status, generation_task_id, generation_attempt_id, generation_started_at FROM studio_jobs WHERE id = $1`,
		jobs[0].ID).Scan(&status, &taskID, &attemptID, &startedAt); err != nil {
		t.Fatalf("read job: %v", err)
	}
	if status != "queued" || taskID != nil || attemptID != nil || startedAt != nil {
		t.Fatalf("stale job not cleanly reset: status=%v task=%v attempt=%v started=%v", status, taskID, attemptID, startedAt)
	}

	// The fresh job is untouched.
	var freshStatus string
	if err := pool.QueryRow(ctx, `SELECT status FROM studio_jobs WHERE id = $1`, jobs[1].ID).Scan(&freshStatus); err != nil {
		t.Fatalf("read fresh: %v", err)
	}
	if freshStatus != "generating" {
		t.Fatalf("fresh job disturbed: %q", freshStatus)
	}

	// The fan-out was re-triggered for the batch — this is what makes the
	// fully-idle system self-healing.
	var runBatch int
	for _, typ := range rec.types {
		if typ == "studio:run_batch" {
			runBatch++
		}
	}
	if runBatch != 1 {
		t.Fatalf("run_batch triggers = %d, want exactly 1", runBatch)
	}
}

// TestTerminalWritesAreFenced pins the ADR-076 final-hardening fence matrix:
// every terminal write lands for the owning execution's attempt and bounces
// with ErrJobFenceBounced for any other — including a zombie whose job was
// reclaimed and re-claimed. This is what makes reclamation safe: a merely
// slow execution can never corrupt a job another execution now owns.
func TestTerminalWritesAreFenced(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	userID := integrationUser(t, ctx, pool)
	store := NewStore(&db.DB{Writer: pool, Reader: pool})

	personaID := integrationPersona(t, ctx, pool)
	mkJob := func(topic string) (batchID, jobID pgtype.UUID) {
		t.Helper()
		batch, jobs, err := store.CreateBatchWithJobs(ctx, userID,
			"fence-test-"+topic+time.Now().Format("150405.000000"), nil,
			[]CreateJobInput{{PersonaID: personaID, ContentType: "discussion", TopicPrompt: topic}})
		if err != nil {
			t.Fatalf("create batch: %v", err)
		}
		return batch.ID, jobs[0].ID
	}

	cleanup := func(batchID pgtype.UUID) {
		_, _ = pool.Exec(ctx, `DELETE FROM studio_jobs WHERE batch_id = $1`, batchID)
		_, _ = pool.Exec(ctx, `DELETE FROM studio_batches WHERE id = $1`, batchID)
	}

	attemptA := pgtype.UUID{Bytes: [16]byte{10}, Valid: true}
	attemptB := pgtype.UUID{Bytes: [16]byte{11}, Valid: true}
	draft := pgtype.UUID{Bytes: [16]byte{12}, Valid: true}
	review := pgtype.UUID{Bytes: [16]byte{13}, Valid: true}

	// 1. generated: correct fence lands, wrong fence bounces.
	batchID, jobID := mkJob("fence-gen")
	if err := store.MarkJobGeneratingCAS(ctx, jobID, "owner", attemptA); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := store.UpdateJobGenerated(ctx, jobID, draft, "m", attemptB); !errors.Is(err, ErrJobFenceBounced) {
		t.Fatalf("generated with wrong fence: err=%v, want ErrJobFenceBounced", err)
	}
	if err := store.UpdateJobGenerated(ctx, jobID, draft, "m", attemptA); err != nil {
		t.Fatalf("generated with correct fence: %v", err)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM studio_jobs WHERE id = $1`, jobID).Scan(&status); err != nil {
		t.Fatalf("read: %v", err)
	}
	if status != "draft_ready" {
		t.Fatalf("status = %q, want draft_ready", status)
	}

	// 2. routed-to-review: same matrix from the draft_ready predecessor.
	if err := store.UpdateJobRoutedToReview(ctx, jobID, review, attemptB); !errors.Is(err, ErrJobFenceBounced) {
		t.Fatalf("routed with wrong fence: err=%v, want ErrJobFenceBounced", err)
	}
	if err := store.UpdateJobRoutedToReview(ctx, jobID, review, attemptA); err != nil {
		t.Fatalf("routed with correct fence: %v", err)
	}
	cleanup(batchID)

	// 3. published: correct fence lands from 'generating' (auto-publish path).
	batchID, jobID = mkJob("fence-pub")
	if err := store.MarkJobGeneratingCAS(ctx, jobID, "owner", attemptA); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := store.UpdateJobPublished(ctx, jobID, draft, "m", attemptB); !errors.Is(err, ErrJobFenceBounced) {
		t.Fatalf("published with wrong fence: err=%v, want ErrJobFenceBounced", err)
	}
	if err := store.UpdateJobPublished(ctx, jobID, draft, "m", attemptA); err != nil {
		t.Fatalf("published with correct fence: %v", err)
	}
	cleanup(batchID)

	// 4. failed-if-active: wrong fence must not even fail the job.
	batchID, jobID = mkJob("fence-fail")
	if err := store.MarkJobGeneratingCAS(ctx, jobID, "owner", attemptA); err != nil {
		t.Fatalf("claim: %v", err)
	}
	marked, err := store.MarkJobFailedIfActive(ctx, jobID, "zombie failure", attemptB)
	if err != nil {
		t.Fatalf("failed wrong fence err: %v", err)
	}
	if marked {
		t.Fatal("zombie failure write must not land")
	}
	if err := pool.QueryRow(ctx, `SELECT status FROM studio_jobs WHERE id = $1`, jobID).Scan(&status); err != nil {
		t.Fatalf("read: %v", err)
	}
	if status != "generating" {
		t.Fatalf("zombie failure regressed the job: status = %q", status)
	}

	// 5. The zombie-after-reclaim chain end to end: claim with fence A,
	// reclaim (backdated staleness), zombie writes bounce, a fresh chain
	// re-claims cleanly and drives the job to completion.
	if _, err := pool.Exec(ctx,
		`UPDATE studio_jobs SET generation_started_at = now() - make_interval(mins => 45) WHERE id = $1`,
		jobID); err != nil {
		t.Fatalf("backdate: %v", err)
	}
	if _, err := store.ReclaimStaleGeneratingJobs(ctx, 30); err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if err := store.UpdateJobGenerated(ctx, jobID, draft, "m", attemptA); !errors.Is(err, ErrJobFenceBounced) {
		t.Fatalf("zombie write after reclaim: err=%v, want ErrJobFenceBounced", err)
	}
	if err := store.MarkJobGeneratingCAS(ctx, jobID, "new-owner", attemptB); err != nil {
		t.Fatalf("re-claim after reclaim: %v", err)
	}
	if err := store.UpdateJobGenerated(ctx, jobID, draft, "m", attemptB); err != nil {
		t.Fatalf("new owner write lands: %v", err)
	}
	cleanup(batchID)
}
