package spaces

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/brand"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/rbac"
	slugpkg "github.com/jedafe/japa/internal/slug"
	"github.com/jedafe/japa/internal/slugredirect"
	"github.com/jedafe/japa/internal/wallet"
)

// ---------------------------------------------------------------------------
// Permission Presets
// ---------------------------------------------------------------------------

// ListPermissionPresets returns every permission preset owned by the given
// platform, oldest first.
func (s *Service) ListPermissionPresets(ctx context.Context) ([]gen.SpacePermissionPreset, error) {
	presets, err := s.read.ListPermissionPresets(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing permission presets: %w", err)
	}

	return presets, nil
}

// GetPermissionPreset returns the permission preset matching the given name,
// scoped to the platform.
func (s *Service) GetPermissionPreset(ctx context.Context, name string) (gen.SpacePermissionPreset, error) {
	preset, err := s.read.GetPermissionPresetByName(ctx,
		name,
	)
	if err != nil {
		return gen.SpacePermissionPreset{}, fmt.Errorf("getting permission preset: %w", err)
	}

	return preset, nil
}

// UpdatePermissionPreset updates the five permission axes of a system preset,
// scoped to the platform.
func (s *Service) UpdatePermissionPreset(ctx context.Context, params gen.UpdatePermissionPresetParams) (gen.SpacePermissionPreset, error) {
	preset, err := s.write.UpdatePermissionPreset(ctx, params)
	if err != nil {
		return gen.SpacePermissionPreset{}, fmt.Errorf("updating permission preset: %w", err)
	}

	return preset, nil
}

// ---------------------------------------------------------------------------
// Space Types
// ---------------------------------------------------------------------------

// SpaceTypeCategory is a distinct category value used by space types.
type SpaceTypeCategory struct {
	Value      string `json:"value"`
	Selectable bool   `json:"selectable"`
}

// ListSpaceTypeCategories returns the distinct categories used by space types
// for this platform, plus the global system geo categories that are not selectable
// when creating custom types.
func (s *Service) ListSpaceTypeCategories(ctx context.Context) ([]SpaceTypeCategory, error) {
	values, err := s.read.ListSpaceTypeCategories(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing space type categories: %w", err)
	}

	categories := make([]SpaceTypeCategory, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		categories = append(categories, SpaceTypeCategory{
			Value:      value,
			Selectable: isAllowedCategory(value),
		})
	}

	return categories, nil
}

// ListSpaceTypes returns every space type owned by the given platform,
// oldest first.
func (s *Service) ListSpaceTypes(ctx context.Context) ([]gen.SpaceType, error) {
	types, err := s.read.ListSpaceTypes(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing space types: %w", err)
	}

	return types, nil
}

// ListSpaceTypesFiltered returns space types for the given platform, optionally
// filtered by a search query (matched against name and slug), a category
// filter, and a selectable-only flag. Pass empty strings and false booleans
// to skip filters.
func (s *Service) ListSpaceTypesFiltered(ctx context.Context, search, categoryFilter string, selectableOnly bool) ([]gen.SpaceType, error) {
	types, err := s.read.ListSpaceTypesFiltered(ctx, gen.ListSpaceTypesFilteredParams{
		Search:         search,
		CategoryFilter: categoryFilter,
		SelectableOnly: selectableOnly,
	})
	if err != nil {
		return nil, fmt.Errorf("listing space types (filtered): %w", err)
	}

	return types, nil
}

// GetSpaceType returns the space type with the given ID, scoped to the
// platform.
func (s *Service) GetSpaceType(ctx context.Context, id pgtype.UUID) (gen.SpaceType, error) {
	st, err := s.read.GetSpaceTypeByID(ctx,
		id,
	)
	if err != nil {
		return gen.SpaceType{}, fmt.Errorf("getting space type: %w", err)
	}

	return st, nil
}

// GetSpaceTypesByIDs returns the space types matching the given IDs —
// batch lookup for list serializers that need per-row wiki_only without
// N+1 type queries (§80 wiki-only space types).
func (s *Service) GetSpaceTypesByIDs(ctx context.Context, ids []pgtype.UUID) ([]gen.SpaceType, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	types, err := s.read.GetSpaceTypesByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("getting space types by ids: %w", err)
	}

	return types, nil
}

// GetSpaceTypeBySlug returns the space type matching the given slug, scoped
// to the platform.
func (s *Service) GetSpaceTypeBySlug(ctx context.Context, slug string) (gen.SpaceType, error) {
	st, err := s.read.GetSpaceTypeBySlug(ctx,
		slug,
	)
	if err != nil {
		return gen.SpaceType{}, fmt.Errorf("getting space type by slug: %w", err)
	}

	return st, nil
}

// CreateSpaceType creates a new space type. Platform-created types are never
// system types; set IsSystem to false from API handlers.
func (s *Service) CreateSpaceType(ctx context.Context, params gen.CreateSpaceTypeParams) (gen.SpaceType, error) {
	st, err := s.write.CreateSpaceType(ctx, params)
	if err != nil {
		return gen.SpaceType{}, fmt.Errorf("creating space type: %w", err)
	}

	return st, nil
}

// UpdateSpaceType updates the mutable fields of a non-system space type,
// scoped to the platform. System types are protected at the database level.
func (s *Service) UpdateSpaceType(ctx context.Context, params gen.UpdateSpaceTypeParams) (gen.SpaceType, error) {
	st, err := s.write.UpdateSpaceType(ctx, params)
	if err != nil {
		return gen.SpaceType{}, fmt.Errorf("updating space type: %w", err)
	}

	return st, nil
}

// DeleteSpaceType deletes a non-system space type, scoped to the platform.
// System types are protected at the database level.
func (s *Service) DeleteSpaceType(ctx context.Context, id pgtype.UUID) error {
	if err := s.write.DeleteSpaceType(ctx,
		id,
	); err != nil {
		return fmt.Errorf("deleting space type: %w", err)
	}

	return nil
}

// ---------------------------------------------------------------------------
// Spaces
// ---------------------------------------------------------------------------

// ListSpaces returns every space owned by the given platform, newest first.
// The viewerUserID filters by visibility: unauthenticated callers (zero UUID)
// only see public spaces; authenticated callers also see members/private
// spaces they belong to (Section 05 line 272, §9 platform scoping, BUG-007).
func (s *Service) ListSpaces(ctx context.Context, viewerUserID pgtype.UUID) ([]gen.ListSpacesRow, error) {
	spaces, err := s.read.ListSpaces(ctx,

		viewerUserID,
	)
	if err != nil {
		return nil, fmt.Errorf("listing spaces: %w", err)
	}

	return spaces, nil
}

// ListSpacesPaginated returns a page of spaces with SQL-level search, geo,
// level, region, subregion, sort, and visibility filtering (SPACES-009/011).
// Replaces the in-memory filter+paginate in the ListSpaces handler for the
// default (no type/parent filter) branch.
func (s *Service) ListSpacesPaginated(ctx context.Context, viewerUserID pgtype.UUID, search, geoCode, level, region, subregion, sort string, spaceTypeID pgtype.UUID, joinedOnly, memberCreated bool, limit, offset int32) ([]gen.ListSpacesPaginatedRow, error) {
	return s.ListSpacesPaginatedWithin(ctx, viewerUserID, search, geoCode, level, region, subregion, "", sort, spaceTypeID, joinedOnly, memberCreated, limit, offset)
}

