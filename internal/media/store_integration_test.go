package media

// store_integration_test.go — DB-backed verification of the owner-scoped
// mutation contract: update/delete/bulk-delete must report ErrMediaNotFound
// (or exclude from the count) when rows are missing, foreign-owned, or
// already deleted. Requires JC_TEST_DATABASE_URL; skipped otherwise.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jedafe/japa/internal/db/gen"
)

func integrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping DB integration test")
	}

	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Skipf("test database unreachable: %v", err)
	}
	t.Cleanup(pool.Close)

	return pool
}

// integrationFixture provisions two users plus owned/foreign/deleted media
// rows and cleans them up at test end.
type integrationFixture struct {
	ownerID     pgtype.UUID
	otherID     pgtype.UUID
	ownedID     pgtype.UUID // live row owned by ownerID
	foreignID   pgtype.UUID // live row owned by otherID
	deletedID   pgtype.UUID // already-deleted row owned by ownerID
	cleanupIDs  []pgtype.UUID
	cleanupUser []pgtype.UUID
}

func newIntegrationFixture(t *testing.T, pool *pgxpool.Pool) integrationFixture {
	t.Helper()

	ctx := context.Background()
	suffix := time.Now().UnixNano()

	mkUser := func(n int) pgtype.UUID {
		var id pgtype.UUID
		err := pool.QueryRow(ctx,
			`INSERT INTO users (email, username) VALUES ($1, $2) RETURNING id`,
			fmt.Sprintf("mediait%d_%d@example.test", suffix, n),
			fmt.Sprintf("mediait%d_%d", suffix%100000, n),
		).Scan(&id)
		if err != nil {
			t.Fatalf("inserting test user: %v", err)
		}

		return id
	}

	ownerID := mkUser(1)
	otherID := mkUser(2)

	q := gen.New(pool)
	insert := func(uploader pgtype.UUID) pgtype.UUID {
		m, err := q.InsertMedia(ctx, gen.InsertMediaParams{
			UploaderUserID:   uploader,
			OriginalFilename: "integration-test.bin",
			MimeType:         "application/octet-stream",
			FileSizeBytes:    1,
			StoragePath:      fmt.Sprintf("it/%d/%d.bin", suffix, time.Now().UnixNano()%1000),
			StorageBucket:    "media",
		})
		if err != nil {
			t.Fatalf("inserting test media: %v", err)
		}

		return m.ID
	}

	fx := integrationFixture{
		ownerID:   ownerID,
		otherID:   otherID,
		ownedID:   insert(ownerID),
		foreignID: insert(otherID),
		deletedID: insert(ownerID),
	}
	fx.cleanupUser = []pgtype.UUID{ownerID, otherID}
	fx.cleanupIDs = []pgtype.UUID{fx.ownedID, fx.foreignID, fx.deletedID}

	if _, err := pool.Exec(ctx, `UPDATE media SET deleted_at = now() WHERE id = $1`, fx.deletedID); err != nil {
		t.Fatalf("pre-deleting fixture row: %v", err)
	}

	t.Cleanup(func() {
		ctx := context.Background()
		for _, id := range fx.cleanupIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM media WHERE id = $1`, id)
		}
		for _, id := range fx.cleanupUser {
			_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id)
		}
	})

	return fx
}

func integrationStore(pool *pgxpool.Pool) *Store {
	return NewStore(gen.New(pool), gen.New(pool), pool, pool)
}

func TestIntegrationUpdateMediaMetadataOwnContract(t *testing.T) {
	pool := integrationPool(t)
	fx := newIntegrationFixture(t, pool)
	store := integrationStore(pool)
	ctx := context.Background()

	alt := "updated alt"

	// Owner updating their own live row succeeds.
	if err := store.UpdateMediaMetadataOwn(ctx, gen.UpdateMediaMetadataOwnParams{
		ID: fx.ownedID, UploaderUserID: fx.ownerID, AltText: &alt,
	}); err != nil {
		t.Fatalf("owner update must succeed: %v", err)
	}

	// The writer-read confirmation must observe the mutation it follows —
	// the property the agent ingest/update readbacks rely on when the
	// reader pool is an asynchronously replicated standby.
	wrow, rerr := store.GetMediaByIDWriter(ctx, fx.ownedID)
	if rerr != nil {
		t.Fatalf("writer-read after owner update must succeed: %v", rerr)
	}
	if wrow.AltText == nil || *wrow.AltText != alt {
		t.Fatalf("writer-read must return the just-written alt text %q, got %v", alt, wrow.AltText)
	}

	// Foreign-owned row reads as not-found — never a silent success.
	err := store.UpdateMediaMetadataOwn(ctx, gen.UpdateMediaMetadataOwnParams{
		ID: fx.foreignID, UploaderUserID: fx.ownerID, AltText: &alt,
	})
	if !errors.Is(err, ErrMediaNotFound) {
		t.Fatalf("foreign update must return ErrMediaNotFound, got %v", err)
	}

	// Already-deleted row the caller owns reads as not-found too.
	err = store.UpdateMediaMetadataOwn(ctx, gen.UpdateMediaMetadataOwnParams{
		ID: fx.deletedID, UploaderUserID: fx.ownerID, AltText: &alt,
	})
	if !errors.Is(err, ErrMediaNotFound) {
		t.Fatalf("update of deleted row must return ErrMediaNotFound, got %v", err)
	}

	// The foreign row must be untouched by the denied update.
	row, err := gen.New(pool).GetMediaByID(ctx, fx.foreignID)
	if err != nil {
		t.Fatalf("reading foreign row: %v", err)
	}
	if row.AltText != nil && *row.AltText == alt {
		t.Fatal("denied update mutated the foreign row")
	}
}

func TestIntegrationSoftDeleteMediaOwnContract(t *testing.T) {
	pool := integrationPool(t)
	fx := newIntegrationFixture(t, pool)
	store := integrationStore(pool)
	ctx := context.Background()

	// Foreign-owned delete reads as not-found and does not delete.
	if err := store.SoftDeleteMediaOwn(ctx, fx.foreignID, fx.ownerID); !errors.Is(err, ErrMediaNotFound) {
		t.Fatalf("foreign delete must return ErrMediaNotFound, got %v", err)
	}
	if _, err := gen.New(pool).GetMediaByID(ctx, fx.foreignID); err != nil {
		t.Fatal("foreign row must survive the denied delete")
	}

	// Already-deleted row reads as not-found.
	if err := store.SoftDeleteMediaOwn(ctx, fx.deletedID, fx.ownerID); !errors.Is(err, ErrMediaNotFound) {
		t.Fatalf("delete of deleted row must return ErrMediaNotFound, got %v", err)
	}

	// Owner deleting their own live row succeeds.
	if err := store.SoftDeleteMediaOwn(ctx, fx.ownedID, fx.ownerID); err != nil {
		t.Fatalf("owner delete must succeed: %v", err)
	}
	if _, err := gen.New(pool).GetMediaByID(ctx, fx.ownedID); err == nil {
		t.Fatal("owned row must be soft-deleted after the delete")
	}
}

func TestIntegrationBulkSoftDeleteMediaOwnHonestCount(t *testing.T) {
	pool := integrationPool(t)
	fx := newIntegrationFixture(t, pool)
	store := integrationStore(pool)
	ctx := context.Background()

	// A mixed batch — one live owned row, one foreign row, one
	// already-deleted row, plus a UUID that does not exist at all —
	// deletes exactly one row and reports exactly one.
	missing := pgtype.UUID{Bytes: [16]byte{0xff}, Valid: true}

	affected, err := store.BulkSoftDeleteMediaOwn(ctx, fx.ownerID, []pgtype.UUID{fx.ownedID, fx.foreignID, fx.deletedID, missing})
	if err != nil {
		t.Fatalf("bulk delete: %v", err)
	}
	if affected != 1 {
		t.Fatalf("bulk delete must report exactly 1 deletion, got %d", affected)
	}

	// The foreign row survives; the owned row is gone.
	if _, err := gen.New(pool).GetMediaByID(ctx, fx.foreignID); err != nil {
		t.Fatal("foreign row must survive the batch")
	}
	if _, err := gen.New(pool).GetMediaByID(ctx, fx.ownedID); err == nil {
		t.Fatal("owned row must be deleted by the batch")
	}

	// A fully-foreign batch reports zero.
	affected, err = store.BulkSoftDeleteMediaOwn(ctx, fx.ownerID, []pgtype.UUID{fx.foreignID})
	if err != nil {
		t.Fatalf("foreign-only bulk delete: %v", err)
	}
	if affected != 0 {
		t.Fatalf("foreign-only batch must report 0 deletions, got %d", affected)
	}
}
