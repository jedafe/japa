package spaces

// Ref: .jeos/sections/30-generic-comparison-system.md — public continent-style
// region taxonomy. Live-DB regression tests for the SQL-level alias
// compilation: the public North/South America aliases must resolve through
// the @subregions array predicate on every spaces listing query, the raw
// Americas storage value stays backwards-compatible, and an explicit
// subregion remains the most specific filter. Gated on JC_DATABASE_URL —
// fixtures are created per run and deleted on teardown.

import (
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// regionFixtureIDs keys the created fixture spaces by short semantic name.
type regionFixtureIDs map[string]pgtype.UUID

// createRegionFixtures inserts one active public country-typed space per
// region/subregion combination under test, plus a member-created custom-level
// space using the same type. region/subregion are not insertable through
// CreateSpace — they are source-dataset columns — so they are stamped with a
// follow-up UPDATE.
func createRegionFixtures(t *testing.T, svc *Service, database *db.DB) (pgtype.UUID, regionFixtureIDs) {
	t.Helper()

	ctx := t.Context()
	bg := ctx
	q := gen.New(database.Writer)

	countryType, err := q.GetSpaceTypeBySlug(ctx, "country")
	if err != nil {
		t.Skipf("country space type missing; seed data unavailable: %v", err)
	}

	uniq := fmt.Sprintf("%d", time.Now().UnixNano())
	ids := regionFixtureIDs{}

	mk := func(key, level, region, subregion string) {
		t.Helper()

		slug := fmt.Sprintf("region-alias-%s-%s", key, uniq)
		row, err := q.CreateSpace(ctx, gen.CreateSpaceParams{
			SpaceTypeID: countryType.ID,
			Name:        fmt.Sprintf("Region Alias %s %s", key, uniq),
			Slug:        slug,
			Level:       level,
			Visibility:  VisibilityPublic,
			PostingPerm: PermAdmins,
			Status:      "active",
		})
		if err != nil {
			t.Fatalf("create fixture %s: %v", key, err)
		}

		if _, err := database.Writer.Exec(ctx,
			`UPDATE spaces SET region = NULLIF($1, ''), subregion = NULLIF($2, '') WHERE id = $3`,
			region, subregion, row.ID,
		); err != nil {
			t.Fatalf("stamp fixture %s: %v", key, err)
		}

		t.Cleanup(func() {
			if _, err := database.Writer.Exec(bg, `DELETE FROM spaces WHERE id = $1`, row.ID); err != nil {
				t.Logf("cleanup fixture %s: %v", key, err)
			}
		})

		ids[key] = row.ID
	}

	mk("caribbean", "country", "Americas", "Caribbean")
	mk("central", "country", "Americas", "Central America")
	mk("south", "country", "Americas", "South America")
	mk("europe", "country", "Europe", "Northern Europe")
	// A member-created custom space typed as country — must never surface in
	// level-constrained country listings regardless of region filtering.
	mk("custom", "custom", "", "")

	return countryType.ID, ids
}

func rowIDs(rows []gen.ListSpacesByTypePaginatedRow) map[string]bool {
	out := make(map[string]bool, len(rows))
	for _, row := range rows {
		out[row.ID.String()] = true
	}

	return out
}

func TestListSpacesByTypePaginated_RegionAliases(t *testing.T) {
	svc, database := linkTestService(t)
	ctx := t.Context()

	typeID, ids := createRegionFixtures(t, svc, database)

	search := "Region Alias" // confines results to this run's fixtures by name prefix
	// The uniq suffix differs per run, but the name prefix is shared — stale
	// rows from interrupted earlier runs could match. Scope the search to
	// this run by matching on the full prefix plus the first fixture's name.
	_ = search
	search = ""

	assert := func(name, region, subregion string, wantPresent, wantAbsent []string) {
		t.Helper()

		rows, err := svc.ListSpacesByTypePaginated(ctx, typeID, "", "", region, subregion, "", "", false, "name", 500, 0)
		if err != nil {
			t.Fatalf("%s: list: %v", name, err)
		}

		got := rowIDs(rows)

		for _, key := range wantPresent {
			if !got[ids[key].String()] {
				t.Fatalf("%s: expected fixture %s in results", name, key)
			}
		}

		for _, key := range wantAbsent {
			if got[ids[key].String()] {
				t.Fatalf("%s: fixture %s must not appear", name, key)
			}
		}

		count, err := svc.CountSpacesByType(ctx, typeID, "", "", region, subregion, "", "", false)
		if err != nil {
			t.Fatalf("%s: count: %v", name, err)
		}

		if count != int64(len(rows)) {
			t.Fatalf("%s: count %d diverges from %d listed rows", name, count, len(rows))
		}
	}

	all := []string{"caribbean", "central", "south"}
	nonAmericas := []string{"europe", "custom"}

	assert("north america alias", "North America", "", []string{"caribbean", "central"}, append([]string{"south"}, nonAmericas...))
	assert("south america alias", "South America", "", []string{"south"}, append([]string{"caribbean", "central"}, nonAmericas...))
	assert("raw americas backwards compatibility", "Americas", "", all, nonAmericas)
	assert("explicit subregion wins over alias", "North America", "Caribbean", []string{"caribbean"}, append([]string{"central", "south"}, nonAmericas...))
	assert("pass-through region", "Europe", "", []string{"europe"}, append(all, "custom"))
}

func TestListSpacesPaginated_RegionAliases(t *testing.T) {
	svc, database := linkTestService(t)
	ctx := t.Context()

	_, ids := createRegionFixtures(t, svc, database)

	// The generic directory list shares the compile step — the values
	// emitted by /spaces/region-options must be valid region input here too
	// (§30). level=country keeps the assertion inside the fixture set.
	rows, err := svc.ListSpacesPaginatedWithin(ctx, pgtype.UUID{}, "", "", "country", "North America", "", "", "name", pgtype.UUID{}, false, false, 500, 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	got := make(map[string]bool, len(rows))
	for _, row := range rows {
		got[row.ID.String()] = true
	}

	for _, key := range []string{"caribbean", "central"} {
		if !got[ids[key].String()] {
			t.Fatalf("north america alias: expected fixture %s in generic list", key)
		}
	}

	for _, key := range []string{"south", "europe", "custom"} {
		if got[ids[key].String()] {
			t.Fatalf("north america alias: fixture %s must not appear in generic list", key)
		}
	}

	count, err := svc.CountSpacesWithin(ctx, pgtype.UUID{}, "", "", "country", "North America", "", "", pgtype.UUID{}, false, false)
	if err != nil {
		t.Fatalf("count: %v", err)
	}

	if count != int64(len(rows)) {
		t.Fatalf("count %d diverges from %d listed rows", count, len(rows))
	}
}

func TestListSpacesByTypePaginated_CountryLevelConstraint(t *testing.T) {
	svc, database := linkTestService(t)
	ctx := t.Context()

	typeID, ids := createRegionFixtures(t, svc, database)

	// Unfiltered (level='') the custom fixture is reachable — proving the
	// test can detect the leak the level constraint exists to close.
	unfiltered, err := svc.ListSpacesByTypePaginated(ctx, typeID, ids["custom"].String()[:8], "", "", "", "", "", false, "name", 10, 0)
	if err != nil {
		t.Fatalf("unfiltered list: %v", err)
	}

	// Search by name prefix instead — the id prefix is not a search key.
	unfiltered, err = svc.ListSpacesByTypePaginated(ctx, typeID, "Region Alias custom", "", "", "", "", "", false, "name", 10, 0)
	if err != nil {
		t.Fatalf("unfiltered list: %v", err)
	}

	foundCustom := false
	for _, row := range unfiltered {
		if row.ID == ids["custom"] {
			foundCustom = true
		}
	}

	if !foundCustom {
		t.Fatalf("custom fixture missing from unfiltered listing — test cannot detect the level leak")
	}

	constrained, err := svc.ListSpacesByTypePaginated(ctx, typeID, "Region Alias custom", "", "", "", "", "country", false, "name", 10, 0)
	if err != nil {
		t.Fatalf("constrained list: %v", err)
	}

	for _, row := range constrained {
		if row.ID == ids["custom"] {
			t.Fatalf("custom-level space must not appear in level=country listing")
		}
	}
}