// ListSpacesPaginatedWithin adds the optional @within closure (primary-space
// slug — matches spaces linked to it or its geo descendants) for callers
// that need the hierarchical country/state/city filter.
func (s *Service) ListSpacesPaginatedWithin(ctx context.Context, viewerUserID pgtype.UUID, search, geoCode, level, region, subregion, within, sort string, spaceTypeID pgtype.UUID, joinedOnly, memberCreated bool, limit, offset int32) ([]gen.ListSpacesPaginatedRow, error) {
	// Public continent-style aliases compile here too so every spaces list
	// endpoint accepts the values emitted by /spaces/region-options (§30).
	region, subregion, subregions := compileRegionSubregionFilter(region, subregion)
	spaces, err := s.read.ListSpacesPaginated(ctx, gen.ListSpacesPaginatedParams{
		ViewerUserID:  viewerUserID,
		Search:        search,
		GeoCode:       geoCode,
		Level:         level,
		Region:        region,
		Subregion:     subregion,
		Subregions:    subregions,
		Within:        within,
		Sort:          sort,
		SpaceTypeID:   spaceTypeID,
		JoinedOnly:    joinedOnly,
		MemberCreated: memberCreated,
		LimitVal:      limit,
		OffsetVal:     offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing spaces paginated: %w", err)
	}

	return spaces, nil
}

// CountSpaces returns the total count of spaces matching the paginated
// discovery filters (SPACES-009).
func (s *Service) CountSpaces(ctx context.Context, viewerUserID pgtype.UUID, search, geoCode, level, region, subregion string, spaceTypeID pgtype.UUID, joinedOnly, memberCreated bool) (int64, error) {
	return s.CountSpacesWithin(ctx, viewerUserID, search, geoCode, level, region, subregion, "", spaceTypeID, joinedOnly, memberCreated)
}

// CountSpacesWithin mirrors ListSpacesPaginatedWithin — the @within
// primary-space-slug closure must apply to the count too or pagination
// totals drift from the filtered rows.
func (s *Service) CountSpacesWithin(ctx context.Context, viewerUserID pgtype.UUID, search, geoCode, level, region, subregion, within string, spaceTypeID pgtype.UUID, joinedOnly, memberCreated bool) (int64, error) {
	region, subregion, subregions := compileRegionSubregionFilter(region, subregion)
	total, err := s.read.CountSpaces(ctx, gen.CountSpacesParams{
		ViewerUserID:  viewerUserID,
		Search:        search,
		GeoCode:       geoCode,
		Level:         level,
		Region:        region,
		Subregion:     subregion,
		Subregions:    subregions,
		Within:        within,
		SpaceTypeID:   spaceTypeID,
		JoinedOnly:    joinedOnly,
		MemberCreated: memberCreated,
	})
	if err != nil {
		return 0, fmt.Errorf("counting spaces: %w", err)
	}

	return total, nil
}

// AdminListSpaces returns paginated spaces for the admin view with owner and
// space_type name resolved via JOINs. Search, status, and visibility filters
// are applied at the SQL level — pass "" for no filter. sortKey/sortDir are
// whitelisted at the SQL level — unknown values fall back to created_at DESC.
func (s *Service) AdminListSpaces(ctx context.Context, search, status, visibility, deleted string, spaceTypeID pgtype.UUID, memberCreated bool, sortKey, sortDir string, limit, offset int32) ([]gen.AdminListSpacesRow, error) {
	// An unset filter must reach SQL as a valid zero UUID — an invalid
	// pgtype.UUID serializes as NULL, and "NULL = '00000000-…'" evaluates to
	// NULL, silently filtering out every row.
	if !spaceTypeID.Valid {
		spaceTypeID = pgtype.UUID{Valid: true}
	}

	rows, err := s.read.AdminListSpaces(ctx, gen.AdminListSpacesParams{
		Search:        search,
		Status:        status,
		Visibility:    visibility,
		SpaceTypeID:   spaceTypeID,
		Deleted:       deleted,
		MemberCreated: memberCreated,
		SortKey:       sortKey,
		SortDir:       sortDir,
		LimitVal:      limit,
		OffsetVal:     offset,
	})
	if err != nil {
		return nil, fmt.Errorf("admin listing spaces: %w", err)
	}

	return rows, nil
}

// AdminListSpacesCount returns the total number of spaces for the platform,
// respecting the same search/status/visibility/space-type/deleted filters as
// AdminListSpaces.
func (s *Service) AdminListSpacesCount(ctx context.Context, search, status, visibility, deleted string, spaceTypeID pgtype.UUID, memberCreated bool) (int64, error) {
	if !spaceTypeID.Valid {
		spaceTypeID = pgtype.UUID{Valid: true}
	}

	count, err := s.read.AdminListSpacesCount(ctx, gen.AdminListSpacesCountParams{
		Search:        search,
		Status:        status,
		Visibility:    visibility,
		SpaceTypeID:   spaceTypeID,
		Deleted:       deleted,
		MemberCreated: memberCreated,
	})
	if err != nil {
		return 0, fmt.Errorf("admin counting spaces: %w", err)
	}

	return count, nil
}

// ListSpacesByMember returns every space the given user belongs to, most
// recently joined first (catalog: GET /me/spaces). The search parameter
// filters by name/slug (case-insensitive) at the SQL level — pass "" for
// no filter. level and spaceTypeID filter by hierarchy level and space type;
// pass "" and a zero UUID to skip. limit/offset are applied at the SQL level
// to keep the payload small for the authenticated shell (most callers only need the first page).
func (s *Service) ListSpacesByMember(ctx context.Context, userID pgtype.UUID, search, level string, spaceTypeID pgtype.UUID, memberCreated bool, limit, offset int32) ([]gen.ListSpacesByMemberUserRow, error) {
	spaces, err := s.read.ListSpacesByMemberUser(ctx, gen.ListSpacesByMemberUserParams{
		UserID: userID,

		Search:        search,
		Level:         level,
		SpaceTypeID:   spaceTypeID,
		MemberCreated: memberCreated,
		LimitVal:      limit,
		OffsetVal:     offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing spaces by member: %w", err)
	}

	return spaces, nil
}

// ListAllSpacesForAdmin returns every active space in the platform with no
// visibility or membership filter. Used by GET /me/spaces when the caller is
// a super_admin so they can post to any space without joining it first
// (Section 03 — admin override).
func (s *Service) ListAllSpacesForAdmin(ctx context.Context, userID pgtype.UUID, search, level string, spaceTypeID pgtype.UUID, memberCreated bool, limit, offset int32) ([]gen.ListAllSpacesForAdminRow, error) {
	spaces, err := s.read.ListAllSpacesForAdmin(ctx, gen.ListAllSpacesForAdminParams{
		UserID: userID,

		Search:        search,
		Level:         level,
		SpaceTypeID:   spaceTypeID,
		MemberCreated: memberCreated,
		LimitVal:      limit,
		OffsetVal:     offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing all spaces for admin: %w", err)
	}

	return spaces, nil
}

// IsSuperAdmin reports whether the user belongs to the super_admin user group
// for the given platform. Used to gate admin-only space listing.
func (s *Service) IsSuperAdmin(ctx context.Context, userID pgtype.UUID) (bool, error) {
	return s.read.IsUserInGroup(ctx, gen.IsUserInGroupParams{
		UserID:    userID,
		GroupSlug: "super_admin",
	})
}

// ListSpacesByModerator returns every space the given user moderates
// (catalog: GET /me/spaces/moderated). Supports optional search/pagination.
func (s *Service) ListSpacesByModerator(ctx context.Context, userID pgtype.UUID, search string, limit, offset int32) ([]gen.ListSpacesByModeratorUserRow, error) {
	spaces, err := s.read.ListSpacesByModeratorUser(ctx, gen.ListSpacesByModeratorUserParams{
		UserID: userID,

		Search:    search,
		LimitVal:  limit,
		OffsetVal: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing spaces by moderator: %w", err)
	}

	return spaces, nil
}

// ListSpacesByOwner returns every space the given user owns
// (space_members.role = 'owner') (catalog: GET /me/spaces/owned). Supports
// optional search/pagination.
func (s *Service) ListSpacesByOwner(ctx context.Context, userID pgtype.UUID, search string, limit, offset int32) ([]gen.ListSpacesByOwnerUserRow, error) {
	spaces, err := s.read.ListSpacesByOwnerUser(ctx, gen.ListSpacesByOwnerUserParams{
		UserID: userID,

		Search:    search,
		LimitVal:  limit,
		OffsetVal: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing spaces by owner: %w", err)
	}

	return spaces, nil
}

// ListPublicByMemberUser returns the PUBLIC, active spaces the given user is
// a member of, paginated. Powers the public profile Spaces tab — excludes
// members-only/private and non-active spaces.
func (s *Service) ListPublicByMemberUser(ctx context.Context, userID pgtype.UUID, limit, offset int32) ([]gen.ListPublicSpacesByMemberUserRow, error) {
	spaces, err := s.read.ListPublicSpacesByMemberUser(ctx, gen.ListPublicSpacesByMemberUserParams{
		UserID: userID,

		PageLimit:  limit,
		PageOffset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing public spaces by member: %w", err)
	}

	return spaces, nil
}

// ListStatesByCountryCode returns the state/province spaces parented to the
// country with the given ISO geo_code (catalog: GET /geo/countries/:code/states).
func (s *Service) ListStatesByCountryCode(ctx context.Context, countryCode string) ([]gen.ListStatesByCountryGeoCodeRow, error) {
	states, err := s.read.ListStatesByCountryGeoCode(ctx,

		&countryCode,
	)
	if err != nil {
		return nil, fmt.Errorf("listing states by country code: %w", err)
	}

	return states, nil
}

// ListCitiesByState returns the city spaces parented to the given state
// (catalog: GET /geo/states/:id/cities).
func (s *Service) ListCitiesByState(ctx context.Context, stateID pgtype.UUID) ([]gen.ListCitiesByStateIDRow, error) {
	cities, err := s.read.ListCitiesByStateID(ctx,
		stateID,
	)
	if err != nil {
		return nil, fmt.Errorf("listing cities by state: %w", err)
	}

	return cities, nil
}

// ListSpacesByLevel returns every space at the given hierarchy level for the
// platform, newest first. The viewerUserID filters by visibility: unauthenticated
// callers (zero UUID) only see public spaces; authenticated callers also see
// members/private spaces they belong to (SPACES-001, Section 05 line 272).
func (s *Service) ListSpacesByLevel(ctx context.Context, viewerUserID pgtype.UUID, level string) ([]gen.ListSpacesByLevelRow, error) {
	spaces, err := s.read.ListSpacesByLevel(ctx, gen.ListSpacesByLevelParams{
		Level:        level,
		ViewerUserID: viewerUserID,
	})
	if err != nil {
		return nil, fmt.Errorf("listing spaces by level: %w", err)
	}

	return spaces, nil
}

// GetSpaceByGeoCode returns the country-level Space whose geo_code matches the
// given ISO-3166-1 alpha-2 country code, scoped to the platform. Used by the
// /geo/me suggested_spaces algorithm (Section 37) and the onboarding primary
// space auto-join (Section 05, ADR-005).
func (s *Service) GetSpaceByGeoCode(ctx context.Context, countryCode string) (gen.GetSpaceByGeoCodeRow, error) {
	space, err := s.read.GetSpaceByGeoCode(ctx,
		&countryCode,
	)
	if err != nil {
		return gen.GetSpaceByGeoCodeRow{}, fmt.Errorf("getting space by geo code: %w", err)
	}

	return space, nil
}

// ResolveCountryCurrencyCode returns the ISO 4217 currency code of the
// space's country context (§58 "Country → currency linkage"): the
// country-level ancestor's currency_code via the geo parent chain, or —
// for spaces outside the chain whose geo_code is a country ISO (e.g.
// university spaces carry 'CA') — that country's currency_code. Display
// context only (name/symbol lookups); inactive currencies resolve fine.
// Empty string when no country resolves. Never returns an error to its
// caller's response path — failures degrade to "".
func (s *Service) ResolveCountryCurrencyCode(ctx context.Context, spaceID pgtype.UUID, geoCode *string) string {
	code, err := s.read.GetSpaceCountryCurrencyCode(ctx, spaceID)
	if err == nil && code != nil && *code != "" {
		return *code
	}

	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		slog.Warn("spaces: country currency walk failed", "space_id", spaceID.String(), "error", err)
	}

	if geoCode == nil || *geoCode == "" {
		return ""
	}

	country, err := s.read.GetSpaceByGeoCode(ctx, geoCode)
	if err != nil || country.CurrencyCode == nil {
		return ""
	}

	return *country.CurrencyCode
}

// FindCitySpaceByName returns the city-level Space whose name matches the
// given city name (case-insensitive), scoped to the platform. Used by the
// /geo/me suggested_spaces algorithm (Section 37) and the reverse-geocoding
// flow (ADR-064a).
func (s *Service) FindCitySpaceByName(ctx context.Context, cityName string) (gen.FindCitySpaceByNameRow, error) {
	space, err := s.read.FindCitySpaceByName(ctx,
		cityName,
	)
	if err != nil {
		return gen.FindCitySpaceByNameRow{}, fmt.Errorf("finding city space by name: %w", err)
	}

	return space, nil
}

// ListSpacesByType returns every space of the given type for the platform,
// newest first. The viewerUserID filters by visibility (SPACES-001).
func (s *Service) ListSpacesByType(ctx context.Context, viewerUserID, spaceTypeID pgtype.UUID) ([]gen.ListSpacesByTypeRow, error) {
	spaces, err := s.read.ListSpacesByType(ctx, gen.ListSpacesByTypeParams{
		SpaceTypeID:  spaceTypeID,
		ViewerUserID: viewerUserID,
	})
	if err != nil {
		return nil, fmt.Errorf("listing spaces by type: %w", err)
	}

	return spaces, nil
}

// ListSpacesByTypePaginated returns a page of spaces of the given type,
// filtered by optional search, geo_code, region, subregion, and within,
// with server-side pagination and optional sort (” = newest, 'name',
// 'members', 'followers', 'posts'). within is a primary-space slug
// (country/state/city) matched against the space_parent_spaces junction and
// spaces.parent_id, including descendants of the target.
func (s *Service) ListSpacesByTypePaginated(ctx context.Context, spaceTypeID pgtype.UUID, search, geoCode, region, subregion, within, level string, includeInactive bool, sort string, limit, offset int32) ([]gen.ListSpacesByTypePaginatedRow, error) {
	region, subregion, subregions := compileRegionSubregionFilter(region, subregion)
	spaces, err := s.read.ListSpacesByTypePaginated(ctx, gen.ListSpacesByTypePaginatedParams{
		SpaceTypeID:     spaceTypeID,
		IncludeInactive: includeInactive,
		Search:          search,
		GeoCode:         geoCode,
		Region:          region,
		Subregion:       subregion,
		Subregions:      subregions,
		Within:          within,
		Level:           level,
		Sort:            sort,
		LimitVal:        limit,
		OffsetVal:       offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing spaces by type (paginated): %w", err)
	}

	return spaces, nil
}

// CountSpacesByType returns the total count of spaces of the given type,
// matching the same optional search, geo_code, region, subregion, and
// within filters as ListSpacesByTypePaginated.
func (s *Service) CountSpacesByType(ctx context.Context, spaceTypeID pgtype.UUID, search, geoCode, region, subregion, within, level string, includeInactive bool) (int64, error) {
	region, subregion, subregions := compileRegionSubregionFilter(region, subregion)
	total, err := s.read.CountSpacesByType(ctx, gen.CountSpacesByTypeParams{
		SpaceTypeID:     spaceTypeID,
		IncludeInactive: includeInactive,
		Search:          search,
		GeoCode:         geoCode,
		Region:          region,
		Subregion:       subregion,
		Subregions:      subregions,
		Within:          within,
		Level:           level,
	})
	if err != nil {
		return 0, fmt.Errorf("counting spaces by type: %w", err)
	}

	return total, nil
}

// ListSpacesByParentPaginated returns a page of child spaces of the given
// parent via the space_parent_spaces junction, with the same
// search/geo/level/region/subregion/sort/visibility filter set as
// ListSpacesPaginated. Replaces the unfiltered ListChildSpaces/
// ListSpacesByParentAndLevel branches in the directory ListSpaces handler.
func (s *Service) ListSpacesByParentPaginated(ctx context.Context, viewerUserID, parentID pgtype.UUID, search, geoCode, level, region, subregion, sort string, joinedOnly, memberCreated bool, limit, offset int32) ([]gen.ListSpacesByParentPaginatedRow, error) {
	region, subregion, subregions := compileRegionSubregionFilter(region, subregion)
	spaces, err := s.read.ListSpacesByParentPaginated(ctx, gen.ListSpacesByParentPaginatedParams{
		ParentID: parentID,

		ViewerUserID:  viewerUserID,
		Search:        search,
		GeoCode:       geoCode,
		Level:         level,
		Region:        region,
		Subregion:     subregion,
		Subregions:    subregions,
		Sort:          sort,
		JoinedOnly:    joinedOnly,
		MemberCreated: memberCreated,
		LimitVal:      limit,
		OffsetVal:     offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing spaces by parent (paginated): %w", err)
	}

	return spaces, nil
}

// CountSpacesByParent returns the total count of child spaces matching the
// same filters as ListSpacesByParentPaginated.
func (s *Service) CountSpacesByParent(ctx context.Context, viewerUserID, parentID pgtype.UUID, search, geoCode, level, region, subregion string, joinedOnly, memberCreated bool) (int64, error) {
	region, subregion, subregions := compileRegionSubregionFilter(region, subregion)
	total, err := s.read.CountSpacesByParent(ctx, gen.CountSpacesByParentParams{
		ParentID: parentID,

		ViewerUserID:  viewerUserID,
		Search:        search,
		GeoCode:       geoCode,
		Level:         level,
		Region:        region,
		Subregion:     subregion,
		Subregions:    subregions,
		JoinedOnly:    joinedOnly,
		MemberCreated: memberCreated,
	})
	if err != nil {
		return 0, fmt.Errorf("counting spaces by parent: %w", err)
	}

	return total, nil
}

// ViewerSpaceRelations carries the viewer-scoped flags for one space.
type ViewerSpaceRelations struct {
	IsMember    bool
	IsPending   bool
	IsFollowing bool
}

// ListViewerSpaceRelations batch-resolves membership/pending/follow flags
// for a set of space ids — one query per list page, so the directory can
// stamp is_member/is_pending/is_following on every card without N+1 calls
// (audit fix: the frontend previously guessed membership from the capped
// /me/spaces list, which breaks for super-admins and members of >50 spaces).
func (s *Service) ListViewerSpaceRelations(ctx context.Context, viewerUserID pgtype.UUID, spaceIDs []pgtype.UUID) (map[string]ViewerSpaceRelations, error) {
	out := make(map[string]ViewerSpaceRelations, len(spaceIDs))
	if !viewerUserID.Valid || len(spaceIDs) == 0 {
		return out, nil
	}

	rows, err := s.read.ListViewerSpaceRelations(ctx, gen.ListViewerSpaceRelationsParams{
		ViewerUserID: viewerUserID,
		SpaceIds:     spaceIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("listing viewer space relations: %w", err)
	}

	for _, row := range rows {
		out[row.SpaceID.String()] = ViewerSpaceRelations{
			IsMember:    row.IsMember,
			IsPending:   row.IsPending,
			IsFollowing: row.IsFollowing,
		}
	}

	return out, nil
}

// ListChildSpaces returns every space whose parent is the given space,
// scoped to the platform, oldest first. The viewerUserID filters by
// visibility (SPACES-001).
func (s *Service) ListChildSpaces(ctx context.Context, viewerUserID, parentID pgtype.UUID) ([]gen.ListChildSpacesRow, error) {
	spaces, err := s.read.ListChildSpaces(ctx, gen.ListChildSpacesParams{
		ParentID: parentID,

		ViewerUserID: viewerUserID,
	})
	if err != nil {
		return nil, fmt.Errorf("listing child spaces: %w", err)
	}

	return spaces, nil
}

// ListSpacesByParentAndLevel returns child spaces of a given level using the
// canonical space_parent_spaces junction.
func (s *Service) ListSpacesByParentAndLevel(ctx context.Context, viewerUserID, parentID pgtype.UUID, level string) ([]gen.ListSpacesByParentAndLevelRow, error) {
	return s.read.ListSpacesByParentAndLevel(ctx, gen.ListSpacesByParentAndLevelParams{
		ParentID:     parentID,
		Level:        level,
		ViewerUserID: viewerUserID,
	})
}

// ListSpacesByAncestorAndType returns spaces of a specific type that are linked
// to an ancestor via space_parent_spaces. level further narrows to a hierarchy
// level (geo resolvers pass it so member-created custom spaces never leak into
// state/city pickers); pass "" for no level filter.
func (s *Service) ListSpacesByAncestorAndType(ctx context.Context, spaceTypeID, ancestorID pgtype.UUID, search, level, sort string, limit, offset int32) ([]gen.ListSpacesByAncestorAndTypeRow, error) {
	return s.read.ListSpacesByAncestorAndType(ctx, gen.ListSpacesByAncestorAndTypeParams{
		SpaceTypeID:     spaceTypeID,
		AncestorSpaceID: ancestorID,
		Search:          search,
		Level:           level,
		Sort:            sort,
		LimitVal:        limit,
		OffsetVal:       offset,
	})
}

// CountSpacesByAncestorAndType returns the count of spaces of a specific type
// linked to an ancestor via space_parent_spaces.
func (s *Service) CountSpacesByAncestorAndType(ctx context.Context, spaceTypeID, ancestorID pgtype.UUID, search, level string) (int64, error) {
	return s.read.CountSpacesByAncestorAndType(ctx, gen.CountSpacesByAncestorAndTypeParams{
		SpaceTypeID:     spaceTypeID,
		AncestorSpaceID: ancestorID,
		Search:          search,
		Level:           level,
	})
}

// ListDistinctRegions returns the distinct regions for country-level spaces.
func (s *Service) ListDistinctRegions(ctx context.Context) ([]*string, error) {
	return s.read.ListDistinctRegions(ctx)
}

// ListDistinctSubregions returns the distinct subregions for a given region.
func (s *Service) ListDistinctSubregions(ctx context.Context, region string) ([]*string, error) {
	return s.read.ListDistinctSubregions(ctx,

		&region,
	)
}

// GetSpace returns the space with the given ID, scoped to the platform.
func (s *Service) GetSpace(ctx context.Context, id pgtype.UUID) (gen.GetSpaceByIDRow, error) {
	space, err := s.read.GetSpaceByID(ctx,
		id,
	)
	if err != nil {
		return gen.GetSpaceByIDRow{}, fmt.Errorf("getting space: %w", err)
	}

	return space, nil
}

// GetSpaceStrong reads the space through the writer pool. Validation reads
// feeding mutation decisions in chained write flows must observe the
// caller's own writes: the governed agent lane validates an explicit
// parent_id that may have been created moments earlier by the same operator,
// and a replica-lagged read falsely rejects the chain (§103 validation-read
// consistency amendment).
func (s *Service) GetSpaceStrong(ctx context.Context, id pgtype.UUID) (gen.GetSpaceByIDRow, error) {
	space, err := s.write.GetSpaceByID(ctx,
		id,
	)
	if err != nil {
		return gen.GetSpaceByIDRow{}, fmt.Errorf("getting space: %w", err)
	}

	return space, nil
}

// GetSpaceBySlug returns the space matching the given slug, scoped to the
// platform.
func (s *Service) GetSpaceBySlug(ctx context.Context, slug string) (gen.GetSpaceBySlugRow, error) {
	space, err := s.read.GetSpaceBySlug(ctx, slug)
	if err != nil && errors.Is(err, pgx.ErrNoRows) {
		if renamed, ok := slugredirect.Resolve(ctx, s.read, "space", slug); ok {
			space, err = s.read.GetSpaceBySlug(ctx, renamed)
		}
	}
	if err != nil {
		return gen.GetSpaceBySlugRow{}, fmt.Errorf("getting space by slug: %w", err)
	}

	return space, nil
}

// GetPublicSpaceBySlug returns the space matching the given slug only when
// it is public, active, and not soft-deleted (Section 47 public surface).
func (s *Service) GetPublicSpaceBySlug(ctx context.Context, slug string) (gen.GetPublicSpaceBySlugRow, error) {
	space, err := s.read.GetPublicSpaceBySlug(ctx, slug)
	if err != nil && errors.Is(err, pgx.ErrNoRows) {
		if renamed, ok := slugredirect.Resolve(ctx, s.read, "space", slug); ok {
			space, err = s.read.GetPublicSpaceBySlug(ctx, renamed)
		}
	}
	if err != nil {
		return gen.GetPublicSpaceBySlugRow{}, fmt.Errorf("getting public space by slug: %w", err)
	}

	return space, nil
}

// GetPublicSpaceByGeoCode returns the country-level space for an ISO
// geo_code only when it is public, active, and not soft-deleted (Section
// 47 extension digest — destination resolution). Unlike GetSpaceByGeoCode
// the visibility/status guard lives in the query.
func (s *Service) GetPublicSpaceByGeoCode(ctx context.Context, geoCode string) (gen.GetPublicSpaceByGeoCodeRow, error) {
	space, err := s.read.GetPublicSpaceByGeoCode(ctx, &geoCode)
	if err != nil {
		return gen.GetPublicSpaceByGeoCodeRow{}, fmt.Errorf("getting public space by geo code: %w", err)
	}

	return space, nil
}

// spaceSlugTakenError is the canonical duplicate-slug error: it wraps
// errpkg.ErrDuplicate so REST surfaces 409 already_exists and agent callers
// can detect the conflict class instead of parsing a raw unique violation.
func spaceSlugTakenError(slug string) error {
	return fmt.Errorf("space slug %q is already taken: %w", slug, errpkg.ErrDuplicate)
}

// checkSpaceSlugAvailable is the advisory pre-check mirroring the personas
// taken-username pattern: the partial unique index idx_spaces_slug_global
// remains the authoritative guard, but the common-case conflict should
// produce a clean duplicate error rather than a raw SQLSTATE dump. Exact
// case-sensitive match, live rows only — same semantics as the index.
func checkSpaceSlugAvailable(ctx context.Context, q *gen.Queries, slug string) error {
	_, err := q.GetSpaceIDByExactSlug(ctx, slug)
	if err == nil {
		return spaceSlugTakenError(slug)
	}

	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("checking space slug availability: %w", err)
	}

	return nil
}

// mapSpaceInsertUniqueViolation converts a raced 23505 on the space insert
// into the canonical duplicate error. Applied only to the CreateSpace step
// itself — the owner/parent-link steps have their own constraint vocabulary.
func mapSpaceInsertUniqueViolation(err error, slug string) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return spaceSlugTakenError(slug)
	}

	return fmt.Errorf("creating space: %w", err)
}

// CreateSpace creates a new space. The caller is responsible for validating
// the level and permission axes before calling this method.
func (s *Service) CreateSpace(ctx context.Context, params gen.CreateSpaceParams) (gen.CreateSpaceRow, error) {
	params.Slug = slugify(params.Slug)
	s.coerceWikiOnlyAxes(ctx, &params)
	s.coercePrimaryVerification(&params)

	if err := checkSpaceSlugAvailable(ctx, s.write, params.Slug); err != nil {
		return gen.CreateSpaceRow{}, err
	}

	space, err := s.write.CreateSpace(ctx, params)
	if err != nil {
		return gen.CreateSpaceRow{}, mapSpaceInsertUniqueViolation(err, params.Slug)
	}

	return space, nil
}

// enforceSpaceCreationQuota is the transactional quota gate. The advisory
// lock must be acquired before counting: it serializes concurrent creation
// transactions for the same creator, so a racing transaction either waits
// for the winner's insert to commit (and then counts it) or reads a state
// the winner never committed. Grant/count lookup failures fail closed —
// a quota lookup error must never bypass the cap (BUG-012). -1 is unlimited,
// 0 means the account holds no creation grant at all.
func enforceSpaceCreationQuota(ctx context.Context, q *gen.Queries, creatorUserID pgtype.UUID) error {
	if err := q.LockSpaceCreationQuota(ctx, creatorUserID.String()); err != nil {
		return fmt.Errorf("locking space creation quota: %w", err)
	}

	maxSpaces, err := q.GetUserMaxSpacesCreatable(ctx, creatorUserID)
	if err != nil {
		return fmt.Errorf("loading max_spaces_creatable quota: %w", err)
	}

	if maxSpaces == 0 {
		return fmt.Errorf("%w: account is not allowed to create spaces", errpkg.ErrQuotaExceeded)
	}

	if maxSpaces > 0 {
		count, err := q.CountSpacesByOwnerUser(ctx, creatorUserID)
		if err != nil {
			return fmt.Errorf("counting owned spaces for quota: %w", err)
		}

		if int(count) >= int(maxSpaces) {
			return fmt.Errorf("%w: maximum number of creatable spaces reached", errpkg.ErrQuotaExceeded)
		}
	}

	return nil
}

// CreateSpaceWithOwner creates a space, adds the creator as owner, increments
// the member count, and links any primary parent spaces — all in a single
// transaction (BUG-001). If any step fails the entire operation rolls back,
// preventing orphaned spaces without owners.
//
// When enforceQuota is true the max_spaces_creatable grant is enforced
// inside the transaction: a per-creator advisory lock serializes concurrent
// creation attempts and the grant/count reads run against the transaction's
// own consistent view, closing the check-then-insert race an outside
// pre-check can never close (§103 validation-read consistency amendment).
// Operator-facing paths (REST route, agent lane) must opt in; system
// provisioning paths (the attraction seeder's service identity) hold no
// quota grant and must pass false.
//
// Ref: sections/05-geo-first-space-system.md lines 198-224 (moderator
// assignment requires creator ownership).
func (s *Service) CreateSpaceWithOwner(
	ctx context.Context,
	params gen.CreateSpaceParams,
	creatorUserID pgtype.UUID,
	parentSpaceIDs []pgtype.UUID,
	enforceQuota bool,
) (gen.CreateSpaceRow, error) {
	params.Slug = slugify(params.Slug)
	s.coerceWikiOnlyAxes(ctx, &params)
	s.coercePrimaryVerification(&params)

	// §05 amendment — member-created spaces stamp creator_user_id (the
	// primary/member discriminator). Platform-seeded callers use plain
	// CreateSpace and leave it NULL.
	params.CreatorUserID = creatorUserID

	space, err := db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (gen.CreateSpaceRow, error) {
		if enforceQuota {
			if err := enforceSpaceCreationQuota(ctx, q, creatorUserID); err != nil {
				return gen.CreateSpaceRow{}, err
			}
		}

		if err := checkSpaceSlugAvailable(ctx, q, params.Slug); err != nil {
			return gen.CreateSpaceRow{}, err
		}

		space, err := q.CreateSpace(ctx, params)
		if err != nil {
			return gen.CreateSpaceRow{}, mapSpaceInsertUniqueViolation(err, params.Slug)
		}

		if err := q.AddSpaceOwner(ctx, gen.AddSpaceOwnerParams{
			SpaceID: space.ID,
			UserID:  creatorUserID,
		}); err != nil {
			return gen.CreateSpaceRow{}, fmt.Errorf("adding space owner: %w", err)
		}

		// member_count: the AddSpaceOwner insert above fires
		// trg_space_member_count, so no explicit increment is needed.

		for _, psid := range parentSpaceIDs {
			if err := q.AddParentSpace(ctx, gen.AddParentSpaceParams{
				SpaceID:       space.ID,
				ParentSpaceID: psid,
			}); err != nil {
				return gen.CreateSpaceRow{}, fmt.Errorf("linking parent space: %w", err)
			}
		}

		return space, nil
	})
	if err != nil {
		return gen.CreateSpaceRow{}, err
	}

	s.maybeCreateSourceForSpace(ctx, space, creatorUserID)

	// §126: a member-created space born into the public envelope gets its
	// Group actor immediately (unless federate_opt_out was set).
	if space.Visibility == "public" && space.Level == LevelCustom && !space.FederateOptOut {
		s.maybeProvisionGroupActor(ctx, space.ID)
	}

	return space, nil
}

func (s *Service) maybeCreateSourceForSpace(ctx context.Context, space gen.CreateSpaceRow, creatorUserID pgtype.UUID) {
	if s.sources == nil {
		return
	}

	// §05 amendment — universities are education-typed; level is the
	// discriminator (member education spaces are level='custom').
	if space.Level != "university" {
		return
	}

	if s.settings != nil {
		enabled, err := s.settings.GetSettingBool(ctx, "sources.auto_create_for_universities")
		if err != nil || !enabled {
			return
		}
	}

	category := "university"

	sourceURL := ""
	if s.siteURL != "" {
		sourceURL = fmt.Sprintf("%s/spaces/%s", s.siteURL, space.Slug)
	}

	source, sErr := s.sources.CreateSourceFromEntity(ctx, space.ID, creatorUserID, "space", space.Name, space.Slug, sourceURL, category)
	if sErr != nil {
		slog.Warn("spaces: failed to create source for space", "space_id", space.ID, "error", sErr)
		return
	}

	if err := s.write.UpdateSpaceSourceID(ctx, gen.UpdateSpaceSourceIDParams{
		ID:       space.ID,
		SourceID: source.ID,
	}); err != nil {
		slog.Warn("spaces: failed to link space source_id", "space_id", space.ID, "source_id", source.ID, "error", err)
	}
}

// slugify converts a human-readable name to the platform's canonical public
// slug form. Blank input stays blank so required-field validation can reject
// it instead of minting an "untitled" space.
func slugify(name string) string {
	if strings.TrimSpace(name) == "" {
		return ""
	}
	return slugpkg.Slugify(name)
}

// CreateCity creates a city-level geo space under the given state. It is
// intentionally separate from CreateSpaceWithOwner because adding a missing
// city to the geo catalog should not count against the user's
// max_spaces_creatable quota (the user does not own the city).
func (s *Service) CreateCity(ctx context.Context, stateID pgtype.UUID, name string) (gen.CreateSpaceRow, error) {
	state, err := s.read.GetSpaceByID(ctx, stateID)
	if err != nil {
		return gen.CreateSpaceRow{}, fmt.Errorf("getting state: %w", err)
	}

	if state.Level != LevelState {
		return gen.CreateSpaceRow{}, errors.New("parent is not a state")
	}

	cityType, err := s.read.GetSpaceTypeBySlug(ctx,
		"city",
	)
	if err != nil {
		return gen.CreateSpaceRow{}, fmt.Errorf("getting city space type: %w", err)
	}

	axes := DefaultPermAxesForLevel(LevelCity)
	params := gen.CreateSpaceParams{
		ParentID:       stateID,
		SpaceTypeID:    cityType.ID,
		Name:           strings.TrimSpace(name),
		Slug:           slugify(name),
		Level:          LevelCity,
		Visibility:     axes.Visibility,
		PostingPerm:    axes.Posting,
		ReplyingPerm:   axes.Replying,
		CommentingPerm: axes.Commenting,
		JoiningPerm:    axes.Joining,
		Status:         StatusActive,
	}

	return db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (gen.CreateSpaceRow, error) {
		space, err := q.CreateSpace(ctx, params)
		if err != nil {
			return gen.CreateSpaceRow{}, fmt.Errorf("creating city: %w", err)
		}

		if err := q.AddParentSpace(ctx, gen.AddParentSpaceParams{
			SpaceID:       space.ID,
			ParentSpaceID: stateID,
		}); err != nil {
			return gen.CreateSpaceRow{}, fmt.Errorf("linking city to state: %w", err)
		}

		return space, nil
	})
}

// LinkSpaceToPrimarySpaces keyword-matches the space name against public
// primary (country/state/city) spaces and returns the most specific matched
// space ID (city > state > country) plus all matched IDs. The matches are
// intended to populate the space_parent_spaces junction.
//
// When geoCode is set, parent selection is anchored to that country: the
// geo_code country space is linked unconditionally and keyword matches are
// filtered to that country's subtree. This keeps geo-coded spaces
// (universities, seeded entities) from acquiring foreign-country parents —
// name tokens like "Asia", "Africa", or "Island" otherwise match dozens of
// countries whose keyword lists include continent names (§05 fallback
// matcher is only meant for parentless custom spaces).
func (s *Service) LinkSpaceToPrimarySpaces(ctx context.Context, spaceID pgtype.UUID, name, geoCode string) (pgtype.UUID, []pgtype.UUID, error) {
	geoCode = strings.TrimSpace(geoCode)
	if geoCode == "" {
		return s.linkByKeywords(ctx, name)
	}

	return s.linkGeoScoped(ctx, name, geoCode)
}

// linkByKeywords is the legacy unscoped path — every keyword match becomes a
// junction parent, most-specific first. Used when no geo_code anchors the
// space to a country.
func (s *Service) linkByKeywords(ctx context.Context, name string) (pgtype.UUID, []pgtype.UUID, error) {
	keywords := extractSpaceKeywords(name)
	if len(keywords) == 0 {
		return pgtype.UUID{}, nil, nil
	}

	matches, err := s.FindSpacesByKeywords(ctx, keywords)
	if err != nil {
		return pgtype.UUID{}, nil, fmt.Errorf("finding primary spaces by keywords: %w", err)
	}

	if len(matches) == 0 {
		return pgtype.UUID{}, nil, nil
	}

	parentIDs := make([]pgtype.UUID, 0, len(matches))
	for _, m := range matches {
		parentIDs = append(parentIDs, m.ID)
	}

	return matches[0].ID, parentIDs, nil
}

// linkGeoScoped anchors parent selection to the geo_code country: the
// country space is always a parent, and keyword matches contribute only
// state/city ancestors inside that country's subtree. Falls back to the
// unscoped matcher when the geo_code resolves to no country space or no
// keywords extract.
func (s *Service) linkGeoScoped(ctx context.Context, name, geoCode string) (pgtype.UUID, []pgtype.UUID, error) {
	country, err := s.read.GetSpaceByGeoCode(ctx, &geoCode)
	if err != nil || !country.ID.Valid {
		return s.linkByKeywords(ctx, name)
	}

	keywords := extractSpaceKeywords(name)
	if len(keywords) == 0 {
		return country.ID, []pgtype.UUID{country.ID}, nil
	}

	matches, err := s.FindSpacesByKeywords(ctx, keywords)
	if err != nil {
		return pgtype.UUID{}, nil, fmt.Errorf("finding primary spaces by keywords: %w", err)
	}

	// Resolve each candidate's country ancestor; a candidate survives only
	// when it is the geo_code country itself or a state/city under it.
	candidateIDs := make([]pgtype.UUID, 0, len(matches))
	for _, m := range matches {
		candidateIDs = append(candidateIDs, m.ID)
	}

	inCountry := map[pgtype.UUID]bool{country.ID: true}

	if len(candidateIDs) > 0 {
		ancRows, err := s.read.GetSpaceCountryAncestorIDs(ctx, candidateIDs)
		if err != nil {
			return pgtype.UUID{}, nil, fmt.Errorf("resolving candidate country ancestors: %w", err)
		}

		for _, r := range ancRows {
			if r.CountryID == country.ID {
				inCountry[r.SpaceID] = true
			}
		}
	}

	parentIDs := []pgtype.UUID{country.ID}
	primary := country.ID

	for _, m := range matches {
		// Skip non-geo candidates outright (education/custom spaces are not
		// geo ancestors) and anything outside the geo_code country subtree.
		if m.ID == country.ID {
			continue
		}

		if m.Level != "state" && m.Level != "city" {
			continue
		}

		if !inCountry[m.ID] {
			continue
		}

		parentIDs = append(parentIDs, m.ID)
		// The first in-country state/city keyword hit is the most specific
		// match — a better primary parent than the country.
		if primary == country.ID {
			primary = m.ID
		}
	}

	return primary, parentIDs, nil
}

// SetSpaceParent updates a space's parent_id and links it to the given primary
// parent spaces in a single transaction.
func (s *Service) SetSpaceParent(ctx context.Context, spaceID, parentID pgtype.UUID, parentIDs []pgtype.UUID) error {
	return db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		if err := q.UpdateSpaceParentID(ctx, gen.UpdateSpaceParentIDParams{
			ID: spaceID,

			ParentID: parentID,
		}); err != nil {
			return fmt.Errorf("updating parent_id: %w", err)
		}

		for _, pid := range parentIDs {
			if err := q.AddParentSpace(ctx, gen.AddParentSpaceParams{
				SpaceID:       spaceID,
				ParentSpaceID: pid,
			}); err != nil {
				return fmt.Errorf("adding parent space: %w", err)
			}
		}

		return nil
	})
}

// UpdateSpace updates the mutable fields of a space, scoped to the platform.
func (s *Service) UpdateSpace(ctx context.Context, params gen.UpdateSpaceParams) (gen.UpdateSpaceRow, error) {
	// §80 wiki-only space types: force the restrictive axes regardless of
	// caller input — the space's type can't change on update, so the check
	// keys off the stored row's space_type_id. The row is also reused below
	// to detect envelope-relevant transitions for §126 provisioning.
	existing, existingErr := s.read.GetSpaceByID(ctx, params.ID)
	if existingErr == nil && s.IsWikiOnlyType(ctx, existing.SpaceTypeID) {
		params.Visibility = VisibilityPublic
		params.PostingPerm = PermAdmins
		params.ReplyingPerm = PermAdmins
		params.CommentingPerm = PermAdmins
		params.JoiningPerm = JoiningInvite
	}

	space, err := s.write.UpdateSpace(ctx, params)
	if err != nil {
		return gen.UpdateSpaceRow{}, fmt.Errorf("updating space: %w", err)
	}

	// Public/active gate mirrors the wiki anchor mint — a space that just
	// closed takes its pages' public thread pages down with it.
	s.dropThreadAnchorsIfClosed(ctx, space.ID)

	// §126: a private→public flip (or clearing federate_opt_out, or
	// reactivation) brings the space into the Group envelope — mint/revive
	// its actor. Only on an envelope-relevant transition so unrelated edits
	// don't hit the federation tables. Soft-fail.
	if space.Visibility == "public" && space.Level == LevelCustom && !space.FederateOptOut &&
		(existingErr != nil ||
			existing.Visibility != space.Visibility ||
			existing.Status != space.Status ||
			existing.FederateOptOut != space.FederateOptOut) {
		s.maybeProvisionGroupActor(ctx, space.ID)
	}

	return space, nil
}

// UpdateSpaceSlug updates only the slug of a space, scoped to the platform.
// The caller is responsible for mapping a unique-violation (pgcode 23505)
// to a 409. Ref: sections/39-space-types-university.md (admin slug rename).
func (s *Service) UpdateSpaceSlug(ctx context.Context, id pgtype.UUID, slug string) (gen.UpdateSpaceSlugRow, error) {
	slug = slugify(slug)
	if slug == "" {
		return gen.UpdateSpaceSlugRow{}, errors.New("slug is required")
	}
	space, err := s.write.UpdateSpaceSlug(ctx, gen.UpdateSpaceSlugParams{
		ID: id,

		Slug: slug,
	})
	if err != nil {
		return gen.UpdateSpaceSlugRow{}, fmt.Errorf("updating space slug: %w", err)
	}
	return space, nil
}

// UpdateSpaceKeywords updates only the keywords array on a space.
// Ref: sections/05-geo-first-space-system.md.
func (s *Service) UpdateSpaceKeywords(ctx context.Context, id pgtype.UUID, keywords []string) error {
	if err := s.write.UpdateSpaceKeywords(ctx, gen.UpdateSpaceKeywordsParams{
		Keywords: keywords,
		ID:       id,
	}); err != nil {
		return fmt.Errorf("updating space keywords: %w", err)
	}

	return nil
}

// GetSpaceKeywords returns the keywords array for a space.
func (s *Service) GetSpaceKeywords(ctx context.Context, id pgtype.UUID) ([]string, error) {
	return s.read.GetSpaceKeywords(ctx,
		id,
	)
}

// UpdateSpaceWikiContent updates only the wiki_content field of a space.
func (s *Service) UpdateSpaceWikiContent(ctx context.Context, spaceID pgtype.UUID, wikiContent []byte) (gen.UpdateSpaceRow, error) {
	// Load current space to preserve all other fields.
	space, err := s.read.GetSpaceByID(ctx, spaceID)
	if err != nil {
		return gen.UpdateSpaceRow{}, fmt.Errorf("getting space for wiki update: %w", err)
	}

	space.WikiContent = wikiContent

	updated, err := s.write.UpdateSpace(ctx, gen.UpdateSpaceParams{
		Name:           space.Name,
		Description:    space.Description,
		WikiContent:    wikiContent,
		GeoCode:        space.GeoCode,
		Visibility:     space.Visibility,
		PostingPerm:    space.PostingPerm,
		ReplyingPerm:   space.ReplyingPerm,
		CommentingPerm: space.CommentingPerm,
		JoiningPerm:    space.JoiningPerm,
		Status:         space.Status,
		ID:             spaceID,
	})
	if err != nil {
		return gen.UpdateSpaceRow{}, fmt.Errorf("updating wiki content: %w", err)
	}

	return updated, nil
}

// UpdateSpaceLogoMediaID updates only the logo_media_id field of a space.
// Used by the university:fetch_logo task (Section 39) to attach a downloaded
// university logo to its space.
func (s *Service) UpdateSpaceLogoMediaID(ctx context.Context, params gen.UpdateSpaceLogoMediaIDParams) (gen.UpdateSpaceLogoMediaIDRow, error) {
	space, err := s.write.UpdateSpaceLogoMediaID(ctx, params)
	if err != nil {
		return gen.UpdateSpaceLogoMediaIDRow{}, fmt.Errorf("updating space logo_media_id: %w", err)
	}

	return space, nil
}

// UpdateSpaceHeaderImageID updates only the header_image_id field of a space.
// Used by the space settings UI to attach a banner image to a space.
func (s *Service) UpdateSpaceHeaderImageID(ctx context.Context, params gen.UpdateSpaceHeaderImageIDParams) (gen.UpdateSpaceHeaderImageIDRow, error) {
	space, err := s.write.UpdateSpaceHeaderImageID(ctx, params)
	if err != nil {
		return gen.UpdateSpaceHeaderImageIDRow{}, fmt.Errorf("updating space header_image_id: %w", err)
	}

	return space, nil
}

// DeleteSpace deletes a space, scoped to the platform. Follow rows
// targeting the space are removed so users' following lists cannot dangle.
func (s *Service) DeleteSpace(ctx context.Context, id pgtype.UUID) error {
	if err := s.write.DeleteSpace(ctx,
		id,
	); err != nil {
		return fmt.Errorf("deleting space: %w", err)
	}

	if err := s.write.DeleteFollowsByEntity(ctx, gen.DeleteFollowsByEntityParams{
		EntityType: "space",
		EntityID:   id,
	}); err != nil {
		return fmt.Errorf("deleting space follows: %w", err)
	}

	if s.followInv != nil {
		s.followInv(ctx, "space", id)
	}

	// A deleted space takes the /thread pages bound to it — wiki pages and
	// content filed under it — same as a visibility/status closure.
	s.dropThreadAnchorsIfClosed(ctx, id)

	return nil
}

// HardDeleteSpace permanently removes a soft-deleted space (admin
// ?force=true). Space-owned children cascade via ON DELETE CASCADE; child
// spaces are independent entities and must be deleted first (ErrInUse).
// Returns pgx.ErrNoRows when missing and errpkg.ErrNotDeleted while live.
func (s *Service) HardDeleteSpace(ctx context.Context, id pgtype.UUID) error {
	affected, err := s.write.HardDeleteSpace(ctx, id)
	if err != nil {
		return fmt.Errorf("hard deleting space: %w", err)
	}

	if affected > 0 {
		if err := s.write.DeleteFollowsByEntity(ctx, gen.DeleteFollowsByEntityParams{
			EntityType: "space",
			EntityID:   id,
		}); err != nil {
			return fmt.Errorf("deleting space follows: %w", err)
		}

		if s.followInv != nil {
			s.followInv(ctx, "space", id)
		}
	}

	if affected == 0 {
		exists, err := s.read.SpaceExists(ctx, id)
		if err != nil {
			return fmt.Errorf("check space exists: %w", err)
		}

		if !exists {
			return pgx.ErrNoRows
		}

		hasChildren, err := s.read.SpaceHasChildSpaces(ctx, id)
		if err != nil {
			return fmt.Errorf("check space children: %w", err)
		}

		if hasChildren {
			return errpkg.ErrInUse
		}

		return errpkg.ErrNotDeleted
	}

	return nil
}

// member_count is maintained by trg_space_member_count (migration 000967):
// every space_members INSERT/DELETE/status change adjusts the counter in the
// same transaction, so no IncrementSpaceCount service method exists.

// ---------------------------------------------------------------------------
// Space Rules
// ---------------------------------------------------------------------------

// ListSpaceRules returns every rule belonging to the given space, ordered by
// position then creation time.
func (s *Service) ListSpaceRules(ctx context.Context, spaceID pgtype.UUID) ([]gen.SpaceRule, error) {
	rules, err := s.read.ListSpaceRulesBySpace(ctx, spaceID)
	if err != nil {
		return nil, fmt.Errorf("listing space rules: %w", err)
	}

	return rules, nil
}

// CreateSpaceRule adds a new rule to a space.
func (s *Service) CreateSpaceRule(ctx context.Context, params gen.CreateSpaceRuleParams) (gen.SpaceRule, error) {
	rule, err := s.write.CreateSpaceRule(ctx, params)
	if err != nil {
		return gen.SpaceRule{}, fmt.Errorf("creating space rule: %w", err)
	}

	return rule, nil
}

// UpdateSpaceRule updates the title, body, and position of a rule, identified
// by both rule ID and space ID.
func (s *Service) UpdateSpaceRule(ctx context.Context, params gen.UpdateSpaceRuleParams) (gen.SpaceRule, error) {
	rule, err := s.write.UpdateSpaceRule(ctx, params)
	if err != nil {
		return gen.SpaceRule{}, fmt.Errorf("updating space rule: %w", err)
	}

	return rule, nil
}

// DeleteSpaceRule removes a rule from a space, identified by both rule ID
// and space ID.
func (s *Service) DeleteSpaceRule(ctx context.Context, id, spaceID pgtype.UUID) error {
	if err := s.write.DeleteSpaceRule(ctx, gen.DeleteSpaceRuleParams{
		ID:      id,
		SpaceID: spaceID,
	}); err != nil {
		return fmt.Errorf("deleting space rule: %w", err)
	}

	return nil
}

// ---------------------------------------------------------------------------
// Space Members
// ---------------------------------------------------------------------------

// IsMember returns true if the user is a member of the space.
func (s *Service) IsMember(ctx context.Context, spaceID, userID pgtype.UUID) (bool, error) {
	isMember, err := s.read.CheckSpaceMembership(ctx, gen.CheckSpaceMembershipParams{
		SpaceID: spaceID,
		UserID:  userID,
	})
	if err != nil {
		return false, fmt.Errorf("checking space membership: %w", err)
	}

	return isMember, nil
}

// IsOwner returns true if the user is the owner (role='owner') of the space.
func (s *Service) IsOwner(ctx context.Context, spaceID, userID pgtype.UUID) (bool, error) {
	isOwner, err := s.read.CheckSpaceOwnership(ctx, gen.CheckSpaceOwnershipParams{
		SpaceID: spaceID,
		UserID:  userID,
	})
	if err != nil {
		return false, fmt.Errorf("checking space ownership: %w", err)
	}

	return isOwner, nil
}

// VerifySpace marks a space verified (admin grant, POST
// /admin/spaces/{id}/verify) and emits the space.verified webhook event
// (Section 12). adminID is the administrator who granted the badge; vtype is
// the space-scope taxonomy value (official|community|organization seeds) —
// nil preserves any existing value.
// Ref: sections/07-organization-profiles-claim-ownership.md (Verification Requests).
func (s *Service) VerifySpace(ctx context.Context, id, adminID pgtype.UUID, vtype *string) error {
	space, err := s.read.GetSpaceByID(ctx, id)
	if err != nil {
		return fmt.Errorf("fetching space for verify: %w", err)
	}

	rows, err := s.write.VerifySpace(ctx, gen.VerifySpaceParams{ID: id, VerificationType: vtype})
	if err != nil {
		return fmt.Errorf("verifying space: %w", err)
	}
	if rows == 0 {
		// Already in the requested state (or a concurrent grant won the
		// race) — the UPDATE's atomic predicate is the authority, not the
		// possibly-stale replica read above. Skip the email/webhook.
		return nil
	}

	// §07: the spaces index carries verified/verification_type — resync so
	// search results reflect the badge grant immediately.
	s.EnqueueSearchIndex(ctx, id, "index")

	// Effective type = supplied value, else what the COALESCE preserved —
	// the payload must not claim null while the row keeps its type.
	effectiveType := vtype
	if effectiveType == nil {
		effectiveType = space.VerificationType
	}

	s.emitWebhook(ctx, "space.verified", map[string]any{
		"space_id":          id,
		"name":              space.Name,
		"verification_type": effectiveType,
		"verified_by":       adminID,
	})

	// Notify the space owner the badge was granted — §07 parity with the
	// user/org grant emails (fire-and-forget, Rule 8).
	s.enqueueVerifyEmail(ctx, id, space.Name, space.Slug, "space_verification_granted",
		fmt.Sprintf("%s has been verified on %s", space.Name, brand.Get()),
		"Your space \""+space.Name+"\" has been verified — the badge is now shown publicly on the space.\n")

	return nil
}

// UnverifySpace revokes a space's verification badge, clears its type, and
// emits the space.unverified webhook event (Section 12).
// Ref: sections/07-organization-profiles-claim-ownership.md (Verification Requests).
func (s *Service) UnverifySpace(ctx context.Context, id, adminID pgtype.UUID) error {
	// Existence check — the UPDATE matches 0 rows on a missing/deleted id,
	// which would otherwise emit space.unverified for a phantom space.
	space, err := s.read.GetSpaceByID(ctx, id)
	if err != nil {
		return fmt.Errorf("fetching space for unverify: %w", err)
	}

	rows, err := s.write.UnverifySpace(ctx, id)
	if err != nil {
		return fmt.Errorf("unverifying space: %w", err)
	}
	if rows == 0 {
		// Already unverified — the UPDATE's AND verified predicate is the
		// atomic authority (a stale replica could show verified=false while
		// the primary still holds the badge). Skip the webhook/email.
		return nil
	}

	s.EnqueueSearchIndex(ctx, id, "index")

	s.emitWebhook(ctx, "space.unverified", map[string]any{
		"space_id":      id,
		"name":          space.Name,
		"unverified_by": adminID,
	})

	// Notify the space owner the badge was revoked — §07 parity with
	// verification_revoked (fire-and-forget, Rule 8).
	s.enqueueVerifyEmail(ctx, id, space.Name, space.Slug, "space_verification_revoked",
		fmt.Sprintf("Verification removed from %s on %s", space.Name, brand.Get()),
		"The verification badge on your space \""+space.Name+"\" has been removed by our review team.\n")

	return nil
}

// Join adds the user as a member of the space.
func (s *Service) Join(ctx context.Context, spaceID, userID pgtype.UUID) error {
	if _, err := s.write.AddSpaceMember(ctx, gen.AddSpaceMemberParams{
		SpaceID: spaceID,
		UserID:  userID,
	}); err != nil {
		return fmt.Errorf("adding space member: %w", err)
	}

	// §64: record the space.joined activity so badge/challenge triggers
	// (e.g. space_explorer) can fire. Reference is per (space, joiner) —
	// activity_events dedupes globally on (activity_key, reference), so the
	// user must be embedded or only the first member of each space records
	// the event. Leave/rejoin cycles still dedupe per user.
	s.emitActivity(ctx, userID, wallet.ActivityKeySpaceJoined, "space:"+spaceID.String()+":"+userID.String(), nil)

	return nil
}

// JoinPending submits a pending join request for spaces with
// joining_perm='request' (Section 05 lines 358-360, BUG-004). The row is
// inserted with status='pending' and must be approved by an admin before the
// user is considered a member.
func (s *Service) JoinPending(ctx context.Context, spaceID, userID pgtype.UUID) error {
	if err := s.write.AddSpaceMemberPending(ctx, gen.AddSpaceMemberPendingParams{
		SpaceID: spaceID,
		UserID:  userID,
	}); err != nil {
		return fmt.Errorf("adding pending space member: %w", err)
	}

	return nil
}

// AddOwner inserts the creator as the space owner (role='owner') so they can
// exercise the space_owner moderator-assignment path (Section 05 lines
// 198-224, BUG-001).
func (s *Service) AddOwner(ctx context.Context, spaceID, userID pgtype.UUID) error {
	if err := s.write.AddSpaceOwner(ctx, gen.AddSpaceOwnerParams{
		SpaceID: spaceID,
		UserID:  userID,
	}); err != nil {
		return fmt.Errorf("adding space owner: %w", err)
	}

	return nil
}

// Leave removes the user from the space. SPACES-017: the sole owner cannot
// leave — an ownerless space can never gain moderators (assignment is
// owner-gated) nor be deleted (owner-only, 0-member rule). The owner must
// delete the space or have a platform admin (spaces.moderate.any /
// spaces.delete) intervene.
func (s *Service) Leave(ctx context.Context, spaceID, userID pgtype.UUID) error {
	isOwner, err := s.read.CheckSpaceOwnership(ctx, gen.CheckSpaceOwnershipParams{
		SpaceID: spaceID,
		UserID:  userID,
	})
	if err != nil {
		return fmt.Errorf("checking space ownership: %w", err)
	}

	if isOwner {
		owners, err := s.read.CountSpaceOwners(ctx, spaceID)
		if err != nil {
			return fmt.Errorf("counting space owners: %w", err)
		}
		if owners <= 1 {
			return fmt.Errorf("%w: the sole owner cannot leave their space — delete it or ask a platform admin to take over", errpkg.ErrForbidden)
		}
	}

	if err := s.write.RemoveSpaceMember(ctx, gen.RemoveSpaceMemberParams{
		SpaceID: spaceID,
		UserID:  userID,
	}); err != nil {
		return fmt.Errorf("removing space member: %w", err)
	}

	return nil
}

// CountMembers returns the number of members in the space.
func (s *Service) CountMembers(ctx context.Context, spaceID pgtype.UUID) (int64, error) {
	count, err := s.read.CountSpaceMembers(ctx,
		spaceID,
	)
	if err != nil {
		return 0, fmt.Errorf("counting space members: %w", err)
	}

	return count, nil
}

// SpaceStat contains live member, post and follower counts for a space.
type SpaceStat struct {
	MemberCount   int32
	PostCount     int32
	FollowerCount int32
	// DiscussionCount counts published forum-thread contents in the space —
	// shown as the "Discussions" stat on space/university detail pages.
	DiscussionCount int32
}

// CountSpaceStats returns live member, post and follower counts for a set of
// spaces. Counts are computed from the authoritative tables rather than the
// denormalised columns, which can drift (e.g. negative member_count).
// gatedTypes carries the content_types hidden for this caller (§42) so
// post/discussion counts exclude feature-flagged rows.
func (s *Service) CountSpaceStats(ctx context.Context, spaceIDs []pgtype.UUID, gatedTypes []string) (map[string]SpaceStat, error) {
	if len(spaceIDs) == 0 {
		return map[string]SpaceStat{}, nil
	}

	rows, err := s.read.CountSpaceStats(ctx, gen.CountSpaceStatsParams{
		SpaceIds:   spaceIDs,
		GatedTypes: gatedTypes,
	})
	if err != nil {
		return nil, fmt.Errorf("counting space stats: %w", err)
	}

	stats := make(map[string]SpaceStat, len(rows))
	for _, r := range rows {
		stats[r.ID.String()] = SpaceStat{
			MemberCount:     r.MemberCount,
			PostCount:       r.PostCount,
			FollowerCount:   r.FollowerCount,
			DiscussionCount: r.DiscussionCount,
		}
	}

	return stats, nil
}

// ListSpaceMemberAvatars returns up to perSpace latest approved members'
// avatar URLs per space — the /spaces directory card's avatar stack (§05
// hub-redesign). One batched query per page of spaces. viewerID carries
// the roster's profile_visibility/user_blocks gates (BLK-006); pass an
// invalid UUID for guests.
func (s *Service) ListSpaceMemberAvatars(ctx context.Context, viewerID pgtype.UUID, spaceIDs []pgtype.UUID, perSpace int32) (map[string][]string, error) {
	out := make(map[string][]string, len(spaceIDs))
	if len(spaceIDs) == 0 {
		return out, nil
	}
	if perSpace <= 0 || perSpace > 20 {
		perSpace = 4
	}

	rows, err := s.read.ListSpaceMemberAvatarBatch(ctx, gen.ListSpaceMemberAvatarBatchParams{
		ViewerID: viewerID,
		SpaceIds: spaceIDs,
		PerSpace: perSpace,
	})
	if err != nil {
		return nil, fmt.Errorf("listing space member avatars: %w", err)
	}

	for _, r := range rows {
		out[r.SpaceID.String()] = r.Avatars
	}

	return out, nil
}

// CountUpcomingSpaceEvents returns published, upcoming calendar entry
// counts per space — the directory card's "Upcoming events" stat row (§05
// hub-redesign).
func (s *Service) CountUpcomingSpaceEvents(ctx context.Context, spaceIDs []pgtype.UUID) (map[string]int32, error) {
	out := make(map[string]int32, len(spaceIDs))
	if len(spaceIDs) == 0 {
		return out, nil
	}

	rows, err := s.read.CountUpcomingSpaceEvents(ctx, spaceIDs)
	if err != nil {
		return nil, fmt.Errorf("counting upcoming space events: %w", err)
	}

	for _, r := range rows {
		out[r.SpaceID.String()] = r.UpcomingCount
	}

	return out, nil
}

// SpaceMemberRow represents a space member with user profile information.
type SpaceMemberRow struct {
	UserID           pgtype.UUID        `json:"user_id"`
	Username         string             `json:"username"`
	DisplayName      *string            `json:"display_name"`
	AvatarURL        *string            `json:"avatar_url"`
	Verified         bool               `json:"verified"`
	VerificationType *string            `json:"verification_type"`
	JoinedAt         pgtype.Timestamptz `json:"joined_at"`
}

// ListMembers returns paginated members of a space with user profile data.
// viewerID filters mutually-blocked members (BLK-006); invalid = unfiltered.
func (s *Service) ListMembers(ctx context.Context, viewerID, spaceID pgtype.UUID, limit, offset int32) ([]SpaceMemberRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	rows, err := s.read.ListSpaceMembersWithProfile(ctx, gen.ListSpaceMembersWithProfileParams{
		SpaceID:  spaceID,
		ViewerID: viewerID,

		PageLimit:  limit,
		PageOffset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing space members: %w", err)
	}

	members := make([]SpaceMemberRow, 0, len(rows))

	for _, r := range rows {
		members = append(members, SpaceMemberRow{
			UserID:           r.UserID,
			Username:         r.Username,
			DisplayName:      r.DisplayName,
			AvatarURL:        r.AvatarUrl,
			Verified:         r.Verified,
			VerificationType: r.VerificationType,
			JoinedAt:         r.JoinedAt,
		})
	}

	return members, nil
}

// ---------------------------------------------------------------------------
// Space Moderators
// ---------------------------------------------------------------------------

// AssignModerator adds a user as a moderator of the space. Duplicate
// assignments are silently ignored via ON CONFLICT DO NOTHING.
func (s *Service) AssignModerator(ctx context.Context, params gen.AssignSpaceModeratorParams) error {
	if err := s.write.AssignSpaceModerator(ctx, params); err != nil {
		return fmt.Errorf("assigning space moderator: %w", err)
	}

	// space_moderators insert → invalidate the target user's permission cache
	// (Rule 6). Failure to invalidate is non-fatal: the cache entry expires.
	if err := rbac.InvalidatePermCache(ctx, s.vk, params.UserID); err != nil {
		slog.WarnContext(ctx, "perm cache invalidation failed after moderator assign",
			"user_id", params.UserID.String(), "error", err)
	}

	return nil
}

// RemoveModerator removes a user from the space moderator list.
// SPACES-015: platform-scoped for defense-in-depth.
func (s *Service) RemoveModerator(ctx context.Context, spaceID, userID pgtype.UUID) error {
	if err := s.write.RemoveSpaceModerator(ctx, gen.RemoveSpaceModeratorParams{
		SpaceID: spaceID,
		UserID:  userID,
	}); err != nil {
		return fmt.Errorf("removing space moderator: %w", err)
	}

	// space_moderators delete → invalidate the target user's permission cache
	// (Rule 6). Failure to invalidate is non-fatal: the cache entry expires.
	if err := rbac.InvalidatePermCache(ctx, s.vk, userID); err != nil {
		slog.WarnContext(ctx, "perm cache invalidation failed after moderator removal",
			"user_id", userID.String(), "error", err)
	}

	return nil
}

// UserExists reports whether a user id resolves to a live account —
// the invitee check for POST /spaces/{slug}/invites' user_id path (a
// non-existent id would otherwise fail the FK on insert; a deleted
// account shouldn't receive invites).
func (s *Service) UserExists(ctx context.Context, userID pgtype.UUID) (bool, error) {
	row, err := s.read.GetUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("getting user by id: %w", err)
	}
	return row.Status != "deleted", nil
}

// GetUserIDByUsername resolves a username to a user ID within the platform.
// Uses the sqlc-generated GetUserByUsername query (Rule 2 — no raw SQL).
func (s *Service) GetUserIDByUsername(ctx context.Context, username string) (pgtype.UUID, error) {
	row, err := s.read.GetUserByUsername(ctx,

		username,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, errors.New("user not found")
		}

		return pgtype.UUID{}, fmt.Errorf("resolving username: %w", err)
	}
	// GetUserByUsername selects `COALESCE(up.id, gen_random_uuid()) AS id`
	// (the user_profiles row id — or a random UUID when no profile exists)
	// alongside `u.id AS user_id`. The caller needs the USERS table id, which
	// is row.UserID; returning row.ID here would insert a profile id (or a
	// non-existent random UUID) into space_moderators.user_id and trip the
	// FK-to-users(id) constraint.
	return row.UserID, nil
}

