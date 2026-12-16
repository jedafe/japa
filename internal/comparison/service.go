package comparison

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/comparison/resolver"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/customfields"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/media"
	"golang.org/x/sync/errgroup"
)

// ---------------------------------------------------------------------------
// Comparison Type Definitions
// ---------------------------------------------------------------------------

// CreateComparisonTypeInput holds parameters for creating a comparison type.
type CreateComparisonTypeInput struct {
	Name         string
	Slug         string
	Description  string
	Icon         string
	FieldGroupID pgtype.UUID
	ItemLabel    string
	IsSystem     bool
	Config       []byte
}

// CreateComparisonType creates a new admin-defined comparison type.
func (s *Service) CreateComparisonType(ctx context.Context, input CreateComparisonTypeInput) (gen.CreateComparisonTypeRow, error) {
	if input.Name == "" {
		return gen.CreateComparisonTypeRow{}, errors.New("name is required")
	}

	if input.Slug == "" {
		return gen.CreateComparisonTypeRow{}, errors.New("slug is required")
	}

	if input.ItemLabel == "" {
		input.ItemLabel = "Item"
	}

	description, icon, config, err := prepComparisonTypeConfig(input)
	if err != nil {
		return gen.CreateComparisonTypeRow{}, err
	}

	return db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (gen.CreateComparisonTypeRow, error) {
		return s.createComparisonTypeQ(ctx, q, input, description, icon, config)
	})
}

// prepComparisonTypeConfig normalizes a type-creation payload — nullable
// description/icon, the '{}' config default, and the seeded UI option lists
// the JCE comparison builder relies on so it never falls back to hardcoded
// frontend defaults.
func prepComparisonTypeConfig(input CreateComparisonTypeInput) (description, icon *string, config []byte, err error) {
	if input.Description != "" {
		description = &input.Description
	}

	if input.Icon != "" {
		icon = &input.Icon
	}

	config = input.Config
	if len(config) == 0 {
		config = []byte("{}")
	}

	var cfg map[string]any
	if err := json.Unmarshal(config, &cfg); err != nil {
		cfg = map[string]any{}
	}

	if cfg["page_size_options"] == nil {
		cfg["page_size_options"] = []int{12, 24, 48, 96}
	}

	if cfg["sort_options"] == nil {
		cfg["sort_options"] = []string{"title", "title_desc", "members", "newest"}
	}

	config, err = json.Marshal(cfg)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("marshalling comparison type config: %w", err)
	}

	return description, icon, config, nil
}

// createComparisonTypeQ is the transaction-composable core of
// CreateComparisonType: the type row plus the dimension-pool seed through
// the caller's querier, so CreateComparisonWithType can commit the type in
// the same transaction as the comparison that uses it.
func (s *Service) createComparisonTypeQ(ctx context.Context, q *gen.Queries, input CreateComparisonTypeInput, description, icon *string, config []byte) (gen.CreateComparisonTypeRow, error) {
	row, err := q.CreateComparisonType(ctx, gen.CreateComparisonTypeParams{
		Name:         input.Name,
		Slug:         input.Slug,
		Description:  description,
		Icon:         icon,
		FieldGroupID: input.FieldGroupID,
		ItemLabel:    input.ItemLabel,
		IsSystem:     input.IsSystem,
		Config:       config,
	})
	if err != nil {
		return row, err
	}

	// Sub-spec 6: the bound group is always the pool's default member.
	if input.FieldGroupID.Valid {
		if err := q.CreateComparisonTypeFieldGroup(ctx, gen.CreateComparisonTypeFieldGroupParams{
			TypeID:    row.ID,
			GroupID:   input.FieldGroupID,
			IsDefault: true,
		}); err != nil {
			return row, fmt.Errorf("seeding dimension pool: %w", err)
		}
	}

	return row, nil
}

// GetComparisonType retrieves a comparison type by ID.
func (s *Service) GetComparisonType(ctx context.Context, id pgtype.UUID) (gen.GetComparisonTypeByIDRow, error) {
	return s.store.getComparisonTypeByID(ctx, id)
}

// GetComparisonTypeBySlug retrieves a comparison type by slug.
func (s *Service) GetComparisonTypeBySlug(ctx context.Context, slug string) (gen.GetComparisonTypeBySlugRow, error) {
	return s.store.getComparisonTypeBySlug(ctx, slug)
}

// GetFieldGroupBySlug resolves a custom field group by slug — used to
// validate filter_theme params on the comparisons list endpoint.
func (s *Service) GetFieldGroupBySlug(ctx context.Context, slug string) (gen.CustomFieldGroup, error) {
	return s.store.getCustomFieldGroupBySlug(ctx, slug)
}

// ComparisonTypeDimension is the dimension (custom field) projection shown in
// the admin Comparison Type detail view. Each field in the type's field group
// becomes one comparison dimension (Section 30).
//
//nolint:revive // Public type name already used by callers; rename would be a breaking change.
type ComparisonTypeDimension struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	FieldType   string `json:"field_type"`
}

// ComparisonTypeDetail is the enriched type response returned by
// GET /comparisons/types/{slug}. It augments the raw type definition with the
// field-group dimensions and the item count so the admin detail panel can
// render real data instead of placeholders (Section 30 — "field count,
// comparison count").
//
//nolint:revive // Public type name already used by callers; rename would be a breaking change.
type ComparisonTypeDetail struct {
	gen.GetComparisonTypeBySlugRow
	Dimensions []ComparisonTypeDimension `json:"dimensions"`
	ItemCount  int32                     `json:"item_count"`
}

// MarshalJSON renders the comparison type as a JSON object, decoding the
// JSONB `config` column so the admin UI receives a plain object instead of a
// base64-encoded byte slice.
func (d ComparisonTypeDetail) MarshalJSON() ([]byte, error) {
	config := map[string]any{}
	if len(d.Config) > 0 {
		_ = json.Unmarshal(d.Config, &config)
	}

	if config == nil {
		config = map[string]any{}
	}

	return json.Marshal(map[string]any{
		"id":             d.ID,
		"name":           d.Name,
		"slug":           d.Slug,
		"description":    d.Description,
		"icon":           d.Icon,
		"field_group_id": d.FieldGroupID,
		"item_label":     d.ItemLabel,
		"is_system":      d.IsSystem,
		"config":         config,
		"created_at":     d.CreatedAt,
		"dimensions":     d.Dimensions,
		"item_count":     d.ItemCount,
	})
}

// GetComparisonTypeDetail returns a comparison type by slug together with its
// dimensions (projected from the linked custom field group's fields) and the
// count of comparison items linked to the type.
//
// Ref: japaconnect-engineering/sections/30-generic-comparison-system.md.
func (s *Service) GetComparisonTypeDetail(ctx context.Context, slug string) (ComparisonTypeDetail, error) {
	typeDef, err := s.store.getComparisonTypeBySlug(ctx, slug)
	if err != nil {
		return ComparisonTypeDetail{}, err
	}

	dimensions := make([]ComparisonTypeDimension, 0)

	if typeDef.FieldGroupID.Valid {
		fields, err := s.cfSvc.ListFieldsByGroup(ctx, typeDef.FieldGroupID)
		if err != nil {
			return ComparisonTypeDetail{}, fmt.Errorf("listing type dimensions: %w", err)
		}

		fields = filterFieldsByConfigSections(fields, typeDef.Config)

		for _, f := range fields {
			if fieldToDimensionType(f.FieldType, f.Options) == "" {
				continue // non-comparable composite — §80 Wiki Topic Pages
			}

			dimensions = append(dimensions, ComparisonTypeDimension{
				ID:          f.ID.String(),
				Name:        f.Label,
				Description: f.Key,
				FieldType:   f.FieldType,
			})
		}
	}

	itemCount, err := s.store.countComparisonItemsByType(ctx, typeDef.ID)
	if err != nil {
		return ComparisonTypeDetail{}, fmt.Errorf("counting comparison items: %w", err)
	}

	return ComparisonTypeDetail{
		GetComparisonTypeBySlugRow: typeDef,
		Dimensions:                 dimensions,
		ItemCount:                  itemCount,
	}, nil
}

// ComparisonTypeListItem augments a type definition with aggregate counts for
// the admin list view (Section 30 — "name, slug, field count, comparison
// count, enabled/disabled").
//
//nolint:revive // Public type name already used by callers; rename would be a breaking change.
type ComparisonTypeListItem struct {
	gen.ListComparisonTypesRow
	FieldCount int32 `json:"field_count"`
	ItemCount  int32 `json:"item_count"`
	// CanCreate reports whether the requesting user may create comparisons of
	// this type (§30 — pickers must only offer types where the caller's group
	// has can_create). Computed with no group membership for anonymous callers.
	CanCreate bool `json:"can_create"`
}

// MarshalJSON decodes the JSONB `config` column before serialization so the
// admin comparison-type list receives a regular JSON object.
func (i ComparisonTypeListItem) MarshalJSON() ([]byte, error) {
	config := map[string]any{}
	if len(i.Config) > 0 {
		_ = json.Unmarshal(i.Config, &config)
	}

	if config == nil {
		config = map[string]any{}
	}

	return json.Marshal(map[string]any{
		"id":             i.ID,
		"name":           i.Name,
		"slug":           i.Slug,
		"description":    i.Description,
		"icon":           i.Icon,
		"field_group_id": i.FieldGroupID,
		"item_label":     i.ItemLabel,
		"is_system":      i.IsSystem,
		"config":         config,
		"created_at":     i.CreatedAt,
		"field_count":    i.FieldCount,
		"item_count":     i.ItemCount,
		"can_create":     i.CanCreate,
	})
}

// ListComparisonTypesWithCounts returns all comparison types for a platform,
// each enriched with its field count (dimensions) and item count.
//
// Ref: japaconnect-engineering/sections/30-generic-comparison-system.md.
func (s *Service) ListComparisonTypesWithCounts(ctx context.Context, userID pgtype.UUID, limit, offset int32) ([]ComparisonTypeListItem, error) {
	types, err := s.store.listComparisonTypesByPlatform(ctx, limit, offset)
	if err != nil {
		return nil, err
	}

	// Resolve the caller's groups once so every type can be annotated with a
	// can_create flag (§30 — pickers only offer types the caller may create).
	var groupSet map[string]bool

	if userID.Valid {
		groupIDs, err := s.store.listUserGroupIDsForUser(ctx, userID)
		if err != nil {
			return nil, fmt.Errorf("getting caller groups: %w", err)
		}

		groupSet = make(map[string]bool, len(groupIDs))

		for _, id := range groupIDs {
			groupSet[id] = true
		}
	}

	items := make([]ComparisonTypeListItem, 0, len(types))

	for _, td := range types {
		var fieldCount int32

		if td.FieldGroupID.Valid {
			fields, err := s.cfSvc.ListFieldsByGroup(ctx, td.FieldGroupID)
			if err != nil {
				return nil, fmt.Errorf("listing fields for type %s: %w", td.Slug, err)
			}

			// §80: honor config.sections — a section-scoped type must not
			// report the shared group's full field count.
			fields = filterFieldsByConfigSections(fields, td.Config)

			fieldCount = toInt32(len(fields))
		}

		itemCount, err := s.store.countComparisonItemsByType(ctx, td.ID)
		if err != nil {
			return nil, fmt.Errorf("counting items for type %s: %w", td.Slug, err)
		}

		access, err := s.store.listComparisonTypeAccess(ctx, td.ID)
		if err != nil {
			return nil, fmt.Errorf("listing access for type %s: %w", td.Slug, err)
		}

		items = append(items, ComparisonTypeListItem{
			ListComparisonTypesRow: td,
			FieldCount:             fieldCount,
			ItemCount:              itemCount,
			CanCreate:              accessGrantsCreate(access, groupSet),
		})
	}

	return items, nil
}

