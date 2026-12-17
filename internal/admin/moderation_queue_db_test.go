// Package admin — moderation_queue_db_test.go is the live-Postgres regression
// suite for the unified moderation queue agent-lane surfacing
// (specs/2026-12-18-agent-hitl-queue-surfacing.md): agent_draft_request rows
// must be discoverable, severity must extract only for the current verdict
// schema version, and agent_tool telemetry rows must stay out of the queue.
package admin

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
	gen "github.com/jedafe/japa/internal/db/gen"
)

func moderationQueueDB(t *testing.T) *db.DB {
	t.Helper()

	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping live Postgres test")
	}

	database, err := db.New(context.Background(), dsn)
	if err != nil {
		t.Skipf("test database unreachable: %v", err)
	}

	t.Cleanup(func() { database.Close() })

	return database
}

func insertHITLRow(t *testing.T, database *db.DB, source, aiOutput string) pgtype.UUID {
	t.Helper()

	var id pgtype.UUID
	if err := database.Writer.QueryRow(context.Background(), `
		INSERT INTO ai_hitl_reviews (content_type, ai_output, source, status)
		VALUES ('guide', $1::jsonb, $2, 'pending')
		RETURNING id`, aiOutput, source).Scan(&id); err != nil {
		t.Fatalf("insert ai_hitl_reviews: %v", err)
	}

	t.Cleanup(func() {
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM ai_hitl_reviews WHERE id = $1`, id)
	})

	return id
}

func queueSeverityByID(t *testing.T, database *db.DB, id pgtype.UUID) (found bool, severity *string) {
	t.Helper()

	rows, err := gen.New(database.Reader).ListUnifiedModerationQueue(context.Background(), gen.ListUnifiedModerationQueueParams{
		StatusFilter: "",
		TypeFilter:   "",
		SearchFilter: "%",
		Lim:          500,
		Off:          0,
	})
	if err != nil {
		t.Fatalf("list unified moderation queue: %v", err)
	}

	for _, row := range rows {
		if row.ID == id {
			return true, row.GroundingSeverity
		}
	}

	return false, nil
}

const groundingVerdictPayload = `{"_grounding":{"schema_version":"content.grounding_verification/v1","severity":"contradicted"},"title":"Test"}`

func TestUnifiedQueue_AgentDraftRequestSurfaces(t *testing.T) {
	t.Parallel()

	database := moderationQueueDB(t)
	id := insertHITLRow(t, database, "agent_draft_request", groundingVerdictPayload)

	found, severity := queueSeverityByID(t, database, id)
	if !found {
		t.Fatal("agent_draft_request row must surface in the unified moderation queue")
	}

	if severity == nil || *severity != "contradicted" {
		t.Fatalf("severity = %v, want contradicted", severity)
	}
}

func TestUnifiedQueue_StaleSchemaVersionCarriesNoSeverity(t *testing.T) {
	t.Parallel()

	database := moderationQueueDB(t)
	stalePayload := `{"_grounding":{"schema_version":"content.grounding_verification/v0","severity":"contradicted"}}`
	id := insertHITLRow(t, database, "agent_draft_request", stalePayload)

	found, severity := queueSeverityByID(t, database, id)
	if !found {
		t.Fatal("row must surface regardless of verdict staleness")
	}

	if severity != nil {
		t.Fatalf("stale schema version must not surface severity, got %q", *severity)
	}
}

func TestUnifiedQueue_UnverifiedRowHasNoSeverity(t *testing.T) {
	t.Parallel()

	database := moderationQueueDB(t)
	id := insertHITLRow(t, database, "agent_draft_request", `{"title":"No verdict"}`)

	found, severity := queueSeverityByID(t, database, id)
	if !found {
		t.Fatal("unverified row must still surface")
	}

	if severity != nil {
		t.Fatalf("unverified row must carry no severity, got %q", *severity)
	}
}

func TestUnifiedQueue_AgentToolTelemetryStaysOut(t *testing.T) {
	t.Parallel()

	database := moderationQueueDB(t)
	id := insertHITLRow(t, database, "agent_tool", groundingVerdictPayload)

	found, _ := queueSeverityByID(t, database, id)
	if found {
		t.Fatal("agent_tool rows are post-write telemetry — nothing gates on them, they must not queue")
	}
}

func TestUnifiedQueue_StudioRowsStillSurface(t *testing.T) {
	t.Parallel()

	database := moderationQueueDB(t)
	id := insertHITLRow(t, database, "studio", `{"title":"Studio draft"}`)

	found, _ := queueSeverityByID(t, database, id)
	if !found {
		t.Fatal("studio rows must keep surfacing — regression guard for the widened predicate")
	}
}
