// Package geography contains shared projections over the source-dataset
// region/subregion values stored on geo spaces.
package geography

import "strings"

// Ref: japaconnect-engineering/sections/80-destination-wiki.md
// Ref: japaconnect-engineering/sections/30-generic-comparison-system.md
// Public destination-region taxonomy. spaces.region/subregion retain the
// source dataset values internally; these helpers project them into the
// user-facing continent-style filters.

var northAmericaSubregions = []string{"Northern America", "Central America", "Caribbean"}
var southAmericaSubregions = []string{"South America"}

// regionOrder is the display order for public region filters. The Americas
// stay adjacent even though the values are not alphabetically adjacent.
var regionOrder = []string{
	"Africa",
	"Asia",
	"Europe",
	"North America",
	"South America",
	"Oceania",
	"Polar",
}

// RegionFacet is one raw region/subregion pair present on a geo space.
type RegionFacet struct {
	Region    string
	Subregion string
}

// RegionPredicate compiles the public region aliases into the storage
// predicate. Raw storage values (including the backwards-compatible
// Americas) pass through unchanged.
func RegionPredicate(region string) (string, []string) {
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "north america":
		return "Americas", append([]string(nil), northAmericaSubregions...)
	case "south america":
		return "Americas", append([]string(nil), southAmericaSubregions...)
	default:
		return region, nil
	}
}

// RegionOptions projects raw facets into the public taxonomy. Americas never
// surfaces directly; Global is a source-dataset artifact and is deliberately
// suppressed.
func RegionOptions(facets []RegionFacet) []string {
	present := make(map[string]bool, len(regionOrder))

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
	for _, region := range regionOrder {
		if present[region] {
			out = append(out, region)
		}
	}

	return out
}
