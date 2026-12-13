package scholarships

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jedafe/japa/internal/db/gen"
)

// Live-verification harness — skipped unless JC_TEST_DSN is set. Compares
// the static finder's row sets against hand-written reference SQL for the
// key filter/sort arms.
func TestFinderLiveEquivalence(t *testing.T) {
	dsn := os.Getenv("JC_TEST_DSN")
	if dsn == "" {
		t.Skip("JC_TEST_DSN not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	now := time.Now()

	// arm 1: default filter set — expiry floor armed, everything else NULL
	params, err := buildFindScholarshipsParams(ScholarshipFilters{Limit: 200, Page: 1}, now)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := gen.New(pool).FindScholarships(ctx, params)
	if err != nil {
		t.Fatalf("default finder: %v", err)
	}
	var refCount int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM scholarships s WHERE s.deadline IS NULL OR s.deadline >= $1::date`, now.UTC().Format("2006-01-02")).Scan(&refCount); err != nil {
		t.Fatal(err)
	}
	if int64(len(rows)) != refCount {
		t.Fatalf("default arm: got %d rows, reference %d", len(rows), refCount)
	}
	// every row must carry the windowed total equal to the full filtered count
	for _, r := range rows {
		if r.TotalCount != refCount {
			t.Fatalf("total_count mismatch: row carries %d, reference %d", r.TotalCount, refCount)
		}
	}

	// arm 2: q text search without engine ids — ILIKE across three columns
	q := "scholarship"
	params, err = buildFindScholarshipsParams(ScholarshipFilters{Q: q, IncludeExpired: true, Limit: 200, Page: 1}, now)
	if err != nil {
		t.Fatal(err)
	}
	rowsQ, err := gen.New(pool).FindScholarships(ctx, params)
	if err != nil {
		t.Fatalf("q finder: %v", err)
	}
	var refQ int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM scholarships s WHERE s.title ILIKE '%'||$1||'%' OR s.university ILIKE '%'||$1||'%' OR s.description ILIKE '%'||$1||'%'`, q).Scan(&refQ); err != nil {
		t.Fatal(err)
	}
	if int64(len(rowsQ)) != refQ {
		t.Fatalf("q arm: got %d rows, reference %d", len(rowsQ), refQ)
	}

	// arm 3: relevance sort with engine ids — array_position ordering
	rawIDs, err := pool.Query(ctx, `SELECT id FROM scholarships LIMIT 3`)
	if err != nil {
		t.Fatal(err)
	}
	var idVals []string
	for rawIDs.Next() {
		var v string
		if err := rawIDs.Scan(&v); err != nil {
			t.Fatal(err)
		}
		idVals = append(idVals, v)
	}
	rawIDs.Close()
	if len(idVals) < 2 {
		t.Skip("insufficient scholarships for relevance arm")
	}

	// arm 3: relevance sort — rows must come back in array_position order
	// of the engine-supplied id list
	pgIDs := make([]pgtype.UUID, 0, len(idVals))
	for _, v := range idVals {
		var u pgtype.UUID
		if err := u.Scan(v); err != nil {
			t.Fatal(err)
		}
		pgIDs = append(pgIDs, u)
	}
	params, err = buildFindScholarshipsParams(ScholarshipFilters{MatchIDs: pgIDs, IncludeExpired: true, Limit: 200, Page: 1}, now)
	if err != nil {
		t.Fatal(err)
	}
	if params.Sort != "relevance" {
		t.Fatalf("expected relevance sort, got %q", params.Sort)
	}
	rowsR, err := gen.New(pool).FindScholarships(ctx, params)
	if err != nil {
		t.Fatalf("relevance finder: %v", err)
	}
	if len(rowsR) != len(pgIDs) {
		t.Fatalf("relevance arm: got %d rows, want %d", len(rowsR), len(pgIDs))
	}
	for i, r := range rowsR {
		if r.ID != pgIDs[i] {
			t.Fatalf("relevance order broken at %d: got %v want %v", i, r.ID, pgIDs[i])
		}
	}
	t.Logf("all arms verified: default=%d q=%d relevance=%d rows", len(rows), len(rowsQ), len(rowsR))
}
