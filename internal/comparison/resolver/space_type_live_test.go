package resolver

// Ref: .jeos/sections/30-generic-comparison-system.md — geo entity types are
// constrained to their primary hierarchy level. Live-DB regression test for
// the country resolver: member-created custom spaces typed as country must
// never surface as comparison items, and the public region aliases must
// compose through the resolver into the storage predicate. Runs when
// JC_TEST_DATABASE_URL (or JC_DATABASE_URL) points at a migrated database;
// skips otherwise.

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/spaces"
)

func spaceTypeLiveTestDB(t *testing.T) *db.DB {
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

func insertCountryFixture(t *testing.T, d *db.DB, typeID pgtype.UUID, uniq, key, level, region, subregion string) string {
	t.Helper()

	ctx := context.Background()

	var id pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO spaces (space_type_id, name, slug, level, region, subregion)
		 VALUES ($1, $2, $3, $4, NULLIF($5, ''), NULLIF($6, '')) RETURNING id`,
		typeID, "Resolver Fixture "+key+" "+uniq, "resolver-fixture-"+key+"-"+uniq, level, region, subregion,
	).Scan(&id); err != nil {
		t.Fatalf("insert fixture %s: %v", key, err)
	}

	t.Cleanup(func() {
		if _, err := d.Writer.Exec(ctx, `DELETE FROM spaces WHERE id = $1`, id); err != nil {
			t.Logf("cleanup fixture %s: %v", key, err)
		}
	})

	return id.String()
}

func TestCountryResolver_LevelConstraintAndRegionAliases(t *testing.T) {
	d := spaceTypeLiveTestDB(t)
	ctx := context.Background()
	uniq := fmt.Sprintf("%d", time.Now().UnixNano())

	var typeID pgtype.UUID
	if err := d.Reader.QueryRow(ctx, `SELECT id FROM space_types WHERE slug = 'country'`).Scan(&typeID); err != nil {
		t.Skipf("country space type missing; seed data unavailable: %v", err)
	}

	caribbeanID := insertCountryFixture(t, d, typeID, uniq, "caribbean", "country", "Americas", "Caribbean")
	southID := insertCountryFixture(t, d, typeID, uniq, "south", "country", "Americas", "South America")
	customID := insertCountryFixture(t, d, typeID, uniq, "custom", "custom", "Americas", "Caribbean")

	svc := spaces.NewService(d)
	r := NewSpaceTypeResolver(svc, "country", "country")

	contains := func(items []ResolvedItem, id string) bool {
		for _, item := range items {
			if item.ID == id {
				return true
			}
		}

		return false
	}

	t.Run("custom spaces are never comparison items", func(t *testing.T) {
		items, err := r.Search(ctx, "Resolver Fixture", map[string]any{}, 500, 0)
		if err != nil {
			t.Fatalf("search: %v", err)
		}

		if !contains(items, caribbeanID) {
			t.Fatalf("country fixture missing from unfiltered search")
		}

		if contains(items, customID) {
			t.Fatalf("custom-level space surfaced as a country comparison item")
		}

		counter, ok := r.(Counter)
		if !ok {
			t.Fatalf("country resolver does not implement Counter")
		}

		count, err := counter.Count(ctx, "Resolver Fixture", map[string]any{})
		if err != nil {
			t.Fatalf("count: %v", err)
		}

		if count != int64(len(items)) {
			t.Fatalf("count %d diverges from %d searched items", count, len(items))
		}
	})

	t.Run("north america alias composes through the resolver", func(t *testing.T) {
		items, err := r.Search(ctx, "Resolver Fixture", map[string]any{"region": "North America"}, 500, 0)
		if err != nil {
			t.Fatalf("search: %v", err)
		}

		if !contains(items, caribbeanID) {
			t.Fatalf("caribbean fixture missing from North America alias search")
		}

		if contains(items, southID) {
			t.Fatalf("south america fixture surfaced under the North America alias")
		}

		if contains(items, customID) {
			t.Fatalf("custom-level space surfaced under the North America alias")
		}
	})

	t.Run("explicit subregion stays most specific", func(t *testing.T) {
		items, err := r.Search(ctx, "Resolver Fixture", map[string]any{"region": "North America", "subregion": "South America"}, 500, 0)
		if err != nil {
			t.Fatalf("search: %v", err)
		}

		if contains(items, caribbeanID) {
			t.Fatalf("caribbean fixture surfaced under explicit South America subregion")
		}

		if !contains(items, southID) {
			t.Fatalf("south america fixture missing under explicit South America subregion")
		}
	})

	t.Run("raw americas stays backwards compatible", func(t *testing.T) {
		items, err := r.Search(ctx, "Resolver Fixture", map[string]any{"region": "Americas"}, 500, 0)
		if err != nil {
			t.Fatalf("search: %v", err)
		}

		if !contains(items, caribbeanID) || !contains(items, southID) {
			t.Fatalf("raw Americas must match both caribbean and south america fixtures")
		}
	})
}
