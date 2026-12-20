package enrich

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/extriple"
)

// --- fakes ---

type fakeExtractor struct {
	ext     extractor.Extraction
	err     error
	verrs   []extractor.ValidationError
	records []extractor.Extraction

	gotSchema    schemas.EntitySchema
	gotSourceURL string
	callCount    int
}

func (f *fakeExtractor) Extract(_ context.Context, schema schemas.EntitySchema, sourceURL, _, sourceText string) (extractor.ExtractResult, error) {
	f.callCount++
	f.gotSchema = schema
	f.gotSourceURL = sourceURL
	if f.err != nil {
		return extractor.ExtractResult{}, f.err
	}
	res := extractor.ExtractResult{Extraction: f.ext, Errors: f.verrs}
	if len(f.records) > 0 {
		res.Records = f.records
		res.Extraction = f.records[0]
	}
	return res, nil
}

type fakeHTTP struct {
	body   string
	status int
	err    error
}

func (f *fakeHTTP) Do(_ *http.Request) (*http.Response, error) {
	if f.err != nil {
		return nil, f.err
	}
	status := f.status
	if status == 0 {
		status = 200
	}
	body := f.body
	if body == "" {
		body = "<html><body><p>" + strings.Repeat("scholarship deadline funding amount eligibility ", 40) + "</p></body></html>"
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"text/html"}},
	}, nil
}

type fakeScholarshipStore struct {
	calls []gen.UpdateScholarshipParams
	err   error
}

func (f *fakeScholarshipStore) UpdateScholarship(_ context.Context, arg gen.UpdateScholarshipParams) error {
	if f.err != nil {
		return f.err
	}
	f.calls = append(f.calls, arg)
	return nil
}

type fakeVisaStore struct {
	calls []gen.UpdateVisaRouteIntelParams
	err   error
}

func (f *fakeVisaStore) UpdateVisaRouteIntel(_ context.Context, arg gen.UpdateVisaRouteIntelParams) error {
	if f.err != nil {
		return f.err
	}
	f.calls = append(f.calls, arg)
	return nil
}

// triple builds one extraction triple the way the extractor emits them —
// the applicators read .Value through the same helpers either way.
func triple(value any) extriple.Triple {
	return extriple.Triple{Value: value}
}

func scholarshipRow(mut func(*gen.Scholarship)) gen.Scholarship {
	row := gen.Scholarship{
		Title:     "Test Scholarship",
		SourceUrl: "https://example.edu/award",
		Country:   "CAN",
	}
	if mut != nil {
		mut(&row)
	}
	return row
}

// --- tests ---

// The core safety contract: a column that already carries a value must
// survive enrichment untouched even when the extraction offers a shinier
// one. Fill-empty-only is the whole point of the backfill.
func TestEnrichScholarshipNeverOverwritesFilledColumns(t *testing.T) {
	ext := extractor.Extraction{
		"title":        triple("Test Scholarship"),
		"university":   triple("Harvard University"),
		"degree_level": triple("Masters"),
	}
	fx := &fakeExtractor{ext: ext}
	store := &fakeScholarshipStore{}
	e := newForTest(fx, &fakeHTTP{})

	existingUniversity := "Oxford University"
	row := scholarshipRow(func(r *gen.Scholarship) {
		r.University = &existingUniversity // already filled — must survive
	})

	out := e.EnrichScholarship(context.Background(), store, row, false)

	if out.Status != StatusEnriched {
		t.Fatalf("status = %q, want enriched (err %s)", out.Status, out.Error)
	}
	if len(store.calls) != 1 {
		t.Fatalf("store calls = %d, want 1", len(store.calls))
	}
	params := store.calls[0]
	if params.University == nil || *params.University != existingUniversity {
		t.Errorf("University overwritten: got %v, want %q preserved", params.University, existingUniversity)
	}
	if params.DegreeLevel == nil || *params.DegreeLevel != "Masters" {
		t.Errorf("DegreeLevel not filled: got %v, want Masters", params.DegreeLevel)
	}
	for _, f := range out.Filled {
		if f == "university" {
			t.Error("university reported as filled despite being pre-filled")
		}
	}
}

