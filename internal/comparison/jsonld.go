package comparison

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/media"
)

// comparisonJSONLDFields builds the scalar interpolation map for the seeded
// comparison WebPage/ItemList template. The matrix itself is injected after
// interpolation because it is a nested items×dimensions structure rather
// than a scalar field.
func comparisonJSONLDFields(c gen.GetComparisonBySlugOrIDRow, canonicalURL string) map[string]string {
	desc := ""
	if c.MetaDescription != nil {
		desc = *c.MetaDescription
	}
	if desc == "" {
		desc = content.ExcerptFromBody(c.Body, c.BodyHtml, 160)
	}

	coverImageURL := ""
	if c.FeaturedStorageBucket != nil && c.FeaturedStoragePath != nil {
		coverImageURL = media.MediaURL(*c.FeaturedStorageBucket, *c.FeaturedStoragePath, media.ImageProxyOpts{})
	}

	authorName := c.AuthorName
	if c.AuthorDisplayName != nil && *c.AuthorDisplayName != "" {
		authorName = *c.AuthorDisplayName
	}

	authorProfileURL := ""
	if c.AuthorUsername != "" {
		authorProfileURL = originFromURL(canonicalURL) + "/u/" + c.AuthorUsername
	}

	return map[string]string{
		"title":              c.Title,
		"description":        desc,
		"canonical_url":      canonicalURL,
		"published_at":       comparisonJSONLDTimestamp(c.PublishedAt),
		"updated_at":         comparisonJSONLDTimestamp(c.UpdatedAt),
		"created_at":         comparisonJSONLDTimestamp(c.CreatedAt),
		"cover_image_url":    coverImageURL,
		"author_name":        authorName,
		"author_profile_url": authorProfileURL,
	}
}

// comparisonJSONLDTimestamp renders a pg timestamp as RFC3339. Kept as a
// small helper so an unpublished draft does not leak a zero-date string.
func comparisonJSONLDTimestamp(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}
	return t.Time.UTC().Format(time.RFC3339)
}

// originFromURL returns scheme://host for an absolute URL. JSON-LD profile
// links are absolute when the canonical page URL is absolute.
func originFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// ResolveComparisonJSONLDByContentID loads the batched comparison page and
// resolves its matrix JSON-LD. It implements content.ComparisonJSONLDResolver
// without the content package importing comparison.
func (s *Service) ResolveComparisonJSONLDByContentID(ctx context.Context, contentID pgtype.UUID, canonicalURL string) (json.RawMessage, error) {
	page, err := s.GetJCEComparisonPage(ctx, contentID.String())
	if err != nil {
		return nil, fmt.Errorf("loading comparison page for JSON-LD: %w", err)
	}
	return s.ResolveComparisonJSONLD(ctx, page, canonicalURL)
}

// ResolveComparisonJSONLD resolves the admin-managed comparison JSON-LD
// template and injects the live matrix into its mainEntity ItemList. A
// missing/inactive template returns nil, matching the content package's
// template-resolution contract.
func (s *Service) ResolveComparisonJSONLD(ctx context.Context, page JCEComparisonPage, canonicalURL string) (json.RawMessage, error) {
	if s.contentSvc == nil {
		return nil, nil
	}

	raw, err := s.contentSvc.ResolveJSONLD(ctx, content.TypeComparison, comparisonJSONLDFields(page.Comparison.Content, canonicalURL))
	if err != nil {
		return nil, fmt.Errorf("resolving comparison JSON-LD template: %w", err)
	}
	if len(raw) == 0 {
		return nil, nil
	}

	return injectComparisonMatrixJSONLD(raw, page.Matrix, canonicalURL), nil
}

// injectComparisonMatrixJSONLD writes itemListElement/numberOfItems into the
// first ItemList node in a resolved JSON-LD document. Best-effort: malformed
// input is returned unchanged.
func injectComparisonMatrixJSONLD(jsonLd []byte, matrix []ComparisonMatrixItem, canonicalURL string) []byte {
	var doc any
	if err := json.Unmarshal(jsonLd, &doc); err != nil {
		return jsonLd
	}

	list := comparisonItemListNode(doc)
	if list == nil {
		return jsonLd
	}

	elements := make([]map[string]any, 0, len(matrix))
	for i := range matrix {
		position := i + 1
		itemNode := comparisonJSONLDItemNode(matrix[i])
		elements = append(elements, map[string]any{
			"@type":    "ListItem",
			"position": position,
			"url":      fmt.Sprintf("%s#item-%d", canonicalURL, position),
			"item":     itemNode,
		})
	}

	list["itemListElement"] = elements
	list["numberOfItems"] = len(matrix)

	out, err := json.Marshal(doc)
	if err != nil {
		return jsonLd
	}
	return out
}

