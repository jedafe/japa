package promoter

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"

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
	// Enough realistic guide markdown to pass the production SEO floor.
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

## Detailed guidance

` + strings.Repeat("Each section preserves a concrete fact and explains the practical decision it affects, including the documents required, the sequence the applicant must follow, the cost or funding implication, the deadline risk, and the verification step the reader should complete before acting. ", 9) + `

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
		EntityType: testEntityScholarship,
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
	// Message zero is system/persona context; the user message is the factual
	// output contract.
	prompt := ""

	for _, msg := range gw.gotReq.Messages {
		if msg.Role == "user" {
			prompt = msg.Content
		}
	}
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
		EntityType: testEntityScholarship, Title: "T", Extraction: extractor.Extraction{}, Schema: schemas.Scholarship,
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
		EntityType: testEntityScholarship, Title: "T", Extraction: extractor.Extraction{}, Schema: schemas.Scholarship,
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
		EntityType: testEntityScholarship, Title: "T", Extraction: extractor.Extraction{}, Schema: schemas.Scholarship,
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
		EntityType: testEntityScholarship, Title: "T", Extraction: extractor.Extraction{}, Schema: schemas.Scholarship,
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

	result, err := c.Compose(context.Background(), ComposeInput{EntityType: testEntityScholarship, Title: "X", Schema: schemas.Scholarship})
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

	result, err := c.ComposeEnrich(context.Background(), ComposeInput{EntityType: testEntityVisa, Title: "X", Schema: schemas.Scholarship})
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

	if _, err := c.ComposeEnrich(context.Background(), ComposeInput{EntityType: testEntityVisa, Title: "X", Schema: schemas.Scholarship}); err != nil {
		t.Fatalf("honest-empty must succeed so the marker stamps: %v", err)
	}
}

func TestComposeEnrichInvalidJSONFails(t *testing.T) {
	gw := &fakeComposerGateway{response: `sorry, I could not find anything`}
	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil

	if _, err := c.ComposeEnrich(context.Background(), ComposeInput{EntityType: testEntityVisa, Title: "X", Schema: schemas.Scholarship}); err == nil {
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
		EntityType: testEntityScholarship,
		Extracted:  payload,
	}
}

func sourceForTest() gen.IntelSource {
	return gen.IntelSource{
		Name:      "Test Source",
		SourceUrl: "https://example.org/program",
	}
}

func outlineComposeOutput(body, supplement string) string {
	return outlineDelimiter + `
1. What the offer really provides
   - funding figures and duration
   - who administers it
2. Eligibility and evidence
   - citizenship, degree, and work-experience gates
3. Application sequence
   - account creation, course choices, essays, references, interview
4. Dates, verification, and reader questions
   - deadline, decision window, official links, FAQs
` + guideDelimiter + `
` + body + `
` + supplementDelimiter + `
` + supplement
}

