package server

// agent_tools_registry_contract_test.go — pins the static tool catalog's
// countSQL/readSQL entries against the generated schema models
// (internal/db/gen/models.go, always in sync with migrations by
// construction). The registry executes these statements generically, so
// sqlc cannot type-check them; the real failure mode is catalog drift — a
// migration renames or drops a column and the read starts erroring at
// runtime. This test fails at CI time instead.
//
// Verified contracts:
//  1. countSQL and readSQL of each entry reference the same base table,
//     and that table exists in the generated models;
//  2. every simple projection column exists in the table model — an alias,
//     expression, or JOIN anywhere but the documented mentorship_connection
//     read-model entry fails the test;
//  3. simple reads keep their single-row shape — id-first projection,
//     exactly one trailing WHERE condition `id = $1`;
//  4. countSQL keeps the plain SELECT COUNT(*) shape (mentorship excepted,
//     pinned separately).

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// modelColumns parses internal/db/gen/models.go and returns
// struct-name → column set, keyed by the json tags sqlc emits verbatim
// from the database columns.
func modelColumns(t *testing.T) map[string]map[string]bool {
	t.Helper()

	data, err := os.ReadFile("../db/gen/models.go")
	if err != nil {
		t.Fatalf("reading models.go: %v", err)
	}

	out := map[string]map[string]bool{}

	structRe := regexp.MustCompile(`(?m)^type (\w+) struct \{$`)
	fieldRe := regexp.MustCompile("^\t\\w+\\s+\\S+\\s+`json:\"(\\w+)[\",]")

	lines := strings.Split(string(data), "\n")

	var current string
	for _, line := range lines {
		if m := structRe.FindStringSubmatch(line); m != nil {
			current = m[1]
			out[current] = map[string]bool{}
			continue
		}
		if line == "}" {
			current = ""
			continue
		}
		if current == "" {
			continue
		}
		if m := fieldRe.FindStringSubmatch(line); m != nil {
			out[current][m[1]] = true
		}
	}

	return out
}

// camelize converts snake_case to CamelCase — the sqlc model naming base.
func camelize(s string) string {
	parts := strings.Split(s, "_")
	for i, p := range parts {
		if p == "" {
			continue
		}
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	return strings.Join(parts, "")
}

// resolveModel maps a table name to its sqlc model struct, trying the
// plural form first then sqlc's singularizations (trailing s dropped,
// ies → y). Returns "" when no variant exists.
func resolveModel(table string, models map[string]map[string]bool) string {
	candidates := []string{camelize(table)}
	if strings.HasSuffix(table, "ies") {
		candidates = append(candidates, camelize(table[:len(table)-3]+"y"))
	}
	if strings.HasSuffix(table, "s") {
		candidates = append(candidates, camelize(table[:len(table)-1]))
	}

	for _, c := range candidates {
		if _, ok := models[c]; ok {
			return c
		}
	}

	return ""
}

var (
	countShapeRe = regexp.MustCompile(`^SELECT COUNT\(\*\) FROM (\w+)$`)
	readPartsRe  = regexp.MustCompile(`(?i)^SELECT\s+(.+?)\s+FROM\s+(\w+)(?:\s+WHERE\s+(.+))?$`)
	identRe      = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)
)

func TestToolCatalogCountShapes(t *testing.T) {
	for _, def := range toolCatalog {
		m := countShapeRe.FindStringSubmatch(def.countSQL)
		if def.toolType == "mentorship_connection" {
			// The mentorship read-model counts bookings anchored to the
			// shadow listing — pinned in TestMentorshipReadModelShape.
			if m != nil {
				t.Errorf("mentorship_connection countSQL unexpectedly plain — review the pin")
			}
			continue
		}
		if def.toolType == "readiness_assessment" {
			// The readiness writers manage assessment forms, so the count is
			// filtered to forms.form_type='assessment' — pinned below.
			if m != nil {
				t.Errorf("readiness_assessment countSQL unexpectedly plain — review the pin")
			}
			continue
		}
		if m == nil {
			t.Errorf("%s: countSQL %q is not the plain SELECT COUNT(*) shape — "+
				"a non-plain count needs a documented pin like mentorship_connection", def.toolType, def.countSQL)
		}
	}
}

