package wiki

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"golang.org/x/sync/singleflight"

	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/valkey"
)

// Wiki entity directory (§80 Entity Directory amendment): /wiki/e and
// /wiki/e/{type} — the index + per-kind listing surfaces. The kind→table
// binding is wiki_entity_kinds (source_table/id_column/slug_column);
// name/discriminator columns are fixed per kind mirroring ResolveEntityRef.
// All identifiers interpolated into dynamic SQL come from the kinds row —
// never from request input.

// kindListSource describes each entity kind's listing source: the FROM
// clause (joins allowed), the name/slug expressions, and the base WHERE —
// all fixed constants, never request-derived. Mirrors ResolveEntityRef.
type kindListSource struct {
	from     string
	idExpr   string // qualified — joins make bare "id" ambiguous
	nameExpr string
	slugExpr string
	where    string
}

var kindListSources = map[string]kindListSource{
	"visa_route": {
		"visa_routes", "id", "name", "slug", "is_active = true",
	},
	"organization": {
		"organizations", "id", "name", "slug", "deleted_at IS NULL AND status = 'active'",
	},
	"bank": {
		"banks", "id", "name", "slug", "is_active = true",
	},
	"embassy": {
		"embassies", "id", "name", "slug", "is_active = true",
	},
	"course": {
		"university_course_offerings o JOIN university_course_catalog c ON c.id = o.course_id",
		"o.id", "c.title", "o.slug", "o.deleted_at IS NULL AND o.is_published = true",
	},
	"program": {
		"university_course_catalog", "id", "title", "slug", "deleted_at IS NULL AND is_published = true",
	},
	"scholarship": {
		"scholarships", "id", "title", "slug", "",
	},
	// Products, providers and deals are intentionally absent: like mentors,
	// they are comparison entities (JCE resolvers) with dedicated surfaces
	// (/products, /products/deals, /deal/{provider}) — they do not surface
	// under /wiki/e.
}

// kindDiscriminatorColumn maps kind → its discriminator column, "" = none.
var kindDiscriminatorColumn = map[string]string{
	"visa_route":   "visa_category",
	"organization": "org_type",
}

// EntityKindTypeDTO is one discriminated type entry on the index —
// e.g. student_visa inside visa_route, each linking to its own listing.
type EntityKindTypeDTO struct {
	Slug  string `json:"slug"`
	Label string `json:"label"`
	Count int64  `json:"entity_count"`
}

// EntityKindDTO is one entry on the /wiki/e index.
type EntityKindDTO struct {
	Kind        string              `json:"kind"`
	Label       string              `json:"label"`
	EntityCount int64               `json:"entity_count"`
	Types       []EntityKindTypeDTO `json:"types,omitempty"`
}

