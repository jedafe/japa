package tags

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
)

// TestTagModeratorsIntegration exercises the full tag-moderator lifecycle
// (add → list → remove) against a real Postgres. It is skipped unless
// JC_DATABASE_URL is set, so it never runs in CI without a database.
func TestTagModeratorsIntegration(t *testing.T) {
	dsn := os.Getenv("JC_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_DATABASE_URL not set; skipping integration test")
	}

	database, err := db.New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}

	// Pool close must be the first-registered cleanup so LIFO ordering runs
	// it last — a defer would close the pools before fixture cleanups run,
	// dooming their deletes against a closed pool.
	t.Cleanup(func() {
		database.Writer.Close()
		database.Reader.Close()
	})

	ctx := t.Context()
	svc := NewService(database)

	// Minimal fixtures (cascade cleanup at the end).
	var userID, tagID pgtype.UUID

	mustExecReturning := func(query string, args ...any) pgtype.UUID {
		var id pgtype.UUID
		if err := database.Writer.QueryRow(ctx, query, args...).Scan(&id); err != nil {
			t.Fatalf("fixture insert: %v", err)
		}

		return id
	}

	userID = mustExecReturning(`INSERT INTO users (id,email,username,profile_type,status,created_at,updated_at,follower_count,force_password_change)
		VALUES (gen_random_uuid(),gen_random_uuid()::text||'@test.local','mod_'||replace(gen_random_uuid()::text,'-',''),'regular','active',now(),now(),0,false) RETURNING id`)
	tagID = mustExecReturning(`INSERT INTO tags (id,name,slug,follower_count,created_at,updated_at)
		VALUES (gen_random_uuid(),'modtag_'||replace(gen_random_uuid()::text,'-',''),'modtag_'||replace(gen_random_uuid()::text,'-',''),0,now(),now()) RETURNING id`)

	t.Cleanup(func() {
		uncancelled := context.WithoutCancel(ctx) // cleanup outlives test cancellation
		_, _ = database.Writer.Exec(uncancelled, `DELETE FROM tag_moderators WHERE tag_id=$1`, tagID)
		_, _ = database.Writer.Exec(uncancelled, `DELETE FROM tags WHERE id=$1`, tagID)
		_, _ = database.Writer.Exec(uncancelled, `DELETE FROM users WHERE id=$1`, userID)
	})

	// Add.
	added, err := svc.AddTagModerator(ctx, AddTagModeratorInput{
		TagID:  tagID,
		UserID: userID,
	})
	if err != nil {
		t.Fatalf("AddTagModerator: %v", err)
	}

	if added.TagID != tagID || added.UserID != userID {
		t.Fatalf("unexpected row: %+v", added)
	}

	// List → exactly one.
	list, err := svc.ListTagModerators(ctx, tagID)
	if err != nil {
		t.Fatalf("ListTagModerators: %v", err)
	}

	if len(list) != 1 {
		t.Fatalf("expected 1 moderator, got %d", len(list))
	}

	if list[0].UserID != userID || list[0].Username == "" {
		t.Fatalf("unexpected list row: %+v", list[0])
	}

	// Idempotent re-add does not duplicate.
	if _, err := svc.AddTagModerator(ctx, AddTagModeratorInput{
		TagID:  tagID,
		UserID: userID,
	}); err != nil {
		t.Fatalf("re-AddTagModerator: %v", err)
	}

	list, _ = svc.ListTagModerators(ctx, tagID)
	if len(list) != 1 {
		t.Fatalf("expected idempotent add to keep 1 moderator, got %d", len(list))
	}

	// Remove.
	if err := svc.RemoveTagModerator(ctx, tagID, userID); err != nil {
		t.Fatalf("RemoveTagModerator: %v", err)
	}

	list, _ = svc.ListTagModerators(ctx, tagID)
	if len(list) != 0 {
		t.Fatalf("expected 0 moderators after remove, got %d", len(list))
	}
}
