package promoter

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	"strings"
	"testing"
	"time"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/intelligence/extractor"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/extriple"
)

// fakeComposerGateway returns a scripted ChatWithTools response.
type fakeComposerGateway struct {
	response string
	err      error
	gotReq   ai.ChatWithToolsRequest
	gotCat   string
}

func (f *fakeComposerGateway) ChatWithTools(_ context.Context, category string, req ai.ChatWithToolsRequest) (ai.ChatWithToolsResponse, error) {
	f.gotReq = req
	f.gotCat = category
	if f.err != nil {
		return ai.ChatWithToolsResponse{}, f.err
	}
	return ai.ChatWithToolsResponse{Content: f.response}, nil
}

func strptr(s string) *string { return &s }

func comprehensiveBody() string {
	// >600 runes of realistic guide markdown.
	return `# Chevening Scholarships

## Overview

Chevening is the UK government's international scholarships programme, funded by the Foreign, Commonwealth and Development Office. It awards around 1,500 scholarships per year to emerging leaders from over 160 countries.

## What it covers

Chevening is fully funded: tuition fees, a monthly living allowance, an economy return airfare to the UK, and additional grants covering essential expenditure.

## Eligibility

Applicants must be citizens of a Chevening-eligible country, hold an undergraduate degree, and have at least two years of work experience (2,800 hours).

## How to apply — step by step

1. Create an account on the Chevening application portal.
2. Select up to three eligible UK master's courses.
3. Complete the application form with education, work experience, and four essays.
4. Submit before the deadline — late applications are not considered.
5. Shortlisted candidates attend an interview at the British embassy or high commission.

## Key dates and deadlines

Applications close on 5 November 2025 (as of 2026-01-01). Decisions follow between November 2026 and July 2027.

## Official links

- [Apply on chevening.org](https://chevening.org/apply)
`
}

