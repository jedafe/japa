package comparison

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/bots"
	"github.com/jedafe/japa/internal/comparison/resolver"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/media"
	"github.com/valkey-io/valkey-go"
	"golang.org/x/sync/errgroup"
)

// Depth values for comparison_content_metadata.
const (
	DepthQuick    = "quick"
	DepthDetailed = "detailed"
)

// JCEItemInput is an item passed by the JCE comparison picker.
type JCEItemInput struct {
	Title       string
	Description string
	TypeID      pgtype.UUID
	ImageID     pgtype.UUID
	GeoSpaceID  pgtype.UUID
	Position    int32
	ItemRef     []byte
}

// CreateJCEComparisonInput holds parameters for creating a quick or detailed comparison.
type CreateJCEComparisonInput struct {
	Title      string
	Body       string
	Slug       string
	Visibility string
	Status     string
	SpaceID    pgtype.UUID
	TypeID     pgtype.UUID
	Depth      string // 'quick' or 'detailed'
	Items      []JCEItemInput
	Dimensions []string
	// Sub-spec 6: dimension pool picks — mutually exclusive with Dimensions
	// and with each other. FieldIDs selects individual custom_fields across
	// the type's pool; GroupIDs selects whole pool groups.
	FieldIDs []string
	GroupIDs []string
	Config   []byte // JSON metadata config
	// Optional journey targeting for the backing content row — describes the
	// journey the comparison covers, not the author's (§14 Global Template
	// Literals / §71).
	JourneyStage  *string
	VisaRoute     *string
	SourceCountry *string
	TargetCountry *string
}

// JCEComparisonResult holds the result of creating a JCE comparison.
type JCEComparisonResult struct {
	ID pgtype.UUID `json:"id"`

	AuthorID   pgtype.UUID `json:"author_id"`
	Title      string      `json:"title"`
	Slug       string      `json:"slug"`
	Visibility string      `json:"visibility"`
	Status     string      `json:"status"`
	Depth      string      `json:"depth"`
	SpaceID    pgtype.UUID `json:"space_id"`
	// TypeID is the comparison type the content was created against — see
	// CreateComparisonResult.TypeID.
	TypeID pgtype.UUID `json:"type_id"`
}

// JCEComparison is the assembled detail view for the JCE API.
type JCEComparison struct {
	Content    gen.GetComparisonBySlugOrIDRow
	Metadata   gen.ComparisonContentMetadatum
	Items      []gen.ListComparisonItemsByContentRow
	Dimensions []gen.ListComparisonDimensionsByContentRow
	TypeSlug   string
}

// JCEComparisonFilter holds listing filters.
type JCEComparisonFilter struct {
	SpaceID pgtype.UUID
	// TypeIDs filters by comparison type (nil = no filter; one element =
	// legacy single-type filter). filter_type accepts a CSV of type slugs.
	TypeIDs    []pgtype.UUID
	Depth      string
	Status     string
	Visibility string
	Mine       bool
	UserID     pgtype.UUID
	Query      string
	Sort       string
	// ViewerID is the authenticated caller (invalid for anonymous) and
	// BypassAudience marks comparison.edit_any callers — together they drive
	// the SQL audience clause so private/draft/quick rows are only ever
	// listed to their owner or privileged viewers, members rows only to
	// authenticated users, regardless of caller-supplied filters.
	ViewerID       pgtype.UUID
	BypassAudience bool
	// Deleted selects the soft-delete view: "" = live only, "only" = deleted
	// only, "all" = both. Only settable by admin list paths — public callers
	// never populate it.
	Deleted string
	// FacetTypes requests per-type counts in meta.facets.types. FacetScope
	// restricts the counted type set (family pages pass member types);
	// nil/empty = all types.
	FacetTypes bool
	FacetScope []pgtype.UUID
	// FacetThemes requests per-field-group counts in meta.facets.themes.
	// Counts use FacetScope when set (family-wide), else TypeIDs.
	FacetThemes bool
	// ThemeGroupIds filters to comparisons whose live dimensions draw from
	// any of these field groups (theme checkboxes in the refine rail).
	ThemeGroupIds []pgtype.UUID
	// Previews hydrates ≤3-item card previews per row (batched queries plus
	// resolver calls). Only the public HTTP list sets this — admin and agent
	// callers strip rows and shouldn't pay the hydration cost.
	Previews bool
	Limit    int32
	Offset   int32
}

// JCETypeFacet is one row of meta.facets.types on GET /jce/comparisons.
type JCETypeFacet struct {
	TypeID string `json:"type_id"`
	Slug   string `json:"slug,omitempty"`
	Count  int32  `json:"count"`
}

// JCEThemeFacet is one row of meta.facets.themes on GET /jce/comparisons —
// a field group the comparisons' dimensions draw from. Label strips the
// "(scope)" suffix group names carry (e.g. "Cost of Living (city)").
type JCEThemeFacet struct {
	GroupID string `json:"group_id"`
	Slug    string `json:"slug"`
	Label   string `json:"label"`
	Count   int32  `json:"count"`
}