// ListComparisonTypes returns all comparison types for a platform.
func (s *Service) ListComparisonTypes(ctx context.Context, limit, offset int32) ([]gen.ListComparisonTypesRow, error) {
	return s.store.listComparisonTypesByPlatform(ctx, limit, offset)
}

// ComparisonItemInput is a single item passed by the create wizard.
//
//nolint:revive // Public type name already used by callers; rename would be a breaking change.
type ComparisonItemInput struct {
	Name string
	Slug string
}

// CreateComparisonInput holds parameters for creating a comparison.
type CreateComparisonInput struct {
	Title      string
	Body       string
	Visibility string
	Status     string // 'draft' or 'published' (default 'published')
	SpaceID    pgtype.UUID
	TypeID     pgtype.UUID // optional: links the comparison to a comparison_type_definition
	Items      []ComparisonItemInput
	Dimensions []string // dimension labels (from the wizard's step 3)
	// Optional journey targeting for the backing content row (§14 / §71).
	JourneyStage  *string
	VisaRoute     *string
	SourceCountry *string
	TargetCountry *string
}

// CreateComparisonResult holds the result of creating a comparison.
type CreateComparisonResult struct {
	ID         pgtype.UUID `json:"id"`
	AuthorID   pgtype.UUID `json:"author_id"`
	Title      string      `json:"title"`
	Slug       string      `json:"slug"`
	Visibility string      `json:"visibility"`
	SpaceID    pgtype.UUID `json:"space_id"`
	// TypeID is the comparison type the content was created against — set
	// from input.TypeID inside the write transaction, so composed
	// type+comparison creation surfaces the new type's id.
	TypeID pgtype.UUID `json:"type_id"`
}

// fieldTypeToDimensionType maps a custom_field field_type to a comparison
// dimension_type. Unknown field types default to text.
func fieldTypeToDimensionType(fieldType string) string {
	switch fieldType {
	case "number", "integer":
		return DimensionTypeNumber
	case "currency", "price_range":
		// §80 amendment: price_range composites compare on their avg value
		// (hydrateMatrixCell extracts avg for map-shaped raw values).
		return DimensionTypeCurrency
	case "boolean", "checkbox":
		return DimensionTypeBoolean
	case "rating", "select":
		return DimensionTypeRating
	default:
		return DimensionTypeText
	}
}

// fieldToDimensionType maps a field to a comparison dimension honoring
// composite projections: a price_parts field compares on its declared
// options.primary_part — money parts map to currency, number parts to
// number (§80 Wiki Topic Pages). Returns "" when the field is
// non-comparable (a price_parts field without a usable primary_part).
func fieldToDimensionType(fieldType string, options []byte) string {
	if fieldType != customfields.FieldTypePriceParts {
		return fieldTypeToDimensionType(fieldType)
	}

	opts := customfields.PricePartsOptionsFromJSON(options)
	if opts == nil || opts.PrimaryPart == "" {
		return ""
	}

	if opts.PricePartKind(opts.PrimaryPart) == customfields.PricePartKindNumber {
		return DimensionTypeNumber
	}

	return DimensionTypeCurrency
}

// autoDimensionHintGroup describes one heuristic group: if any hint word is
// found in the item names, the listed dimensions are added, either at the
// front or the back of the suggestion list.
type autoDimensionHintGroup struct {
	Hints      []string `json:"hints"`
	Dimensions []string `json:"dimensions"`
	Prepend    bool     `json:"prepend"`
}

// autoDimensionHints is the JSON shape stored under the
// comparison.auto_dimension_hints system setting.
type autoDimensionHints struct {
	Default []string                 `json:"default"`
	Groups  []autoDimensionHintGroup `json:"groups"`
}

// defaultAutoDimensionHintsJSON is the built-in fallback used when the platform
// has not configured comparison.auto_dimension_hints. Admins can override the
// heuristic via system_settings without a deploy.
const defaultAutoDimensionHintsJSON = `{"default":["Overview","Key features","Pros","Cons","Overall rating"],"groups":[{"hints":["price","cost","plan","package","version","edition","model"],"dimensions":["Price","Value for money"],"prepend":true},{"hints":["course","university","school","program","degree","certification"],"dimensions":["Curriculum","Duration","Cost","Accreditation"],"prepend":false}]}`

// SuggestDimensions returns a deterministic set of comparison dimensions based
// on the supplied item names. The heuristic is read from
// system_settings.comparison.auto_dimension_hints so admins can tune it
// without a deploy (Rule 3 / Rule 16).
//
// Ref: japaconnect-engineering/sections/16-comparisons.md (Phase 16.05 — HITL).
func (s *Service) SuggestDimensions(ctx context.Context, items []string) ([]string, error) {
	if s.settingsSvc == nil {
		return nil, errors.New("settings service not configured")
	}

	raw := s.settingsSvc.GetStringOr(ctx, "comparison.auto_dimension_hints", defaultAutoDimensionHintsJSON)

	var hints autoDimensionHints
	if err := json.Unmarshal([]byte(raw), &hints); err != nil {
		return nil, fmt.Errorf("parsing auto-dimension hints: %w", err)
	}

	dims := make([]string, 0, len(hints.Default))
	dims = append(dims, hints.Default...)

	itemBlob := strings.ToLower(strings.Join(items, " "))

	for _, g := range hints.Groups {
		for _, hint := range g.Hints {
			if strings.Contains(itemBlob, hint) {
				if g.Prepend {
					dims = append(g.Dimensions, dims...)
				} else {
					dims = append(dims, g.Dimensions...)
				}

				break
			}
		}
	}

	return dims, nil
}

// canCreateComparisonForType checks the comparison_type_access table for
// can_create grants. A type with no access rows is unrestricted for backward
// compatibility (system types are seeded without access rows). A row with a
// NULL user_group_id is treated as a wildcard grant.
func (s *Service) canCreateComparisonForType(ctx context.Context, typeID, userID pgtype.UUID) (bool, error) {
	access, err := s.store.listComparisonTypeAccess(ctx, typeID)
	if err != nil {
		return false, fmt.Errorf("listing comparison type access: %w", err)
	}

	groupIDs, err := s.store.listUserGroupIDsForUser(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("getting user groups: %w", err)
	}

	groupSet := make(map[string]bool, len(groupIDs))
	for _, id := range groupIDs {
		groupSet[id] = true
	}

	return accessGrantsCreate(access, groupSet), nil
}

// filterFieldsByConfigSections limits a type's field-group fields to the
// sections named in its config.sections (§80 itemized pricing): a type with
// {"sections":["transportation"]} yields only that section's dims, so a
// single shared group (wiki_city_prices) can power section-scoped
// comparisons without a group per section. Empty/absent lists leave the
// field set untouched.
func filterFieldsByConfigSections(fields []gen.ListCustomFieldsByGroupRow, config []byte) []gen.ListCustomFieldsByGroupRow {
	if len(config) == 0 {
		return fields
	}

	var cfg struct {
		Sections []string `json:"sections"`
	}

	if err := json.Unmarshal(config, &cfg); err != nil || len(cfg.Sections) == 0 {
		return fields
	}

	set := make(map[string]bool, len(cfg.Sections))
	for _, s := range cfg.Sections {
		set[s] = true
	}

	out := make([]gen.ListCustomFieldsByGroupRow, 0, len(fields))

	for _, f := range fields {
		if f.Section != nil && set[*f.Section] {
			out = append(out, f)
		}
	}

	return out
}

// accessGrantsCreate reports whether a caller may create comparisons of a type
// given its access rows: no rows means unrestricted, and a row with a NULL
// user_group_id is a wildcard grant. A nil groupSet matches nothing.
func accessGrantsCreate(access []gen.ListComparisonTypeAccessRow, groupSet map[string]bool) bool {
	if len(access) == 0 {
		return true
	}

	for _, a := range access {
		if !a.CanCreate {
			continue
		}

		if !a.UserGroupID.Valid {
			return true
		}

		if groupSet[a.UserGroupID.String()] {
			return true
		}
	}

	return false
}

// CreateComparison creates a comparison by inserting a content row with
// content_type='comparison', then creates the items and dimensions supplied by
// the wizard. When a type_id is supplied, the type's field-group fields are
// auto-converted into dimensions (Section 30: "each field = one
// comparison_dimension row") unless the caller already supplied dimensions.
//
// Ref: japaconnect-engineering/sections/30-generic-comparison-system.md.
//
//nolint:gocyclo // Creates content, type-specific dimensions, caller-supplied dimensions, and items in one transaction.
func (s *Service) CreateComparison(ctx context.Context, userID pgtype.UUID, input CreateComparisonInput) (CreateComparisonResult, error) {
	if input.Title == "" {
		return CreateComparisonResult{}, errors.New("title is required")
	}

	visibility := input.Visibility
	if visibility == "" {
		visibility = content.VisibilityMembers
	}

	// Default to published for backward compat; the /compare/new wizard
	// passes 'draft' so the user can fill cell values in the /create editor
	// before publishing (Section 30 — "Publish (standard content publish flow)").
	status := input.Status
	if status == "" {
		status = content.StatusPublished
	}

	// Resolve the comparison type (if supplied) BEFORE the transaction so the
	// read-only lookup doesn't hold a transaction lock (BUG-003/BUG-004).
	var typeDef *gen.GetComparisonTypeByIDRow

	if input.TypeID.Valid {
		td, err := s.store.getComparisonTypeByID(ctx, input.TypeID)
		if err != nil {
			return CreateComparisonResult{}, fmt.Errorf("resolving comparison type: %w", err)
		}

		typeDef = &td

		allowed, aerr := s.canCreateComparisonForType(ctx, input.TypeID, userID)
		if aerr != nil {
			return CreateComparisonResult{}, fmt.Errorf("checking comparison type access: %w", aerr)
		}

		if !allowed {
			return CreateComparisonResult{}, errpkg.ErrForbidden
		}
	}

	// Pre-fetch field-group fields (if auto-generating dimensions) outside the
	// transaction for the same reason — avoids holding a txn during cf reads.
	var autoFields []gen.ListCustomFieldsByGroupRow

	if len(input.Dimensions) == 0 && typeDef != nil && typeDef.FieldGroupID.Valid {
		fields, ferr := s.cfSvc.ListFieldsByGroup(ctx, typeDef.FieldGroupID)
		if ferr != nil {
			return CreateComparisonResult{}, fmt.Errorf("listing field-group fields: %w", ferr)
		}

		autoFields = filterFieldsByConfigSections(fields, typeDef.Config)
	}

	input.Visibility = visibility
	input.Status = status

	// Collapse duplicate inputs so the transaction cannot insert multiple
	// rows for the same logical item or dimension.
	input.Items = dedupeComparisonItemInputs(input.Items)
	input.Dimensions = dedupeStringDimensions(input.Dimensions)

	// All writes (content row + items + dimensions) run in a single
	// transaction so a failure partway through rolls back the entire
	// comparison — no orphaned content rows without items/dimensions.
	// Ref: §6.2 transaction boundary, BUG-001.
	return db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (CreateComparisonResult, error) {
		return s.createComparisonQ(ctx, q, userID, input, autoFields)
	})
}