func TestComposeParsesBodyAndSupplement(t *testing.T) {
	supplementJSON := `{"deadline": {"value": "2025-11-05", "confidence": 0.93, "evidence": "Applications close on 5 November 2025"}, "application_url": {"value": "https://chevening.org/apply", "confidence": 0.9, "evidence": "Apply at chevening.org/apply"}}`
	gw := &fakeComposerGateway{response: comprehensiveBody() + "\n" + supplementDelimiter + "\n" + supplementJSON}

	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil // unit tests never fetch
	result, err := c.Compose(context.Background(), ComposeInput{
		EntityType: "scholarship",
		Title:      "Chevening Scholarships",
		Extraction: extractor.Extraction{},
		SourceURL:  "https://www.chevening.org/",
		Schema:     schemas.Scholarship,
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	if len([]rune(result.Body)) < 600 {
		t.Fatalf("body unexpectedly thin: %d runes", len([]rune(result.Body)))
	}
	if !strings.Contains(result.Body, "## Eligibility") {
		t.Error("body missing eligibility section")
	}
	if result.Supplement["deadline"].Value != "2025-11-05" {
		t.Errorf("deadline supplement not parsed: %v", result.Supplement["deadline"].Value)
	}
	if result.Supplement["application_url"].Value != "https://chevening.org/apply" {
		t.Errorf("application_url supplement not parsed")
	}

	// The turn must dispatch through content_generation as one-shot pipeline work.
	if gw.gotCat != "content_generation" {
		t.Errorf("category = %q, want content_generation", gw.gotCat)
	}
	if !gw.gotReq.OneShot {
		t.Error("composition must be one-shot — never starves the interactive lane")
	}

	// The prompt must carry the research discipline — the core contract.
	prompt := gw.gotReq.Messages[0].Content
	for _, must := range []string{"PASSAGE", "never fabricate", supplementDelimiter, "step by step", "do not research"} {
		if !strings.Contains(strings.ToLower(prompt), strings.ToLower(must)) {
			t.Errorf("prompt missing contract element %q", must)
		}
	}
}

func TestComposeDropsUnevidencedAndUnknownSupplementFields(t *testing.T) {
	supplementJSON := `{
		"deadline": {"value": "2025-11-05", "confidence": 0.9, "evidence": "deadline is 5 November"},
		"min_gpa": {"value": "3.5", "confidence": 0.9, "evidence": null},
		"totally_invented_field": {"value": "x", "confidence": 0.9, "evidence": "quote"},
		"funding_amount": {"value": null, "confidence": 0, "evidence": "nothing"}
	}`
	gw := &fakeComposerGateway{response: comprehensiveBody() + "\n" + supplementDelimiter + "\n" + supplementJSON}

	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil // unit tests never fetch
	result, err := c.Compose(context.Background(), ComposeInput{
		EntityType: "scholarship", Title: "T", Extraction: extractor.Extraction{}, Schema: schemas.Scholarship,
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	if len(result.Supplement) != 1 {
		t.Fatalf("expected exactly 1 surviving supplement field, got %d: %v", len(result.Supplement), result.Supplement)
	}
	if _, ok := result.Supplement["deadline"]; !ok {
		t.Error("evidenced deadline should survive")
	}
}

func TestComposeRejectsThinBody(t *testing.T) {
	gw := &fakeComposerGateway{response: "A short stub answer." + "\n" + supplementDelimiter + "\n{}"}
	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil // unit tests never fetch
	_, err := c.Compose(context.Background(), ComposeInput{
		EntityType: "scholarship", Title: "T", Extraction: extractor.Extraction{}, Schema: schemas.Scholarship,
	})
	if err == nil {
		t.Fatal("thin body must be refused — the deterministic stub is strictly better")
	}
}

func TestComposeKeepsBodyWhenSupplementMalformed(t *testing.T) {
	gw := &fakeComposerGateway{response: comprehensiveBody() + "\n" + supplementDelimiter + "\n{not json"}
	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil // unit tests never fetch
	result, err := c.Compose(context.Background(), ComposeInput{
		EntityType: "scholarship", Title: "T", Extraction: extractor.Extraction{}, Schema: schemas.Scholarship,
	})
	if err != nil {
		t.Fatalf("malformed supplement must not sink the body: %v", err)
	}
	if len(result.Supplement) != 0 {
		t.Error("malformed supplement must drop cleanly")
	}
	if len([]rune(result.Body)) < 600 {
		t.Error("body must survive")
	}
}

func TestComposeGatewayFailurePropagates(t *testing.T) {
	gw := &fakeComposerGateway{err: errors.New("provider down")}
	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil // unit tests never fetch
	_, err := c.Compose(context.Background(), ComposeInput{
		EntityType: "scholarship", Title: "T", Extraction: extractor.Extraction{}, Schema: schemas.Scholarship,
	})
	if err == nil {
		t.Fatal("gateway failure must propagate so the promoter can degrade")
	}
}

func TestMergeSupplementFillEmpty(t *testing.T) {
	ext := extractor.Extraction{
		"deadline":       {Value: "2026-10-06", Confidence: 0.9, Evidence: strptr("existing evidence wins")},
		"funding_amount": {Value: nil, Confidence: 0, Evidence: nil},
	}
	supplement := extractor.Extraction{
		"deadline":       {Value: "2025-11-05", Confidence: 0.95, Evidence: strptr("new evidence")},
		"funding_amount": {Value: "fully funded", Confidence: 0.9, Evidence: strptr("fully funded quote")},
		"contact_email":  {Value: "info@example.org", Confidence: 0.8, Evidence: strptr("contact us")},
	}

	merged := mergeSupplementFillEmpty(ext, supplement)

	if merged["deadline"].Value != "2026-10-06" {
		t.Error("extraction value must win over supplement — fill-empty-only")
	}
	if merged["funding_amount"].Value != "fully funded" {
		t.Error("null extraction field must adopt the supplement")
	}
	if merged["contact_email"].Value != "info@example.org" {
		t.Error("absent extraction field must adopt the supplement")
	}
}

func TestBodyForGuidePrefersComposed(t *testing.T) {
	ext := extractor.Extraction{"title": extriple.Triple{Value: "X", Confidence: 1, Evidence: strptr("e")}}
	if got := bodyForGuide("# Composed markdown", ext); got != "# Composed markdown" {
		t.Error("composed body must win when present")
	}
	if got := bodyForGuide("", ext); got == "# Composed markdown" || got == "" {
		t.Error("empty composed must fall back to the deterministic stub")
	}
}

func TestComposeRoutesNonSchemaKeysToFacts(t *testing.T) {
	gw := &fakeComposerGateway{response: comprehensiveBody() + "\n" + supplementDelimiter + "\n" + `{
		"application_url": {"value": "https://example.org/apply", "confidence": 0.9, "evidence": "apply at example.org"},
		"dependents_policy": {"value": "No allowance for dependents", "confidence": 0.8, "evidence": "does not cover dependents"},
		"deadline_text": {"value": "early October annually", "confidence": 0.8, "evidence": "applications open in early October"},
		"unfounded_fact": {"value": "garbage without evidence"},
		"bad key!": {"value": "bad key shape", "confidence": 0.5, "evidence": "q"},
		"_compose": {"value": "self-minted", "confidence": 1, "evidence": "x"}
	}`}
	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil

	result, err := c.Compose(context.Background(), ComposeInput{EntityType: "scholarship", Title: "X", Schema: schemas.Scholarship})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	if _, ok := result.Supplement["application_url"]; !ok {
		t.Fatal("schema field should route to supplement")
	}
	if _, ok := result.Facts["dependents_policy"]; !ok {
		t.Fatal("non-schema evidenced key should route to facts")
	}
	if _, ok := result.Facts["deadline_text"]; !ok {
		t.Fatal("fuzzy shadow key should route to facts")
	}
	if _, ok := result.Facts["unfounded_fact"]; ok {
		t.Fatal("unevidenced fact must drop")
	}
	if _, ok := result.Facts["bad key!"]; ok {
		t.Fatal("malformed key must drop")
	}
	if _, ok := result.Facts[compositionMarkerKey]; ok {
		t.Fatal("marker key is reserved — a turn must not mint provenance")
	}
}

func TestComposeEnrichParsesBareJSON(t *testing.T) {
	gw := &fakeComposerGateway{response: `{
		"visa_fee": {"value": "185 USD", "confidence": 0.9, "evidence": "the fee is $185"},
		"processing_time": {"value": "3-6 weeks", "confidence": 0.8, "evidence": "takes 3-6 weeks"}
	}`}
	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil

	result, err := c.ComposeEnrich(context.Background(), ComposeInput{EntityType: "visa", Title: "X", Schema: schemas.Scholarship})
	if err != nil {
		t.Fatalf("enrich: %v", err)
	}
	if result.Body != "" {
		t.Fatal("enrich mode carries no prose body")
	}
	if len(result.Facts) != 2 {
		t.Fatalf("expected 2 facts, got %d", len(result.Facts))
	}
}

func TestComposeEnrichEmptyObjectIsSuccess(t *testing.T) {
	gw := &fakeComposerGateway{response: `{}`}
	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil

	if _, err := c.ComposeEnrich(context.Background(), ComposeInput{EntityType: "visa", Title: "X", Schema: schemas.Scholarship}); err != nil {
		t.Fatalf("honest-empty must succeed so the marker stamps: %v", err)
	}
}

func TestComposeEnrichInvalidJSONFails(t *testing.T) {
	gw := &fakeComposerGateway{response: `sorry, I could not find anything`}
	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil

	if _, err := c.ComposeEnrich(context.Background(), ComposeInput{EntityType: "visa", Title: "X", Schema: schemas.Scholarship}); err == nil {
		t.Fatal("contract-breaking output must fail so no provenance persists")
	}
}

func TestCompositionMarkerRoundTrips(t *testing.T) {
	ext := extractor.Extraction{
		"title": {Value: "X", Confidence: 1},
	}
	if hasCompositionMarker(ext) {
		t.Fatal("unmarked extraction must not report a marker")
	}
	ext[compositionMarkerKey] = compositionMarker("enrich", 0, time.Now())
	if !hasCompositionMarker(ext) {
		t.Fatal("stamped extraction must report a marker")
	}
}

func TestEnrichExtractionFillEmptyAndMarks(t *testing.T) {
	gw := &fakeComposerGateway{response: `{
		"deadline_text": {"value": "October annually", "confidence": 0.8, "evidence": "every October"},
		"country": {"value": ["FRA"], "confidence": 0.9, "evidence": "france"}
	}`}
	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil

	ext := extractor.Extraction{
		"title":   {Value: "Visa X", Confidence: 1},
		"country": {Value: []any{"GBR"}, Confidence: 0.7},
	}
	record := extractionRecordForTest(t, ext)

	enriched, err := enrichExtractionViaComposition(context.Background(), c, sourceForTest(), record, ext)
	if err != nil {
		t.Fatalf("enrich: %v", err)
	}

	// fill-empty: existing country wins, absent deadline_text lands
	if got := stringField(enriched, "country"); got != "GBR" {
		t.Fatalf("extraction value must win over supplement, got %q", got)
	}
	if !hasCompositionMarker(enriched) {
		t.Fatal("enriched extraction must carry the marker")
	}
	if _, ok := ext[compositionMarkerKey]; ok {
		t.Fatal("input extraction must never be mutated")
	}
}

// extractionRecordForTest builds a minimal scholarship intel record carrying
// the given extraction — enrichExtractionViaComposition reads entity type and
// source linkage off it.
func extractionRecordForTest(t *testing.T, ext extractor.Extraction) gen.IntelRecord {
	t.Helper()
	payload, err := json.Marshal(ext)
	if err != nil {
		t.Fatal(err)
	}
	return gen.IntelRecord{
		ID:         pgtype.UUID{Bytes: [16]byte{1}, Valid: true},
		EntityType: "scholarship",
		Extracted:  payload,
	}
}

func sourceForTest() gen.IntelSource {
	return gen.IntelSource{
		Name:      "Test Source",
		SourceUrl: "https://example.org/program",
	}
}