// JCEPreviewItem is a ≤3-item card preview embedded on list summaries.
// ImageURL is the header/cover visual (split banner); AvatarURL is the
// entity logo for the vs medallion — cards fall back to flag codes.
type JCEPreviewItem struct {
	Title       string `json:"title"`
	ImageURL    string `json:"image_url,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	GeoCode     string `json:"geo_code,omitempty"`
	CountryCode string `json:"country_code,omitempty"`
	ItemType    string `json:"item_type,omitempty"`
}

// JCEComparisonListItem wraps the list row with card previews. The embedded
// sqlc row's JSON fields stay flat — the payload is additive only.
type JCEComparisonListItem struct {
	gen.ListComparisonsWithFiltersRow
	PreviewItems []JCEPreviewItem `json:"preview_items,omitempty"`
}

// previewItemParts carries one resolved facet of a preview item; empty fields
// never overwrite values already set (explicit image/geo beats resolver data).
type previewItemParts struct {
	imageURL    string
	avatarURL   string
	geoCode     string
	countryCode string
	itemType    string
}

func mergePreviewItem(p *JCEPreviewItem, parts previewItemParts) {
	if p.ImageURL == "" {
		p.ImageURL = parts.imageURL
	}
	if p.AvatarURL == "" {
		p.AvatarURL = parts.avatarURL
	}
	if p.GeoCode == "" {
		p.GeoCode = parts.geoCode
	}
	if p.CountryCode == "" {
		p.CountryCode = parts.countryCode
	}
	if p.ItemType == "" {
		p.ItemType = parts.itemType
	}
}

// JCEComparisonListResult is the paged result of ListJCEComparisons.
type JCEComparisonListResult struct {
	Items           []JCEComparisonListItem
	Total           int32
	Page            int32
	Size            int32
	SortOptions     []string `json:"sort_options,omitempty"`
	PageSizeOptions []int32  `json:"page_size_options,omitempty"`
	TypeFacets      []JCETypeFacet
	ThemeFacets     []JCEThemeFacet
}

// createJCEContentAndMetadata creates the content row and the metadata row inside a transaction.
func (s *Service) createJCEContentAndMetadata(
	ctx context.Context,
	q *gen.Queries,
	userID pgtype.UUID,
	input CreateJCEComparisonInput,
) (gen.CreateContentRow, gen.ComparisonContentMetadatum, error) {
	if input.Title == "" {
		return gen.CreateContentRow{}, gen.ComparisonContentMetadatum{}, errors.New("title is required")
	}

	depth := input.Depth
	if depth == "" {
		depth = DepthQuick
	}

	if depth != DepthQuick && depth != DepthDetailed {
		return gen.CreateContentRow{}, gen.ComparisonContentMetadatum{}, errors.New("invalid comparison depth")
	}

	// Quick comparisons are always private, draft, and non-indexable.
	// Detailed comparisons may be public and indexable once published.
	// Callers may override visibility/status for detailed comparisons only.
	visibility := input.Visibility
	if visibility == "" {
		visibility = content.VisibilityPrivate
	}

	status := input.Status
	if status == "" {
		status = content.StatusDraft
	}

	if depth == DepthQuick {
		visibility = content.VisibilityPrivate
		status = content.StatusDraft
	}

	// §43: seo_indexable is derived, not toggled — detailed depth +
	// published + public + a body that meets the comparison word gate.
	// Quick comparisons fail the depth check by construction.
	seoIndexable := bots.ComparisonSeoIndexable(
		depth, status, visibility,
		len(strings.Fields(input.Body)), s.comparisonMinWords(ctx))

	config := input.Config
	if len(config) == 0 {
		config = []byte("{}")
	}

	metadata := gen.ComparisonContentMetadatum{
		ContentID: pgtype.UUID{Valid: false},

		Depth:          depth,
		PromotedFromID: pgtype.UUID{Valid: false},
		PromotedAt:     pgtype.Timestamptz{Valid: false},
		Config:         config,
	}

	// Infer the filing space when the caller did not pick one. Comparisons
	// are inherently geo-scoped (type configs carry scope chains targeting
	// geo spaces), so the modal item geo space wins; unscoped comparisons
	// fall back to the author's current geo space — the platform default
	// for viewer-scoped content. Without one of these, publishing fails
	// the content primary-space gate with ErrMissingPrimarySpace.
	var inferredGeoSpace pgtype.UUID
	if !input.SpaceID.Valid {
		inferredGeoSpace = modalItemGeoSpace(input.Items)
		if !inferredGeoSpace.Valid {
			if row, gerr := q.GetUserCurrentGeoSpace(ctx, userID); gerr == nil {
				inferredGeoSpace = row.CurrentGeoSpaceID
			}
		}
	}

	contentRow, err := s.contentSvc.CreateContentWithQueries(ctx, q, content.CreateContentInput{
		AuthorID:                 userID,
		SpaceID:                  input.SpaceID,
		GeoSpaceID:               inferredGeoSpace,
		ContentType:              content.TypeComparison,
		Title:                    input.Title,
		Slug:                     input.Slug,
		Body:                     input.Body,
		SeoIndexable:             seoIndexable,
		Status:                   status,
		Visibility:               visibility,
		JourneyStage:             input.JourneyStage,
		VisaRoute:                input.VisaRoute,
		SourceCountry:            input.SourceCountry,
		TargetCountry:            input.TargetCountry,
		ComparisonDepth:          depth,
		ComparisonConfig:         config,
		ComparisonPromotedFromID: metadata.PromotedFromID,
		ComparisonPromotedAt:     metadata.PromotedAt,
	})
	if err != nil {
		return gen.CreateContentRow{}, gen.ComparisonContentMetadatum{}, fmt.Errorf("creating comparison content: %w", err)
	}
	metadata.ContentID = contentRow.ID

	return contentRow, metadata, nil
}

// modalItemGeoSpace returns the most common valid geo space across the
// comparison's items. Ties and empty input yield an invalid UUID so the
// caller falls back to the author's own geo space.
func modalItemGeoSpace(items []JCEItemInput) pgtype.UUID {
	counts := map[[16]byte]int{}
	first := map[[16]byte]pgtype.UUID{}
	for _, it := range items {
		if !it.GeoSpaceID.Valid {
			continue
		}
		counts[it.GeoSpaceID.Bytes]++
		first[it.GeoSpaceID.Bytes] = it.GeoSpaceID
	}

	best, bestN := pgtype.UUID{}, 0
	for k, n := range counts {
		if n > bestN {
			bestN = n
			best = first[k]
		}
	}

	return best
}

// jceTypeConfig mirrors the JSONB config stored on comparison_type_definitions.
type jceTypeConfig struct {
	ItemRefTypes           []string `json:"item_ref_types"`
	DefaultItemRefType     string   `json:"default_item_ref_type"`
	AllowNestedComparisons bool     `json:"allow_nested_comparisons"`
	AllowedNestedTypes     []string `json:"allowed_nested_types"`
	MaxItemCount           int      `json:"max_item_count"`
	DefaultItemCount       int      `json:"default_item_count"`
	ScopeChain             []string `json:"scope_chain"`
	ContentType            string   `json:"content_type"`
}

func parseJCETypeConfig(b []byte) (jceTypeConfig, error) {
	var cfg jceTypeConfig
	if len(b) == 0 || string(b) == "{}" {
		return cfg, nil
	}

	if err := json.Unmarshal(b, &cfg); err != nil {
		return cfg, err
	}

	return cfg, nil
}

func sliceContains(ss []string, s string) bool {
	for _, v := range ss {
		if v == s {
			return true
		}
	}

	return false
}

// ErrNestedNotAllowed is returned when a comparison item nests another
// comparison whose type the parent type does not allow — distinct from a
// generic invalid input so the picker can render an inline hint naming the
// allowed nested types.
var ErrNestedNotAllowed = fmt.Errorf("%w: nested comparison type is not allowed", errpkg.ErrInvalid)

// defaultDailyComparisonLimits are the per-tier fallbacks for
// jce.comparisons.max_per_day.{tier} from the system-settings catalog.
// A negative value means unlimited.
var defaultDailyComparisonLimits = map[string]int{
	"regular":     5,
	"pro":         25,
	"business":    -1,
	"staff":       50,
	"admin":       100,
	"super_admin": -1,
}

// dailyComparisonCountKey returns the Valkey counter key tracking how many JCE
// comparisons a user has created today.
// Ref: conventions/valkey-keys-catalog.md — jc:jce:comparisons:created:{user_id}:{date}.
func dailyComparisonCountKey(userID pgtype.UUID) string {
	return fmt.Sprintf("jc:jce:comparisons:created:%s:%s", userID.String(), time.Now().UTC().Format("2006-01-02"))
}

// checkDailyComparisonLimit rejects creation once the caller reaches the
// per-tier daily quota (jce.comparisons.max_per_day.{tier}). A negative limit
// means unlimited. Fail-open on tier-resolution or Valkey errors so an outage
// cannot block creation — mirrors the ai agent daily-limit pattern.
func (s *Service) checkDailyComparisonLimit(ctx context.Context, userID pgtype.UUID) error {
	if s.vk == nil || s.tierResolver == nil || !userID.Valid {
		return nil
	}

	tier, err := s.tierResolver.ResolveUserTier(ctx, userID)
	if err != nil {
		slog.Warn("comparison: failed to resolve user tier for daily limit", "error", err)
		return nil
	}

	fallback := defaultDailyComparisonLimits["regular"]
	if d, ok := defaultDailyComparisonLimits[tier]; ok {
		fallback = d
	}

	limit := fallback
	if s.settingsSvc != nil {
		limit = s.settingsSvc.GetIntOr(ctx, "jce.comparisons.max_per_day."+tier, fallback)
	}

	if limit < 0 {
		return nil
	}

	count, err := s.vk.Get(ctx, dailyComparisonCountKey(userID)).Int64()
	if err != nil {
		return nil // missing counter or Valkey outage → fail-open
	}

	if count >= int64(limit) {
		return fmt.Errorf("%w: daily comparison limit reached (%d)", errpkg.ErrRateLimited, limit)
	}

	return nil
}

// recordDailyComparison increments the caller's daily comparison counter after
// a successful create. Best-effort: Valkey failures are logged, never returned.
func (s *Service) recordDailyComparison(ctx context.Context, userID pgtype.UUID) {
	if s.vk == nil || !userID.Valid {
		return
	}

	key := dailyComparisonCountKey(userID)

	count, err := s.vk.Incr(ctx, key).Result()
	if err != nil {
		slog.Warn("comparison: failed to increment daily comparison counter", "error", err)
		return
	}

	if count == 1 {
		if err := s.vk.Expire(ctx, key, 24*time.Hour).Err(); err != nil {
			slog.Warn("comparison: failed to set daily counter TTL", "error", err)
		}
	}
}

// CreateJCEComparison creates a quick or detailed JCE comparison.
func (s *Service) CreateJCEComparison(ctx context.Context, userID pgtype.UUID, input CreateJCEComparisonInput) (JCEComparisonResult, error) {
	var typeDef *gen.GetComparisonTypeByIDRow

	var typeCfg jceTypeConfig

	if input.TypeID.Valid {
		td, err := s.store.getComparisonTypeByID(ctx, input.TypeID)
		if err != nil {
			return JCEComparisonResult{}, fmt.Errorf("resolving comparison type: %w", err)
		}

		typeDef = &td

		cfg, cerr := parseJCETypeConfig(typeDef.Config)
		if cerr != nil {
			return JCEComparisonResult{}, fmt.Errorf("parsing comparison type config: %w", cerr)
		}

		typeCfg = cfg

		allowed, aerr := s.canCreateComparisonForType(ctx, input.TypeID, userID)
		if aerr != nil {
			return JCEComparisonResult{}, fmt.Errorf("checking comparison type access: %w", aerr)
		}

		if !allowed {
			return JCEComparisonResult{}, errpkg.ErrForbidden
		}
	}

	if typeCfg.MaxItemCount > 0 && len(input.Items) > typeCfg.MaxItemCount {
		return JCEComparisonResult{}, fmt.Errorf("%w: too many items (max %d)", errpkg.ErrInvalid, typeCfg.MaxItemCount)
	}

	var autoFields []dimensionField

	switch {
	case len(input.Dimensions) > 0 && (len(input.FieldIDs) > 0 || len(input.GroupIDs) > 0):
		return JCEComparisonResult{}, fmt.Errorf("%w: dimensions is mutually exclusive with field_ids/group_ids", errpkg.ErrInvalid)
	case len(input.FieldIDs) > 0 && len(input.GroupIDs) > 0:
		return JCEComparisonResult{}, fmt.Errorf("%w: field_ids and group_ids are mutually exclusive", errpkg.ErrInvalid)
	case len(input.FieldIDs) > 0:
		if !input.TypeID.Valid {
			return JCEComparisonResult{}, fmt.Errorf("%w: field_ids requires a comparison type", errpkg.ErrInvalid)
		}

		fields, ferr := s.poolFieldsByIDs(ctx, input.TypeID, input.FieldIDs)
		if ferr != nil {
			return JCEComparisonResult{}, ferr
		}

		autoFields = fields
	case len(input.GroupIDs) > 0:
		if !input.TypeID.Valid {
			return JCEComparisonResult{}, fmt.Errorf("%w: group_ids requires a comparison type", errpkg.ErrInvalid)
		}

		fields, ferr := s.poolFieldsByGroups(ctx, input.TypeID, input.GroupIDs)
		if ferr != nil {
			return JCEComparisonResult{}, ferr
		}

		autoFields = fields
	case len(input.Dimensions) == 0 && typeDef != nil && typeDef.FieldGroupID.Valid:
		fields, ferr := s.cfSvc.ListFieldsByGroup(ctx, typeDef.FieldGroupID)
		if ferr != nil {
			return JCEComparisonResult{}, fmt.Errorf("listing field-group fields: %w", ferr)
		}

		autoFields = dimensionFieldsFromGroup(filterFieldsByConfigSections(fields, typeDef.Config))
	}

	// Enforce the per-tier daily creation quota
	// (jce.comparisons.max_per_day.{tier}) before persisting.
	if err := s.checkDailyComparisonLimit(ctx, userID); err != nil {
		return JCEComparisonResult{}, err
	}

	// Collapse duplicate inputs before persisting so the store never inserts
	// multiple rows for the same logical item or dimension.
	input.Items = dedupeJCEItemInputs(input.Items)
	input.Dimensions = dedupeStringDimensions(input.Dimensions)

	result, err := db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (JCEComparisonResult, error) {
		return s.createJCEComparisonQ(ctx, q, userID, input, typeCfg, autoFields)
	})
	if err != nil {
		return JCEComparisonResult{}, err
	}

	s.recordDailyComparison(ctx, userID)

	return result, nil
}

// createJCEComparisonQ is the transaction-composable core of
// CreateJCEComparison: content row + metadata + items + dimensions through
// the caller's querier, so a new comparison type can commit in the same
// transaction as the comparison that uses it. input.TypeID must already
// name the type — pre-resolved, or the just-inserted row inside the
// composition.
func (s *Service) createJCEComparisonQ(ctx context.Context, q *gen.Queries, userID pgtype.UUID, input CreateJCEComparisonInput, typeCfg jceTypeConfig, autoFields []dimensionField) (JCEComparisonResult, error) {
	contentRow, metadata, err := s.createJCEContentAndMetadata(ctx, q, userID, input)
	if err != nil {
		return JCEComparisonResult{}, err
	}

	for i, item := range input.Items {
		resolved, err := s.resolveItemRef(ctx, item)
		if err != nil {
			return JCEComparisonResult{}, fmt.Errorf("resolving item ref %d: %w", i, err)
		}

		// Validate item_ref against the comparison type configuration.
		if resolved != nil {
			refType := resolved.Type
			if input.TypeID.Valid && len(typeCfg.ItemRefTypes) > 0 && !sliceContains(typeCfg.ItemRefTypes, refType) {
				return JCEComparisonResult{}, fmt.Errorf("%w: item_ref type %q is not allowed for this comparison type", errpkg.ErrInvalid, refType)
			}

			if refType == "comparison" {
				// feature.jce.nested_items (§30): nested item refs are an
				// opt-in sub-feature — the flag gates them globally before
				// the per-type AllowNestedComparisons check.
				if !s.flagOn(ctx, "feature.jce.nested_items") {
					return JCEComparisonResult{}, fmt.Errorf("%w: nested comparisons are disabled", ErrNestedNotAllowed)
				}

				if !typeCfg.AllowNestedComparisons {
					return JCEComparisonResult{}, fmt.Errorf("%w: nested comparisons are not enabled for this type", ErrNestedNotAllowed)
				}

				if len(typeCfg.AllowedNestedTypes) > 0 {
					nestedSlug, _ := resolved.Metadata["type_slug"].(string)
					if !sliceContains(typeCfg.AllowedNestedTypes, nestedSlug) {
						return JCEComparisonResult{}, fmt.Errorf("%w: nested comparison type %q is not allowed", ErrNestedNotAllowed, nestedSlug)
					}
				}
			}
		}

		title := item.Title
		if title == "" && resolved != nil {
			title = resolved.Title
		}

		if title == "" {
			continue
		}

		desc := toNullableString(item.Description)
		if desc == nil && resolved != nil && resolved.Description != "" {
			desc = &resolved.Description
		}

		itemTypeID := item.TypeID
		if !itemTypeID.Valid && input.TypeID.Valid {
			itemTypeID = input.TypeID
		}

		_, ierr := q.CreateComparisonItem(ctx, gen.CreateComparisonItemParams{
			ContentID: contentRow.ID,

			TypeID:      itemTypeID,
			Title:       title,
			Description: desc,
			ImageID:     item.ImageID,
			GeoSpaceID:  item.GeoSpaceID,
			Position:    toInt32(i),
			ItemRef:     item.ItemRef,
		})
		if ierr != nil {
			return JCEComparisonResult{}, fmt.Errorf("creating comparison item %d: %w", i, ierr)
		}
	}

	if autoFields != nil {
		for i, f := range autoFields {
			if f.Key == "" {
				continue
			}

			dimType := fieldToDimensionType(f.FieldType, f.Options)
			if dimType == "" {
				// Non-comparable composite (§80 Wiki Topic Pages — a
				// price_parts field with no usable primary_part).
				continue
			}

			_, derr := q.CreateComparisonDimension(ctx, gen.CreateComparisonDimensionParams{
				ContentID: contentRow.ID,

				TypeID:        input.TypeID,
				Label:         f.Label,
				DimensionType: dimType,
				Position:      toInt32(i),
				// §30 Sub-spec 5: link the dimension to its source field so
				// matrix cells can hydrate from entity field values.
				SourceFieldID: f.ID,
			})
			if derr != nil {
				return JCEComparisonResult{}, fmt.Errorf("auto-creating dimension %d: %w", i, derr)
			}
		}
	} else {
		for i, label := range input.Dimensions {
			if label == "" {
				continue
			}

			_, derr := q.CreateComparisonDimension(ctx, gen.CreateComparisonDimensionParams{
				ContentID: contentRow.ID,

				TypeID:        input.TypeID,
				Label:         label,
				DimensionType: DimensionTypeText,
				Position:      toInt32(i),
				SourceFieldID: pgtype.UUID{},
			})
			if derr != nil {
				return JCEComparisonResult{}, fmt.Errorf("creating comparison dimension %d: %w", i, derr)
			}
		}
	}

	return JCEComparisonResult{
		ID: contentRow.ID,

		AuthorID:   contentRow.AuthorID,
		Title:      contentRow.Title,
		Slug:       contentRow.Slug,
		Visibility: contentRow.Visibility,
		Status:     contentRow.Status,
		Depth:      metadata.Depth,
		SpaceID:    contentRow.SpaceID,
		TypeID:     input.TypeID,
	}, nil
}

// CreateJCEComparisonWithType creates a new comparison type and a JCE
// comparison of it in a single writer transaction — committing them
// separately orphans an empty type behind an error result when the
// comparison write fails. New types have no dimension-pool bindings yet,
// so field_ids/group_ids dimension sources are rejected as a client error;
// explicit dimensions and items compose fully.
func (s *Service) CreateJCEComparisonWithType(ctx context.Context, userID pgtype.UUID, typeInput CreateComparisonTypeInput, input CreateJCEComparisonInput) (JCEComparisonResult, error) {
	if typeInput.Name == "" {
		return JCEComparisonResult{}, errors.New("name is required")
	}

	if typeInput.Slug == "" {
		return JCEComparisonResult{}, errors.New("slug is required")
	}

	if typeInput.ItemLabel == "" {
		typeInput.ItemLabel = "Item"
	}

	if len(input.FieldIDs) > 0 || len(input.GroupIDs) > 0 {
		return JCEComparisonResult{}, fmt.Errorf("%w: field_ids/group_ids require an existing comparison type", errpkg.ErrInvalid)
	}

	description, icon, typeConfig, err := prepComparisonTypeConfig(typeInput)
	if err != nil {
		return JCEComparisonResult{}, err
	}

	typeCfg, err := parseJCETypeConfig(typeConfig)
	if err != nil {
		return JCEComparisonResult{}, fmt.Errorf("parsing comparison type config: %w", err)
	}

	if typeCfg.MaxItemCount > 0 && len(input.Items) > typeCfg.MaxItemCount {
		return JCEComparisonResult{}, fmt.Errorf("%w: too many items (max %d)", errpkg.ErrInvalid, typeCfg.MaxItemCount)
	}

	// Auto-dimensions from the type's default field group — the same
	// fallback CreateJCEComparison runs for an existing type.
	var autoFields []dimensionField

	if len(input.Dimensions) == 0 && typeInput.FieldGroupID.Valid {
		fields, ferr := s.cfSvc.ListFieldsByGroup(ctx, typeInput.FieldGroupID)
		if ferr != nil {
			return JCEComparisonResult{}, fmt.Errorf("listing field-group fields: %w", ferr)
		}

		autoFields = dimensionFieldsFromGroup(filterFieldsByConfigSections(fields, typeConfig))
	}

	// Enforce the per-tier daily creation quota
	// (jce.comparisons.max_per_day.{tier}) before persisting.
	if err := s.checkDailyComparisonLimit(ctx, userID); err != nil {
		return JCEComparisonResult{}, err
	}

	input.Items = dedupeJCEItemInputs(input.Items)
	input.Dimensions = dedupeStringDimensions(input.Dimensions)

	result, err := db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (JCEComparisonResult, error) {
		typeRow, err := s.createComparisonTypeQ(ctx, q, typeInput, description, icon, typeConfig)
		if err != nil {
			return JCEComparisonResult{}, fmt.Errorf("creating comparison type: %w", err)
		}

		input.TypeID = typeRow.ID

		return s.createJCEComparisonQ(ctx, q, userID, input, typeCfg, autoFields)
	})
	if err != nil {
		return JCEComparisonResult{}, err
	}

	s.recordDailyComparison(ctx, userID)

	return result, nil
}

// resolveItemRef attempts to resolve an item reference into a ResolvedItem.
// It returns (nil, nil) when the item has no resolvable ref.
func (s *Service) resolveItemRef(ctx context.Context, item JCEItemInput) (*resolver.ResolvedItem, error) {
	if s.resolver == nil || len(item.ItemRef) == 0 {
		return nil, nil
	}

	ref, err := resolver.CoerceMap(item.ItemRef)
	if err != nil {
		return nil, err
	}

	if len(ref) == 0 {
		return nil, nil
	}

	resolved, err := s.resolver.Resolve(ctx, ref)
	if err != nil {
		return nil, err
	}

	return &resolved, nil
}

// GetJCEComparison returns a comparison plus metadata.
// Callers must enforce visibility before returning to users.
func (s *Service) GetJCEComparison(ctx context.Context, idOrSlug string) (JCEComparison, error) {
	var id pgtype.UUID

	var slug *string

	if parsed, err := uuid.Parse(idOrSlug); err == nil {
		id = pgtype.UUID{Bytes: parsed, Valid: true}
	} else {
		slug = &idOrSlug
	}

	contentRow, err := s.store.getComparisonBySlugOrID(ctx, id, slug)
	if err != nil {
		return JCEComparison{}, fmt.Errorf("getting comparison: %w", err)
	}

	metadata, err := s.store.getComparisonContentMetadata(ctx, contentRow.ID)
	if err != nil {
		return JCEComparison{}, fmt.Errorf("getting comparison metadata: %w", err)
	}

	items, err := s.store.listComparisonItemsByContent(ctx, contentRow.ID)
	if err != nil {
		return JCEComparison{}, fmt.Errorf("listing comparison items: %w", err)
	}

	items, _ = dedupeComparisonItems(items)

	dims, err := s.store.listComparisonDimensionsByContent(ctx, contentRow.ID)
	if err != nil {
		return JCEComparison{}, fmt.Errorf("listing comparison dimensions: %w", err)
	}

	dims, _ = dedupeComparisonDimensions(dims)

	cmp := JCEComparison{
		Content:    contentRow,
		Metadata:   metadata,
		Items:      items,
		Dimensions: dims,
	}

	for _, it := range items {
		if it.TypeID.Valid {
			typeRow, err := s.store.getComparisonTypeByID(ctx, it.TypeID)
			if err == nil {
				cmp.TypeSlug = typeRow.Slug
			}

			break
		}
	}

	return cmp, nil
}

// ListJCEComparisons returns a filtered, paged list of comparisons with metadata.
func (s *Service) ListJCEComparisons(ctx context.Context, f JCEComparisonFilter) (JCEComparisonListResult, error) {
	if f.Limit <= 0 || f.Limit > MaxPageSize {
		f.Limit = DefaultPageSize
	}

	if f.Offset < 0 {
		f.Offset = 0
	}

	var depth, status, visibility, query, sort, deleted *string
	if f.Deleted != "" {
		deleted = &f.Deleted
	}

	if f.Depth != "" && f.Depth != "all" {
		depth = &f.Depth
	}

	if f.Status != "" {
		status = &f.Status
	}

	if f.Visibility != "" {
		visibility = &f.Visibility
	}

	if f.Query != "" {
		query = &f.Query
	}

	if f.Sort != "" {
		sort = &f.Sort
	}

	mine := f.Mine
	userID := f.UserID

	if !mine {
		userID = pgtype.UUID{Valid: false}
	}

	items, err := s.store.listComparisonsWithFilters(ctx, gen.ListComparisonsWithFiltersParams{
		Deleted:        deleted,
		SpaceID:        f.SpaceID,
		TypeIds:        f.TypeIDs,
		GroupIds:       f.ThemeGroupIds,
		Depth:          depth,
		Status:         status,
		Visibility:     visibility,
		BypassAudience: f.BypassAudience,
		ViewerID:       f.ViewerID,
		Mine:           &mine,
		UserID:         userID,
		Q:              query,
		Sort:           sort,
		PageLimit:      f.Limit,
		PageOffset:     f.Offset,
	})
	if err != nil {
		return JCEComparisonListResult{}, err
	}

	// Attach ≤3-item card previews (batched hydration; never fails the list).
	var previewByContent map[pgtype.UUID][]JCEPreviewItem
	if f.Previews {
		contentIDs := make([]pgtype.UUID, 0, len(items))
		for _, it := range items {
			contentIDs = append(contentIDs, it.ID)
		}
		previewByContent = s.loadPreviewItems(ctx, contentIDs)
	}
	listItems := make([]JCEComparisonListItem, len(items))
	for i, it := range items {
		listItems[i] = JCEComparisonListItem{
			ListComparisonsWithFiltersRow: it,
			PreviewItems:                  previewByContent[it.ID],
		}
	}

	total, err := s.store.countComparisonsWithFilters(ctx, gen.CountComparisonsWithFiltersParams{
		Deleted:        deleted,
		SpaceID:        f.SpaceID,
		TypeIds:        f.TypeIDs,
		GroupIds:       f.ThemeGroupIds,
		Depth:          depth,
		Status:         status,
		Visibility:     visibility,
		BypassAudience: f.BypassAudience,
		ViewerID:       f.ViewerID,
		Mine:           &mine,
		UserID:         userID,
		Q:              query,
	})
	if err != nil {
		return JCEComparisonListResult{}, err
	}

	page := int32(1)
	if f.Limit > 0 {
		page = f.Offset/f.Limit + 1
	}

	sortOptions := []string{"created_at", "title", "popularity", "trending"}

	if s.settingsSvc != nil {
		raw := s.settingsSvc.GetStringOr(ctx, "jce.comparisons.sort_options", `["created_at","title","popularity","trending"]`)
		_ = json.Unmarshal([]byte(raw), &sortOptions)
	}

	pageSizeOptions := []int32{12, 24, 48, 96}

	if s.settingsSvc != nil {
		raw := s.settingsSvc.GetStringOr(ctx, "jce.comparisons.page_size_options", `[12,24,48,96]`)
		_ = json.Unmarshal([]byte(raw), &pageSizeOptions)
	}

	var typeFacets []JCETypeFacet
	if f.FacetTypes {
		rows, ferr := s.store.countComparisonsByType(ctx, gen.CountComparisonsByTypeParams{
			Deleted:        deleted,
			SpaceID:        f.SpaceID,
			Depth:          depth,
			Status:         status,
			Visibility:     visibility,
			BypassAudience: f.BypassAudience,
			ViewerID:       f.ViewerID,
			Mine:           &mine,
			UserID:         userID,
			Q:              query,
			ScopeIds:       f.FacetScope,
		})
		if ferr == nil {
			typeFacets = make([]JCETypeFacet, 0, len(rows))
			for _, r := range rows {
				if !r.TypeID.Valid {
					continue
				}
				facet := JCETypeFacet{
					TypeID: r.TypeID.String(),
					Count:  r.Count,
				}
				if r.Slug != nil {
					facet.Slug = *r.Slug
				}
				typeFacets = append(typeFacets, facet)
			}
		}
	}

	var themeFacets []JCEThemeFacet
	if f.FacetThemes {
		// Facet counts span the family (FacetScope) when set so theme
		// numbers stay stable while a sub/theme filter narrows the list.
		scope := f.FacetScope
		if len(scope) == 0 {
			scope = f.TypeIDs
		}
		rows, gerr := s.store.countComparisonGroups(ctx, gen.CountComparisonGroupsParams{
			Deleted:        deleted,
			SpaceID:        f.SpaceID,
			TypeIds:        scope,
			Depth:          depth,
			Status:         status,
			Visibility:     visibility,
			BypassAudience: f.BypassAudience,
			ViewerID:       f.ViewerID,
			Mine:           &mine,
			UserID:         userID,
			Q:              query,
		})
		if gerr == nil {
			// Strip " (scope)" suffixes for clean labels — but when two
			// groups strip to the same label ("Overview" from university
			// and course pools), keep the suffix on all of them so rail
			// checkboxes stay distinguishable.
			stripped := make([]string, len(rows))
			collisions := map[string]int{}
			for i, r := range rows {
				stripped[i] = themeLabel(r.Name)
				collisions[stripped[i]]++
			}
			themeFacets = make([]JCEThemeFacet, 0, len(rows))
			for i, r := range rows {
				label := stripped[i]
				if collisions[label] > 1 {
					label = r.Name
				}
				themeFacets = append(themeFacets, JCEThemeFacet{
					GroupID: r.ID.String(),
					Slug:    r.Slug,
					Label:   label,
					Count:   r.Count,
				})
			}
		}
	}

	return JCEComparisonListResult{
		Items:           listItems,
		Total:           total,
		Page:            page,
		Size:            f.Limit,
		SortOptions:     sortOptions,
		PageSizeOptions: pageSizeOptions,
		TypeFacets:      typeFacets,
		ThemeFacets:     themeFacets,
	}, nil
}

// UpdateJCEComparisonInput holds editable fields for a quick or detailed comparison.
type UpdateJCEComparisonInput struct {
	Title      string
	Body       string
	Slug       string
	Visibility string
	Status     string
	Config     []byte
}

// UpdateJCEComparison updates the content and metadata of a JCE comparison.
// Only the author or users with comparison.edit_any may update.
func (s *Service) UpdateJCEComparison(ctx context.Context, id, userID pgtype.UUID, input UpdateJCEComparisonInput, bypassOwnership bool) (JCEComparison, error) {
	existing, err := s.contentSvc.GetContent(ctx, id)
	if err != nil {
		return JCEComparison{}, fmt.Errorf("getting comparison for update: %w", err)
	}

	if !bypassOwnership && (!existing.AuthorID.Valid || existing.AuthorID.Bytes != userID.Bytes) {
		return JCEComparison{}, errpkg.ErrForbidden
	}

	metadata, err := s.store.getComparisonContentMetadata(ctx, id)
	if err != nil {
		return JCEComparison{}, fmt.Errorf("getting comparison metadata: %w", err)
	}

	title := input.Title
	if title == "" {
		title = existing.Title
	}

	visibility := input.Visibility
	status := input.Status

	if visibility == "" {
		visibility = existing.Visibility
	}

	if status == "" {
		status = existing.Status
	}

	// Quick comparisons cannot be made public or published.
	if metadata.Depth == DepthQuick {
		visibility = content.VisibilityPrivate
		status = content.StatusDraft
	}

	// §43: quick comparisons are never indexable; detailed ones only when
	// public + published with enough body words to pass the comparison word
	// gate. An omitted body preserves the stored one — the word gate counts
	// the effective body, not the empty PATCH payload.
	body := input.Body
	if body == "" {
		body = existing.Body
	}
	indexable := bots.ComparisonSeoIndexable(
		metadata.Depth, status, visibility,
		len(strings.Fields(body)), s.comparisonMinWords(ctx))
	seoIndexable := &indexable

	_, uerr := s.contentSvc.UpdateContent(ctx, id, userID, content.UpdateContentInput{
		Title:        title,
		Slug:         input.Slug,
		Body:         input.Body,
		Visibility:   visibility,
		Status:       status,
		SeoIndexable: seoIndexable,
	}, bypassOwnership)
	if uerr != nil {
		return JCEComparison{}, fmt.Errorf("updating comparison content: %w", uerr)
	}

	// The freshness cache derives from matrix/visibility state — any content
	// or metadata mutation must drop it, not just value writes.
	s.DeleteJCEComparisonCaches(ctx, id)

	if len(input.Config) > 0 {
		cfg := input.Config
		if len(cfg) == 0 {
			cfg = metadata.Config
		}

		if err := s.store.updateComparisonContentMetadata(ctx, gen.UpdateComparisonContentMetadataParams{
			ContentID: id,

			Depth:  &metadata.Depth,
			Config: cfg,
		}); err != nil {
			return JCEComparison{}, fmt.Errorf("updating comparison metadata: %w", err)
		}
	}

	return s.GetJCEComparison(ctx, id.String())
}

// DeleteJCEComparison soft-deletes a JCE comparison.
func (s *Service) DeleteJCEComparison(ctx context.Context, id, userID pgtype.UUID, bypassOwnership bool) error {
	existing, err := s.contentSvc.GetContent(ctx, id)
	if err != nil {
		return fmt.Errorf("getting comparison for delete: %w", err)
	}

	if !bypassOwnership && (!existing.AuthorID.Valid || existing.AuthorID.Bytes != userID.Bytes) {
		return errpkg.ErrForbidden
	}

	if err := s.contentSvc.DeleteContent(ctx, id); err != nil {
		return fmt.Errorf("deleting comparison content: %w", err)
	}

	s.DeleteJCEComparisonCaches(ctx, id)

	return nil
}

// HardDeleteJCEComparison permanently removes a soft-deleted comparison's
// contents row (admin ?force=true — gated by admin.hard_delete). Returns
// pgx.ErrNoRows when missing and errpkg.ErrNotDeleted while live.
func (s *Service) HardDeleteJCEComparison(ctx context.Context, id pgtype.UUID) error {
	if err := s.contentSvc.HardDeleteContent(ctx, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("hard deleting comparison content: %w", err)
	}

	return nil
}

// PromoteJCEComparison promotes a quick comparison to a new detailed draft.
func (s *Service) PromoteJCEComparison(ctx context.Context, id, userID pgtype.UUID, bypassOwnership bool) (JCEComparisonResult, error) {
	existing, err := s.GetJCEComparison(ctx, id.String())
	if err != nil {
		return JCEComparisonResult{}, fmt.Errorf("getting comparison for promotion: %w", err)
	}

	if existing.Metadata.Depth != DepthQuick {
		return JCEComparisonResult{}, errors.New("only quick comparisons can be promoted")
	}

	if !bypassOwnership && (!existing.Content.AuthorID.Valid || existing.Content.AuthorID.Bytes != userID.Bytes) {
		return JCEComparisonResult{}, errpkg.ErrForbidden
	}

	// Resolve comparison type from the first item, if any.
	typeID := pgtype.UUID{Valid: false}
	if len(existing.Items) > 0 && existing.Items[0].TypeID.Valid {
		typeID = existing.Items[0].TypeID
	}

	return db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (JCEComparisonResult, error) {
		newContent, newMetadata, err := s.createJCEContentAndMetadata(ctx, q, userID, CreateJCEComparisonInput{
			Title:      existing.Content.Title,
			Body:       existing.Content.Body,
			SpaceID:    existing.Content.SpaceID,
			TypeID:     typeID,
			Depth:      DepthDetailed,
			Visibility: content.VisibilityPublic,
		})
		if err != nil {
			return JCEComparisonResult{}, fmt.Errorf("creating detailed comparison: %w", err)
		}

		// Collapse any duplicate source rows before cloning so promotion does
		// not spread existing data-integrity issues.
		dedupedItems, itemIDMap := dedupeComparisonItems(existing.Items)
		dedupedDimensions, dimIDMap := dedupeComparisonDimensions(existing.Dimensions)

		// Clone items.
		newItemMap := make(map[pgtype.UUID]pgtype.UUID, len(dedupedItems))

		for i, item := range dedupedItems {
			newItem, ierr := q.CreateComparisonItem(ctx, gen.CreateComparisonItemParams{
				ContentID: newContent.ID,

				TypeID:      item.TypeID,
				Title:       item.Title,
				Description: item.Description,
				ImageID:     item.ImageID,
				GeoSpaceID:  item.GeoSpaceID,
				Position:    item.Position,
				ItemRef:     item.ItemRef,
			})
			if ierr != nil {
				return JCEComparisonResult{}, fmt.Errorf("cloning item %d: %w", i, ierr)
			}

			newItemMap[item.ID] = newItem.ID
		}

		// Clone dimensions.
		newDimMap := make(map[pgtype.UUID]pgtype.UUID, len(dedupedDimensions))

		for i, dim := range dedupedDimensions {
			newDim, derr := q.CreateComparisonDimension(ctx, gen.CreateComparisonDimensionParams{
				ContentID: newContent.ID,

				TypeID:        dim.TypeID,
				Label:         dim.Label,
				DimensionType: dim.DimensionType,
				Position:      dim.Position,
				// Preserve the source-field link so cloned/promoted comparisons
				// keep hydrating cells from entity field values (§30 Sub-spec 5).
				SourceFieldID: dim.SourceFieldID,
			})
			if derr != nil {
				return JCEComparisonResult{}, fmt.Errorf("cloning dimension %d: %w", i, derr)
			}

			newDimMap[dim.ID] = newDim.ID
		}

		// Clone values, mapping duplicate source IDs to the surviving row and
		// merging any values attached to removed duplicates.
		values, verr := q.GetComparisonValuesByContent(ctx,
			id,
		)
		if verr != nil {
			return JCEComparisonResult{}, fmt.Errorf("listing values for promotion: %w", verr)
		}

		mergedValues := make(map[pgtype.UUID]map[pgtype.UUID]gen.ComparisonValue)

		for _, v := range values {
			dedupedItemID, ok := itemIDMap[v.ItemID]
			if !ok {
				continue
			}

			dedupedDimID, ok := dimIDMap[v.DimensionID]
			if !ok {
				continue
			}

			newItemID, ok := newItemMap[dedupedItemID]
			if !ok {
				continue
			}

			newDimID, ok := newDimMap[dedupedDimID]
			if !ok {
				continue
			}

			if mergedValues[newItemID] == nil {
				mergedValues[newItemID] = make(map[pgtype.UUID]gen.ComparisonValue)
			}

			mergedValues[newItemID][newDimID] = mergeComparisonValues(mergedValues[newItemID][newDimID], v)
		}

		for newItemID, dimMap := range mergedValues {
			for newDimID, v := range dimMap {
				_, verr := q.UpsertComparisonValueWithMetadata(ctx, gen.UpsertComparisonValueWithMetadataParams{
					DimensionID: newDimID,
					ItemID:      newItemID,

					Value:        v.Value,
					ValueRating:  v.ValueRating,
					ValueBoolean: v.ValueBoolean,
					Metadata:     v.Metadata,
				})
				if verr != nil {
					return JCEComparisonResult{}, fmt.Errorf("cloning value: %w", verr)
				}
			}
		}

		// Link promotion metadata.
		promotedAt := pgtype.Timestamptz{Time: time.Now(), Valid: true}
		promotedFromID := existing.Content.ID

		if err := q.UpdateComparisonContentMetadata(ctx, gen.UpdateComparisonContentMetadataParams{
			ContentID: newContent.ID,

			Depth:          &newMetadata.Depth,
			PromotedFromID: promotedFromID,
			PromotedAt:     promotedAt,
			Config:         newMetadata.Config,
		}); err != nil {
			return JCEComparisonResult{}, fmt.Errorf("updating promotion metadata: %w", err)
		}

		return JCEComparisonResult{
			ID: newContent.ID,

			AuthorID:   newContent.AuthorID,
			Title:      newContent.Title,
			Slug:       newContent.Slug,
			Visibility: newContent.Visibility,
			Status:     newContent.Status,
			Depth:      newMetadata.Depth,
			SpaceID:    newContent.SpaceID,
		}, nil
	})
}

// SearchJCEEntities returns candidate items of the given entity type and, when
// the resolver supports it, the total number of matching items.
func (s *Service) SearchJCEEntities(ctx context.Context, entityType, query string, filters map[string]any, limit, offset int32) ([]resolver.ResolvedItem, int64, error) {
	if s.resolver == nil {
		return nil, -1, errors.New("resolver not configured")
	}

	g, ctx := errgroup.WithContext(ctx)

	var items []resolver.ResolvedItem

	g.Go(func() error {
		var err error
		items, err = s.resolver.Search(ctx, entityType, query, filters, limit, offset)

		return err
	})

	var total int64 = -1

	g.Go(func() error {
		var err error

		total, err = s.resolver.Count(ctx, entityType, query, filters)
		if err != nil {
			slog.ErrorContext(ctx, "jce entity count failed", "type", entityType, "error", err)

			total = -1
		}

		return nil
	})

	if err := g.Wait(); err != nil {
		return nil, -1, err
	}

	return items, total, nil
}

// ResolveJCEEntity resolves a single entity reference by id or slug.
func (s *Service) ResolveJCEEntity(ctx context.Context, entityType, idOrSlug string) (resolver.ResolvedItem, error) {
	if s.resolver == nil {
		return resolver.ResolvedItem{}, errors.New("resolver not configured")
	}

	ref := map[string]any{"type": entityType}
	if _, err := uuid.Parse(idOrSlug); err == nil {
		ref["id"] = idOrSlug
	} else {
		ref["slug"] = idOrSlug
	}

	return s.resolver.Resolve(ctx, ref)
}

// GetJCEComparisonMatrix returns the assembled matrix with items, dimensions, and values.
func (s *Service) GetJCEComparisonMatrix(ctx context.Context, id pgtype.UUID) ([]ComparisonMatrixItem, error) {
	return s.GetComparisonMatrix(ctx, id)
}

// JCEComparisonPage is the batched detail + matrix payload for the comparison
// detail page — the SSR frontend previously issued two requests that each
// re-fetched the same items/dimensions rows.
type JCEComparisonPage struct {
	Comparison JCEComparison
	Matrix     []ComparisonMatrixItem
	// Indexable is the §43 verdict — detailed depth plus the published/
	// public/seo_indexable/word-count gate. The frontend noindexes pages
	// that fail it; sitemap exclusion alone doesn't stop indexing.
	Indexable bool `json:"indexable"`
}

// GetJCEComparisonPage resolves a comparison by ID or slug and returns the
// detail payload together with the assembled matrix, fetching the shared
// items/dimensions rows once. Callers must enforce visibility before
// returning to users.
func (s *Service) GetJCEComparisonPage(ctx context.Context, idOrSlug string) (JCEComparisonPage, error) {
	var id pgtype.UUID

	var slug *string

	if parsed, err := uuid.Parse(idOrSlug); err == nil {
		id = pgtype.UUID{Bytes: parsed, Valid: true}
	} else {
		slug = &idOrSlug
	}

	contentRow, err := s.store.getComparisonBySlugOrID(ctx, id, slug)
	if err != nil {
		return JCEComparisonPage{}, fmt.Errorf("getting comparison: %w", err)
	}

	var (
		metadata gen.ComparisonContentMetadatum
		items    []gen.ListComparisonItemsByContentRow
		dims     []gen.ListComparisonDimensionsByContentRow
		values   []gen.ComparisonValue
	)

	// Metadata, items, dimensions, and values depend only on the resolved
	// content ID — fetch them in one concurrent wave.
	g, gctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		var err error
		metadata, err = s.store.getComparisonContentMetadata(gctx, contentRow.ID)
		if err != nil {
			return fmt.Errorf("getting comparison metadata: %w", err)
		}

		return nil
	})
	g.Go(func() error {
		var err error
		items, err = s.store.listComparisonItemsByContent(gctx, contentRow.ID)
		if err != nil {
			return fmt.Errorf("listing comparison items: %w", err)
		}

		return nil
	})
	g.Go(func() error {
		var err error
		dims, err = s.store.listComparisonDimensionsByContent(gctx, contentRow.ID)
		if err != nil {
			return fmt.Errorf("listing comparison dimensions: %w", err)
		}

		return nil
	})
	g.Go(func() error {
		var err error
		values, err = s.store.getComparisonValuesByContent(gctx, contentRow.ID)
		if err != nil {
			return fmt.Errorf("listing values for matrix: %w", err)
		}

		return nil
	})

	if err := g.Wait(); err != nil {
		return JCEComparisonPage{}, err
	}

	dedupedItems, itemIDMap := dedupeComparisonItems(items)
	dedupedDims, dimIDMap := dedupeComparisonDimensions(dims)

	cmp := JCEComparison{
		Content:    contentRow,
		Metadata:   metadata,
		Items:      dedupedItems,
		Dimensions: dedupedDims,
	}

	for _, it := range dedupedItems {
		if it.TypeID.Valid {
			typeRow, err := s.store.getComparisonTypeByID(ctx, it.TypeID)
			if err == nil {
				cmp.TypeSlug = typeRow.Slug
			}

			break
		}
	}

	matrix, err := s.assembleComparisonMatrix(ctx, dedupedItems, itemIDMap, dedupedDims, dimIDMap, values)
	if err != nil {
		return JCEComparisonPage{}, err
	}

	return JCEComparisonPage{Comparison: cmp, Matrix: matrix, Indexable: s.comparisonIndexable(ctx, contentRow, metadata)}, nil
}

// comparisonMinWords reads the §43 comparison word-gate threshold from
// seo.sitemap.comparison_min_words, falling back to the spec default when
// the settings service is unwired.
func (s *Service) comparisonMinWords(ctx context.Context) int {
	def := bots.DefaultSitemapQualityConfig().ComparisonMinWords
	if s.settingsSvc == nil {
		return def
	}
	return s.settingsSvc.GetIntOr(ctx, "seo.sitemap.comparison_min_words", def)
}

// comparisonIndexable applies the §43 quality gate to a resolved comparison:
// only promoted/detailed comparisons with published+public status,
// seo_indexable=true, and enough body words qualify. Quick comparisons are
// private drafts by construction and never pass.
func (s *Service) comparisonIndexable(ctx context.Context, c gen.GetComparisonBySlugOrIDRow, m gen.ComparisonContentMetadatum) bool {
	if m.Depth != DepthDetailed {
		return false
	}

	cfg := bots.DefaultSitemapQualityConfig()
	cfg.ComparisonMinWords = s.comparisonMinWords(ctx)

	return bots.IsContentIndexableByType(bots.ContentIndexableInput{
		ContentType:  "comparison",
		Status:       c.Status,
		Visibility:   c.Visibility,
		WordCount:    len(strings.Fields(c.Body)),
		CommentCount: int(c.CommentCount),
		ShareCount:   int(c.ShareCount),
		SeoIndexable: c.SeoIndexable,
	}, cfg)
}

// defaultSelectionTokenTTL is the fallback lifetime of a guest comparison selection token (15 minutes).
const defaultSelectionTokenTTL = 15 * time.Minute

// selectionTokenKey returns the Valkey key for a selection token.
func selectionTokenKey(token string) string {
	return "jc:compare:selection:" + token
}

// generateToken returns a cryptographically random 32-byte hex token.
func generateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generating token: %w", err)
	}

	return hex.EncodeToString(b), nil
}

// CreateSelectionTokenInput holds the guest selection payload.
type CreateSelectionTokenInput struct {
	TypeSlug string
	ItemRefs []map[string]any
}

// CreateSelectionToken stores a guest selection in Valkey and returns the token.
// The type_slug must resolve to a real comparison type; the refs are deduped
// (same key as the matrix assembler) and capped at the type's max_item_count
// so an oversized guest selection fails at mint time, not after login.
func (s *Service) CreateSelectionToken(ctx context.Context, input CreateSelectionTokenInput) (string, error) {
	if s.vk == nil {
		return "", errors.New("valkey not configured")
	}

	if input.TypeSlug == "" {
		return "", fmt.Errorf("%w: type_slug is required", errpkg.ErrInvalid)
	}

	td, err := s.store.getComparisonTypeBySlug(ctx, input.TypeSlug)
	if err != nil {
		return "", fmt.Errorf("resolving selection token type: %w", err)
	}

	cfg, cerr := parseJCETypeConfig(td.Config)
	if cerr != nil {
		return "", fmt.Errorf("parsing comparison type config: %w", cerr)
	}

	refs := dedupeTokenItemRefs(input.ItemRefs)
	if cfg.MaxItemCount > 0 && len(refs) > cfg.MaxItemCount {
		return "", fmt.Errorf("%w: too many items (max %d)", errpkg.ErrInvalid, cfg.MaxItemCount)
	}

	token, err := generateToken()
	if err != nil {
		return "", err
	}

	payload := map[string]any{
		"type_slug":  td.Slug,
		"item_refs":  refs,
		"created_at": time.Now().UTC().Format(time.RFC3339),
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encoding selection token payload: %w", err)
	}

	ttl := defaultSelectionTokenTTL
	if s.settingsSvc != nil {
		ttl = time.Duration(s.settingsSvc.GetIntOr(ctx, "jce.selection_token_ttl_minutes", 15)) * time.Minute
	}

	if err := s.vk.Set(ctx, selectionTokenKey(token), data, ttl).Err(); err != nil {
		return "", fmt.Errorf("storing selection token: %w", err)
	}

	return token, nil
}

// CreateJCEComparisonFromToken creates a quick comparison from a guest selection token.
func (s *Service) CreateJCEComparisonFromToken(ctx context.Context, userID pgtype.UUID, token string, input CreateJCEComparisonInput) (JCEComparisonResult, error) {
	if s.vk == nil {
		return JCEComparisonResult{}, errors.New("valkey not configured")
	}

	data, err := s.vk.Get(ctx, selectionTokenKey(token)).Bytes()
	if err != nil {
		if valkey.IsValkeyNil(err) {
			return JCEComparisonResult{}, errors.New("selection token not found or expired")
		}

		return JCEComparisonResult{}, fmt.Errorf("fetching selection token: %w", err)
	}

	var payload struct {
		TypeSlug string           `json:"type_slug"`
		ItemRefs []map[string]any `json:"item_refs"`
	}

	if err := json.Unmarshal(data, &payload); err != nil {
		return JCEComparisonResult{}, fmt.Errorf("decoding selection token payload: %w", err)
	}

	// The redeeming type must match the minted one — a token minted for
	// universities must not fund a banks comparison after login. When the
	// request omits type_id, the token's slug supplies it (Sub-spec 6
	// field_ids/group_ids validation needs a resolved type either way).
	if input.TypeID.Valid {
		td, terr := s.store.getComparisonTypeByID(ctx, input.TypeID)
		if terr != nil {
			return JCEComparisonResult{}, fmt.Errorf("resolving comparison type: %w", terr)
		}

		if payload.TypeSlug != "" && td.Slug != payload.TypeSlug {
			return JCEComparisonResult{}, fmt.Errorf("%w: selection token is for type %q", errpkg.ErrInvalid, payload.TypeSlug)
		}
	} else if payload.TypeSlug != "" {
		td, terr := s.store.getComparisonTypeBySlug(ctx, payload.TypeSlug)
		if terr == nil {
			input.TypeID = td.ID
		}
	}

	items := make([]JCEItemInput, 0, len(payload.ItemRefs))

	for i, ref := range payload.ItemRefs {
		item := JCEItemInput{
			Position: toInt32(i),
			TypeID:   input.TypeID,
			ItemRef:  marshalJSONB(ref),
		}

		if s.resolver != nil && len(ref) > 0 {
			resolved, rerr := s.resolver.Resolve(ctx, ref)
			if rerr == nil {
				item.Title = resolved.Title
				item.Description = resolved.Description

				if meta := resolved.Metadata; meta != nil {
					if v, ok := meta["image_id"].(string); ok && v != "" {
						if id, err := resolver.ParseUUID(v); err == nil {
							item.ImageID = id
						}
					}

					if v, ok := meta["geo_space_id"].(string); ok && v != "" {
						if id, err := resolver.ParseUUID(v); err == nil {
							item.GeoSpaceID = id
						}
					}
				}
			}
		}

		if item.Title == "" {
			if t, ok := ref["title"].(string); ok {
				item.Title = t
			}
		}

		if item.Description == "" {
			if d, ok := ref["description"].(string); ok {
				item.Description = d
			}
		}

		items = append(items, item)
	}

	input.Items = items
	if input.Depth == "" {
		input.Depth = DepthQuick
	}

	if input.Title == "" {
		titles := make([]string, 0, len(items))

		for _, it := range items {
			if it.Title != "" {
				titles = append(titles, it.Title)
			}
		}

		switch len(titles) {
		case 0:
			input.Title = "Quick comparison"
		case 1:
			input.Title = "Comparison of " + titles[0]
		case 2:
			input.Title = fmt.Sprintf("Comparison of %s and %s", titles[0], titles[1])
		default:
			input.Title = fmt.Sprintf("Comparison of %s and %d others", titles[0], len(titles)-1)
		}
	}

	result, err := s.CreateJCEComparison(ctx, userID, input)
	if err != nil {
		return JCEComparisonResult{}, fmt.Errorf("creating comparison from token: %w", err)
	}

	// Best-effort token deletion. The key has a TTL, so a failed deletion is not fatal.
	_ = s.vk.Del(ctx, selectionTokenKey(token)).Err()

	return result, nil
}

// scopeSuffixRe matches a trailing " (scope)" on wiki group names —
// "Cost of Living (city)" → "Cost of Living" for theme facet labels.
var scopeSuffixRe = regexp.MustCompile(`\s*\([^()]*\)\s*$`)

func themeLabel(groupName string) string {
	return strings.TrimSpace(scopeSuffixRe.ReplaceAllString(groupName, ""))
}

// toNullableString returns a pointer for non-empty strings.
func toNullableString(s string) *string {
	if s == "" {
		return nil
	}

	return &s
}

// marshalJSONB returns a JSONB-safe []byte for an empty object or the given value.
func marshalJSONB(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}

	return b
}

// jceComparisonResponse builds an API-friendly response map from a JCE comparison.
// It decodes JSONB item_ref fields so they are returned as JSON objects rather
// than base64-encoded byte arrays, and resolves cover media storage refs into
// signed imgproxy URLs (§34).
func jceComparisonResponse(cmp JCEComparison) map[string]any {
	items := make([]map[string]any, 0, len(cmp.Items))
	for _, it := range cmp.Items {
		items = append(items, jceComparisonItemResponse(it))
	}

	// Marshal the typed content row to a map so we can attach computed URLs.
	contentBytes, _ := json.Marshal(cmp.Content)
	contentMap := map[string]any{}
	_ = json.Unmarshal(contentBytes, &contentMap)

	if cmp.Content.FeaturedStorageBucket != nil && cmp.Content.FeaturedStoragePath != nil {
		contentMap["featured_image_url"] = media.MediaURL(*cmp.Content.FeaturedStorageBucket, *cmp.Content.FeaturedStoragePath, media.ImageProxyOpts{})
	}

	if cmp.Content.HeaderStorageBucket != nil && cmp.Content.HeaderStoragePath != nil {
		contentMap["header_image_url"] = media.MediaURL(*cmp.Content.HeaderStorageBucket, *cmp.Content.HeaderStoragePath, media.ImageProxyOpts{})
	}

	res := map[string]any{
		"content":    contentMap,
		"metadata":   cmp.Metadata,
		"items":      items,
		"dimensions": cmp.Dimensions,
	}
	if cmp.TypeSlug != "" {
		res["type_slug"] = cmp.TypeSlug
	}

	return res
}

func jceComparisonItemResponse(it gen.ListComparisonItemsByContentRow) map[string]any {
	item := map[string]any{
		"id":       it.ID.String(),
		"title":    it.Title,
		"position": it.Position,
	}
	if it.TypeID.Valid {
		item["type_id"] = it.TypeID.String()
	}

	if it.ImageID.Valid {
		item["image_id"] = it.ImageID.String()
	}

	if it.GeoSpaceID.Valid {
		item["geo_space_id"] = it.GeoSpaceID.String()
	}

	if it.Description != nil && *it.Description != "" {
		item["description"] = *it.Description
	}

	if len(it.ItemRef) > 0 {
		var ref map[string]any
		if err := json.Unmarshal(it.ItemRef, &ref); err == nil {
			item["item_ref"] = ref
		}
	}

	return item
}

// jceMatrixResponse builds an API-friendly matrix response where each row is a
// flat item with its dimensions.
func jceMatrixResponse(matrix []ComparisonMatrixItem) []map[string]any {
	out := make([]map[string]any, 0, len(matrix))

	for _, row := range matrix {
		it := row.Item
		item := map[string]any{
			"id":         it.ID.String(),
			"title":      it.Title,
			"position":   it.Position,
			"dimensions": row.Dimensions,
		}

		if it.Description != nil && *it.Description != "" {
			item["description"] = *it.Description
		}

		// Column-header visuals — hydrated best-effort by the assembler
		// (entity anchor name, logo avatar, flag code, locality label).
		if row.Visual.EntityName != "" {
			item["entity_name"] = row.Visual.EntityName
		}
		if row.Visual.AvatarURL != "" {
			item["avatar_url"] = row.Visual.AvatarURL
		}
		if row.Visual.URL != "" {
			item["url"] = row.Visual.URL
		}
		if row.Visual.GeoCode != "" {
			item["geo_code"] = row.Visual.GeoCode
		}
		if row.Visual.GeoLabel != "" {
			item["geo_label"] = row.Visual.GeoLabel
		}

		out = append(out, item)
	}

	return out
}