// createComparisonQ is the transaction-composable core of CreateComparison:
// content row + items + dimensions through the caller's querier, so
// CreateComparisonWithType can commit the type and the comparison in one
// transaction. input.TypeID must already name the type — pre-resolved for
// existing types, or the just-inserted row inside the composition.
func (s *Service) createComparisonQ(ctx context.Context, q *gen.Queries, userID pgtype.UUID, input CreateComparisonInput, autoFields []gen.ListCustomFieldsByGroupRow) (CreateComparisonResult, error) {
	contentRow, err := s.contentSvc.CreateContentWithQueries(ctx, q, content.CreateContentInput{
		AuthorID:      userID,
		SpaceID:       input.SpaceID,
		ContentType:   content.TypeComparison,
		Title:         input.Title,
		Body:          input.Body,
		SeoIndexable:  true, // default: indexable — matches the column DEFAULT
		Status:        input.Status,
		Visibility:    input.Visibility,
		JourneyStage:  input.JourneyStage,
		VisaRoute:     input.VisaRoute,
		SourceCountry: input.SourceCountry,
		TargetCountry: input.TargetCountry,
	})
	if err != nil {
		return CreateComparisonResult{}, fmt.Errorf("creating comparison content: %w", err)
	}

	// Create items supplied by the wizard (BUG-002).
	for i, item := range input.Items {
		if item.Name == "" {
			continue
		}

		_, err := q.CreateComparisonItem(ctx, gen.CreateComparisonItemParams{
			ContentID: contentRow.ID,

			TypeID:   input.TypeID,
			Title:    item.Name,
			Position: toInt32(i),
		})
		if err != nil {
			return CreateComparisonResult{}, fmt.Errorf("creating comparison item %d: %w", i, err)
		}
	}

	// Auto-generate dimensions from the type's field group (Section 30).
	if autoFields != nil {
		pos := 0

		for _, f := range autoFields {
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
				Position:      toInt32(pos),
				// §30 Sub-spec 5: link the dimension to its source field so
				// matrix cells can hydrate from entity field values.
				SourceFieldID: f.ID,
			})
			if derr != nil {
				return CreateComparisonResult{}, fmt.Errorf("auto-creating dimension %d: %w", pos, derr)
			}

			pos++
		}
	} else {
		// Use caller-supplied dimension labels.
		for i, label := range input.Dimensions {
			if label == "" {
				continue
			}

			_, err := q.CreateComparisonDimension(ctx, gen.CreateComparisonDimensionParams{
				ContentID: contentRow.ID,

				TypeID:        input.TypeID,
				Label:         label,
				DimensionType: DimensionTypeText,
				Position:      toInt32(i),
				SourceFieldID: pgtype.UUID{},
			})
			if err != nil {
				return CreateComparisonResult{}, fmt.Errorf("creating comparison dimension %d: %w", i, err)
			}
		}
	}

	return CreateComparisonResult{
		ID: contentRow.ID,

		AuthorID:   contentRow.AuthorID,
		Title:      contentRow.Title,
		Slug:       contentRow.Slug,
		Visibility: contentRow.Visibility,
		SpaceID:    contentRow.SpaceID,
		TypeID:     input.TypeID,
	}, nil
}

// CreateComparisonWithType creates a new comparison type and a comparison
// of it in a single writer transaction — the agent publishing flow
// otherwise commits the type before the comparison write runs, orphaning
// an empty type behind an error result when the comparison fails. The
// type carries no access rows at birth, so the canCreate check is
// unrestricted by construction (see accessGrantsCreate).
func (s *Service) CreateComparisonWithType(ctx context.Context, userID pgtype.UUID, typeInput CreateComparisonTypeInput, input CreateComparisonInput) (CreateComparisonResult, error) {
	if typeInput.Name == "" {
		return CreateComparisonResult{}, errors.New("name is required")
	}

	if typeInput.Slug == "" {
		return CreateComparisonResult{}, errors.New("slug is required")
	}

	if typeInput.ItemLabel == "" {
		typeInput.ItemLabel = "Item"
	}

	if input.Title == "" {
		return CreateComparisonResult{}, errors.New("title is required")
	}

	description, icon, typeConfig, err := prepComparisonTypeConfig(typeInput)
	if err != nil {
		return CreateComparisonResult{}, err
	}

	visibility := input.Visibility
	if visibility == "" {
		visibility = content.VisibilityMembers
	}

	status := input.Status
	if status == "" {
		status = content.StatusPublished
	}
	input.Visibility = visibility
	input.Status = status

	// Auto-dimension fields resolve from the type input's field group —
	// the type does not exist yet, so the config sections filter runs
	// against the normalized creation config.
	var autoFields []gen.ListCustomFieldsByGroupRow

	if len(input.Dimensions) == 0 && typeInput.FieldGroupID.Valid {
		fields, ferr := s.cfSvc.ListFieldsByGroup(ctx, typeInput.FieldGroupID)
		if ferr != nil {
			return CreateComparisonResult{}, fmt.Errorf("listing field-group fields: %w", ferr)
		}

		autoFields = filterFieldsByConfigSections(fields, typeConfig)
	}

	input.Items = dedupeComparisonItemInputs(input.Items)
	input.Dimensions = dedupeStringDimensions(input.Dimensions)

	return db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (CreateComparisonResult, error) {
		typeRow, err := s.createComparisonTypeQ(ctx, q, typeInput, description, icon, typeConfig)
		if err != nil {
			return CreateComparisonResult{}, fmt.Errorf("creating comparison type: %w", err)
		}

		input.TypeID = typeRow.ID

		return s.createComparisonQ(ctx, q, userID, input, autoFields)
	})
}

// UpdateComparisonInput holds parameters for updating a comparison's metadata.
// Only the parent content row's metadata is editable here; items, dimensions,
// and values have their own endpoints.
type UpdateComparisonInput struct {
	Title      string
	Slug       string
	Body       string
	Visibility string
	EditedBy   pgtype.UUID
}

// UpdateComparison updates the metadata of the content row backing a comparison
// (PATCH /api/v1/comparisons/{id}). It delegates to the content service so the
// standard edit-window, slug-uniqueness, and revision-creation rules apply.
// Only the author may update their comparison unless bypassOwnership is true
// (set when the caller has comparison.edit_any, BUG-002/BUG-011).
//
// Ref: japaconnect-engineering/sections/30-generic-comparison-system.md.
func (s *Service) UpdateComparison(ctx context.Context, id pgtype.UUID, input UpdateComparisonInput, bypassOwnership bool) (gen.UpdateContentRow, error) {
	existing, err := s.contentSvc.GetContent(ctx, id)
	if err != nil {
		return gen.UpdateContentRow{}, fmt.Errorf("getting comparison for update: %w", err)
	}

	if existing.ContentType != content.TypeComparison {
		return gen.UpdateContentRow{}, pgx.ErrNoRows
	}

	if !bypassOwnership {
		if !existing.AuthorID.Valid || existing.AuthorID.Bytes != input.EditedBy.Bytes {
			return gen.UpdateContentRow{}, ErrNotOwner
		}
	}

	visibility := input.Visibility
	body := input.Body

	return s.contentSvc.UpdateContent(ctx, id, input.EditedBy, content.UpdateContentInput{
		Title:      input.Title,
		Slug:       input.Slug,
		Body:       body,
		Visibility: visibility,
	}, bypassOwnership)
}

// DeleteComparison soft-deletes the content row backing a comparison
// (DELETE /api/v1/comparisons/{id}). Per Rule 11, only the content row is
// soft-deleted in V1; the linked comparison_items/dimensions/values remain
// (hidden because list queries filter on contents.deleted_at IS NULL) and are
// hard-removed only by the account:deletion_cleanup Asynq task.
// Only the author may delete their comparison unless bypassOwnership is true
// (set when the caller has comparison.delete_any, BUG-002/BUG-011).
//
// Ref: japaconnect-engineering/sections/30-generic-comparison-system.md.
func (s *Service) DeleteComparison(ctx context.Context, id, deletedBy pgtype.UUID, bypassOwnership bool) error {
	existing, err := s.contentSvc.GetContent(ctx, id)
	if err != nil {
		return fmt.Errorf("getting comparison for delete: %w", err)
	}

	if existing.ContentType != content.TypeComparison {
		return pgx.ErrNoRows
	}

	if !bypassOwnership {
		if !existing.AuthorID.Valid || existing.AuthorID.Bytes != deletedBy.Bytes {
			return ErrNotOwner
		}
	}

	return s.contentSvc.DeleteContent(ctx, id)
}

// ComparisonDetail is the full detail view for a single comparison: the parent
// content metadata plus its items and dimensions.
//
//nolint:revive // Public type name already used by callers; rename would be a breaking change.
type ComparisonDetail struct {
	ID         pgtype.UUID                                `json:"id"`
	AuthorID   pgtype.UUID                                `json:"author_id"`
	Title      string                                     `json:"title"`
	Slug       string                                     `json:"slug"`
	Body       string                                     `json:"body"`
	Visibility string                                     `json:"visibility"`
	Status     string                                     `json:"status"`
	SpaceID    pgtype.UUID                                `json:"space_id"`
	Items      []gen.ListComparisonItemsByContentRow      `json:"items"`
	Dimensions []gen.ListComparisonDimensionsByContentRow `json:"dimensions"`
}

// GetComparisonDetail returns the parent content metadata together with the
// comparison's items and dimensions (GET /api/v1/comparisons/{id}). The earlier
// handler returned only items+dimensions and dropped the title/slug/author the
// detail page needs.
//
// Ref: japaconnect-engineering/sections/30-generic-comparison-system.md.
func (s *Service) GetComparisonDetail(ctx context.Context, id pgtype.UUID) (ComparisonDetail, error) {
	contentRow, err := s.contentSvc.GetContent(ctx, id)
	if err != nil {
		return ComparisonDetail{}, fmt.Errorf("getting comparison content: %w", err)
	}

	if contentRow.ContentType != content.TypeComparison {
		return ComparisonDetail{}, pgx.ErrNoRows
	}

	items, err := s.store.listComparisonItemsByContent(ctx, id)
	if err != nil {
		return ComparisonDetail{}, fmt.Errorf("listing comparison items: %w", err)
	}

	if items == nil {
		items = []gen.ListComparisonItemsByContentRow{}
	}

	dimensions, err := s.store.listComparisonDimensionsByContent(ctx, id)
	if err != nil {
		return ComparisonDetail{}, fmt.Errorf("listing comparison dimensions: %w", err)
	}

	if dimensions == nil {
		dimensions = []gen.ListComparisonDimensionsByContentRow{}
	}

	return ComparisonDetail{
		ID: contentRow.ID,

		AuthorID:   contentRow.AuthorID,
		Title:      contentRow.Title,
		Slug:       contentRow.Slug,
		Body:       contentRow.Body,
		Visibility: contentRow.Visibility,
		Status:     contentRow.Status,
		SpaceID:    contentRow.SpaceID,
		Items:      items,
		Dimensions: dimensions,
	}, nil
}

