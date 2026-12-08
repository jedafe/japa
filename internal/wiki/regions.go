package wiki

import "strings"

// Ref: japaconnect-engineering/sections/80-destination-wiki.md
// Public destination-region taxonomy. spaces.region/subregion retain the
// source dataset values internally; these helpers project them into the
// user-facing continent-style filters.

var northAmericaSubregions = []string{"Northern America", "Central America", "Caribbean"}
var southAmericaSubregions = []string{"South America"}

// destinationRegionOrder is the display order returned by
// GET /wiki/destination-regions. The Americas stay adjacent even though
// the values are not alphabetically adjacent.
var destinationRegionOrder = []string{
	"Africa",
	"Asia",
	"Europe",
	"North America",
	"South America",
	"Oceania",
	"Polar",
}

// WikiDestinationRegionFacet is one raw region/subregion pair present on
// an active wiki-enabled country space.
type WikiDestinationRegionFacet struct {
	Region    string
	Subregion string
}

// destinationRegionPredicate compiles the public region aliases into the
// storage predicate. Raw storage values (including the backwards-compatible
// Americas) pass through unchanged.
func destinationRegionPredicate(region string) (string, []string) {
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "north america":
		return "Americas", append([]string(nil), northAmericaSubregions...)
	case "south america":
		return "Americas", append([]string(nil), southAmericaSubregions...)
	default:
		return region, nil
	}
}

// destinationRegionOptions projects raw facets into the public taxonomy.
// Americas never surfaces directly; Global is a source-dataset artifact and
// is deliberately suppressed.
func destinationRegionOptions(facets []WikiDestinationRegionFacet) []string {
	present := make(map[string]bool, len(destinationRegionOrder))

	for _, facet := range facets {
		switch facet.Region {
		case "Americas":
			switch facet.Subregion {
			case "Northern America", "Central America", "Caribbean":
				present["North America"] = true
			case "South America":
				present["South America"] = true
			}
		case "Africa", "Asia", "Europe", "Oceania", "Polar":
			present[facet.Region] = true
		}
	}

	out := make([]string, 0, len(present))
	for _, region := range destinationRegionOrder {
		if present[region] {
			out = append(out, region)
		}
	}

	return out
}
