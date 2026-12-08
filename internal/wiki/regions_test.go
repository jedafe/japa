package wiki

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestDestinationRegionPredicate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		input          string
		wantRegion     string
		wantSubregions []string
	}{
		{name: "north america", input: "North America", wantRegion: "Americas", wantSubregions: []string{"Northern America", "Central America", "Caribbean"}},
		{name: "south america", input: "South America", wantRegion: "Americas", wantSubregions: []string{"South America"}},
		{name: "case insensitive alias", input: "north america", wantRegion: "Americas", wantSubregions: []string{"Northern America", "Central America", "Caribbean"}},
		{name: "raw americas compatibility", input: "Americas", wantRegion: "Americas"},
		{name: "other regions pass through", input: "Oceania", wantRegion: "Oceania"},
		{name: "empty passes through", input: "", wantRegion: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			region, subregions := destinationRegionPredicate(tt.input)
			if region != tt.wantRegion {
				t.Fatalf("region: got %q want %q", region, tt.wantRegion)
			}
			if !reflect.DeepEqual(subregions, tt.wantSubregions) {
				if len(subregions) != 0 || len(tt.wantSubregions) != 0 {
					t.Fatalf("subregions: got %#v want %#v", subregions, tt.wantSubregions)
				}
			}
		})
	}
}

func TestDestinationRegionOptions(t *testing.T) {
	t.Parallel()

	facets := []WikiDestinationRegionFacet{
		{Region: "Polar", Subregion: "Global"},
		{Region: "Global", Subregion: "Global"},
		{Region: "Oceania", Subregion: "Polynesia"},
		{Region: "Americas", Subregion: "South America"},
		{Region: "Europe", Subregion: "Northern Europe"},
		{Region: "Americas", Subregion: "Northern America"},
		{Region: "Asia", Subregion: "Western Asia"},
		{Region: "Americas", Subregion: "Caribbean"},
		{Region: "Africa", Subregion: "Western Africa"},
	}

	want := []string{
		"Africa",
		"Asia",
		"Europe",
		"North America",
		"South America",
		"Oceania",
		"Polar",
	}

	if got := destinationRegionOptions(facets); !reflect.DeepEqual(got, want) {
		t.Fatalf("options: got %#v want %#v", got, want)
	}
}

func TestDestinationRegionOptionsSuppressesGlobalAndEmpty(t *testing.T) {
	t.Parallel()

	got := destinationRegionOptions([]WikiDestinationRegionFacet{
		{Region: "Global", Subregion: "Global"},
		{Region: "", Subregion: ""},
		{Region: "Americas", Subregion: "Unclassified"},
	})
	if len(got) != 0 {
		t.Fatalf("options: got %#v want empty", got)
	}
}

// TestGetWikiDestinations_AmericasAliases — the public North/South America
// aliases must compile to the Americas region plus their subregion sets at
// the SQL layer. Skipped unless JC_TEST_DATABASE_URL is configured.
func TestGetWikiDestinations_AmericasAliases(t *testing.T) {
	t.Parallel()

	store, database := opsTestStore(t)
	ctx := t.Context()
	hf := seedHierarchyFixture(t, ctx, database)
	uniq := strings.ReplaceAll(genUUID(t, ctx, database), "-", "")[:10]

	insertCountry := func(label, subregion string) pgtype.UUID {
		slug := "wop-region-" + label + "-" + uniq
		spaceID := mustIDF(t, ctx, database,
			`INSERT INTO spaces (id,space_type_id,name,slug,level,region,subregion,visibility,status)
			 VALUES (gen_random_uuid(),$1,$2,$3,'country','Americas',$4,'public','active') RETURNING id`,
			hf.typeID, label+" "+slug, slug, subregion)

		t.Cleanup(func() {
			database.Writer.Exec(context.WithoutCancel(t.Context()), `DELETE FROM spaces WHERE id = $1`, spaceID)
		})

		return spaceID
	}

	northID := insertCountry("north", "Northern America")
	southID := insertCountry("south", "South America")
	svc := NewService(store, nil)

	assertMembership := func(region string, wantNorth, wantSouth bool) {
		t.Helper()

		dests, _, _, err := svc.GetWikiDestinations(ctx, "country", "", region, "", "", false, false, "name", 1, 0, false)
		if err != nil {
			t.Fatalf("%s destinations: %v", region, err)
		}

		northKey := northID.String()
		southKey := southID.String()
		got := make(map[string]bool, len(dests))
		for _, dest := range dests {
			got[dest.SpaceID] = true
		}

		if got[northKey] != wantNorth || got[southKey] != wantSouth {
			t.Fatalf("%s membership: north=%v want %v, south=%v want %v", region, got[northKey], wantNorth, got[southKey], wantSouth)
		}
	}

	assertMembership("North America", true, false)
	assertMembership("South America", false, true)
	assertMembership("Americas", true, true)
}