// ResolveComparisonContentID resolves a comparison identifier that may be
// either a content UUID or a slug into the backing content UUID. UUIDs are
// tried first (fast path); if the input is not a valid UUID it is treated as
// a slug and looked up via the content service (Section 30 —
// GET /api/v1/comparisons/:slug).
//
// The slug path verifies that the resolved content row has
// content_type='comparison' so that a blog post or forum thread slug cannot
// leak through the comparison API (BUG-001).
//
// Ref: japaconnect-engineering/sections/30-generic-comparison-system.md.
func (s *Service) ResolveComparisonContentID(ctx context.Context, identifier string) (pgtype.UUID, error) {
	// Fast path: identifier is a UUID. We still verify the content row
	// is actually a comparison so a blog/forum UUID cannot leak through
	// this API.
	var id pgtype.UUID
	if err := id.Scan(identifier); err == nil {
		contentRow, err := s.contentSvc.GetContent(ctx, id)
		if err != nil {
			return pgtype.UUID{}, fmt.Errorf("resolving comparison identifier %q: %w", identifier, err)
		}

		if contentRow.ContentType != content.TypeComparison {
			return pgtype.UUID{}, fmt.Errorf("resolving comparison identifier %q: %w", identifier, pgx.ErrNoRows)
		}

		return id, nil
	}

	// Slug path: look up the content row by slug, scoped to the platform.
	contentRow, err := s.contentSvc.GetContentBySlug(ctx, identifier)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("resolving comparison identifier %q: %w", identifier, err)
	}

	// Verify the resolved content is actually a comparison — without this
	// check, any content slug (blog, forum, etc.) would resolve as a
	// comparison and leak through this API (BUG-001).
	if contentRow.ContentType != content.TypeComparison {
		return pgtype.UUID{}, fmt.Errorf("resolving comparison identifier %q: %w", identifier, pgx.ErrNoRows)
	}

	return contentRow.ID, nil
}

// UpdateComparisonTypeInput holds parameters for updating a comparison type.
type UpdateComparisonTypeInput struct {
	Name         string
	Slug         string
	Description  string
	Icon         string
	FieldGroupID pgtype.UUID
	ItemLabel    string
	Config       []byte
	// FieldGroupIDs replaces the type's dimension pool when non-nil
	// (Sub-spec 6): nil leaves the pool untouched, empty resets it to the
	// bound group only. The bound FieldGroupID is always re-inserted as
	// is_default.
	FieldGroupIDs *[]string
}

// UpdateComparisonType updates an existing comparison type.
func (s *Service) UpdateComparisonType(ctx context.Context, id pgtype.UUID, input UpdateComparisonTypeInput) (gen.UpdateComparisonTypeRow, error) {
	if input.Name == "" {
		return gen.UpdateComparisonTypeRow{}, errors.New("name is required")
	}

	var description *string
	if input.Description != "" {
		description = &input.Description
	}

	var icon *string
	if input.Icon != "" {
		icon = &input.Icon
	}

	var slug *string
	if input.Slug != "" {
		slug = &input.Slug
	}

	config := input.Config
	if len(config) == 0 {
		config = []byte("{}")
	}

	var cfg map[string]any
	if err := json.Unmarshal(config, &cfg); err != nil {
		cfg = map[string]any{}
	}

	if cfg["page_size_options"] == nil {
		cfg["page_size_options"] = []int{12, 24, 48, 96}
	}

	if cfg["sort_options"] == nil {
		cfg["sort_options"] = []string{"title", "title_desc", "members", "newest"}
	}

	config, err := json.Marshal(cfg)
	if err != nil {
		return gen.UpdateComparisonTypeRow{}, fmt.Errorf("marshalling comparison type config: %w", err)
	}

	row, err := s.store.updateComparisonType(ctx, gen.UpdateComparisonTypeParams{
		ID: id,

		Name:         input.Name,
		Slug:         slug,
		Description:  description,
		Icon:         icon,
		FieldGroupID: input.FieldGroupID,
		ItemLabel:    input.ItemLabel,
		Config:       config,
	})
	if err != nil {
		return row, err
	}

	if input.FieldGroupIDs != nil {
		if err := s.replaceFieldGroupPool(ctx, id, *input.FieldGroupIDs); err != nil {
			return row, err
		}
	}

	return row, nil
}

// ErrComparisonTypeInUse is returned when a DeleteComparisonType is attempted
// on a type that still has comparison_items linked to it.
var ErrComparisonTypeInUse = fmt.Errorf("%w: comparison type is in use by existing comparisons", errpkg.ErrInUse)

// ErrNotOwner is returned when a user attempts to update or delete a
// comparison they did not author. The route-level RBAC check gates on
// comparison.edit_own / comparison.delete_own, but the service must also
// verify ownership so a user with _own permission cannot modify another
// user's comparison. Ref: §5.3 RBAC escape, BUG-002.
var ErrNotOwner = errors.New("only the author can modify this comparison")

// VerifyComparisonOwnership checks that the given user is the author of the
// comparison identified by contentID, or that bypassOwnership is true (set
// when the caller has comparison.edit_any). Returns ErrNotOwner if the user
// is not the author and bypass is false. Ref: §5.3 RBAC escape, BUG-003.
func (s *Service) VerifyComparisonOwnership(ctx context.Context, contentID, userID pgtype.UUID, bypassOwnership bool) error {
	if bypassOwnership {
		return nil
	}

	existing, err := s.contentSvc.GetContent(ctx, contentID)
	if err != nil {
		return fmt.Errorf("getting comparison for ownership check: %w", err)
	}

	if !existing.AuthorID.Valid || existing.AuthorID.Bytes != userID.Bytes {
		return ErrNotOwner
	}

	return nil
}

// VerifyComparisonItemOwnership resolves the parent comparison from an item
// ID and then verifies ownership. Ref: §5.3 RBAC escape, BUG-003.
func (s *Service) VerifyComparisonItemOwnership(ctx context.Context, itemID, userID pgtype.UUID, bypassOwnership bool) error {
	if bypassOwnership {
		return nil
	}

	item, err := s.store.getComparisonItemByID(ctx, itemID)
	if err != nil {
		return fmt.Errorf("getting comparison item for ownership check: %w", err)
	}

	return s.VerifyComparisonOwnership(ctx, item.ContentID, userID, false)
}

// VerifyComparisonDimensionOwnership resolves the parent comparison from a
// dimension ID and then verifies ownership. Ref: §5.3 RBAC escape, BUG-003.
func (s *Service) VerifyComparisonDimensionOwnership(ctx context.Context, dimensionID, userID pgtype.UUID, bypassOwnership bool) error {
	if bypassOwnership {
		return nil
	}

	dim, err := s.store.getComparisonDimensionByID(ctx, dimensionID)
	if err != nil {
		return fmt.Errorf("getting comparison dimension for ownership check: %w", err)
	}

	return s.VerifyComparisonOwnership(ctx, dim.ContentID, userID, false)
}

// DeleteComparisonType removes a comparison type and its cascaded children.
// It refuses to delete a type that is still referenced by comparison
// contents, items, or dimensions (Section 30 — in-use guard, BUG-006):
// items alone undercount when only auto-generated dimensions survive.
// System types (is_system=true) are also protected from deletion.
func (s *Service) DeleteComparisonType(ctx context.Context, id pgtype.UUID) error {
	td, err := s.store.getComparisonTypeByID(ctx, id)
	if err != nil {
		return fmt.Errorf("resolving comparison type: %w", err)
	}

	if td.IsSystem {
		return errors.New("system comparison types cannot be deleted")
	}

	contents, err := s.store.countComparisonContentsByType(ctx, id)
	if err != nil {
		return fmt.Errorf("checking comparison type usage: %w", err)
	}

	items, err := s.store.countComparisonItemsByType(ctx, id)
	if err != nil {
		return fmt.Errorf("checking comparison type usage: %w", err)
	}

	dims, err := s.store.countComparisonDimensionsByType(ctx, id)
	if err != nil {
		return fmt.Errorf("checking comparison type usage: %w", err)
	}

	if contents > 0 || items > 0 || dims > 0 {
		return ErrComparisonTypeInUse
	}

	return s.store.deleteComparisonType(ctx, id)
}

// ---------------------------------------------------------------------------
// Comparison Type Access
// ---------------------------------------------------------------------------

// SetComparisonTypeAccessInput holds parameters for setting type access.
type SetComparisonTypeAccessInput struct {
	UserGroupID pgtype.UUID
	CanCreate   bool
	CanFill     bool
	AICanFill   bool
}

// SetComparisonTypeAccess upserts access permissions for a user group on a type.
// The type is first verified to belong to the caller's platform so a guessed or
// leaked type_id UUID cannot read/write another platform's access rows.
func (s *Service) SetComparisonTypeAccess(ctx context.Context, typeID pgtype.UUID, input SetComparisonTypeAccessInput) error {
	if _, err := s.store.getComparisonTypeByID(ctx, typeID); err != nil {
		return fmt.Errorf("verifying comparison type ownership: %w", err)
	}

	return s.store.setComparisonTypeAccess(ctx, gen.SetComparisonTypeAccessParams{
		TypeID:      typeID,
		UserGroupID: input.UserGroupID,
		CanCreate:   input.CanCreate,
		CanFill:     input.CanFill,
		AiCanFill:   input.AICanFill,
	})
}

// ListComparisonTypeAccess returns all access entries for a type. The type is
// first verified to belong to the caller's platform (cross-platform guard).
func (s *Service) ListComparisonTypeAccess(ctx context.Context, typeID pgtype.UUID) ([]gen.ListComparisonTypeAccessRow, error) {
	if _, err := s.store.getComparisonTypeByID(ctx, typeID); err != nil {
		return nil, fmt.Errorf("verifying comparison type ownership: %w", err)
	}

	return s.store.listComparisonTypeAccess(ctx, typeID)
}

// DeleteComparisonTypeAccess removes an access entry for a user group.
func (s *Service) DeleteComparisonTypeAccess(ctx context.Context, typeID, userGroupID pgtype.UUID) error {
	return s.store.deleteComparisonTypeAccess(ctx, typeID, userGroupID)
}

// ---------------------------------------------------------------------------
// Comparison Items
// ---------------------------------------------------------------------------