func TestComposeParsesOutlineFirstContract(t *testing.T) {
	t.Parallel()

	supplementJSON := `{"deadline": {"value": "2025-11-05", "confidence": 0.93, "evidence": "Applications close on 5 November 2025"}}`
	gw := &fakeComposerGateway{response: outlineComposeOutput(comprehensiveBody(), supplementJSON)}

	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil

	result, err := c.Compose(context.Background(), ComposeInput{
		EntityType: testEntityScholarship,
		Title:      "Chevening Scholarships",
		Extraction: extractor.Extraction{},
		SourceURL:  "https://www.chevening.org/",
		Schema:     schemas.Scholarship,
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	if !strings.Contains(result.Outline, "Application sequence") {
		t.Fatalf("outline not preserved: %q", result.Outline)
	}

	if strings.Contains(result.Body, outlineDelimiter) || strings.Contains(result.Body, guideDelimiter) {
		t.Fatalf("planning delimiters leaked into body: %q", result.Body[:200])
	}

	if strings.Contains(result.Body, "1. What the offer really provides") {
		t.Fatal("outline text leaked into reader-facing body")
	}

	if result.MetaTitle == "" || result.MetaDescription == "" {
		t.Fatalf("SEO metadata was not derived: %+v", result)
	}

	if len([]rune(result.MetaTitle)) > 60 || len([]rune(result.MetaDescription)) > 155 {
		t.Fatalf("SEO metadata exceeds bounds: %q / %q", result.MetaTitle, result.MetaDescription)
	}
}

func TestRepairComposeLinksAddsOnlyValidatedCandidates(t *testing.T) {
	t.Parallel()

	body := strings.Repeat("Useful grounded guidance for readers. ", 30)
	internal := []InternalLink{
		{Title: "UK student visa guide", URL: "/guide/uk-student-visa", ContentType: testContentTypeGuide},
		{Title: "Scholarship deadlines", URL: "/guide/scholarship-deadlines", ContentType: testContentTypeGuide},
	}
	external := []externalLinkCandidate{
		{Title: "Official programme", URL: "https://example.org/", Host: testHostExampleOrg},
		{Title: "Application portal", URL: "https://apply.example.org/start", Host: "apply.example.org"},
	}

	out := repairComposeLinks(body, internal, external)
	for _, want := range []string{
		"## Related reading",
		"](/guide/uk-student-visa)",
		"](/guide/scholarship-deadlines)",
		"## Official and external resources",
		"](https://example.org/)",
		"](https://apply.example.org/start)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("repaired body missing %s:\n%s", want, out)
		}
	}

	if strings.Contains(out, "invented.example") {
		t.Fatal("unexpected target appeared")
	}
}

func TestRepairComposeLinksDoesNotDuplicateExistingCoverage(t *testing.T) {
	t.Parallel()

	body := strings.Repeat("Useful grounded guidance for readers. ", 20) +
		"\n\nSee [one](/guide/one), [two](/guide/two), [official](https://example.org/) and [portal](https://apply.example.org/start)."
	internal := []InternalLink{{Title: "one", URL: "/guide/one"}, {Title: "two", URL: "/guide/two"}}
	external := []externalLinkCandidate{{Title: testSourceTypeOfficial, URL: "https://example.org/"}, {Title: "portal", URL: "https://apply.example.org/start"}}

	out := repairComposeLinks(body, internal, external)
	if strings.Contains(out, "## Related reading") || strings.Contains(out, "## Official and external resources") {
		t.Fatalf("repair duplicated already-covered links:\n%s", out)
	}
}

type fakeComposeImageProvider struct {
	assets []ComposeImage
	err    error
	req    ComposeImageRequest
}

func (f *fakeComposeImageProvider) ComposeImages(_ context.Context, req ComposeImageRequest) ([]ComposeImage, error) {
	f.req = req
	if f.err != nil {
		return nil, f.err
	}

	return f.assets, nil
}

func TestComposeAttachesFeatureAndInlineImages(t *testing.T) {
	t.Parallel()

	longBody := "# Long guide\n\n" + strings.Repeat("Grounded useful words for the reader. ", 90) +
		"\n\n## First detail\n\n" + strings.Repeat("More grounded detail. ", 40) +
		"\n\n## Second detail\n\n" + strings.Repeat("Further grounded detail. ", 40) +
		"\n\n## Third detail\n\n" + strings.Repeat("Final grounded detail. ", 40)

	firstID := pgtype.UUID{Bytes: [16]byte{9}, Valid: true}
	secondID := pgtype.UUID{Bytes: [16]byte{8}, Valid: true}
	provider := &fakeComposeImageProvider{assets: []ComposeImage{
		{MediaID: firstID, URL: "https://cdn.example/img-one.jpg", Alt: "Feature"},
		{MediaID: secondID, URL: "https://cdn.example/img-two.jpg", Alt: "Inline", Photographer: "A Photographer", PhotographerURL: "https://photos.example/a", Provider: "Stock", ProviderURL: "https://stock.example"},
	}}
	gw := &fakeComposerGateway{response: outlineComposeOutput(longBody, "{}")}
	c := NewGuideComposer(gw, time.Minute, WithComposerImageProvider(provider))
	c.contexts = nil

	result, err := c.Compose(context.Background(), ComposeInput{EntityType: testContentTypeGuide, Title: "Long guide", Schema: schemas.EntitySchema{}})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	if result.FeaturedImageID != firstID {
		t.Fatalf("feature image = %v, want %v", result.FeaturedImageID, firstID)
	}

	if provider.req.Count != 2 {
		t.Fatalf("image count request = %d, want 2", provider.req.Count)
	}

	if !strings.Contains(result.Body, "![Inline](https://cdn.example/img-two.jpg)") {
		t.Fatalf("inline image missing:\n%s", result.Body)
	}

	if !strings.Contains(result.Body, "Photo by [A Photographer]") {
		t.Fatal("attribution missing")
	}
}

func TestComposeImageFailureDoesNotFailComposition(t *testing.T) {
	t.Parallel()

	provider := &fakeComposeImageProvider{err: errors.New("stock unavailable")}
	gw := &fakeComposerGateway{response: outlineComposeOutput(comprehensiveBody(), "{}")}
	c := NewGuideComposer(gw, time.Minute, WithComposerImageProvider(provider))
	c.contexts = nil

	if _, err := c.Compose(context.Background(), ComposeInput{EntityType: testEntityScholarship, Title: "X", Schema: schemas.Scholarship}); err != nil {
		t.Fatalf("image failure must degrade, got %v", err)
	}
}

func TestComposeSystemCarriesVoiceAndHumanization(t *testing.T) {
	t.Parallel()

	gw := &fakeComposerGateway{response: outlineComposeOutput(comprehensiveBody(), "{}")}
	c := NewGuideComposer(gw, time.Minute, WithComposerHumanizeResolver(func(context.Context) (bool, ai.HumanizeLevel) {
		return true, ai.HumanizeMedium
	}))
	c.contexts = nil

	_, err := c.Compose(context.Background(), ComposeInput{
		EntityType:   testEntityScholarship,
		Title:        "X",
		Schema:       schemas.Scholarship,
		PersonaVoice: "Write like a careful migration mentor.",
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	if len(gw.gotReq.Messages) < 2 || gw.gotReq.Messages[0].Role != "system" {
		t.Fatalf("system voice message missing: %+v", gw.gotReq.Messages)
	}

	system := gw.gotReq.Messages[0].Content
	if !strings.Contains(system, "careful migration mentor") {
		t.Fatal("persona voice missing from system context")
	}

	if !strings.Contains(system, "Write as a real person would") {
		t.Fatal("configured humanization missing from system context")
	}
}

func TestComposeDropsUncoercibleSchemaSupplement(t *testing.T) {
	t.Parallel()

	gw := &fakeComposerGateway{response: outlineComposeOutput(comprehensiveBody(), `{
		"deadline": {"value": "early October annually", "confidence": 0.9, "evidence": "applications open in early October"},
		"deadline_text": {"value": "early October annually", "confidence": 0.9, "evidence": "applications open in early October"}
	}`)}
	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil

	result, err := c.Compose(context.Background(), ComposeInput{EntityType: testEntityScholarship, Title: "X", Schema: schemas.Scholarship})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	if _, ok := result.Supplement["deadline"]; ok {
		t.Fatal("uncoercible typed deadline must not enter the schema supplement")
	}

	if _, ok := result.Facts["deadline_text"]; !ok {
		t.Fatal("the explicitly fuzzy deadline_text fact should survive instead")
	}
}

func TestComposeDropsInvalidConfidenceAndWhitespaceEvidenceSupplements(t *testing.T) {
	t.Parallel()

	gw := &fakeComposerGateway{response: outlineComposeOutput(comprehensiveBody(), `{
		"deadline": {"value": "2026-10-01", "confidence": 1.4, "evidence": "deadline is 1 October 2026"},
		"deadline_text": {"value": "early October", "confidence": 0.9, "evidence": "   "}
	}`)}
	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil

	result, err := c.Compose(context.Background(), ComposeInput{EntityType: testEntityScholarship, Title: "X", Schema: schemas.Scholarship})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	if len(result.Supplement) != 0 || len(result.Facts) != 0 {
		t.Fatalf("invalid confidence/evidence supplements survived: supplement=%v facts=%v", result.Supplement, result.Facts)
	}
}

func TestComposeRejectsBodyAtOrBelowSeoSubstanceFloor(t *testing.T) {
	t.Parallel()

	short := strings.Repeat("Grounded concise guidance. ", 30)
	gw := &fakeComposerGateway{response: outlineComposeOutput(short, "{}")}
	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil

	_, err := c.Compose(context.Background(), ComposeInput{EntityType: testContentTypeGuide, ContentType: testContentTypeGuide, Title: "Thin guide", Schema: schemas.EntitySchema{}})
	if err == nil || !strings.Contains(err.Error(), "below seo substance floor") {
		t.Fatalf("thin composition must fail the SEO floor, got %v", err)
	}
}

func TestComposeHonorsLiveMinWordsResolver(t *testing.T) {
	t.Parallel()

	body := strings.Repeat("Useful grounded words. ", 30)
	gw := &fakeComposerGateway{response: outlineComposeOutput(body, "{}")}
	c := NewGuideComposer(gw, time.Minute, WithComposerMinWordsResolver(func(context.Context, string) int { return 20 }))
	c.contexts = nil

	if _, err := c.Compose(context.Background(), ComposeInput{EntityType: testContentTypeGuide, ContentType: testContentTypeGuide, Title: "Configured floor", Schema: schemas.EntitySchema{}}); err != nil {
		t.Fatalf("resolver-configured floor should accept this body: %v", err)
	}
}

func TestCompositionMarkerStoresGuideOutline(t *testing.T) {
	t.Parallel()

	marker := compositionMarker(testContentTypeGuide, 3, time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC), " 1. Evidence\n2. Application sequence ")

	value, ok := marker.Value.(map[string]any)
	if !ok {
		t.Fatalf("marker value shape = %T, want map", marker.Value)
	}

	if value["outline"] != "1. Evidence\n2. Application sequence" {
		t.Fatalf("outline provenance missing/incorrect: %#v", value["outline"])
	}
}

func TestComposeFreeformTopicUsesPlatformFetchedExternalResearch(t *testing.T) {
	t.Parallel()

	longText := strings.Repeat("Official research passage explains the visa requirement, evidence, practical decision, caveat, deadline, and verification step. ", 14)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><main><p>` + longText + `</p></main></body></html>`))
	}))
	defer srv.Close()

	gw := &fakeComposerGateway{response: comprehensiveBody() + "\n" + supplementDelimiter + "\n{}"}
	composer := NewGuideComposer(gw, time.Minute, WithComposerWebSearcher(func(_ context.Context, query string, _ int) ([]ai.WebSearchResult, error) {
		// Queries are distilled to lowercase keywords before searching (spec
		// 2026-12-23 amendment 3) — assert the significant terms survive.
		for _, term := range []string{"canada", "study", "permit"} {
			if !strings.Contains(query, term) {
				t.Fatalf("search query = %q missing distilled term %q", query, term)
			}
		}

		return []ai.WebSearchResult{{Title: "Research page", URL: srv.URL + "/research"}}, nil
	}))
	composer.contexts = &composeContextBuilder{client: srv.Client()}

	result, err := composer.Compose(context.Background(), ComposeInput{
		EntityType:            testContentTypeGuide,
		ContentType:           testContentTypeGuide,
		Title:                 "Canada study permit funds",
		TopicPrompt:           "Canada study permit funds",
		AllowGeneralKnowledge: true,
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	if result.Passages != 1 {
		t.Fatalf("passages = %d, want 1", result.Passages)
	}

	prompt := ""

	for _, msg := range gw.gotReq.Messages {
		if msg.Role == "user" {
			prompt = msg.Content
		}
	}

	for _, want := range []string{"EXTERNAL RESEARCH", srv.URL + "/research", "VERIFIED EXTERNAL LINK TARGETS"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("freeform research prompt missing %q", want)
		}
	}
}

func TestComposeSourceGroundedTopicDoesNotUseWebSearch(t *testing.T) {
	t.Parallel()

	called := false
	gw := &fakeComposerGateway{response: comprehensiveBody() + "\n" + supplementDelimiter + "\n{}"}
	composer := NewGuideComposer(gw, time.Minute, WithComposerWebSearcher(func(context.Context, string, int) ([]ai.WebSearchResult, error) {
		called = true
		return nil, nil
	}))
	composer.contexts = nil

	_, err := composer.Compose(context.Background(), ComposeInput{
		EntityType:  testEntityScholarship,
		ContentType: testContentTypeGuide,
		Title:       "Chevening Scholarships",
		SourceURL:   "https://www.chevening.org/",
		Schema:      schemas.Scholarship,
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	if called {
		t.Fatal("source-grounded composition must not broaden into web search")
	}
}

// sequenceComposerGateway scripts a different response per call — the
// feedback-retry tests need first-defective-then-corrected sequencing.
type sequenceComposerGateway struct {
	responses []string
	calls     []ai.ChatWithToolsRequest
}

func (s *sequenceComposerGateway) ChatWithTools(_ context.Context, _ string, req ai.ChatWithToolsRequest) (ai.ChatWithToolsResponse, error) {
	s.calls = append(s.calls, req)

	idx := len(s.calls) - 1
	if idx >= len(s.responses) {
		idx = len(s.responses) - 1
	}

	return ai.ChatWithToolsResponse{Content: s.responses[idx]}, nil
}

func TestComposeFeedbackRetryConvertsThinDraft(t *testing.T) {
	t.Parallel()

	thin := "A short thin body.\n" + supplementDelimiter + "\n{}"
	corrected := comprehensiveBody() + "\n" + supplementDelimiter + "\n{}"

	gw := &sequenceComposerGateway{responses: []string{thin, corrected}}

	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil

	result, err := c.Compose(context.Background(), ComposeInput{
		EntityType: testEntityScholarship,
		Title:      "Chevening Scholarships",
		Extraction: extractor.Extraction{},
		SourceURL:  "https://www.chevening.org/",
		Schema:     schemas.Scholarship,
	})
	if err != nil {
		t.Fatalf("feedback retry should convert the thin draft: %v", err)
	}

	if !strings.Contains(result.Body, "## Eligibility") {
		t.Error("corrected body missing sections")
	}

	if len(gw.calls) != 2 {
		t.Fatalf("gateway calls = %d, want exactly 2 (initial + one feedback retry)", len(gw.calls))
	}

	// The retry carries the defective output as the assistant turn and the
	// feedback as the final user turn — the edit-not-rewrite contract.
	retry := gw.calls[1]

	var assistantSeen bool

	for _, msg := range retry.Messages {
		if msg.Role == "assistant" && strings.Contains(msg.Content, "short thin body") {
			assistantSeen = true
		}
	}

	if !assistantSeen {
		t.Error("retry messages missing the defective output as assistant turn")
	}

	last := retry.Messages[len(retry.Messages)-1]
	if last.Role != "user" || !strings.Contains(last.Content, "failed validation") {
		t.Errorf("final retry message should be the validation feedback, got role=%q", last.Role)
	}

	if !strings.Contains(last.Content, "words") {
		t.Error("feedback should name the substance floor failure")
	}
}

func TestComposeFeedbackRetryFailsAfterOneAttempt(t *testing.T) {
	t.Parallel()

	thin := "A short thin body.\n" + supplementDelimiter + "\n{}"

	gw := &sequenceComposerGateway{responses: []string{thin, thin}}

	c := NewGuideComposer(gw, time.Minute)
	c.contexts = nil

	_, err := c.Compose(context.Background(), ComposeInput{
		EntityType: testEntityScholarship,
		Title:      "Chevening Scholarships",
		Extraction: extractor.Extraction{},
		SourceURL:  "https://www.chevening.org/",
		Schema:     schemas.Scholarship,
	})
	if err == nil {
		t.Fatal("persistently thin output must fail after the single feedback retry")
	}

	if len(gw.calls) != 2 {
		t.Errorf("gateway calls = %d, want exactly 2 — no third blind attempt", len(gw.calls))
	}
}
