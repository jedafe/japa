package comparison

// DB integration coverage for the batch upsert same-comparison validation:
// values must pair a dimension with items of the same comparison — the
// (dimension_id, item_id) foreign keys do not enforce it.

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	errpkg "github.com/jedafe/japa/internal/errors"
)

func TestDBBatchUpsertRejectsForeignItems(t *testing.T) {
	d := comparisonJSONLDTestDB(t)
	ctx := context.Background()
	uniq := fmt.Sprintf("%d", time.Now().UnixNano())

	var authorID, contentA, contentB, itemA, itemB, dimA pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO users (username, email) VALUES ($1, $2) RETURNING id`,
		"cmpup_"+uniq, "cmpup_"+uniq+"@test.dev").Scan(&authorID); err != nil {
		t.Fatalf("inserting user: %v", err)
	}
	for i, c := range map[string]*pgtype.UUID{"a": &contentA, "b": &contentB} {
		if err := d.Writer.QueryRow(ctx,
			`INSERT INTO contents (author_id, title, slug, body, content_type, status, visibility, published_at)
			 VALUES ($1, $2, $3, 'body', 'comparison', 'published', 'public', now()) RETURNING id`,
			authorID, "Batch comparison "+i+uniq, "batch-comparison-"+i+uniq).Scan(c); err != nil {
			t.Fatalf("inserting comparison content: %v", err)
		}
		if _, err := d.Writer.Exec(ctx,
			`INSERT INTO comparison_content_metadata (content_id, depth) VALUES ($1, 'detailed')`, *c); err != nil {
			t.Fatalf("inserting metadata: %v", err)
		}
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO comparison_items (content_id, title, position) VALUES ($1, 'Item A', 0) RETURNING id`,
		contentA).Scan(&itemA); err != nil {
		t.Fatalf("inserting item A: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO comparison_items (content_id, title, position) VALUES ($1, 'Item B', 0) RETURNING id`,
		contentB).Scan(&itemB); err != nil {
		t.Fatalf("inserting item B: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO comparison_dimensions (content_id, label, dimension_type, position) VALUES ($1, 'Rating', 'rating', 0) RETURNING id`,
		contentA).Scan(&dimA); err != nil {
		t.Fatalf("inserting dimension: %v", err)
	}
	t.Cleanup(func() {
		cctx := context.Background()
		d.Writer.Exec(cctx, `DELETE FROM comparison_values WHERE dimension_id = $1`, dimA)
		d.Writer.Exec(cctx, `DELETE FROM contents WHERE id IN ($1, $2)`, contentA, contentB)
		d.Writer.Exec(cctx, `DELETE FROM users WHERE id = $1`, authorID)
	})

	svc := NewService(d)

	// Same-comparison pairing succeeds.
	rating := 4.5
	if _, err := svc.BatchUpsertComparisonValues(ctx, dimA, []UpsertComparisonValueInput{
		{ItemID: itemA, ValueRating: &rating},
	}); err != nil {
		t.Fatalf("same-comparison upsert rejected: %v", err)
	}

	// Cross-comparison pairing is rejected before any write.
	if _, err := svc.BatchUpsertComparisonValues(ctx, dimA, []UpsertComparisonValueInput{
		{ItemID: itemB, ValueRating: &rating},
	}); !errors.Is(err, errpkg.ErrInvalid) {
		t.Fatalf("cross-comparison upsert: got %v, want ErrInvalid", err)
	}

	// And no junk row was persisted for the foreign pairing.
	var n int
	if err := d.Writer.QueryRow(ctx,
		`SELECT count(*) FROM comparison_values WHERE dimension_id = $1 AND item_id = $2`,
		dimA, itemB).Scan(&n); err != nil {
		t.Fatalf("counting values: %v", err)
	}
	if n != 0 {
		t.Fatalf("foreign pairing persisted %d rows", n)
	}
}