// CreateComparisonItemInput holds parameters for creating a comparison item.
type CreateComparisonItemInput struct {
	ContentID   pgtype.UUID
	Title       string
	Description string
	ImageID     pgtype.UUID
	GeoSpaceID  pgtype.UUID
	Position    int32
	ItemRef     []byte
}

// ensureItemRef returns a non-empty JSON object for item_ref, defaulting to
// '{}' to satisfy the comparison_items.item_ref NOT NULL DEFAULT '{}' column.
// Ref: .jeos/sections/30-generic-comparison-system.md.
func ensureItemRef(ref []byte) []byte {
	if len(ref) == 0 {
		return []byte("{}")
	}

	return ref
}

// CreateComparisonItem adds a new item to a comparison.
func (s *Service) CreateComparisonItem(ctx context.Context, input CreateComparisonItemInput) (gen.CreateComparisonItemRow, error) {
	if input.Title == "" {
		return gen.CreateComparisonItemRow{}, errors.New("title is required")
	}

	parent, err := s.contentSvc.GetContent(ctx, input.ContentID)
	if err != nil {
		return gen.CreateComparisonItemRow{}, fmt.Errorf("getting comparison for item: %w", err)
	}

	if parent.ContentType != content.TypeComparison {
		return gen.CreateComparisonItemRow{}, pgx.ErrNoRows
	}

	var description *string
	if input.Description != "" {
		description = &input.Description
	}

	return s.store.createComparisonItem(ctx, gen.CreateComparisonItemParams{
		ContentID: input.ContentID,

		Title:       input.Title,
		Description: description,
		ImageID:     input.ImageID,
		GeoSpaceID:  input.GeoSpaceID,
		Position:    input.Position,
		ItemRef:     ensureItemRef(input.ItemRef),
	})
}

// ListComparisonItems returns all items for a comparison.
func (s *Service) ListComparisonItems(ctx context.Context, contentID pgtype.UUID) ([]gen.ListComparisonItemsByContentRow, error) {
	return s.store.listComparisonItemsByContent(ctx, contentID)
}

// UpdateComparisonItemInput holds parameters for updating a comparison item.
type UpdateComparisonItemInput struct {
	Title       string
	Description string
	ImageID     pgtype.UUID
	GeoSpaceID  pgtype.UUID
	Position    int32
	ItemRef     []byte
}

// UpdateComparisonItem updates an existing comparison item.
func (s *Service) UpdateComparisonItem(ctx context.Context, id pgtype.UUID, input UpdateComparisonItemInput) (gen.UpdateComparisonItemRow, error) {
	if input.Title == "" {
		return gen.UpdateComparisonItemRow{}, errors.New("title is required")
	}

	var description *string
	if input.Description != "" {
		description = &input.Description
	}

	row, err := s.store.updateComparisonItem(ctx, gen.UpdateComparisonItemParams{
		ID: id,

		Title:       input.Title,
		Description: description,
		ImageID:     input.ImageID,
		GeoSpaceID:  input.GeoSpaceID,
		Position:    input.Position,
		ItemRef:     ensureItemRef(input.ItemRef),
	})
	if err != nil {
		return row, err
	}

	s.DeleteJCEComparisonCaches(ctx, row.ContentID)

	return row, nil
}

// DeleteComparisonItem removes a comparison item.
func (s *Service) DeleteComparisonItem(ctx context.Context, id pgtype.UUID) error {
	item, err := s.store.getComparisonItemByID(ctx, id)
	if err != nil {
		return fmt.Errorf("getting comparison item for delete: %w", err)
	}

	if err := s.store.deleteComparisonItem(ctx, id); err != nil {
		return err
	}

	s.DeleteJCEComparisonCaches(ctx, item.ContentID)

	return nil
}

// ReorderComparisonItem changes the position of a comparison item.
func (s *Service) ReorderComparisonItem(ctx context.Context, id, contentID pgtype.UUID, position int32) error {
	return s.store.reorderComparisonItems(ctx, id, contentID, position)
}

// BatchReorderComparisonItems updates positions for all items in a comparison
// in a single pgx.Batch round-trip, avoiding N individual UPDATE queries
// (BUG-004). Each (id, position) pair is queued as a separate statement but
// sent to the database in one network round-trip.
func (s *Service) BatchReorderComparisonItems(ctx context.Context, contentID pgtype.UUID, ids []pgtype.UUID, positions []int32) error {
	if len(ids) != len(positions) {
		return errors.New("ids and positions length mismatch")
	}

	if len(ids) == 0 {
		return nil
	}

	params := make([]gen.BatchUpdateComparisonItemPositionParams, 0, len(ids))
	for i, id := range ids {
		params = append(params, gen.BatchUpdateComparisonItemPositionParams{
			Position:  positions[i],
			ID:        id,
			ContentID: contentID,
		})
	}

	br := gen.New(s.db.Writer).BatchUpdateComparisonItemPosition(ctx, params)

	var batchErr error

	br.Exec(func(_ int, err error) {
		if batchErr == nil && err != nil {
			batchErr = fmt.Errorf("batch reorder item: %w", err)
		}
	})

	if batchErr != nil {
		_ = br.Close()
		return batchErr
	}

	if err := br.Close(); err != nil {
		return fmt.Errorf("closing reorder batch: %w", err)
	}

	return nil
}

// ---------------------------------------------------------------------------
// Comparison Dimensions
// ---------------------------------------------------------------------------

// CreateComparisonDimensionInput holds parameters for creating a dimension.
type CreateComparisonDimensionInput struct {
	ContentID     pgtype.UUID
	Label         string
	DimensionType string
	Position      int32
	// FieldID binds a pool field post-create (Sub-spec 6): label,
	// dimension_type, and source_field_id default from the field def.
	FieldID string
}

// CreateComparisonDimension adds a new dimension to a comparison.
func (s *Service) CreateComparisonDimension(ctx context.Context, input CreateComparisonDimensionInput) (gen.CreateComparisonDimensionRow, error) {
	params, err := s.prepareComparisonDimension(ctx, input)
	if err != nil {
		return gen.CreateComparisonDimensionRow{}, err
	}

	return s.store.createComparisonDimension(ctx, params)
}

// prepareComparisonDimension runs every validation read for a dimension
// creation — field resolution, dimension-pool membership, parent type
// check — and returns the insert params. Split from the insert so batch
// creation can validate everything up front and commit all rows in one
// transaction.
func (s *Service) prepareComparisonDimension(ctx context.Context, input CreateComparisonDimensionInput) (gen.CreateComparisonDimensionParams, error) {
	var sourceFieldID pgtype.UUID

	if input.FieldID != "" {
		fid, err := resolver.ParseUUID(input.FieldID)
		if err != nil {
			return gen.CreateComparisonDimensionParams{}, fmt.Errorf("%w: invalid field_id", errpkg.ErrInvalid)
		}

		fields, err := s.store.listCustomFieldsByIDs(ctx, []pgtype.UUID{fid})
		if err != nil {
			return gen.CreateComparisonDimensionParams{}, err
		}

		if len(fields) == 0 {
			return gen.CreateComparisonDimensionParams{}, fmt.Errorf("%w: field not found", errpkg.ErrInvalid)
		}

		f := fields[0]

		// Pool-validate against the comparison's type — resolved from the
		// first typed item, same rule as promote (Sub-spec 6).
		items, ierr := s.store.listComparisonItemsByContent(ctx, input.ContentID)
		if ierr != nil {
			return gen.CreateComparisonDimensionParams{}, ierr
		}

		var typeID pgtype.UUID

		for _, it := range items {
			if it.TypeID.Valid {
				typeID = it.TypeID
				break
			}
		}

		if typeID.Valid {
			n, cerr := s.store.countPoolFieldsByIDs(ctx, typeID, []pgtype.UUID{fid})
			if cerr != nil {
				return gen.CreateComparisonDimensionParams{}, cerr
			}

			if n == 0 {
				return gen.CreateComparisonDimensionParams{}, fmt.Errorf("%w: field is outside this comparison's dimension pool", errpkg.ErrInvalid)
			}
		}

		if input.Label == "" {
			input.Label = f.Label
		}

		if input.DimensionType == "" {
			input.DimensionType = fieldToDimensionType(f.FieldType, f.Options)
		}

		if input.DimensionType == "" {
			return gen.CreateComparisonDimensionParams{}, fmt.Errorf("%w: field is not comparable", errpkg.ErrInvalid)
		}

		sourceFieldID = f.ID
	}

	if input.Label == "" {
		return gen.CreateComparisonDimensionParams{}, errors.New("label is required")
	}

	if !IsValidDimensionType(input.DimensionType) {
		return gen.CreateComparisonDimensionParams{}, fmt.Errorf("invalid dimension type: %s", input.DimensionType)
	}

	parent, err := s.contentSvc.GetContent(ctx, input.ContentID)
	if err != nil {
		return gen.CreateComparisonDimensionParams{}, fmt.Errorf("getting comparison for dimension: %w", err)
	}

	if parent.ContentType != content.TypeComparison {
		return gen.CreateComparisonDimensionParams{}, pgx.ErrNoRows
	}

	return gen.CreateComparisonDimensionParams{
		ContentID: input.ContentID,

		Label:         input.Label,
		DimensionType: input.DimensionType,
		Position:      input.Position,
		SourceFieldID: sourceFieldID,
	}, nil
}

// CreateComparisonDimensionsBatch creates a batch of dimensions in a single
// writer transaction — the agent's add_dimension tool applies several at
// once, and a mid-batch failure must roll the whole batch back rather than
// strand a partial set behind an error result. All validation reads run
// before the transaction opens.
func (s *Service) CreateComparisonDimensionsBatch(ctx context.Context, inputs []CreateComparisonDimensionInput) ([]gen.CreateComparisonDimensionRow, error) {
	params := make([]gen.CreateComparisonDimensionParams, 0, len(inputs))

	for _, input := range inputs {
		p, err := s.prepareComparisonDimension(ctx, input)
		if err != nil {
			return nil, err
		}

		params = append(params, p)
	}

	return db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) ([]gen.CreateComparisonDimensionRow, error) {
		rows := make([]gen.CreateComparisonDimensionRow, 0, len(params))

		for i, p := range params {
			row, err := q.CreateComparisonDimension(ctx, p)
			if err != nil {
				return nil, fmt.Errorf("creating dimension %d: %w", i, err)
			}

			rows = append(rows, row)
		}

		return rows, nil
	})
}

// ListComparisonDimensions returns all dimensions for a comparison.
func (s *Service) ListComparisonDimensions(ctx context.Context, contentID pgtype.UUID) ([]gen.ListComparisonDimensionsByContentRow, error) {
	return s.store.listComparisonDimensionsByContent(ctx, contentID)
}

// UpdateComparisonDimensionInput holds parameters for updating a dimension.
type UpdateComparisonDimensionInput struct {
	Label         string
	DimensionType string
	Position      int32
}

