package content

// DB integration coverage for ADR-076 final hardening draft adoption:
// contents.studio_job_id threads through CreateContent and the adoption
// lookup finds the row — the mechanism a re-claiming generation execution
// relies on to adopt rather than regenerate. Same skip convention as
// store_comparison_db_test.go.

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestStudioJobProvenanceRoundTrip(t *testing.T) {
	d := cmpSeoTestDB(t)
	ctx := context.Background()
	author := cmpSeoTestUser(t, ctx, d)

	// A real studio_jobs row — the FK is real.
	var batchID, jobID pgtype.UUID
	uniq := fmt.Sprintf("adopt%d", time.Now().UnixNano())
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO studio_batches (name, created_by) VALUES ($1, $2) RETURNING id`,
		uniq, author).Scan(&batchID); err != nil {
		t.Fatalf("insert batch: %v", err)
	}
	var personaID pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO ai_personas (user_id, created_by) VALUES ($1, $2) RETURNING id`,
		author, author).Scan(&personaID); err != nil {
		t.Fatalf("insert persona: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO studio_jobs (batch_id, persona_id, content_type, topic_prompt, created_by)
		 VALUES ($1, $2, 'discussion', $3, $4) RETURNING id`,
		batchID, personaID, uniq, author).Scan(&jobID); err != nil {
		t.Fatalf("insert job: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		d.Writer.Exec(c, `DELETE FROM contents WHERE studio_job_id = $1`, jobID)
		d.Writer.Exec(c, `DELETE FROM studio_jobs WHERE id = $1`, jobID)
		d.Writer.Exec(c, `DELETE FROM studio_batches WHERE id = $1`, batchID)
		d.Writer.Exec(c, `DELETE FROM ai_personas WHERE id = $1`, personaID)
	})

	svc := NewService(d)

	// Create through the service with the provenance link — the path the
	// studio pipeline takes.
	row, err := svc.CreateContent(ctx, CreateContentInput{
		AuthorID:    author,
		ContentType: "discussion",
		Title:       "adoption round trip " + uniq,
		Body:        "adoption round trip body",
		Status:      "draft",
		StudioJobID: jobID,
	})
	if err != nil {
		t.Fatalf("CreateContent: %v", err)
	}

	// The adoption lookup finds exactly that row.
	adopted, err := svc.GetContentByStudioJob(ctx, jobID)
	if err != nil {
		t.Fatalf("GetContentByStudioJob: %v", err)
	}
	if adopted.ID != row.ID {
		t.Fatalf("adopted id = %v, want %v", adopted.ID, row.ID)
	}
	if adopted.Status != "draft" {
		t.Fatalf("adopted status = %q, want draft", adopted.Status)
	}

	// No linkage for an unrelated job id — pgx.ErrNoRows, the normal case.
	var zeroID pgtype.UUID
	_ = zeroID.Scan("00000000-0000-0000-0000-000000000000")
	if _, err := svc.GetContentByStudioJob(ctx, zeroID); err != pgx.ErrNoRows {
		t.Fatalf("unrelated lookup err = %v, want pgx.ErrNoRows", err)
	}

	// Soft-deleted rows are invisible to adoption — a deleted draft must
	// not block regeneration.
	if _, err := d.Writer.Exec(ctx, `UPDATE contents SET deleted_at = now() WHERE id = $1`, row.ID); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	if _, err := svc.GetContentByStudioJob(ctx, jobID); err != pgx.ErrNoRows {
		t.Fatalf("post-delete lookup err = %v, want pgx.ErrNoRows", err)
	}
}