// Editorial pins are absolute: an empty but overridden column stays empty.
func TestEnrichScholarshipRespectsEditorialOverridesOnEmptyColumns(t *testing.T) {
	ext := extractor.Extraction{
		"title":        triple("Test Scholarship"),
		"degree_level": triple("PhD"),
	}
	fx := &fakeExtractor{ext: ext}
	store := &fakeScholarshipStore{}
	e := newForTest(fx, &fakeHTTP{})

	row := scholarshipRow(func(r *gen.Scholarship) {
		r.EditorialOverrides = json.RawMessage(`{"degree_level": true}`)
		// DegreeLevel deliberately nil — empty but PINNED.
	})

	out := e.EnrichScholarship(context.Background(), store, row, false)

	if out.Status != StatusNoop {
		t.Fatalf("status = %q, want noop (pinned field must not fill)", out.Status)
	}
	if len(store.calls) != 0 {
		t.Errorf("store calls = %d, want 0 — pinned field must never be written", len(store.calls))
	}
}

func TestEnrichScholarshipDryRunWritesNothing(t *testing.T) {
	fx := &fakeExtractor{ext: extractor.Extraction{"title": triple("Test Scholarship"), "degree_level": triple("Masters")}}
	store := &fakeScholarshipStore{}
	e := newForTest(fx, &fakeHTTP{})

	out := e.EnrichScholarship(context.Background(), store, scholarshipRow(nil), true)

	if out.Status != StatusDryRun {
		t.Fatalf("status = %q, want dry-run", out.Status)
	}
	if len(out.WouldFill) == 0 {
		t.Error("WouldFill empty — dry-run must report what it would fill")
	}
	if len(store.calls) != 0 {
		t.Errorf("store calls = %d, want 0 in dry-run", len(store.calls))
	}
}

func TestEnrichScholarshipFetchFailureIsolatesRow(t *testing.T) {
	fx := &fakeExtractor{ext: extractor.Extraction{"title": triple("Test Scholarship"), "degree_level": triple("Masters")}}
	store := &fakeScholarshipStore{}
	e := newForTest(fx, &fakeHTTP{err: errors.New("connection refused")})

	out := e.EnrichScholarship(context.Background(), store, scholarshipRow(nil), false)

	if out.Status != StatusFetchFailed {
		t.Fatalf("status = %q, want fetch-failed", out.Status)
	}
	if fx.callCount != 0 {
		t.Error("extractor invoked despite fetch failure")
	}
	if len(store.calls) != 0 {
		t.Error("store written despite fetch failure")
	}
}

func TestEnrichScholarshipSoft404Skips(t *testing.T) {
	fx := &fakeExtractor{}
	store := &fakeScholarshipStore{}
	e := newForTest(fx, &fakeHTTP{body: "<html><body><h1>404 Not Found</h1><p>The page you requested could not be found</p></body></html>"})

	out := e.EnrichScholarship(context.Background(), store, scholarshipRow(nil), false)

	if out.Status != StatusSoft404 && out.Status != StatusNoText {
		t.Fatalf("status = %q, want soft-404 or no-extractable-text", out.Status)
	}
	if fx.callCount != 0 {
		t.Error("extractor invoked for an error page")
	}
}

func TestEnrichScholarshipExtractionFailure(t *testing.T) {
	fx := &fakeExtractor{err: errors.New("all providers failed")}
	store := &fakeScholarshipStore{}
	e := newForTest(fx, &fakeHTTP{})

	out := e.EnrichScholarship(context.Background(), store, scholarshipRow(nil), false)

	if out.Status != StatusExtractFailed {
		t.Fatalf("status = %q, want extract-failed", out.Status)
	}
	if len(store.calls) != 0 {
		t.Error("store written despite extraction failure")
	}
}

// The regression guard for the merge wiring itself: the schema dispatched
// must be the scholarship schema, and the row's own source URL must be the
// extraction's provenance input.
func TestEnrichScholarshipDispatchesCorrectSchemaAndURL(t *testing.T) {
	fx := &fakeExtractor{ext: extractor.Extraction{}}
	store := &fakeScholarshipStore{}
	e := newForTest(fx, &fakeHTTP{})

	row := scholarshipRow(nil)
	e.EnrichScholarship(context.Background(), store, row, false)

	if fx.gotSchema.EntityType != schemas.EntityTypeScholarship {
		t.Errorf("schema = %q, want scholarship", fx.gotSchema.EntityType)
	}
	if fx.gotSourceURL != row.SourceUrl {
		t.Errorf("source URL = %q, want row's %q", fx.gotSourceURL, row.SourceUrl)
	}
}