// UpdateComparisonDimension updates an existing dimension.
func (s *Service) UpdateComparisonDimension(ctx context.Context, id pgtype.UUID, input UpdateComparisonDimensionInput) (gen.UpdateComparisonDimensionRow, error) {
	if input.Label == "" {
		return gen.UpdateComparisonDimensionRow{}, errors.New("label is required")
	}

	if !IsValidDimensionType(input.DimensionType) {
		return gen.UpdateComparisonDimensionRow{}, fmt.Errorf("invalid dimension type: %s", input.DimensionType)
	}

	// The update query writes source_field_id unconditionally; preserve the
	// existing link (§30 Sub-spec 5) since PATCH does not carry it.
	existing, err := s.store.getComparisonDimensionByID(ctx, id)
	if err != nil {
		return gen.UpdateComparisonDimensionRow{}, err
	}

	row, err := s.store.updateComparisonDimension(ctx, gen.UpdateComparisonDimensionParams{
		ID: id,

		Label:         input.Label,
		DimensionType: input.DimensionType,
		Position:      input.Position,
		SourceFieldID: existing.SourceFieldID,
	})
	if err != nil {
		return row, err
	}

	s.DeleteJCEComparisonCaches(ctx, row.ContentID)

	return row, nil
}

// DeleteComparisonDimension removes a comparison dimension and its values.
func (s *Service) DeleteComparisonDimension(ctx context.Context, id pgtype.UUID) error {
	dim, err := s.store.getComparisonDimensionByID(ctx, id)
	if err != nil {
		return fmt.Errorf("getting comparison dimension for delete: %w", err)
	}

	// Delete values first (FK cascade handles this, but explicit for clarity).
	if err := s.store.deleteComparisonValuesByDimension(ctx, id); err != nil {
		return fmt.Errorf("deleting dimension values: %w", err)
	}

	if err := s.store.deleteComparisonDimension(ctx, id); err != nil {
		return err
	}

	s.DeleteJCEComparisonCaches(ctx, dim.ContentID)

	return nil
}

// ReorderComparisonDimension changes the position of a dimension.
func (s *Service) ReorderComparisonDimension(ctx context.Context, id, contentID pgtype.UUID, position int32) error {
	return s.store.reorderComparisonDimensions(ctx, id, contentID, position)
}

// ---------------------------------------------------------------------------
// Comparison Values
// ---------------------------------------------------------------------------

// derefUUID returns the pointed-to pgtype.UUID, or an invalid UUID for a nil pointer.
func derefUUID(u *pgtype.UUID) pgtype.UUID {
	if u == nil {
		return pgtype.UUID{}
	}

	return *u
}

// UpsertComparisonValueInput holds parameters for upserting a value.
type UpsertComparisonValueInput struct {
	DimensionID  pgtype.UUID
	ItemID       pgtype.UUID
	Value        string
	ValueRating  *float64
	ValueBoolean *bool
	DataSourceID *pgtype.UUID
}

// UpsertComparisonValue creates or updates a value at a dimension×item intersection.
func (s *Service) UpsertComparisonValue(ctx context.Context, input UpsertComparisonValueInput) (gen.ComparisonValue, error) {
	var value *string
	if input.Value != "" {
		value = &input.Value
	}

	var valueRating pgtype.Numeric
	if input.ValueRating != nil {
		if err := valueRating.Scan(fmt.Sprintf("%v", *input.ValueRating)); err != nil {
			return gen.ComparisonValue{}, fmt.Errorf("invalid value_rating: %w", err)
		}
	}

	return s.store.upsertComparisonValue(ctx, gen.UpsertComparisonValueParams{
		DimensionID: input.DimensionID,
		ItemID:      input.ItemID,

		Value:        value,
		ValueRating:  valueRating,
		ValueBoolean: input.ValueBoolean,
		DataSourceID: derefUUID(input.DataSourceID),
	})
}

// BatchUpsertComparisonValues upserts multiple values for a single dimension in
// one round-trip using pgx.Batch (BUG-027). This replaces the per-value loop
// in the handler and avoids N round-trips for a large matrix.
func (s *Service) BatchUpsertComparisonValues(ctx context.Context, dimensionID pgtype.UUID, inputs []UpsertComparisonValueInput) ([]gen.ComparisonValue, error) {
	if len(inputs) == 0 {
		return nil, nil
	}

	dim, err := s.store.getComparisonDimensionByID(ctx, dimensionID)
	if err != nil {
		return nil, fmt.Errorf("getting comparison dimension: %w", err)
	}

	// Values pair this dimension with items of the SAME comparison — the
	// (dimension_id, item_id) FKs do not enforce it, and cross-comparison
	// pairs would persist as junk rows no matrix can render.
	items, err := s.store.listComparisonItemsByContent(ctx, dim.ContentID)
	if err != nil {
		return nil, fmt.Errorf("listing comparison items: %w", err)
	}
	validItems := make(map[[16]byte]struct{}, len(items))
	for _, it := range items {
		validItems[it.ID.Bytes] = struct{}{}
	}
	for _, input := range inputs {
		if _, ok := validItems[input.ItemID.Bytes]; !ok {
			return nil, fmt.Errorf("%w: item_id %s does not belong to this comparison", errpkg.ErrInvalid, input.ItemID.String())
		}
	}

	params := make([]gen.BatchUpsertComparisonValueParams, 0, len(inputs))

	for _, input := range inputs {
		var value *string
		if input.Value != "" {
			value = &input.Value
		}

		var valueRating pgtype.Numeric
		if input.ValueRating != nil {
			if err := valueRating.Scan(fmt.Sprintf("%v", *input.ValueRating)); err != nil {
				return nil, fmt.Errorf("scanning value_rating: %w", err)
			}
		}

		params = append(params, gen.BatchUpsertComparisonValueParams{
			DimensionID:  dimensionID,
			ItemID:       input.ItemID,
			Value:        value,
			ValueRating:  valueRating,
			ValueBoolean: input.ValueBoolean,
			DataSourceID: derefUUID(input.DataSourceID),
		})
	}

	results := make([]gen.ComparisonValue, 0, len(inputs))
	br := gen.New(s.db.Writer).BatchUpsertComparisonValue(ctx, params)

	// The generated batch iterates every queued statement; the first scan or
	// query failure aborts result collection exactly like the manual loop.
	var batchErr error

	br.QueryRow(func(_ int, v gen.ComparisonValue, err error) {
		if batchErr != nil {
			return
		}

		if err != nil {
			batchErr = fmt.Errorf("batch upsert query: %w", err)

			return
		}

		results = append(results, v)
	})

	if batchErr != nil {
		return nil, batchErr
	}

	if err := br.Close(); err != nil {
		return nil, fmt.Errorf("closing upsert batch: %w", err)
	}

	s.DeleteJCEComparisonCaches(ctx, dim.ContentID)

	return results, nil
}

// UpsertComparisonValueWithMetadata upserts a comparison value together with
// its provenance metadata JSONB (Section 103 — Comparison Engine Provenance).
// Used by the AI Comparison Engine to record the source
// (custom_field|rag|external|llm_knowledge), source_ref, confidence, and
// retrieved_at timestamp for each value it fills. The metadata column was
// added by migration 000373.
//
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Provenance).
func (s *Service) UpsertComparisonValueWithMetadata(ctx context.Context, input UpsertComparisonValueInput, metadata []byte) (gen.ComparisonValue, error) {
	var value *string
	if input.Value != "" {
		value = &input.Value
	}

	var valueRating pgtype.Numeric
	if input.ValueRating != nil {
		if err := valueRating.Scan(fmt.Sprintf("%v", *input.ValueRating)); err != nil {
			return gen.ComparisonValue{}, fmt.Errorf("invalid value_rating: %w", err)
		}
	}

	var metadataBytes []byte
	if len(metadata) > 0 {
		metadataBytes = metadata
	}

	return s.store.upsertComparisonValueWithMetadata(ctx, gen.UpsertComparisonValueWithMetadataParams{
		DimensionID: input.DimensionID,
		ItemID:      input.ItemID,

		Value:        value,
		ValueRating:  valueRating,
		ValueBoolean: input.ValueBoolean,
		Metadata:     metadataBytes,
		DataSourceID: derefUUID(input.DataSourceID),
	})
}

// ListComparisonValuesByDimension returns all values for a dimension with item titles.
func (s *Service) ListComparisonValuesByDimension(ctx context.Context, dimensionID pgtype.UUID) ([]gen.ListComparisonValuesByDimensionRow, error) {
	return s.store.listComparisonValuesByDimension(ctx, dimensionID)
}

// GetComparisonValue returns a single value at a dimension×item intersection.
func (s *Service) GetComparisonValue(ctx context.Context, dimensionID, itemID pgtype.UUID) (gen.ComparisonValue, error) {
	return s.store.getComparisonValue(ctx, dimensionID, itemID)
}

// ---------------------------------------------------------------------------
// Comparison Matrix (assembled view)
// ---------------------------------------------------------------------------

// ComparisonMatrixItem represents a single item in the comparison matrix.
type ComparisonMatrixItem struct { //nolint:revive // stuttering type name preserved for API compatibility
	Item       gen.ListComparisonItemsByContentRow `json:"item"`
	Dimensions []ComparisonMatrixDimension         `json:"dimensions"`
	Visual     ComparisonMatrixItemVisual          `json:"-"`
}

// ComparisonMatrixItemVisual carries the column-header visuals the matrix
// detail table renders per item — entity display name, logo avatar, flag
// code, and a locality label for the "City, Country" subtitle. Hydrated
// best-effort from the item's image/geo columns and its item_ref entity;
// empty fields fall back to the plain item title client-side.
type ComparisonMatrixItemVisual struct {
	EntityName string `json:"entity_name,omitempty"`
	AvatarURL  string `json:"avatar_url,omitempty"`
	URL        string `json:"url,omitempty"`
	GeoCode    string `json:"geo_code,omitempty"`
	GeoLabel   string `json:"geo_label,omitempty"`
}

// ComparisonMatrixDimension represents a dimension value for an item in the matrix.
type ComparisonMatrixDimension struct { //nolint:revive // stuttering type name preserved for API compatibility
	DimensionID  pgtype.UUID `json:"dimension_id"`
	Label        string      `json:"label"`
	Type         string      `json:"type"`
	Value        *string     `json:"value"`
	ValueRating  *float64    `json:"value_rating"`
	ValueBoolean *bool       `json:"value_boolean"`
	// CurrencyCode is the ISO code bound to a currency dimension via its
	// source custom field's {currency_code} option (§58) — frontends resolve
	// it to the managed currency's name/symbol for display.
	CurrencyCode string `json:"currency_code,omitempty"`
	// HydratedFrom records how the cell was filled when no persisted
	// comparison_values row exists. "entity_field" means the value came from
	// the resolved item's field_values metadata via the dimension's
	// source_field_key (§30 Sub-spec 5 entity-field hydration).
	HydratedFrom string `json:"hydrated_from,omitempty"`
	// SourceFieldKey binds the dimension to an entity custom field. Internal
	// only — the refresh path uses it as the cell's field_values lookup key
	// (CFV as a first-class source); the API shape stays unchanged.
	SourceFieldKey *string `json:"-"`
	// SourceFieldOptions is the bound field's option schema — refresh uses it
	// to project composite values (price_parts primary_part) before persisting.
	SourceFieldOptions []byte `json:"-"`
	// Normalized marks currency cells whose ValueRating was converted from
	// the item's local currency into CurrencyCode (the fx display base).
	Normalized bool `json:"normalized,omitempty"`
}

