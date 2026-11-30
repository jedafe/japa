package spam

// DB integration coverage for the Layer-4 duplicate-hash self-match
// regression: post-insert async scans (content:scan_moderation) read the
// body from an already-committed row, so a scan that doesn't exclude the
// scanned row always matches the row's own stored hash — and because
// content_hash is a hard-block layer, every scanned post was blocked,
// reported, and penalized. Runs when JC_TEST_DATABASE_URL (falls back to
// JC_DATABASE_URL) points at a migrated database; skips otherwise — same
// convention as internal/content/store_comparison_db_test.go.

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
)

func spamHashTestDB(t *testing.T) *db.DB {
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

// seedHashedContent inserts a contents row carrying the stored hash the
// Layer-4 query matches against, exactly as the content service writes it.
func seedHashedContent(t *testing.T, ctx context.Context, d *db.DB, body string) (pgtype.UUID, func()) {
	t.Helper()
	uniq := fmt.Sprintf("spamhash-%d", time.Now().UnixNano())

	var authorID pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO users (username, email) VALUES ($1, $2) RETURNING id`,
		uniq, uniq+"@test.dev").Scan(&authorID); err != nil {
		t.Fatalf("inserting user: %v", err)
	}

	hash := ComputeContentHash(body)
	var id pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO contents (author_id, title, slug, body, content_type, status, visibility, content_hash, created_at)
		 VALUES ($1, $2, $3, $4, 'blog_post', 'published', 'public', $5, now()) RETURNING id`,
		authorID, "spam hash "+uniq, uniq, body, hash).Scan(&id); err != nil {
		t.Fatalf("inserting content: %v", err)
	}

	cleanup := func() {
		cctx := context.Background()
		d.Writer.Exec(cctx, `DELETE FROM contents WHERE id = $1`, id)
		d.Writer.Exec(cctx, `DELETE FROM users WHERE id = $1`, authorID)
	}
	return id, cleanup
}

func TestCheckContentHash_PostInsertScanDoesNotSelfMatch(t *testing.T) {
	d := spamHashTestDB(t)
	ctx := context.Background()
	body := "A totally unique body for the spam self-match regression " + fmt.Sprint(time.Now().UnixNano())

	id, cleanup := seedHashedContent(t, ctx, d, body)
	defer cleanup()

	p := &SpamPipeline{store: NewStore(d)}

	// The async worker scan passes the row it is scanning — the stored hash
	// of that very row must not count as a duplicate.
	_, score, reasons := p.checkContentHash(ctx, SpamCheckRequest{Content: body, EntityID: id})
	if score != 0 {
		t.Errorf("self-scan score = %v, want 0 (reasons: %v)", score, reasons)
	}

	// Sanity: without the entity exclusion the same scan still matches —
	// proving the exercise above isn't vacuous.
	_, score, _ = p.checkContentHash(ctx, SpamCheckRequest{Content: body})
	if score < hardBlockScore {
		t.Errorf("unscoped scan score = %v, want >= %v (self-match would hard-block)", score, hardBlockScore)
	}
}

func TestCheckContentHash_RepostOfDeletedContentStillDetected(t *testing.T) {
	d := spamHashTestDB(t)
	ctx := context.Background()
	body := "A reposted body for the spam deleted-duplicate regression " + fmt.Sprint(time.Now().UnixNano())

	id, cleanup := seedHashedContent(t, ctx, d, body)
	defer cleanup()

	// Soft-delete the original — the partial unique index no longer protects
	// against the repost, so the layer is the only repost detector left.
	if _, err := d.Writer.Exec(ctx, `UPDATE contents SET deleted_at = now() WHERE id = $1`, id); err != nil {
		t.Fatalf("soft-deleting content: %v", err)
	}

	p := &SpamPipeline{store: NewStore(d)}

	// A fresh post with the same body (no EntityID — pre-insert create scan)
	// must still fire the duplicate signal.
	_, score, reasons := p.checkContentHash(ctx, SpamCheckRequest{Content: body})
	if score < hardBlockScore {
		t.Errorf("repost-of-deleted score = %v, want >= %v (reasons: %v)", score, hardBlockScore, reasons)
	}
}
