package spaces

import (
	"context"
	"fmt"
	"strings"

	"github.com/jedafe/japa/internal/geography"
)

// compileRegionSubregionFilter projects public continent-style region
// aliases onto the raw spaces.region/subregion storage columns. An explicit
// subregion remains the most specific filter; region aliases still
// canonicalize so the composed storage predicate stays valid.
func compileRegionSubregionFilter(region, subregion string) (string, string, []string) {
	storageRegion, subregions := geography.RegionPredicate(region)
	if strings.TrimSpace(subregion) != "" {
		return storageRegion, subregion, nil
	}

	return storageRegion, "", subregions
}

// ListPublicRegionOptions returns the grouped public region taxonomy for
// active country-level spaces.
func (s *Service) ListPublicRegionOptions(ctx context.Context) ([]string, error) {
	rows, err := s.read.ListDistinctCountryRegionFacets(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing country region facets: %w", err)
	}

	facets := make([]geography.RegionFacet, 0, len(rows))
	for _, row := range rows {
		facet := geography.RegionFacet{}
		if row.Region != nil {
			facet.Region = *row.Region
		}
		if row.Subregion != nil {
			facet.Subregion = *row.Subregion
		}
		facets = append(facets, facet)
	}

	return geography.RegionOptions(facets), nil
}