func TestToolCatalogColumnsExist(t *testing.T) {
	models := modelColumns(t)

	for _, def := range toolCatalog {
		if def.toolType == "mentorship_connection" {
			continue // pinned separately — a read-model projection, not a simple row scan
		}

		parts := readPartsRe.FindStringSubmatch(def.readSQL)
		if parts == nil {
			t.Errorf("%s: readSQL does not match the simple SELECT … FROM … shape", def.toolType)
			continue
		}

		projection, table, where := parts[1], parts[2], parts[3]

		// countSQL must reference the same table.
		if cm := countShapeRe.FindStringSubmatch(def.countSQL); cm != nil && cm[1] != table {
			t.Errorf("%s: countSQL table %q does not match readSQL table %q", def.toolType, cm[1], table)
		}

		model := resolveModel(table, models)
		if model == "" {
			t.Errorf("%s: table %q has no generated model — typo or missing migration?", def.toolType, table)
			continue
		}

		cols := models[model]

		// Projection must be bare comma-separated identifiers.
		for _, item := range strings.Split(projection, ",") {
			item = strings.TrimSpace(item)
			if !identRe.MatchString(item) {
				t.Errorf("%s: projection item %q is not a bare column — "+
					"expressions/aliases belong in a documented read-model pin", def.toolType, item)
				continue
			}
			if !cols[item] {
				t.Errorf("%s: column %q does not exist on %s — catalog drift, the read errors at runtime",
					def.toolType, item, table)
			}
		}

		// Single-row shape: id projected first, exactly WHERE id = $1 except
		// for documented filtered read models.
		first := strings.TrimSpace(strings.SplitN(projection, ",", 2)[0])
		if first != "id" {
			t.Errorf("%s: projection does not start with id", def.toolType)
		}
		expectedWhere := "id = $1"
		if def.toolType == "readiness_assessment" {
			expectedWhere = "id = $1 AND form_type = 'assessment'"
		}
		if strings.TrimSpace(where) != expectedWhere {
			t.Errorf("%s: WHERE tail %q is not exactly %q", def.toolType, where, expectedWhere)
		}
	}
}

// TestReadinessAssessmentReadModelShape pins the assessment-form filter:
// the dedicated writers return form ids, so generic readback must not drift
// back onto users' scored assessment_results rows.
func TestReadinessAssessmentReadModelShape(t *testing.T) {
	var def *toolCatalogDef
	for i := range toolCatalog {
		if toolCatalog[i].toolType == "readiness_assessment" {
			def = &toolCatalog[i]
		}
	}
	if def == nil {
		t.Skip("readiness_assessment no longer catalogued")
	}

	if !strings.Contains(def.countSQL, "FROM forms WHERE form_type = 'assessment'") {
		t.Errorf("readiness count lost its assessment-form filter: %q", def.countSQL)
	}
	if !strings.Contains(def.readSQL, "FROM forms WHERE id = $1 AND form_type = 'assessment'") {
		t.Errorf("readiness read lost its assessment-form filter: %q", def.readSQL)
	}
	if strings.Contains(def.readSQL, "assessment_results") || strings.Contains(def.countSQL, "assessment_results") {
		t.Errorf("readiness readback must not expose scored user results as the writer entity")
	}
}

// TestMentorshipReadModelShape pins the mentorship booking projection
// documented at the catalog site (service_bookings rows mapped back onto the
// legacy connection vocabulary). Any drift in its anchors fails here rather
// than at runtime.
func TestMentorshipReadModelShape(t *testing.T) {
	models := modelColumns(t)

	var def *toolCatalogDef
	for i := range toolCatalog {
		if toolCatalog[i].toolType == "mentorship_connection" {
			def = &toolCatalog[i]
		}
	}
	if def == nil {
		t.Skip("mentorship_connection no longer catalogued")
	}

	// The base table columns the projection reads must exist.
	bookings, ok := models["ServiceBooking"]
	if !ok {
		t.Fatal("service_bookings model missing")
	}
	for _, col := range []string{
		"id", "provider_user_id", "booker_user_id", "status", "meta", "note",
		"destination_space_id", "confirmed_at", "fulfilled_at", "cancelled_at",
		"cancel_reason", "created_at", "listing_meta_id",
	} {
		if !bookings[col] {
			t.Errorf("mentorship read-model references missing service_bookings.%s", col)
		}
	}

	// sqlc latinizes the singular — meta → metum.
	meta, ok := models["ServiceListingMetum"]
	if !ok {
		t.Fatal("service_listing_meta model missing")
	}
	if !meta["id"] || !meta["listing_kind"] {
		t.Errorf("mentorship read-model join columns missing on service_listing_meta")
	}

	// The legacy-id fallback and the kind anchor are load-bearing — pin them.
	if !strings.Contains(def.readSQL, `sb.meta->>'connection_id'`) {
		t.Errorf("mentorship read lost its legacy connection_id fallback")
	}
	if !strings.Contains(def.readSQL, `sm.listing_kind = 'mentorship'`) {
		t.Errorf("mentorship read lost its shadow-listing anchor")
	}
	if !strings.Contains(def.countSQL, `sm.listing_kind = 'mentorship'`) {
		t.Errorf("mentorship count lost its shadow-listing anchor")
	}
}

// TestToolCatalogNoDuplicateTypes guards the lookup loop — the first match
// wins, so a duplicate type silently shadows every later entry.
func TestToolCatalogNoDuplicateTypes(t *testing.T) {
	seen := map[string]bool{}
	for _, def := range toolCatalog {
		if seen[def.toolType] {
			t.Errorf("duplicate tool_type %q in catalog — first entry shadows the rest", def.toolType)
		}
		seen[def.toolType] = true
		if def.label == "" || def.category == "" {
			t.Errorf("%s: empty label or category", def.toolType)
		}
	}
}
