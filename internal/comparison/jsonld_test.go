package comparison

import (
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
)

func testUUID(t *testing.T, raw string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		t.Fatalf("scanning uuid: %v", err)
	}
	return id
}

func decodeComparisonJSONLD(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("invalid JSON-LD: %v (%s)", err, raw)
	}
	return doc
}

func TestInjectComparisonMatrixJSONLD(t *testing.T) {
	textValue := "Strong research output"
	boolValue := true
	ratingValue := 4.7
	currencyValue := 24500.0
	dimText := testUUID(t, "11111111-1111-1111-1111-111111111111")
	dimBool := testUUID(t, "22222222-2222-2222-2222-222222222222")
	dimRating := testUUID(t, "33333333-3333-3333-3333-333333333333")
	dimCurrency := testUUID(t, "44444444-4444-4444-4444-444444444444")

	matrix := []ComparisonMatrixItem{
		{
			Item: gen.ListComparisonItemsByContentRow{
				ID:          testUUID(t, "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"),
				Title:       "University of Toronto",
				Description: ptrString("Public research university"),
				ItemRef:     json.RawMessage(`{"type":"university","id":"u1"}`),
			},
			Visual: ComparisonMatrixItemVisual{
				AvatarURL: "https://cdn.example.com/uoft.png",
				URL:       "https://japa.to/universities/university-of-toronto",
			},
			Dimensions: []ComparisonMatrixDimension{
				{DimensionID: dimText, Label: "Research", Type: DimensionTypeText, Value: &textValue},
				{DimensionID: dimBool, Label: "Scholarships", Type: DimensionTypeBoolean, ValueBoolean: &boolValue},
				{DimensionID: dimRating, Label: "Overall rating", Type: DimensionTypeRating, ValueRating: &ratingValue},
				{DimensionID: dimCurrency, Label: "Tuition", Type: DimensionTypeCurrency, ValueRating: &currencyValue, CurrencyCode: "CAD"},
				{DimensionID: testUUID(t, "55555555-5555-5555-5555-555555555555"), Label: "Missing", Type: DimensionTypeText},
			},
		},
		{
			Item: gen.ListComparisonItemsByContentRow{
				ID:      testUUID(t, "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"),
				Title:   "McGill University",
				ItemRef: json.RawMessage(`{"type":"university","id":"u2"}`),
			},
			Dimensions: []ComparisonMatrixDimension{
				{DimensionID: dimText, Label: "Research", Type: DimensionTypeText, Value: &textValue},
			},
		},
	}

	template := json.RawMessage(`{
		"@context":"https://schema.org",
		"@type":"WebPage",
		"url":"https://japa.to/comparisons/best-universities",
		"mainEntity":{"@type":"ItemList","name":"Best universities","itemListElement":[],"numberOfItems":0}
	}`)

	out := injectComparisonMatrixJSONLD(template, matrix, "https://japa.to/comparisons/best-universities")
	doc := decodeComparisonJSONLD(t, out)
	mainEntity, ok := doc["mainEntity"].(map[string]any)
	if !ok {
		t.Fatalf("mainEntity missing: %#v", doc)
	}
	if got := mainEntity["numberOfItems"]; got != float64(2) {
		t.Fatalf("numberOfItems = %#v, want 2", got)
	}

	elements, ok := mainEntity["itemListElement"].([]any)
	if !ok || len(elements) != 2 {
		t.Fatalf("itemListElement = %#v, want two rows", mainEntity["itemListElement"])
	}

	first := elements[0].(map[string]any)
	if first["position"] != float64(1) {
		t.Errorf("first position = %#v, want 1", first["position"])
	}
	if first["url"] != "https://japa.to/comparisons/best-universities#item-1" {
		t.Errorf("first url = %#v", first["url"])
	}
	item := first["item"].(map[string]any)
	if item["@type"] != "CollegeOrUniversity" {
		t.Errorf("item type = %#v, want CollegeOrUniversity", item["@type"])
	}
	if item["name"] != "University of Toronto" {
		t.Errorf("item name = %#v", item["name"])
	}
	if item["image"] != "https://cdn.example.com/uoft.png" {
		t.Errorf("item image = %#v", item["image"])
	}
	if item["url"] != "https://japa.to/universities/university-of-toronto" {
		t.Errorf("item url = %#v", item["url"])
	}

	props, ok := item["additionalProperty"].([]any)
	if !ok || len(props) != 4 {
		t.Fatalf("additionalProperty = %#v, want four populated cells", item["additionalProperty"])
	}
	if props[0].(map[string]any)["value"] != textValue {
		t.Errorf("text value = %#v", props[0].(map[string]any)["value"])
	}
	if props[1].(map[string]any)["value"] != true {
		t.Errorf("boolean value = %#v", props[1].(map[string]any)["value"])
	}
	if props[2].(map[string]any)["value"] != ratingValue {
		t.Errorf("rating value = %#v", props[2].(map[string]any)["value"])
	}
	currency := props[3].(map[string]any)
	if currency["value"] != currencyValue || currency["unitText"] != "CAD" {
		t.Errorf("currency prop = %#v", currency)
	}
	if currency["propertyID"] != dimCurrency.String() {
		t.Errorf("propertyID = %#v, want %s", currency["propertyID"], dimCurrency.String())
	}
}