// GetSpaceByID returns a space by its ID within the platform.
func (s *Service) GetSpaceByID(ctx context.Context, id pgtype.UUID) (gen.GetSpaceByIDRow, error) {
	return s.read.GetSpaceByID(ctx, id)
}

// ListModerators returns every moderator assigned to the given space,
// including their username and display name.
// SPACES-015: platform-scoped for defense-in-depth.
func (s *Service) ListModerators(ctx context.Context, spaceID pgtype.UUID) ([]gen.ListSpaceModeratorsRow, error) {
	mods, err := s.read.ListSpaceModerators(ctx,
		spaceID,
	)
	if err != nil {
		return nil, fmt.Errorf("listing space moderators: %w", err)
	}

	return mods, nil
}

// IsModerator returns true if the user is a moderator of the space.
// SPACES-015: platform-scoped for defense-in-depth.
func (s *Service) IsModerator(ctx context.Context, spaceID, userID pgtype.UUID) (bool, error) {
	_, err := s.read.GetSpaceModerator(ctx, gen.GetSpaceModeratorParams{
		SpaceID: spaceID,
		UserID:  userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}

		return false, fmt.Errorf("checking space moderator: %w", err)
	}

	return true, nil
}

// CanManageSpace returns true if the user may manage the space — i.e. is the
// space owner (role='owner' in space_members) or an assigned moderator
// (space_moderators). Used to gate the space analytics dashboard
// (GET /spaces/{id}/analytics, [auth, space-admin] per JEOS §215) so guests
// and non-admin members receive 403 analytics_forbidden.
func (s *Service) CanManageSpace(ctx context.Context, spaceID, userID pgtype.UUID) (bool, error) {
	isOwner, err := s.read.CheckSpaceOwnership(ctx, gen.CheckSpaceOwnershipParams{
		SpaceID: spaceID,
		UserID:  userID,
	})
	if err != nil {
		return false, fmt.Errorf("checking space ownership: %w", err)
	}

	if isOwner {
		return true, nil
	}

	isMod, err := s.IsModerator(ctx, spaceID, userID)
	if err != nil {
		return false, err
	}

	return isMod, nil
}

