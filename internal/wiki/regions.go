package wiki

import "github.com/jedafe/japa/internal/geography"

// Ref: japaconnect-engineering/sections/80-destination-wiki.md
// Wiki destination filters use the shared continent-style projection over
// the source dataset's raw spaces.region/subregion values.

// WikiDestinationRegionFacet is one raw region/subregion pair present on
// an active wiki-enabled country space.
type WikiDestinationRegionFacet = geography.RegionFacet

func destinationRegionPredicate(region string) (string, []string) {
	return geography.RegionPredicate(region)
}

func destinationRegionOptions(facets []WikiDestinationRegionFacet) []string {
	return geography.RegionOptions(facets)
}
