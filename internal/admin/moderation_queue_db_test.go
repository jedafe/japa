// Package admin — moderation_queue_db_test.go is the live-Postgres regression
// suite for the unified moderation queue agent-lane surfacing
// (specs/2026-12-18-agent-hitl-queue-surfacing.md): agent_draft_request rows
// must be discoverable, severity must extract only for the current verdict
// schema version, and agent_tool telemetry rows must stay out of the queue.
package admin

import (
	"context"
	"os"
	"strings"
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

// insertLinkedDraftFixture creates a real user + draft contents row and an
// agent_draft_request review linked to it — the shape content.create_draft
// produces — so the prose-preview join is exercised against real rows.
func insertLinkedDraftFixture(t *testing.T, database *db.DB, title, body string) (reviewID, contentID pgtype.UUID) {
	t.Helper()

	ctx := context.Background()

	var authorID pgtype.UUID
	if err := database.Writer.QueryRow(ctx, `
		INSERT INTO users (id,email,username,profile_type,status,created_at,updated_at,follower_count,force_password_change)
		VALUES (gen_random_uuid(),gen_random_uuid()::text||'@test.local','modq_'||replace(gen_random_uuid()::text,'-',''),'regular','active',now(),now(),0,false)
		RETURNING id`).Scan(&authorID); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	if err := database.Writer.QueryRow(ctx, `
		INSERT INTO contents (id,author_id,title,slug,status,visibility,content_type,body,created_at,updated_at)
		VALUES (gen_random_uuid(),$1,$2,'modq-'||replace(gen_random_uuid()::text,'-',''),'draft','public','guide',$3,now(),now())
		RETURNING id`, authorID, title, body).Scan(&contentID); err != nil {
		t.Fatalf("insert contents: %v", err)
	}

	if err := database.Writer.QueryRow(ctx, `
		INSERT INTO ai_hitl_reviews (content_type, ai_output, source, status, content_id)
		VALUES ('guide', $1::jsonb, 'agent_draft_request', 'pending', $2)
		RETURNING id`, groundingVerdictPayload, contentID).Scan(&reviewID); err != nil {
		t.Fatalf("insert ai_hitl_reviews: %v", err)
	}

	t.Cleanup(func() {
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM ai_hitl_reviews WHERE id = $1`, reviewID)
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM contents WHERE id = $1`, contentID)
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, authorID)
	})

	return reviewID, contentID
}

func queueRowByID(t *testing.T, database *db.DB, id pgtype.UUID) (gen.ListUnifiedModerationQueueRow, bool) {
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
			return row, true
		}
	}

	return gen.ListUnifiedModerationQueueRow{}, false
}

func TestUnifiedQueue_AgentDraftPreviewCarriesProse(t *testing.T) {
	t.Parallel()

	database := moderationQueueDB(t)
	title := "Nigeria Student Visa Checklist"
	prose := "Applicants must show proof of funds covering tuition plus living costs."
	reviewID, contentID := insertLinkedDraftFixture(t, database, title, prose)

	row, found := queueRowByID(t, database, reviewID)
	if !found {
		t.Fatal("linked agent_draft_request row must surface")
	}

	if row.Body == nil {
		t.Fatal("body must not be null for linked draft rows")
	}

	if !strings.Contains(*row.Body, title) || !strings.Contains(*row.Body, prose) {
		t.Fatalf("body = %q, want title + prose preview", *row.Body)
	}

	if strings.Contains(*row.Body, "_ai_provenance") || strings.Contains(*row.Body, "_grounding") {
		t.Fatalf("body must be readable prose, not the metadata payload: %q", *row.Body)
	}

	if !row.ContentID.Valid || row.ContentID != contentID {
		t.Fatalf("content_id = %v, want %v", row.ContentID, contentID)
	}
}

func TestUnifiedQueue_UnlinkedRowFallsBackToPayload(t *testing.T) {
	t.Parallel()

	database := moderationQueueDB(t)
	id := insertHITLRow(t, database, "agent_draft_request", groundingVerdictPayload)

	row, found := queueRowByID(t, database, id)
	if !found {
		t.Fatal("unlinked row must still surface — the join never filters")
	}

	if row.Body == nil || !strings.Contains(*row.Body, "_grounding") {
		t.Fatalf("unlinked row body = %v, want the raw ai_output fallback", row.Body)
	}

	if row.ContentID.Valid {
		t.Fatalf("unlinked row content_id must be NULL, got %v", row.ContentID)
	}
}