// ---------------------------------------------------------------------------
// Space Parent Spaces (Many-to-Many Hierarchy)
// ---------------------------------------------------------------------------

// AddParentSpace links a space to a parent space via the junction table.
// The self-reference check is enforced at the database level (CHECK constraint).
func (s *Service) AddParentSpace(ctx context.Context, spaceID, parentSpaceID pgtype.UUID) error {
	if err := s.write.AddParentSpace(ctx, gen.AddParentSpaceParams{
		SpaceID:       spaceID,
		ParentSpaceID: parentSpaceID,
	}); err != nil {
		return fmt.Errorf("adding parent space: %w", err)
	}

	return nil
}

// RemoveParentSpace unlinks a space from a parent space.
func (s *Service) RemoveParentSpace(ctx context.Context, spaceID, parentSpaceID pgtype.UUID) error {
	if err := s.write.RemoveParentSpace(ctx, gen.RemoveParentSpaceParams{
		SpaceID:       spaceID,
		ParentSpaceID: parentSpaceID,
	}); err != nil {
		return fmt.Errorf("removing parent space: %w", err)
	}

	return nil
}

// GetParentSpaces returns every parent space for the given space, resolved
// through the junction table and scoped to the platform.
func (s *Service) GetParentSpaces(ctx context.Context, spaceID pgtype.UUID) ([]gen.GetParentSpacesBySpaceIDRow, error) {
	spaces, err := s.read.GetParentSpacesBySpaceID(ctx,
		spaceID,
	)
	if err != nil {
		return nil, fmt.Errorf("querying parent spaces: %w", err)
	}

	return spaces, nil
}