// Numeric/date/jsonb filled columns must join the skip-set — a zero-value
// misread here would silently overwrite real data.
func TestScholarshipFilledKeysTypes(t *testing.T) {
	row := scholarshipRow(func(r *gen.Scholarship) {
		r.Funding = json.RawMessage(`{"amount": 5000}`)
		r.Deadline = pgtype.Date{Valid: true}
		r.MinimumGpa = pgtype.Numeric{Valid: true}
		r.FieldsOfStudy = []string{"CS"}
	})
	filled := scholarshipFilledKeys(row)
	for _, key := range []string{"funding", "deadline", "minimum_gpa", "fields_of_study", "title", "country"} {
		if _, ok := filled[key]; !ok {
			t.Errorf("filled key %q missing — overwrite protection hole", key)
		}
	}
	for _, key := range []string{"degree_level", "application_fee", "contact_email"} {
		if _, ok := filled[key]; ok {
			t.Errorf("empty key %q marked filled — would block legitimate enrichment", key)
		}
	}
}

// Validation errors are per-field telemetry, not batch failure — the
// extractor's cleaned output already nulls the offending fields. A batch
// with warnings must still fill the good fields (regression: the first
// implementation discarded the entire extraction if any warning existed,
// making the tool nearly useless in practice).
func TestValidationWarningsDoNotBlockEnrichment(t *testing.T) {
	ext := extractor.Extraction{
		"title":      triple("Test Scholarship"),
		"university": triple("Harvard University"),
	}
	fx := &fakeExtractor{
		ext:   ext,
		verrs: []extractor.ValidationError{{Field: "minimum_gpa", Message: "coerce: not a number"}},
	}
	store := &fakeScholarshipStore{}
	e := newForTest(fx, &fakeHTTP{})

	row := scholarshipRow(nil)
	out := e.EnrichScholarship(context.Background(), store, row, false)

	if out.Status != StatusEnriched {
		t.Fatalf("status = %q, want enriched despite warnings (err %s)", out.Status, out.Error)
	}
	if len(out.Warnings) == 0 {
		t.Error("expected warnings to surface in the outcome")
	}
	if len(store.calls) != 1 || store.calls[0].University == nil || *store.calls[0].University != "Harvard University" {
		t.Errorf("good fields must still fill: %+v", store.calls)
	}
}

// Multi-record pages: a listing page returns several records — filling from
// records[0] blindly writes another entity's data into this row. The unique
// title match must be selected instead.
func TestMultiRecordSelectsUniqueTitleMatch(t *testing.T) {
	other := extractor.Extraction{
		"title":      triple("Different Award"),
		"university": triple("Wrong University"),
	}
	mine := extractor.Extraction{
		"title":      triple("Test Scholarship"),
		"university": triple("Right University"),
	}
	fx := &fakeExtractor{records: []extractor.Extraction{other, mine}}
	store := &fakeScholarshipStore{}
	e := newForTest(fx, &fakeHTTP{})

	row := scholarshipRow(nil) // Title: "Test Scholarship"
	out := e.EnrichScholarship(context.Background(), store, row, false)

	if out.Status != StatusEnriched {
		t.Fatalf("status = %q, want enriched (err %s)", out.Status, out.Error)
	}
	if len(store.calls) != 1 || store.calls[0].University == nil || *store.calls[0].University != "Right University" {
		t.Errorf("must fill from the matching record, got %+v", store.calls)
	}
}

// No unique identity match on a multi-record page → ambiguous, nothing
// written. Cross-contamination of a live row is worse than a skipped row.
func TestMultiRecordNoMatchIsAmbiguous(t *testing.T) {
	rec := extractor.Extraction{
		"title":      triple("Someone Elses Award"),
		"university": triple("Wrong University"),
	}
	fx := &fakeExtractor{records: []extractor.Extraction{rec, rec}}
	store := &fakeScholarshipStore{}
	e := newForTest(fx, &fakeHTTP{})

	out := e.EnrichScholarship(context.Background(), store, scholarshipRow(nil), false)

	if out.Status != StatusAmbiguous {
		t.Fatalf("status = %q, want ambiguous", out.Status)
	}
	if len(store.calls) != 0 {
		t.Error("ambiguous rows must never write")
	}
}

