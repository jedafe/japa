package comparison

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestDBComparisonSpaceInference(t *testing.T) {
	d := comparisonJSONLDTestDB(t)
	ctx := context.Background()
	uniq := fmt.Sprintf("%d", time.Now().UnixNano())

	var authorID, spaceID pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO users (username, email) VALUES ($1, $2) RETURNING id`,
		"spcinf_"+uniq, "spcinf_"+uniq+"@test.dev").Scan(&authorID); err != nil {
		t.Fatalf("user: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`SELECT id FROM spaces WHERE deleted_at IS NULL LIMIT 1`).Scan(&spaceID); err != nil {
		t.Skipf("no spaces seeded: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		d.Writer.Exec(c, `DELETE FROM contents WHERE author_id = $1`, authorID)
		d.Writer.Exec(c, `DELETE FROM users WHERE id = $1`, authorID)
	})

	svc := NewService(d)
	// Published detailed comparison with NO explicit space — items carry the geo scope.
	res, err := svc.CreateJCEComparison(ctx, authorID, CreateJCEComparisonInput{
		Title:      "space inference " + uniq,
		Body:       "body words here",
		Depth:      DepthDetailed,
		Status:     "published",
		Visibility: "members",
		Items: []JCEItemInput{
			{Title: "A", GeoSpaceID: spaceID, Position: 0, ItemRef: marshalJSONB(map[string]any{"type": "city", "id": "x"})},
			{Title: "B", GeoSpaceID: spaceID, Position: 1, ItemRef: marshalJSONB(map[string]any{"type": "city", "id": "y"})},
		},
	})
	if err != nil {
		t.Fatalf("create with item geo inference failed: %v", err)
	}
	var got pgtype.UUID
	if err := d.Writer.QueryRow(ctx, `SELECT geo_space_id FROM contents WHERE id = $1`, res.ID).Scan(&got); err != nil {
		t.Fatalf("reading back content: %v", err)
	}
	if got.Bytes != spaceID.Bytes {
		t.Fatalf("geo space not inferred: got %v want %v", got, spaceID)
	}
	t.Log("modal item geo space inferred — published without explicit space")
}