// EntityDirectoryItem is one row on /wiki/e/{type}.
type EntityDirectoryItem struct {
	ID            string `json:"id"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Discriminator string `json:"discriminator,omitempty"`
	Href          string `json:"href"` // canonical /wiki/e/{type_slug}/{slug}/overview
}

// entityIndexFlight collapses concurrent cold-cache recomputes of the
// /wiki/e index — without it a burst fans out the COUNT(*) storm once
// per in-flight request.
var entityIndexFlight singleflight.Group

// entityIndexCacheTTL bounds staleness of the /wiki/e index counts. Counts
// are expensive (one COUNT(*) per kind + per discriminated type) and change
// slowly — a short cache collapses the fan-out to a single Valkey GET.
// Tunable via system_settings wiki.entity_index_cache_ttl_seconds;
// 0 disables the cache (no read, no write).
func (s *Service) entityIndexCacheTTL(ctx context.Context) time.Duration {
	secs := 300
	if s.settings != nil {
		secs = s.settings.GetIntOr(ctx, "wiki.entity_index_cache_ttl_seconds", 300)
	}
	if secs < 0 {
		secs = 300
	}

	return time.Duration(secs) * time.Second
}

// ListEntityKinds serves the /wiki/e index — every kind with a live count
// from its source table.
func (s *Service) ListEntityKinds(ctx context.Context) ([]EntityKindDTO, error) {
	cacheKey := valkey.MustKey("wiki:entity_index")
	ttl := s.entityIndexCacheTTL(ctx)
	if s.vk != nil && ttl > 0 {
		if cached, err := s.vk.Get(ctx, cacheKey).Result(); err == nil && cached != "" {
			var hit []EntityKindDTO
			if err := json.Unmarshal([]byte(cached), &hit); err == nil {
				return hit, nil
			}
		}
	}

	// WithoutCancel: the leader's request may finish before the counts do —
	// waiters still need the result. WithTimeout re-imposes a hard ceiling so
	// a stalled DB cannot leak the detached work indefinitely.
	v, err, _ := entityIndexFlight.Do("kinds", func() (any, error) {
		detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return s.listEntityKindsUncached(detached)
	})
	if err != nil {
		return nil, err
	}
	out, _ := v.([]EntityKindDTO)

	if s.vk != nil && ttl > 0 {
		if raw, err := json.Marshal(out); err == nil {
			_ = s.vk.Set(ctx, cacheKey, raw, ttl).Err()
		}
	}

	return out, nil
}

// listEntityKindsUncached is the DB-backed body of ListEntityKinds.
func (s *Service) listEntityKindsUncached(ctx context.Context) ([]EntityKindDTO, error) {
	kinds, err := s.store.read.ListWikiEntityKinds(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing entity kinds: %w", err)
	}

	out := make([]EntityKindDTO, 0, len(kinds))
	for _, k := range kinds {
		var n int64
		// Count through the same FROM/WHERE as the listing so the index
		// total matches what /wiki/e/{type} actually shows (active,
		// published, non-deleted rows only).
		from, where := k.SourceTable, ""
		if src, ok := kindListSources[k.EntityKind]; ok {
			from = src.from
			if src.where != "" {
				where = " WHERE " + src.where
			}
		}
		if err := s.store.pool.Reader.QueryRow(ctx,
			fmt.Sprintf("SELECT count(*) FROM %s%s", from, where)).Scan(&n); err != nil {
			n = 0
		}
		out = append(out, EntityKindDTO{Kind: k.EntityKind, Label: k.Label, EntityCount: n})
	}

	// Expand discriminated kinds into per-type entries — each type links to
	// its own filtered listing (/wiki/e/{type_slug}).
	for i := range out {
		src, ok := kindListSources[out[i].Kind]
		discCol := kindDiscriminatorColumn[out[i].Kind]
		if !ok || discCol == "" {
			continue
		}

		typeRows, err := s.store.read.ListEntityWikiTypesByKind(ctx, &out[i].Kind)
		if err != nil {
			continue
		}

		for _, tr := range typeRows {
			dv := DiscriminatorValue(tr.EntityDiscriminator)
			if dv == "" {
				continue // undiscriminated type = the kind listing itself
			}

			var tn int64
			clause := src.where
			if clause == "" {
				clause = fmt.Sprintf("%s = $1", discCol)
			} else {
				clause += fmt.Sprintf(" AND %s = $1", discCol)
			}
			if err := s.store.pool.Reader.QueryRow(ctx,
				fmt.Sprintf("SELECT count(*) FROM %s WHERE %s", src.from, clause), dv).Scan(&tn); err != nil {
				tn = 0
			}

			out[i].Types = append(out[i].Types, EntityKindTypeDTO{Slug: tr.Slug, Label: tr.TypeName, Count: tn})
		}
	}

	return out, nil
}

// ListEntitiesByKind pages one kind's entities. The URL slug may be an
// entity kind ('visa_route') or a wiki type key ('student_visa') — type
// keys resolve through wiki_type_configs to their kind + discriminator
// filter, so each discriminated type gets its own listing.
func (s *Service) ListEntitiesByKind(ctx context.Context, slug, q string, limit, offset int) ([]EntityDirectoryItem, int64, string, error) {
	if limit <= 0 || limit > 100 {
		limit = 24
	}
	if offset < 0 {
		offset = 0
	}

	kind, discFilter, label := slug, "", ""
	if tc, err := s.store.GetEntityKindConfig(ctx, slug); err == nil && tc.EntityKind != nil && *tc.EntityKind != "" {
		kind = *tc.EntityKind
		discFilter = DiscriminatorValue(tc.EntityDiscriminator)
		label = tc.TypeName
		if tc.Label != nil && *tc.Label != "" {
			label = *tc.Label
		}
	} else if kc, err := s.store.read.GetWikiEntityKind(ctx, slug); err == nil {
		label = kc.Label
	} else {
		return nil, 0, "", err
	}

	src, ok := kindListSources[kind]
	if !ok {
		return nil, 0, "", pgx.ErrNoRows // kind exists but has no listing adapter → 404
	}
	discCol := kindDiscriminatorColumn[kind]

	selectDisc := "NULL::text AS discriminator"
	orderBy := src.slugExpr
	if discCol != "" {
		selectDisc = discCol + " AS discriminator"
		orderBy = src.nameExpr
	}

	where := src.where
	args := []any{}
	argN := 1
	nextArg := func() int {
		i := argN
		argN++
		return i
	}
	if discFilter != "" && discCol != "" {
		clause := fmt.Sprintf("%s = $%d", discCol, nextArg())
		args = append(args, discFilter)
		if where == "" {
			where = clause
		} else {
			where += " AND " + clause
		}
	}
	if q != "" {
		clause := fmt.Sprintf("%s ILIKE '%%' || wiki_like_escape($%d) || '%%' ESCAPE chr(92)", src.nameExpr, nextArg())
		args = append(args, q)
		if where == "" {
			where = clause
		} else {
			where += " AND " + clause
		}
	}
	if where != "" {
		where = " WHERE " + where
	}

	var total int64
	if err := s.store.pool.Reader.QueryRow(ctx,
		fmt.Sprintf("SELECT count(*) FROM %s%s", src.from, where), args...).Scan(&total); err != nil {
		return nil, 0, "", fmt.Errorf("counting %s entities: %w", kind, err)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf(
		"SELECT %s AS id, %s AS slug, %s AS name, %s FROM %s%s ORDER BY %s LIMIT %d OFFSET %d",
		src.idExpr, src.slugExpr, src.nameExpr, selectDisc, src.from, where, orderBy, limit, offset))

	rows, err := s.store.pool.Reader.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, 0, "", fmt.Errorf("listing %s entities: %w", kind, err)
	}
	defer rows.Close()

	// Fetch the kind's enabled types once — canonical type resolution is a
	// pure function over this set (previously re-queried per row).
	typeRows, _ := s.store.read.ListEntityWikiTypesByKind(ctx, &kind)
	types := make([]EntityTypeDisc, 0, len(typeRows))
	for _, tr := range typeRows {
		types = append(types, EntityTypeDisc{
			Slug:               tr.Slug,
			DiscriminatorValue: DiscriminatorValue(tr.EntityDiscriminator),
		})
	}

	out := []EntityDirectoryItem{}
	for rows.Next() {
		var it EntityDirectoryItem
		var disc *string
		if err := rows.Scan(&it.ID, &it.Slug, &it.Name, &disc); err != nil {
			return nil, 0, "", err
		}
		if disc != nil {
			it.Discriminator = *disc
		}
		typeSlug := CanonicalEntityTypeSlug(it.Discriminator, types)
		if typeSlug == "" {
			typeSlug = slug
		}
		it.Href = fmt.Sprintf("/wiki/e/%s/%s/overview", typeSlug, it.Slug)
		out = append(out, it)
	}
	return out, total, label, rows.Err()
}

// HandleListEntityKinds serves GET /wiki/entity-kinds — the /wiki/e index.
func (h *Handlers) HandleListEntityKinds(w http.ResponseWriter, r *http.Request) {
	kinds, err := h.service.ListEntityKinds(r.Context())
	if err != nil {
		slog.Error("wiki: list entity kinds failed", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "get_failed", "Failed to list entity kinds")
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": kinds})
}

// HandleListEntitiesByKind serves GET /wiki/entity-kinds/{kind}/entities —
// the /wiki/e/{type} listing.
func (h *Handlers) HandleListEntitiesByKind(w http.ResponseWriter, r *http.Request) {
	kind := chi.URLParam(r, "kind")
	if kind == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_kind", "Entity kind is required")
		return
	}

	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	q := r.URL.Query().Get("q")

	items, total, label, err := h.service.ListEntitiesByKind(r.Context(), kind, q, limit, offset)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			errpkg.WriteError(w, http.StatusNotFound, "kind_not_found", "Entity kind not found")
			return
		}
		slog.Error("wiki: list entities failed", "kind", kind, "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "get_failed", "Failed to list entities")
		return
	}

	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{"items": items, "total": total, "kind": kind, "label": label},
	})
}

// ProductTypeCategory is one field-group category on a product type —
// e.g. overview/pricing/features, each becoming a custom_field_groups row
// (wiki_{type}_{cat}) plus a pool member on the comparison type.
type ProductTypeCategory struct {
	Slug  string `json:"slug"`
	Label string `json:"label"`
}

// CreateProductType provisions a new product "kind" in one chain (§80
// Product Domain): product_types row → per-category custom_field_groups →
// comparison_type_definitions (config.subtype → product resolver) →
// comparison_type_field_groups pool. Sequential writes — a partial failure
// leaves a usable type row, and re-runs are idempotent via unique slugs.
// Products are not wiki entities (same stance as mentors): no space_types /
// wiki_type_configs / page templates are provisioned — the new type is
// browseable on /products and comparable on /compare, never under /wiki/e.
func (s *Service) CreateProductType(ctx context.Context, slug, label, icon string, categories []ProductTypeCategory, config []byte) error {
	if slug == "" || label == "" {
		return fmt.Errorf("product type requires slug and label")
	}
	var serr error
	if slug, serr = normalizeSlug(slug); serr != nil {
		return serr
	}
	var iconVal *string
	if icon != "" {
		iconVal = &icon
	}
	cfg := []byte("{}")
	if len(config) > 0 {
		cfg = config
	}
	tx, err := s.store.pool.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.store.write.WithTx(tx)

	if _, err := q.CreateProductType(ctx, gen.CreateProductTypeParams{
		Slug: slug, Label: label, Icon: iconVal, Config: cfg,
	}); err != nil {
		return err
	}

	// Categories → field groups. Default to overview when unset — every
	// comparison type needs at least a bound group.
	if len(categories) == 0 {
		categories = []ProductTypeCategory{{Slug: "overview", Label: "Overview"}}
	}
	type groupRow struct {
		id       [16]byte
		category ProductTypeCategory
	}
	groups := make([]groupRow, 0, len(categories))
	for i, cat := range categories {
		gslug := "wiki_" + strings.ReplaceAll(slug, "-", "_") + "_" + strings.ReplaceAll(cat.Slug, "-", "_")
		g, err := q.CreateCustomFieldGroup(ctx, gen.CreateCustomFieldGroupParams{
			Name: label + " — " + cat.Label, Slug: gslug, IsSystem: true,
		})
		if err != nil {
			return fmt.Errorf("creating field group %s: %w", gslug, err)
		}
		// Bind the group to the type (entity_class = type slug) so
		// /custom-field-groups?entity_class={slug} resolves the schema.
		if _, err := q.CreateAssignment(ctx, gen.CreateAssignmentParams{
			GroupID: g.ID, EntityClass: slug, Position: int32(i),
		}); err != nil {
			return fmt.Errorf("assigning group %s: %w", gslug, err)
		}
		groups = append(groups, groupRow{id: g.ID.Bytes, category: cat})
	}

	// Comparison type: subtype filter → product resolver; config auto_fields
	// are the resolver-injected core dims (price/rating/deal).
	typeCfg, _ := json.Marshal(map[string]any{
		"subtype":        slug,
		"item_ref_types": []string{"product", "comparison"},
	})
	var overviewID [16]byte
	overviewID = groups[0].id
	desc := "Compare " + label
	ct, err := q.CreateComparisonType(ctx, gen.CreateComparisonTypeParams{
		Name: label, Slug: slug, Description: &desc, Icon: iconVal,
		FieldGroupID: pgtype.UUID{Bytes: overviewID, Valid: true},
		ItemLabel:    label, IsSystem: false, Config: typeCfg,
	})
	if err != nil {
		return fmt.Errorf("creating comparison type %s: %w", slug, err)
	}

	// Pool: every created group is a selectable category on the type.
	for i, g := range groups {
		lbl := g.category.Label
		isDef := i == 0
		if err := q.CreateComparisonTypeFieldGroup(ctx, gen.CreateComparisonTypeFieldGroupParams{
			TypeID: ct.ID, GroupID: pgtype.UUID{Bytes: g.id, Valid: true},
			Category: &g.category.Slug, Label: &lbl, Position: int32(i), IsDefault: isDef,
		}); err != nil {
			return fmt.Errorf("seeding pool for %s: %w", slug, err)
		}
	}

	return tx.Commit(ctx)
}

// HandleCreateProductType serves POST /admin/wiki/product-types.
func (h *Handlers) HandleCreateProductType(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Slug       string                `json:"slug"`
		Label      string                `json:"label"`
		Icon       string                `json:"icon"`
		Categories []ProductTypeCategory `json:"categories"`
		Config     json.RawMessage       `json:"config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_body", "Invalid request body")
		return
	}
	if body.Slug == "" || body.Label == "" {
		errpkg.WriteError(w, http.StatusBadRequest, "missing_field", "slug and label are required")
		return
	}
	if err := h.service.CreateProductType(r.Context(), body.Slug, body.Label, body.Icon, body.Categories, body.Config); err != nil {
		if errors.Is(err, errInvalidSlug) {
			errpkg.WriteError(w, http.StatusBadRequest, "invalid_slug", err.Error())
			return
		}
		var pge *pgconn.PgError
		if errors.As(err, &pge) && pge.Code == "23505" {
			errpkg.WriteError(w, http.StatusConflict, "slug_conflict", "A product type with this slug already exists")
			return
		}
		slog.Error("wiki: create product type failed", "slug", body.Slug, "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "create_failed", "Failed to create product type")
		return
	}
	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": map[string]any{"slug": body.Slug, "label": body.Label}})
}