// gov_source_url is the visa row's extraction source — never a fill target.
// Regression: the first implementation left it unprotected, so extraction
// could silently repoint the row's source (never a fill — always an
// overwrite, since candidate rows always carry it).
func TestVisaGovSourceURLNeverOverwritten(t *testing.T) {
	ext := extractor.Extraction{
		"name":           triple("Test Visa"),
		"gov_source_url": triple("https://evil.example.com/fake"),
		"path_to_pr":     triple("Yes — express entry"),
	}
	fx := &fakeExtractor{ext: ext}
	store := &fakeVisaStore{}
	e := newForTest(fx, &fakeHTTP{})

	row := gen.VisaRoute{
		Name:         "Test Visa",
		VisaCategory: "work",
		GovSourceUrl: "https://canada.ca/real-page",
	}
	out := e.EnrichVisaRoute(context.Background(), store, row, false)

	if out.Status != StatusEnriched {
		t.Fatalf("status = %q, want enriched (err %s)", out.Status, out.Error)
	}
	if len(store.calls) != 1 {
		t.Fatalf("expected 1 write, got %d", len(store.calls))
	}
	if got := store.calls[0].GovSourceUrl; got != "https://canada.ca/real-page" {
		t.Errorf("gov_source_url = %q — source pointer overwritten!", got)
	}
	for _, f := range out.Filled {
		if f == "gov_source_url" {
			t.Error("gov_source_url must never appear in filled fields")
		}
	}
	if store.calls[0].PathToPr == nil || *store.calls[0].PathToPr != "Yes — express entry" {
		t.Error("legitimate empty fields should still fill")
	}
}

// The Georgian Government Scholarship lesson (production, 2026-12-20): a
// homepage-shaped source URL yields evidence-valid extraction that is
// semantically wrong — the ministry homepage mentioned HKU in passing and
// the write attributed it to the row. Identity proof is mandatory: the
// extraction must produce a title compatible with the row's own label.
func TestSingleRecordIncompatibleTitleSkips(t *testing.T) {
	// Simulates the ministry-homepage failure: real values with real
	// evidence, but the page is about something else entirely.
	ext := extractor.Extraction{
		"title":      triple("Ministry announces HKU partnership"),
		"university": triple("University of Hong Kong (HKU)"),
	}
	fx := &fakeExtractor{ext: ext}
	store := &fakeScholarshipStore{}
	e := newForTest(fx, &fakeHTTP{})

	out := e.EnrichScholarship(context.Background(), store, scholarshipRow(nil), false)

	if out.Status != StatusTitleMismatch {
		t.Fatalf("status = %q, want title-mismatch", out.Status)
	}
	if len(store.calls) != 0 {
		t.Error("title-mismatched rows must never write — this is the misattribution guard")
	}
}

// Containment absorbs the canonical-page shapes: ornamental suffixes on
// page titles and year cycles on row labels.
func TestTitleCompatibilityContaintmentShapes(t *testing.T) {
	cases := []struct {
		extracted, row string
		want           bool
	}{
		{"Chevening Scholarships", "Chevening Scholarships 2026-2027", true},
		{"Chevening Scholarships | Study in the UK", "Chevening Scholarships", true},
		{"test scholarship", "Test Scholarship", true}, // case-folding
		{"DAAD EPOS Scholarship", "Chevening", false},
		{"", "Test Scholarship", false}, // null title proves nothing — strict
		{"Some Program", "", false},
	}
	for _, c := range cases {
		if got := titlesCompatible(c.extracted, c.row); got != c.want {
			t.Errorf("titlesCompatible(%q, %q) = %v, want %v", c.extracted, c.row, got, c.want)
		}
	}
}

// A valueless extraction is a noop-in-waiting, not a title-mismatch — the
// guard exists to prevent wrong writes and there is nothing to write.
func TestEmptyExtractionIsNoopNotMismatch(t *testing.T) {
	fx := &fakeExtractor{ext: extractor.Extraction{}}
	store := &fakeScholarshipStore{}
	e := newForTest(fx, &fakeHTTP{})

	out := e.EnrichScholarship(context.Background(), store, scholarshipRow(nil), false)

	if out.Status != StatusNoop {
		t.Fatalf("status = %q, want noop", out.Status)
	}
	if len(store.calls) != 0 {
		t.Error("noop rows must never write")
	}
}
