package comparison

// DB integration coverage for §30 comparison JSON-LD. Runs when
// JC_TEST_DATABASE_URL (or JC_DATABASE_URL) points at a migrated database;
// skips otherwise, matching the content package's comparison DB tests.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
)

func comparisonJSONLDTestDB(t *testing.T) *db.DB {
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

func TestDBResolveComparisonJSONLD(t *testing.T) {
	d := comparisonJSONLDTestDB(t)
	ctx := context.Background()
	uniq := fmt.Sprintf("%d", time.Now().UnixNano())

	var authorID, contentID, itemID, dimensionID pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO users (username, email) VALUES ($1, $2) RETURNING id`,
		"cmpld_"+uniq, "cmpld_"+uniq+"@test.dev").Scan(&authorID); err != nil {
		t.Fatalf("inserting user: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO contents (author_id, title, slug, body, content_type, status, visibility, published_at)
		 VALUES ($1, $2, $3, $4, 'comparison', 'published', 'public', now()) RETURNING id`,
		authorID, "JSON-LD comparison "+uniq, "jsonld-comparison-"+uniq, "A detailed comparison body").Scan(&contentID); err != nil {
		t.Fatalf("inserting comparison content: %v", err)
	}
	if _, err := d.Writer.Exec(ctx,
		`INSERT INTO comparison_content_metadata (content_id, depth) VALUES ($1, 'detailed')`, contentID); err != nil {
		t.Fatalf("inserting comparison metadata: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO comparison_items (content_id, title, description, position, item_ref)
		 VALUES ($1, 'University of Toronto', 'Public research university', 0, '{"type":"university","id":"u1"}'::jsonb) RETURNING id`,
		contentID).Scan(&itemID); err != nil {
		t.Fatalf("inserting comparison item: %v", err)
	}
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO comparison_dimensions (content_id, label, dimension_type, position)
		 VALUES ($1, 'Tuition', 'currency', 0) RETURNING id`,
		contentID).Scan(&dimensionID); err != nil {
		t.Fatalf("inserting comparison dimension: %v", err)
	}
	if _, err := d.Writer.Exec(ctx,
		`INSERT INTO comparison_values (dimension_id, item_id, value_rating) VALUES ($1, $2, 24500)`,
		dimensionID, itemID); err != nil {
		t.Fatalf("inserting comparison value: %v", err)
	}
	t.Cleanup(func() {
		cctx := context.Background()
		d.Writer.Exec(cctx, `DELETE FROM contents WHERE id = $1`, contentID)
		d.Writer.Exec(cctx, `DELETE FROM users WHERE id = $1`, authorID)
	})

	svc := NewService(d)
	page, err := svc.GetJCEComparisonPage(ctx, contentID.String())
	if err != nil {
		t.Fatalf("GetJCEComparisonPage: %v", err)
	}
	raw, err := svc.ResolveComparisonJSONLD(ctx, page, "https://japa.to/comparisons/jsonld-comparison-"+uniq)
	if err != nil {
		t.Fatalf("ResolveComparisonJSONLD: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("ResolveComparisonJSONLD returned empty payload — is the comparison template migration applied?")
	}

	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("invalid JSON-LD: %v (%s)", err, raw)
	}
	if doc["@type"] != "WebPage" {
		t.Fatalf("@type = %#v, want WebPage", doc["@type"])
	}
	mainEntity, ok := doc["mainEntity"].(map[string]any)
	if !ok {
		t.Fatalf("mainEntity missing: %#v", doc)
	}
	if mainEntity["@type"] != "ItemList" || mainEntity["numberOfItems"] != float64(1) {
		t.Fatalf("unexpected mainEntity: %#v", mainEntity)
	}
	elements := mainEntity["itemListElement"].([]any)
	item := elements[0].(map[string]any)["item"].(map[string]any)
	if item["@type"] != "CollegeOrUniversity" || item["name"] != "University of Toronto" {
		t.Fatalf("unexpected item node: %#v", item)
	}
	props := item["additionalProperty"].([]any)
	if len(props) != 1 {
		t.Fatalf("additionalProperty len = %d, want 1 (%#v)", len(props), props)
	}
	prop := props[0].(map[string]any)
	if prop["name"] != "Tuition" || prop["value"] != float64(24500) || prop["propertyID"] != dimensionID.String() {
		t.Fatalf("unexpected PropertyValue: %#v", prop)
	}
}