func TestUnifiedQueue_LongBodyTruncatesWithEllipsis(t *testing.T) {
	t.Parallel()

	database := moderationQueueDB(t)
	prose := strings.Repeat("a", 2100)
	reviewID, _ := insertLinkedDraftFixture(t, database, "Long Draft", prose)

	row, found := queueRowByID(t, database, reviewID)
	if !found {
		t.Fatal("row must surface")
	}

	if row.Body == nil {
		t.Fatal("body must not be null")
	}

	if len(*row.Body) >= len(prose)+100 {
		t.Fatalf("body length = %d, want truncated preview", len(*row.Body))
	}

	if !strings.HasSuffix(*row.Body, "…") {
		t.Fatalf("truncated preview must end with ellipsis, got suffix %q", (*row.Body)[len(*row.Body)-10:])
	}
}

// insertAgentToolRowWithContent creates a content-linked agent_tool review —
// the shape the executor now produces for high-stakes content.create writes
// after the linkage amendment.
func insertAgentToolRowWithContent(t *testing.T, database *db.DB) (reviewID, contentID pgtype.UUID) {
	t.Helper()

	ctx := context.Background()

	var authorID pgtype.UUID
	if err := database.Writer.QueryRow(ctx, `
		INSERT INTO users (id,email,username,profile_type,status,created_at,updated_at,follower_count,force_password_change)
		VALUES (gen_random_uuid(),gen_random_uuid()::text||'@test.local','modq_'||replace(gen_random_uuid()::text,'-',''),'regular','active',now(),now(),0,false)
		RETURNING id`).Scan(&authorID); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	if err := database.Writer.QueryRow(ctx, `
		INSERT INTO contents (id,author_id,title,slug,status,visibility,content_type,body,created_at,updated_at)
		VALUES (gen_random_uuid(),$1,'High-Stakes Visa Guide','modq-'||replace(gen_random_uuid()::text,'-',''),'draft','public','guide','High-stakes body prose.',now(),now())
		RETURNING id`, authorID).Scan(&contentID); err != nil {
		t.Fatalf("insert contents: %v", err)
	}

	toolOutput := `{"content_id":"` + contentID.String() + `","title":"High-Stakes Visa Guide","status":"draft"}`
	if err := database.Writer.QueryRow(ctx, `
		INSERT INTO ai_hitl_reviews (content_type, ai_output, source, status, content_id)
		VALUES ('content', $1::jsonb, 'agent_tool', 'pending', $2)
		RETURNING id`, toolOutput, contentID).Scan(&reviewID); err != nil {
		t.Fatalf("insert ai_hitl_reviews: %v", err)
	}

	t.Cleanup(func() {
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM ai_hitl_reviews WHERE id = $1`, reviewID)
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM contents WHERE id = $1`, contentID)
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, authorID)
	})

	return reviewID, contentID
}

func TestUnifiedQueue_AgentToolWithContentLinkSurfaces(t *testing.T) {
	t.Parallel()

	database := moderationQueueDB(t)
	reviewID, contentID := insertAgentToolRowWithContent(t, database)

	row, found := queueRowByID(t, database, reviewID)
	if !found {
		t.Fatal("content-linked agent_tool row must surface — approval publishes its draft")
	}

	if row.Body == nil || !strings.Contains(*row.Body, "High-Stakes Visa Guide") {
		t.Fatalf("body = %v, want linked draft prose", row.Body)
	}

	if !row.ContentID.Valid || row.ContentID != contentID {
		t.Fatalf("content_id = %v, want %v", row.ContentID, contentID)
	}
}

func TestUnifiedQueue_GroundingVerdictDetailExtracts(t *testing.T) {
	t.Parallel()

	database := moderationQueueDB(t)
	id := insertHITLRow(t, database, "agent_draft_request", groundingVerdictPayload)

	row, found := queueRowByID(t, database, id)
	if !found {
		t.Fatal("row must surface")
	}

	if row.GroundingVerdict == nil {
		t.Fatal("grounding_verdict must extract for current-schema rows")
	}

	if !strings.Contains(*row.GroundingVerdict, `"severity": "contradicted"`) {
		t.Fatalf("grounding_verdict = %q, want the full verdict object", *row.GroundingVerdict)
	}
}

func TestUnifiedQueue_StaleSchemaCarriesNoVerdictDetail(t *testing.T) {
	t.Parallel()

	database := moderationQueueDB(t)
	stalePayload := `{"_grounding":{"schema_version":"content.grounding_verification/v0","severity":"contradicted"}}`
	id := insertHITLRow(t, database, "agent_draft_request", stalePayload)

	row, found := queueRowByID(t, database, id)
	if !found {
		t.Fatal("row must surface")
	}

	if row.GroundingVerdict != nil {
		t.Fatalf("stale-schema verdict must not extract, got %q", *row.GroundingVerdict)
	}
}
