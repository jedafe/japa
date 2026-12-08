package spaces

import (
	"reflect"
	"testing"
)

func TestCompileRegionSubregionFilter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		region         string
		subregion      string
		wantRegion     string
		wantSubregion  string
		wantSubregions []string
	}{
		{
			name:           "north america alias",
			region:         "North America",
			wantRegion:     "Americas",
			wantSubregions: []string{"Northern America", "Central America", "Caribbean"},
		},
		{
			name:           "south america alias",
			region:         "South America",
			wantRegion:     "Americas",
			wantSubregions: []string{"South America"},
		},
		{
			name:       "raw americas compatibility",
			region:     "Americas",
			wantRegion: "Americas",
		},
		{
			name:          "explicit subregion wins",
			region:        "North America",
			subregion:     "Caribbean",
			wantRegion:    "North America",
			wantSubregion: "Caribbean",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			region, subregion, subregions := compileRegionSubregionFilter(tt.region, tt.subregion)
			if region != tt.wantRegion || subregion != tt.wantSubregion {
				t.Fatalf("got region=%q subregion=%q, want region=%q subregion=%q", region, subregion, tt.wantRegion, tt.wantSubregion)
			}
			if !reflect.DeepEqual(subregions, tt.wantSubregions) {
				if len(subregions) != 0 || len(tt.wantSubregions) != 0 {
					t.Fatalf("subregions: got %#v want %#v", subregions, tt.wantSubregions)
				}
			}
		})
	}
}