// GetChildSpaces returns every child space for the given space, resolved
// through the junction table and scoped to the platform.
func (s *Service) GetChildSpaces(ctx context.Context, spaceID pgtype.UUID) ([]gen.GetChildSpacesByParentIDRow, error) {
	spaces, err := s.read.GetChildSpacesByParentID(ctx,
		spaceID,
	)
	if err != nil {
		return nil, fmt.Errorf("querying child spaces: %w", err)
	}

	return spaces, nil
}

// ReorderPinned atomically updates the position of each pinned content in the
// given order. All updates run in a single transaction so a mid-loop failure
// rolls back the entire reorder (BUG-007 fix, §6.2 transaction boundary).
func (s *Service) ReorderPinned(ctx context.Context, spaceID pgtype.UUID, contentIDs []pgtype.UUID) error {
	tx, err := s.db.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning reorder transaction: %w", err)
	}
	defer tx.Rollback(ctx) // no-op after commit

	q := gen.New(tx)
	for i, contentID := range contentIDs {
		if err := q.UpdateSpacePinPosition(ctx, gen.UpdateSpacePinPositionParams{
			SpaceID:   spaceID,
			ContentID: contentID,
			Position:  int32(i), // #nosec
		}); err != nil {
			return fmt.Errorf("updating pin position %d: %w", i, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("committing reorder: %w", err)
	}

	return nil
}

// SpaceAnalyticsSummary holds the aggregate counts returned by
// GetSpaceAnalytics in a single round-trip (BUG-020).
type SpaceAnalyticsSummary struct {
	MemberCount   int
	ContentCount  int
	ViewCount     int
	FollowerCount int
	PostsLast30d  int
}

// GetSpaceAnalyticsSummary returns member/content/view/follower counts and
// the last-30-days post volume for a space in a single SQL query instead of
// sequential ones (BUG-020).
func (s *Service) GetSpaceAnalyticsSummary(ctx context.Context, spaceID pgtype.UUID) (SpaceAnalyticsSummary, error) {
	row, err := s.read.GetSpaceAnalyticsSummary(ctx,
		spaceID,
	)
	if err != nil {
		return SpaceAnalyticsSummary{}, fmt.Errorf("getting space analytics summary: %w", err)
	}

	return SpaceAnalyticsSummary{
		MemberCount:   int(row.MemberCount),
		ContentCount:  int(row.ContentCount),
		ViewCount:     int(row.ViewCount),
		FollowerCount: int(row.FollowerCount),
		PostsLast30d:  int(row.PostsLast30d),
	}, nil
}

// SpaceIndexSignals returns the §43 sitemap quality counters for one space:
// member/post counts from the denormalized columns (same source the spaces
// sitemap uses) plus forum and solved-question counts from published public
// content joined to forum_threads.
func (s *Service) SpaceIndexSignals(ctx context.Context, spaceID pgtype.UUID) (members, posts, forums, questions int, err error) {
	row, err := s.read.GetSpaceIndexSignals(ctx, spaceID)
	if err != nil {
		return 0, 0, 0, 0, fmt.Errorf("spaces: index signals: %w", err)
	}

	return int(row.MemberCount), int(row.PostCount), int(row.ForumCount), int(row.QuestionCount), nil
}

// ---------------------------------------------------------------------------
// Space Contributors (§05 hub-redesign amendment — "Top contributors" card)
// ---------------------------------------------------------------------------

// ListSpaceContributors returns the top contributors to a space — authors
// of published contents, non-anonymous forum threads, and approved wiki
// revisions grouped by author and ordered by contribution count.
func (s *Service) ListSpaceContributors(ctx context.Context, spaceID pgtype.UUID, limit int32) ([]gen.ListSpaceContributorsRow, error) {
	if limit <= 0 || limit > 50 {
		limit = 5
	}
	rows, err := s.read.ListSpaceContributors(ctx, gen.ListSpaceContributorsParams{
		SpaceID:   spaceID,
		PageLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("listing space contributors: %w", err)
	}
	return rows, nil
}

// ---------------------------------------------------------------------------
// Space Invites (§05 hub-redesign amendment — custom spaces only)
// ---------------------------------------------------------------------------

// CreateSpaceInvite records a pending member→user invite. The caller-side
// checks (member inviter, custom space, invitee not a member, no pending
// dupe) happen in the handler — this is the raw insert.
func (s *Service) CreateSpaceInvite(ctx context.Context, spaceID, inviterID, inviteeID pgtype.UUID) (gen.SpaceInvite, error) {
	row, err := s.write.CreateSpaceInvite(ctx, gen.CreateSpaceInviteParams{
		SpaceID:   spaceID,
		InviterID: inviterID,
		InviteeID: inviteeID,
	})
	if err != nil {
		return gen.SpaceInvite{}, fmt.Errorf("creating space invite: %w", err)
	}
	return row, nil
}

// GetPendingSpaceInvite returns the pending invite for (space, invitee) —
// pgx.ErrNoRows maps to found=false so callers can branch without importing
// pgx.
func (s *Service) GetPendingSpaceInvite(ctx context.Context, spaceID, inviteeID pgtype.UUID) (gen.SpaceInvite, bool, error) {
	row, err := s.read.GetPendingSpaceInvite(ctx, gen.GetPendingSpaceInviteParams{
		SpaceID:   spaceID,
		InviteeID: inviteeID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.SpaceInvite{}, false, nil
		}
		return gen.SpaceInvite{}, false, fmt.Errorf("getting pending space invite: %w", err)
	}
	return row, true, nil
}

// ListSpaceInvites returns pending invites on a space (owner/moderator view).
func (s *Service) ListSpaceInvites(ctx context.Context, spaceID pgtype.UUID, limit, offset int32) ([]gen.ListSpaceInvitesRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.read.ListSpaceInvites(ctx, gen.ListSpaceInvitesParams{
		SpaceID:    spaceID,
		PageLimit:  limit,
		PageOffset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing space invites: %w", err)
	}
	return rows, nil
}

// ListSpaceInvitesByInvitee returns a user's pending invites across spaces.
func (s *Service) ListSpaceInvitesByInvitee(ctx context.Context, inviteeID pgtype.UUID, limit, offset int32) ([]gen.ListSpaceInvitesByInviteeRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.read.ListSpaceInvitesByInvitee(ctx, gen.ListSpaceInvitesByInviteeParams{
		InviteeID:  inviteeID,
		PageLimit:  limit,
		PageOffset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing space invites by invitee: %w", err)
	}
	return rows, nil
}

// DeclineSpaceInvite flips a pending invite to 'declined' — invitee-scoped,
// so a caller can only decline their own invite. found=false means no
// pending invite for (id, invitee).
func (s *Service) DeclineSpaceInvite(ctx context.Context, id, inviteeID pgtype.UUID) (gen.SpaceInvite, bool, error) {
	row, err := s.write.DeclineSpaceInvite(ctx, gen.DeclineSpaceInviteParams{
		ID:        id,
		InviteeID: inviteeID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.SpaceInvite{}, false, nil
		}
		return gen.SpaceInvite{}, false, fmt.Errorf("declining space invite: %w", err)
	}
	return row, true, nil
}

// RevokeSpaceInvite flips a pending invite to 'revoked' — space-scoped so
// an admin of one space can't revoke another's. found=false means no
// pending invite for (id, space).
func (s *Service) RevokeSpaceInvite(ctx context.Context, id, spaceID pgtype.UUID) (gen.SpaceInvite, bool, error) {
	row, err := s.write.RevokeSpaceInvite(ctx, gen.RevokeSpaceInviteParams{
		ID:      id,
		SpaceID: spaceID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.SpaceInvite{}, false, nil
		}
		return gen.SpaceInvite{}, false, fmt.Errorf("revoking space invite: %w", err)
	}
	return row, true, nil
}

// ResolveSpaceInvite flips a pending invite to a terminal status
// ('accepted'|'declined'|'revoked'). found=false means the invite was not
// pending (already resolved or unknown id).
func (s *Service) ResolveSpaceInvite(ctx context.Context, id pgtype.UUID, status string) (gen.SpaceInvite, bool, error) {
	row, err := s.write.ResolveSpaceInvite(ctx, gen.ResolveSpaceInviteParams{
		ID:     id,
		Status: status,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.SpaceInvite{}, false, nil
		}
		return gen.SpaceInvite{}, false, fmt.Errorf("resolving space invite: %w", err)
	}
	return row, true, nil
}

// ListSpaceLeaders returns the space's leadership — owners first, then
// moderators — for the hub's "Space leaders" sidebar card.
func (s *Service) ListSpaceLeaders(ctx context.Context, spaceID pgtype.UUID, limit int32) ([]gen.ListSpaceLeadersRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	rows, err := s.read.ListSpaceLeaders(ctx, gen.ListSpaceLeadersParams{
		SpaceID:   spaceID,
		PageLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("listing space leaders: %w", err)
	}
	return rows, nil
}
