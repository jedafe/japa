package campaign

// sync_guard_integration_test.go — DB-backed verification of the ADR-076
// cancellation amendment: (1) job cancellation is a state transition the
// generation CAS can never claim, and (2) generation-outcome sync refuses
// to overwrite terminal or operator-cancelled items while still allowing
// the legitimate in-cycle sequence queued → draft_ready → in_review.
// Requires JC_TEST_DATABASE_URL; skipped otherwise.

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

func syncGuardPool(t *testing.T) *pgxpool.Pool {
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

func TestSyncItemFromGenerationGuard(t *testing.T) {
	pool := syncGuardPool(t)
	ctx := context.Background()

	var userID pgtype.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM users LIMIT 1`).Scan(&userID); err != nil {
		t.Skipf("no user fixture: %v", err)
	}
	var personaID pgtype.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM ai_personas LIMIT 1`).Scan(&personaID); err != nil {
		t.Skipf("no persona fixture: %v", err)
	}

	suffix := time.Now().UnixNano()
	var campaignID pgtype.UUID
	err := pool.QueryRow(ctx,
		`INSERT INTO content_campaigns (name, prompt, status, requested_count, persona_pool, created_by)
		 VALUES ($1, 'guard test', 'generating', 1, $2, $3) RETURNING id`,
		"guard-test-"+string(rune('a'+suffix%26)), []pgtype.UUID{personaID}, userID).Scan(&campaignID)
	if err != nil {
		t.Fatalf("create campaign: %v", err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM content_campaign_items WHERE campaign_id = $1`, campaignID)
		_, _ = pool.Exec(ctx, `DELETE FROM content_campaigns WHERE id = $1`, campaignID)
	}()

	var itemID pgtype.UUID
	err = pool.QueryRow(ctx,
		`INSERT INTO content_campaign_items (campaign_id, sort_order, persona_id, content_type, topic_prompt, status)
		 VALUES ($1, 0, $2, 'discussion', 'guard test topic', 'queued') RETURNING id`,
		campaignID, personaID).Scan(&itemID)
	if err != nil {
		t.Fatalf("create item: %v", err)
	}

	store := NewStore(&db.DB{Writer: pool, Reader: pool})

	// content_id/review_id carry real FKs — the guard behavior under test is
	// independent of linkage writes, so the syncs leave them unset (COALESCE
	// keeps the existing NULLs).

	// 1. In-cycle sequence is writable: queued → draft_ready.
	synced, err := store.SyncItemFromGeneration(ctx, gen.SyncContentCampaignItemFromGenerationParams{
		ID: itemID, Status: "draft_ready",
	})
	if err != nil || !synced {
		t.Fatalf("queued -> draft_ready sync must land: synced=%v err=%v", synced, err)
	}

	// 2. In-cycle progression continues: draft_ready → in_review.
	synced, err = store.SyncItemFromGeneration(ctx, gen.SyncContentCampaignItemFromGenerationParams{
		ID: itemID, Status: "in_review",
	})
	if err != nil || !synced {
		t.Fatalf("draft_ready -> in_review sync must land: synced=%v err=%v", synced, err)
	}

	// 3. Terminal states refuse overwrite — the regression guard.
	synced, err = store.SyncItemFromGeneration(ctx, gen.SyncContentCampaignItemFromGenerationParams{
		ID: itemID, Status: "published",
	})
	if err != nil {
		t.Fatalf("sync error: %v", err)
	}
	if synced {
		t.Fatal("sync overwrote a terminal (in_review) item — regression guard broken")
	}

	// 4. The refused write must not have mutated the row at all.
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM content_campaign_items WHERE id = $1`, itemID).Scan(&status); err != nil {
		t.Fatalf("read item: %v", err)
	}
	if status != "in_review" {
		t.Fatalf("item mutated despite refusal: status=%q", status)
	}

	// 5. Operator-cancelled items (failed) refuse late generation outcomes.
	if _, err := pool.Exec(ctx, `UPDATE content_campaign_items SET status = 'failed', error_message = 'cancelled' WHERE id = $1`, itemID); err != nil {
		t.Fatalf("cancel item: %v", err)
	}
	synced, err = store.SyncItemFromGeneration(ctx, gen.SyncContentCampaignItemFromGenerationParams{
		ID: itemID, Status: "published",
	})
	if err != nil {
		t.Fatalf("sync error: %v", err)
	}
	if synced {
		t.Fatal("sync overwrote an operator-cancelled item — cancelled content could publish")
	}

	// 6. Retry re-enters the writable states: back at 'queued', sync lands.
	if _, err := pool.Exec(ctx, `UPDATE content_campaign_items SET status = 'queued', error_message = NULL WHERE id = $1`, itemID); err != nil {
		t.Fatalf("reset item: %v", err)
	}
	synced, err = store.SyncItemFromGeneration(ctx, gen.SyncContentCampaignItemFromGenerationParams{
		ID: itemID, Status: "draft_ready",
	})
	if err != nil || !synced {
		t.Fatalf("post-retry-cycle sync must land: synced=%v err=%v", synced, err)
	}
}
