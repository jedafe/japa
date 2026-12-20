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
	ext extractor.Extraction
	err error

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
	return extractor.ExtractResult{Extraction: f.ext}, nil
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
	fx := &fakeExtractor{ext: extractor.Extraction{"degree_level": triple("Masters")}}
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
	fx := &fakeExtractor{ext: extractor.Extraction{"degree_level": triple("Masters")}}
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