func TestComparisonItemSchemaType(t *testing.T) {
	tests := map[string]string{
		`{"type":"university"}`:   "CollegeOrUniversity",
		`{"type":"country"}`:      "Country",
		`{"type":"state"}`:        "State",
		`{"type":"city"}`:         "City",
		`{"type":"course"}`:       "Course",
		`{"type":"mentor"}`:       "Person",
		`{"type":"job_listing"}`:  "JobPosting",
		`{"type":"organization"}`: "Organization",
		`{"type":"product"}`:      "Product",
		`{"type":"visa_route"}`:   "Service",
		`{"type":"unknown"}`:      "Thing",
		`{}`:                      "Thing",
	}
	for raw, want := range tests {
		if got := comparisonItemSchemaType(json.RawMessage(raw)); got != want {
			t.Errorf("comparisonItemSchemaType(%s) = %q, want %q", raw, got, want)
		}
	}
}

func ptrString(s string) *string { return &s }

func TestComparisonJSONLDCellValueFallbacks(t *testing.T) {
	str := func(v string) *string { return &v }
	boolPtr := func(v bool) *bool { return &v }
	floatPtr := func(v float64) *float64 { return &v }

	cases := []struct {
		name   string
		dim    ComparisonMatrixDimension
		want   any
		wantOK bool
	}{
		{
			name:   "boolean dimension parses text true",
			dim:    ComparisonMatrixDimension{Type: DimensionTypeBoolean, Value: str("true")},
			want:   true,
			wantOK: true,
		},
		{
			name:   "boolean dimension parses text false",
			dim:    ComparisonMatrixDimension{Type: DimensionTypeBoolean, Value: str("False")},
			want:   false,
			wantOK: true,
		},
		{
			name:   "boolean dimension carries non-parseable text",
			dim:    ComparisonMatrixDimension{Type: DimensionTypeBoolean, Value: str("sometimes")},
			want:   "sometimes",
			wantOK: true,
		},
		{
			name:   "boolean dimension falls through to typed slot",
			dim:    ComparisonMatrixDimension{Type: DimensionTypeBoolean, ValueBoolean: boolPtr(true)},
			want:   true,
			wantOK: true,
		},
		{
			name:   "whitespace-only text is omitted",
			dim:    ComparisonMatrixDimension{Type: DimensionTypeText, Value: str("   ")},
			wantOK: false,
		},
		{
			name:   "whitespace-only text falls through to typed slots",
			dim:    ComparisonMatrixDimension{Type: DimensionTypeText, Value: str("  "), ValueBoolean: boolPtr(false)},
			want:   false,
			wantOK: true,
		},
		{
			name:   "numeric dimension parses numeric text",
			dim:    ComparisonMatrixDimension{Type: DimensionTypeNumber, Value: str("42.5")},
			want:   42.5,
			wantOK: true,
		},
		{
			name:   "numeric dimension carries non-numeric text",
			dim:    ComparisonMatrixDimension{Type: DimensionTypeNumber, Value: str("high")},
			want:   "high",
			wantOK: true,
		},
		{
			name:   "currency prefers numeric slot over text",
			dim:    ComparisonMatrixDimension{Type: DimensionTypeCurrency, Value: str("cheap"), ValueRating: floatPtr(999.0)},
			want:   999.0,
			wantOK: true,
		},
		{
			name:   "rating uses typed slot",
			dim:    ComparisonMatrixDimension{Type: DimensionTypeRating, ValueRating: floatPtr(3.5)},
			want:   3.5,
			wantOK: true,
		},
		{
			name:   "empty dimension is omitted",
			dim:    ComparisonMatrixDimension{Type: DimensionTypeText},
			wantOK: false,
		},
		{
			name:   "text is trimmed",
			dim:    ComparisonMatrixDimension{Type: DimensionTypeText, Value: str("  padded  ")},
			want:   "padded",
			wantOK: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := comparisonJSONLDCellValue(tc.dim)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (value %#v)", ok, tc.wantOK, got)
			}
			if tc.wantOK && got != tc.want {
				t.Fatalf("value = %#v, want %#v", got, tc.want)
			}
		})
	}
}