// comparisonItemListNode prefers the template's WebPage.mainEntity node and
// otherwise finds the first exact ItemList object in the document. Exact-type
// matching avoids confusing BreadcrumbList with the comparison matrix list.
func comparisonItemListNode(doc any) map[string]any {
	root, ok := doc.(map[string]any)
	if !ok {
		return nil
	}
	if main, ok := root["mainEntity"].(map[string]any); ok && jsonLDTypeIs(main, "ItemList") {
		return main
	}
	return findJSONLDTypeNode(doc, "ItemList")
}

func findJSONLDTypeNode(node any, typ string) map[string]any {
	switch v := node.(type) {
	case map[string]any:
		if jsonLDTypeIs(v, typ) {
			return v
		}
		for _, child := range v {
			if found := findJSONLDTypeNode(child, typ); found != nil {
				return found
			}
		}
	case []any:
		for _, child := range v {
			if found := findJSONLDTypeNode(child, typ); found != nil {
				return found
			}
		}
	}
	return nil
}

func jsonLDTypeIs(node map[string]any, typ string) bool {
	switch t := node["@type"].(type) {
	case string:
		return t == typ
	case []any:
		for _, x := range t {
			if s, ok := x.(string); ok && s == typ {
				return true
			}
		}
	}
	return false
}

// comparisonJSONLDItemNode converts one matrix column into a schema.org
// entity node. additionalProperty carries every populated matrix cell as a
// machine-readable PropertyValue; empty cells are omitted by design.
func comparisonJSONLDItemNode(row ComparisonMatrixItem) map[string]any {
	item := row.Item
	node := map[string]any{
		"@type": comparisonItemSchemaType(item.ItemRef),
		"name":  item.Title,
	}

	if item.Description != nil && *item.Description != "" {
		node["description"] = *item.Description
	}
	if row.Visual.AvatarURL != "" {
		node["image"] = row.Visual.AvatarURL
	}
	if row.Visual.URL != "" {
		node["url"] = row.Visual.URL
	}

	props := make([]map[string]any, 0, len(row.Dimensions))
	for _, dim := range row.Dimensions {
		value, ok := comparisonJSONLDCellValue(dim)
		if !ok {
			continue
		}
		prop := map[string]any{
			"@type":      "PropertyValue",
			"propertyID": dim.DimensionID.String(),
			"name":       dim.Label,
			"value":      value,
		}
		if dim.Type == DimensionTypeCurrency && dim.CurrencyCode != "" {
			prop["unitText"] = dim.CurrencyCode
		}
		props = append(props, prop)
	}
	if len(props) > 0 {
		node["additionalProperty"] = props
	}

	return node
}

// comparisonJSONLDCellValue mirrors the visible matrix fallback order — the
// write path does not constrain which value slot a dimension type uses, so a
// boolean dimension can legitimately carry text ("true") and a numeric one a
// bare string. Structured data must reflect what the matrix renders: values
// are typed when they parse as the dimension's type and otherwise carried as
// text. Whitespace-only text is treated as empty so no "" values are emitted.
func comparisonJSONLDCellValue(dim ComparisonMatrixDimension) (any, bool) {
	isNumeric := dim.Type == DimensionTypeRating || dim.Type == DimensionTypeNumber || dim.Type == DimensionTypeCurrency

	// Currency dimensions render their normalized numeric slot first (the
	// matrix formats it as money), matching formatValue in the matrix page.
	if dim.Type == DimensionTypeCurrency && dim.ValueRating != nil {
		return *dim.ValueRating, true
	}

	if dim.Value != nil {
		if text := strings.TrimSpace(*dim.Value); text != "" {
			switch {
			case dim.Type == DimensionTypeBoolean:
				if b, err := strconv.ParseBool(strings.ToLower(text)); err == nil {
					return b, true
				}
			case isNumeric:
				if n, err := strconv.ParseFloat(text, 64); err == nil {
					return n, true
				}
			}
			return text, true
		}
	}

	if dim.ValueRating != nil {
		return *dim.ValueRating, true
	}
	if dim.ValueBoolean != nil {
		return *dim.ValueBoolean, true
	}

	return nil, false
}

// comparisonItemSchemaType maps item_ref entity kinds to the most specific
// safe schema.org type defined by §30. Unknown/manual items remain Thing.
func comparisonItemSchemaType(raw json.RawMessage) string {
	var ref struct {
		Type string `json:"type"`
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &ref)
	}

	switch ref.Type {
	case "university":
		return "CollegeOrUniversity"
	case "country":
		return "Country"
	case "state":
		return "State"
	case "city", "col_city":
		return "City"
	case "course":
		return "Course"
	case "mentor":
		return "Person"
	case "job", "job_listing":
		return "JobPosting"
	case "organization", "bank", "provider":
		return "Organization"
	case "product", "deal":
		return "Product"
	case "visa_route", "scholarship", "languagetest", "remittance", "travel", "pof_requirement":
		return "Service"
	case "guide":
		return "Article"
	case "comparison":
		return "WebPage"
	case "credential_pathway":
		return "Course"
	default:
		return "Thing"
	}
}