// GetComparisonMatrix assembles the full items×dimensions matrix for a comparison.
// Duplicate item or dimension rows (same position + title/label) are collapsed and
// their values are merged so the matrix never renders repeated columns or rows.
func (s *Service) GetComparisonMatrix(ctx context.Context, contentID pgtype.UUID) ([]ComparisonMatrixItem, error) {
	var (
		items      []gen.ListComparisonItemsByContentRow
		dimensions []gen.ListComparisonDimensionsByContentRow
		values     []gen.ComparisonValue
	)

	// Items, dimensions, and values depend only on contentID — fetch them
	// concurrently rather than stacking sequential round-trips.
	g, gctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		var err error
		items, err = s.store.listComparisonItemsByContent(gctx, contentID)
		if err != nil {
			return fmt.Errorf("listing items for matrix: %w", err)
		}

		return nil
	})
	g.Go(func() error {
		var err error
		dimensions, err = s.store.listComparisonDimensionsByContent(gctx, contentID)
		if err != nil {
			return fmt.Errorf("listing dimensions for matrix: %w", err)
		}

		return nil
	})
	g.Go(func() error {
		var err error
		// Fetch all values in a single query instead of M×N individual lookups.
		values, err = s.store.getComparisonValuesByContent(gctx, contentID)
		if err != nil {
			return fmt.Errorf("listing values for matrix: %w", err)
		}

		return nil
	})

	if err := g.Wait(); err != nil {
		return nil, err
	}

	dedupedItems, itemIDMap := dedupeComparisonItems(items)
	dedupedDimensions, dimIDMap := dedupeComparisonDimensions(dimensions)

	return s.assembleComparisonMatrix(ctx, dedupedItems, itemIDMap, dedupedDimensions, dimIDMap, values)
}

// assembleComparisonMatrix builds the items×dimensions matrix from already
// fetched, deduplicated rows — shared by GetComparisonMatrix (standalone
// endpoint) and GetJCEComparisonPage (batched detail+matrix endpoint), which
// both need the same value indexing, item_ref resolution, and fx handling.
func (s *Service) assembleComparisonMatrix(
	ctx context.Context,
	dedupedItems []gen.ListComparisonItemsByContentRow,
	itemIDMap map[pgtype.UUID]pgtype.UUID,
	dedupedDimensions []gen.ListComparisonDimensionsByContentRow,
	dimIDMap map[pgtype.UUID]pgtype.UUID,
	values []gen.ComparisonValue,
) ([]ComparisonMatrixItem, error) {
	// Index values by (dedupedItemID, dedupedDimensionID), merging any values
	// attached to removed duplicate rows into the surviving row.
	type valueKey struct {
		itemID      [16]byte
		dimensionID [16]byte
	}

	valueIndex := make(map[valueKey]gen.ComparisonValue, len(values))

	for _, v := range values {
		dedupedItemID, ok := itemIDMap[v.ItemID]
		if !ok {
			continue
		}

		dedupedDimID, ok := dimIDMap[v.DimensionID]
		if !ok {
			continue
		}

		key := valueKey{dedupedItemID.Bytes, dedupedDimID.Bytes}
		valueIndex[key] = mergeComparisonValues(valueIndex[key], v)
	}

	// Lazily-resolved item cache for entity-field hydration: each distinct
	// item_ref is resolved at most once per matrix call. A nil entry records a
	// failed/unresolvable ref so it is not retried per dimension.
	resolvedItems := make(map[string]*resolver.ResolvedItem)

	resolveItem := func(item gen.ListComparisonItemsByContentRow) *resolver.ResolvedItem {
		if s.resolver == nil {
			return nil
		}

		key := itemRefDedupKey(item.ItemRef)
		if key == "" {
			return nil
		}

		if it, ok := resolvedItems[key]; ok {
			return it
		}

		resolvedItems[key] = nil

		ref, err := resolver.CoerceMap(item.ItemRef)
		if err != nil {
			slog.Warn("comparison: malformed item_ref during matrix hydration", "item_id", item.ID.String(), "error", err)
			return nil
		}

		resolved, err := s.resolver.Resolve(ctx, ref)
		if err != nil {
			slog.Warn("comparison: item_ref resolution failed during matrix hydration", "item_id", item.ID.String(), "error", err)
			return nil
		}

		resolvedItems[key] = &resolved

		return &resolved
	}

	// §58+§112 currency normalization context: geo-space-backed items
	// (col_city) expose geo_space_id in resolved metadata → country
	// currency → fx base rate. Cached per currency code — items in the
	// same country share one lookup.
	type cellFx struct {
		localCode string
		rate      float64 // local units per 1 base unit; 0 = unconvertible
		base      string
	}

	cellFxByCode := make(map[string]cellFx)
	itemFx := func(item gen.ListComparisonItemsByContentRow) cellFx {
		if s.currencyRes == nil {
			return cellFx{}
		}

		resolved := resolveItem(item)
		if resolved == nil {
			return cellFx{}
		}

		raw, _ := resolved.Metadata["geo_space_id"].(string)

		var sid pgtype.UUID

		if raw == "" || sid.Scan(raw) != nil || !sid.Valid {
			return cellFx{}
		}

		code, err := s.currencyRes.ResolveSpaceCurrencyCode(ctx, sid)
		if err != nil || code == "" {
			return cellFx{}
		}

		fx, ok := cellFxByCode[code]
		if !ok {
			fx = cellFx{localCode: code}

			if s.fxRates != nil {
				if rate, base, _, _, ferr := s.fxRates.BaseRate(ctx, code); ferr == nil && rate > 0 {
					fx.rate, fx.base = rate, base
				}
			}

			cellFxByCode[code] = fx
		}

		return fx
	}
	// applyCellFx denominates a currency-dimension cell: converted → base
	// code + Normalized; unconvertible → the item's local code.
	applyCellFx := func(md *ComparisonMatrixDimension, fx cellFx) {
		if fx.rate > 0 {
			*md.ValueRating /= fx.rate
			md.CurrencyCode = fx.base
			md.Normalized = true

			return
		}

		md.CurrencyCode = fx.localCode
	}

	matrix := make([]ComparisonMatrixItem, 0, len(dedupedItems))

	for _, item := range dedupedItems {
		mi := ComparisonMatrixItem{Item: item, Dimensions: make([]ComparisonMatrixDimension, 0, len(dedupedDimensions))}

		for _, dim := range dedupedDimensions {
			md := ComparisonMatrixDimension{
				DimensionID:        dim.ID,
				Label:              dim.Label,
				Type:               dim.DimensionType,
				SourceFieldKey:     dim.SourceFieldKey,
				SourceFieldOptions: dim.SourceFieldOptions,
			}
			if dim.DimensionType == DimensionTypeCurrency {
				md.CurrencyCode = customfields.CurrencyCodeFromOptions(dim.SourceFieldOptions)
			}

			if val, ok := valueIndex[valueKey{item.ID.Bytes, dim.ID.Bytes}]; ok {
				md.Value = val.Value

				if val.ValueRating.Valid {
					if f, err := val.ValueRating.Float64Value(); err == nil && f.Valid {
						md.ValueRating = &f.Float64
					}
				}

				md.ValueBoolean = val.ValueBoolean
			} else if dim.SourceFieldKey != nil && *dim.SourceFieldKey != "" {
				// §30 Sub-spec 5: no persisted value — hydrate from the
				// resolved entity's field_values metadata.
				if resolved := resolveItem(item); resolved != nil {
					hydrateMatrixCell(&md, dim.DimensionType, *dim.SourceFieldKey, resolved.Metadata, dim.SourceFieldOptions)
				}
			}
			// Currency-dimension cells on geo-space-backed items normalize
			// to the fx display base (§58+§112) — both persisted and
			// hydrated values are denominated in the item's local currency.
			if dim.DimensionType == DimensionTypeCurrency && md.ValueRating != nil {
				if fx := itemFx(item); fx.localCode != "" {
					applyCellFx(&md, fx)
				}
			}

			mi.Dimensions = append(mi.Dimensions, md)
		}

		matrix = append(matrix, mi)
	}

	s.hydrateMatrixItemVisuals(ctx, matrix, resolveItem)

	return matrix, nil
}

// hydrateMatrixItemVisuals fills each matrix item's header visuals — entity
// display name, logo avatar, ISO geo code, and locality label — using the
// same sources as the directory card previews (explicit item image/geo →
// geo space logo/label → resolved item_ref metadata). Batched: one spaces
// query and one media query for the whole matrix; entity resolutions reuse
// the assembler's deduped lazy cache. Best-effort: failures leave fields
// empty and the frontend falls back to the plain item title.
func (s *Service) hydrateMatrixItemVisuals(
	ctx context.Context,
	matrix []ComparisonMatrixItem,
	resolveItem func(gen.ListComparisonItemsByContentRow) *resolver.ResolvedItem,
) {
	if len(matrix) == 0 {
		return
	}

	// Collect the geo-space each item resolves to — explicit geo_space_id
	// first, then the resolved entity's geo_space_id / university_id (the
	// preview path treats both as the item's anchor space).
	spaceByIdx := make(map[int]pgtype.UUID, len(matrix))
	spaceSeen := map[[16]byte]bool{}
	var spaceIDs []pgtype.UUID

	queueSpace := func(idx int, id pgtype.UUID) {
		if !id.Valid {
			return
		}
		if _, taken := spaceByIdx[idx]; taken {
			return
		}
		spaceByIdx[idx] = id
		if !spaceSeen[id.Bytes] {
			spaceSeen[id.Bytes] = true
			spaceIDs = append(spaceIDs, id)
		}
	}

	for i := range matrix {
		item := matrix[i].Item
		if item.GeoSpaceID.Valid {
			queueSpace(i, item.GeoSpaceID)
		}
		if resolved := resolveItem(item); resolved != nil && resolved.Metadata != nil {
			for _, key := range []string{"geo_space_id", "university_id"} {
				raw, _ := resolved.Metadata[key].(string)
				if raw == "" {
					continue
				}
				var sid pgtype.UUID
				if err := sid.Scan(raw); err == nil && sid.Valid {
					queueSpace(i, sid)
					break
				}
			}
		}
	}

	// Geo batch: space → ISO code, locality label, logo media id.
	type geoParts struct {
		code, label string
		logo        pgtype.UUID
	}
	geoBySpace := map[[16]byte]geoParts{}
	if len(spaceIDs) > 0 {
		if rows, err := s.store.listSpaceGeoByIDs(ctx, spaceIDs); err == nil {
			for _, g := range rows {
				code := ""
				if g.GeoCode != nil {
					code = *g.GeoCode
				}
				// Locality for the "City, Country" subtitle: geo-level
				// spaces (city/state/country) use their own name; anchored
				// spaces (university, institution) use the parent locality.
				label := g.Name
				switch g.Level {
				case "country", "state", "city":
				default:
					if g.ParentName != nil && *g.ParentName != "" {
						label = *g.ParentName
					}
				}
				geoBySpace[g.ID.Bytes] = geoParts{code: code, label: label, logo: g.LogoMediaID}
			}
		}
	}

	// Media batch: avatar candidates in precedence order — explicit item
	// image → anchor space logo → resolved entity's image_id. First set
	// wins per item.
	mediaIdxByItem := make([][]pgtype.UUID, len(matrix))
	mediaSeen := map[[16]byte]bool{}
	var mediaIDs []pgtype.UUID
	queueMedia := func(idx int, id pgtype.UUID) {
		if !id.Valid {
			return
		}
		mediaIdxByItem[idx] = append(mediaIdxByItem[idx], id)
		if !mediaSeen[id.Bytes] {
			mediaSeen[id.Bytes] = true
			mediaIDs = append(mediaIDs, id)
		}
	}

	for i := range matrix {
		item := matrix[i].Item
		queueMedia(i, item.ImageID)
		if gp, ok := geoBySpace[spaceByIdx[i].Bytes]; ok {
			queueMedia(i, gp.logo)
		}
		if resolved := resolveItem(item); resolved != nil && resolved.Metadata != nil {
			if raw, _ := resolved.Metadata["image_id"].(string); raw != "" {
				var mid pgtype.UUID
				if err := mid.Scan(raw); err == nil {
					queueMedia(i, mid)
				}
			}
		}
	}

	urlByMedia := map[[16]byte]string{}
	if len(mediaIDs) > 0 {
		if rows, err := s.store.getMediaByIDs(ctx, mediaIDs); err == nil {
			for _, m := range rows {
				urlByMedia[m.ID.Bytes] = media.MediaURL(m.StorageBucket, m.StoragePath, media.ImageProxyOpts{})
			}
		}
	}

	for i := range matrix {
		item := matrix[i].Item
		v := &matrix[i].Visual

		if resolved := resolveItem(item); resolved != nil {
			v.URL = resolved.URL
			if resolved.Metadata != nil {
				// Anchor entity name — course items name their host university;
				// other entities display under their own title.
				if name, _ := resolved.Metadata["university_name"].(string); name != "" {
					v.EntityName = name
				} else {
					v.EntityName = resolved.Title
				}
				if c, _ := resolved.Metadata["geo_code"].(string); c != "" {
					v.GeoCode = c
				}
			}
		}
		if gp, ok := geoBySpace[spaceByIdx[i].Bytes]; ok {
			if v.GeoCode == "" {
				v.GeoCode = gp.code
			}
			v.GeoLabel = gp.label
		}
		for _, mid := range mediaIdxByItem[i] {
			if u := urlByMedia[mid.Bytes]; u != "" {
				v.AvatarURL = u
				break
			}
		}
	}
}

// hydrateMatrixCell fills an empty matrix cell from the resolved item's
// field_values metadata, coercing the raw value into the dimension's storage
// slot (rating/number/currency → value_rating, boolean → value_boolean,
// anything else → value). fieldOpts carries the source field's options —
// a price_parts dimension projects its declared primary_part out of the
// composite value (§80 Wiki Topic Pages). It sets HydratedFrom=
// "entity_field" only when a value was actually written.
func hydrateMatrixCell(md *ComparisonMatrixDimension, dimType, fieldKey string, meta map[string]any, fieldOpts []byte) {
	fieldValues, ok := meta["field_values"].(map[string]any)
	if !ok {
		return
	}

	raw, ok := fieldValues[fieldKey]
	if !ok || raw == nil {
		return
	}

	// §80 Wiki Topic Pages: price_parts values are {"parts":{...}} —
	// hydrate the declared primary_part, never the whole composite. The
	// projection applies only when the source field IS price_parts
	// (options carry the object schema); a non-parts field whose value
	// happens to carry a "parts" member hydrates untouched.
	if customfields.PricePartsOptionsFromJSON(fieldOpts) != nil {
		if m, isMap := raw.(map[string]any); isMap {
			if parts, hasParts := m["parts"].(map[string]any); hasParts {
				pp := customfields.PrimaryPartFromOptions(fieldOpts)
				if pp == "" {
					return // non-comparable field — no cell
				}

				raw, ok = parts[pp]
				if !ok || raw == nil {
					return
				}
			}
		}
	}

	switch dimType {
	case DimensionTypeRating, DimensionTypeNumber, DimensionTypeCurrency:
		if n, ok := matrixCellNumber(raw); ok {
			md.ValueRating = &n
			md.HydratedFrom = "entity_field"
		}
	case DimensionTypeBoolean:
		if b, ok := matrixCellBool(raw); ok {
			md.ValueBoolean = &b
			md.HydratedFrom = "entity_field"
		}
	default:
		if str, ok := matrixCellString(raw); ok {
			md.Value = &str
			md.HydratedFrom = "entity_field"
		}
	}
}

// matrixCellNumber coerces a hydrated field value to float64 for rating,
// number, and currency dimensions. Strings that parse as numbers are
// accepted; json.Number is handled for JSON-decoded sources.
func matrixCellNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint, uint8, uint16, uint32, uint64:
		return float64(reflectUint(n)), true
	case json.Number:
		if f, err := n.Float64(); err == nil {
			return f, true
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil {
			return f, true
		}
	case map[string]any:
		// §80 price_range composite {avg,min,max} — compare on avg, then
		// the tighter bound when avg is absent.
		for _, k := range []string{"avg", "min", "max"} {
			if f, ok := matrixCellNumber(n[k]); ok {
				return f, true
			}
		}
	}

	return 0, false
}

// reflectUint converts an unsigned integer any to uint64 without reflection
// tricks — the switch callers guarantee the concrete type.
func reflectUint(v any) uint64 {
	switch n := v.(type) {
	case uint:
		return uint64(n)
	case uint8:
		return uint64(n)
	case uint16:
		return uint64(n)
	case uint32:
		return uint64(n)
	case uint64:
		return n
	}

	return 0
}

// matrixCellBool coerces a hydrated field value to bool for boolean
// dimensions. Accepts bools, numbers (non-zero = true), and common string
// spellings.
func matrixCellBool(v any) (bool, bool) {
	switch b := v.(type) {
	case bool:
		return b, true
	case string:
		s := strings.ToLower(strings.TrimSpace(b))
		switch s {
		case "true", "yes", "y", "on", "1":
			return true, true
		case "false", "no", "n", "off", "0":
			return false, true
		}
	case json.Number:
		if f, err := b.Float64(); err == nil {
			return f != 0, true
		}
	}

	if n, ok := matrixCellNumber(v); ok {
		return n != 0, true
	}

	return false, false
}

// matrixCellString renders a hydrated field value as text for text-like
// dimensions. Strings pass through; slices join with ", " when all elements
// are strings; other scalars use fmt.Sprint; maps and mixed slices are
// JSON-encoded.
func matrixCellString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		if x == "" {
			return "", false
		}

		return x, true
	case []any:
		parts := make([]string, 0, len(x))
		allStrings := true

		for _, item := range x {
			s, ok := item.(string)
			if !ok {
				allStrings = false
				break
			}

			parts = append(parts, s)
		}

		if allStrings {
			if len(parts) == 0 {
				return "", false
			}

			return strings.Join(parts, ", "), true
		}
	case []string:
		if len(x) == 0 {
			return "", false
		}

		return strings.Join(x, ", "), true
	case bool:
		return strconv.FormatBool(x), true
	case json.Number:
		return x.String(), true
	}

	if n, ok := matrixCellNumber(v); ok {
		return strconv.FormatFloat(n, 'f', -1, 64), true
	}

	if b, err := json.Marshal(v); err == nil && len(b) > 0 {
		return string(b), true
	}

	return "", false
}

// ListComparisonsFilter holds optional filters for the comparison list.
type ListComparisonsFilter struct {
	TypeID     pgtype.UUID
	SpaceID    pgtype.UUID
	Depth      string
	Status     string
	Visibility string
	// Deleted selects the soft-delete view: "" = live only, "only" = deleted
	// only, "all" = both. Only settable by admin list paths.
	Deleted string
	Limit   int32
	Offset  int32
}

// ListComparisons returns a page of comparison content rows for the platform,
// optionally filtered by type_id and space_id (Section 30, BUG-007/BUG-008).
// Pagination is offset-based per conventions/api-response-format.md.
func (s *Service) ListComparisons(ctx context.Context, f ListComparisonsFilter) ([]gen.ListComparisonsFilteredRow, error) {
	if f.Limit <= 0 || f.Limit > MaxPageSize {
		f.Limit = DefaultPageSize
	}

	if f.Offset < 0 {
		f.Offset = 0
	}

	return s.store.listComparisonsFiltered(ctx, gen.ListComparisonsFilteredParams{
		SpaceID:    f.SpaceID,
		TypeID:     f.TypeID,
		PageOffset: f.Offset,
		PageLimit:  f.Limit,
	})
}

// ListComparisonsAdmin returns all non-deleted comparison content rows for the
// platform, optionally filtered by type_id, space_id, depth, status, and visibility.
// This is used by the admin comparison manager and includes drafts, private, and
// unpublished rows. It uses the JCE filtered list so depth and promoted_from
// metadata are available.
func (s *Service) ListComparisonsAdmin(ctx context.Context, f ListComparisonsFilter) ([]gen.ListComparisonsWithFiltersRow, error) {
	if f.Limit <= 0 || f.Limit > MaxPageSize {
		f.Limit = DefaultPageSize
	}

	if f.Offset < 0 {
		f.Offset = 0
	}

	var typeIDs []pgtype.UUID
	if f.TypeID.Valid {
		typeIDs = []pgtype.UUID{f.TypeID}
	}

	res, err := s.ListJCEComparisons(ctx, JCEComparisonFilter{
		SpaceID:        f.SpaceID,
		TypeIDs:        typeIDs,
		Depth:          f.Depth,
		Status:         f.Status,
		Visibility:     f.Visibility,
		Deleted:        f.Deleted,
		Limit:          f.Limit,
		Offset:         f.Offset,
		BypassAudience: true,
	})
	if err != nil {
		return nil, err
	}

	rows := make([]gen.ListComparisonsWithFiltersRow, len(res.Items))
	for i, it := range res.Items {
		rows[i] = it.ListComparisonsWithFiltersRow
	}

	return rows, nil
}

// DeleteJCEComparisonCaches deletes the JCE freshness cache for a comparison
// after its values or metadata change. The deletion is best-effort; a Valkey
// error is logged but not returned, so the primary operation always succeeds.
func (s *Service) DeleteJCEComparisonCaches(ctx context.Context, contentID pgtype.UUID) {
	if s.vk == nil {
		return
	}

	if err := s.vk.Del(ctx, "jc:jce:freshness:"+contentID.String()).Err(); err != nil {
		slog.Warn("comparison: failed to delete JCE freshness cache", "error", err)
	}
}
