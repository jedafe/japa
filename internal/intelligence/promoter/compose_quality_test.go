package promoter

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor"
)

func TestComposeResearchURLPrefersValidatedRecordItemURL(t *testing.T) {
	t.Parallel()

	ext := extractor.Extraction{
		testArticleURLField: {Value: "https://publisher.example/news/post-study-work-rules"},
	}
	if got := ComposeResearchURL("https://publisher.example/feed", ext); got != "https://publisher.example/news/post-study-work-rules" {
		t.Fatalf("ComposeResearchURL did not prefer the record item URL: %q", got)
	}

	ext[testArticleURLField] = extractor.FieldExtraction{Value: "javascript:alert(1)"}
	if got := ComposeResearchURL("https://publisher.example/feed", ext); got != "https://publisher.example/feed" {
		t.Fatalf("dangerous record URL must fall back to the source URL: %q", got)
	}
}

func TestComposeLinkKeywordsCountryCodesBecomeDisplayPhrases(t *testing.T) {
	t.Parallel()

	keywords := composeLinkKeywords(ComposeInput{
		EntityType: testEntityScholarship,
		Title:      "EPOS postgraduate funding",
		Extraction: extractor.Extraction{
			testCountryField: {Value: []any{testCountryCodeCAN}, Confidence: 0.9},
		},
	})

	if !containsString(keywords, "canada") {
		t.Fatalf("expected resolved country phrase canada in %v", keywords)
	}

	if containsString(keywords, "can") {
		t.Fatalf("alpha-3 code must not leak as the ambiguous lexical token can: %v", keywords)
	}
}

func TestComposeLinkKeywordsMultiwordCountryDisplayPhrase(t *testing.T) {
	t.Parallel()

	keywords := composeLinkKeywords(ComposeInput{
		EntityType: testEntityVisa,
		Title:      "UAE Golden Visa",
		Extraction: extractor.Extraction{
			testDestinationCountryField: {Value: []any{"ARE"}, Confidence: 0.9},
		},
	})

	if !containsString(keywords, "united arab emirates") {
		t.Fatalf("expected multi-word display phrase in %v", keywords)
	}

	if containsString(keywords, "are") {
		t.Fatalf("alpha-3 code must not leak as the ambiguous lexical token are: %v", keywords)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}

	return false
}

func TestApplyComposePresentationCreateFillsSEOAndFeatureImage(t *testing.T) {
	t.Parallel()

	imageID := testUUID(t, "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa")
	composed := ComposeResult{
		MetaTitle:       "Canada Express Entry guide",
		MetaDescription: "Proof of funds, documents, and application sequencing for Express Entry.",
		FeaturedImageID: imageID,
	}
	params := genCreateContentParamsForTest()

	applyComposePresentationCreate(&params, composed)

	if params.MetaTitle == nil || *params.MetaTitle != composed.MetaTitle {
		t.Fatalf("meta title not filled: %+v", params.MetaTitle)
	}

	if params.MetaDescription == nil || *params.MetaDescription != composed.MetaDescription {
		t.Fatalf("meta description not filled: %+v", params.MetaDescription)
	}

	if params.FeaturedImageID != imageID {
		t.Fatalf("featured image = %v, want %v", params.FeaturedImageID, imageID)
	}
}

func TestApplyComposePresentationUpdateFillsEmptyOnly(t *testing.T) {
	t.Parallel()

	composedID := testUUID(t, "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb")
	existingID := testUUID(t, "cccccccc-cccc-cccc-cccc-cccccccccccc")
	composed := ComposeResult{
		MetaTitle:       "Machine SEO title",
		MetaDescription: "Machine SEO description",
		FeaturedImageID: composedID,
	}

	editorialTitle := "Editorial title"
	existing := gen.GetContentByIDRow{
		MetaTitle:       &editorialTitle,
		FeaturedImageID: existingID,
	}
	params := buildContentUpdateParams(existing, "Title", "slug", "Body", "hash", 1)

	changes, changed := applyComposePresentationUpdate(&params, existing, composed)

	if params.MetaTitle == nil || *params.MetaTitle != editorialTitle {
		t.Fatalf("editorial meta title overwritten: %+v", params.MetaTitle)
	}

	if params.MetaDescription == nil || *params.MetaDescription != composed.MetaDescription {
		t.Fatalf("empty meta description not filled: %+v", params.MetaDescription)
	}

	if params.FeaturedImageID != existingID {
		t.Fatalf("existing featured image overwritten: %v", params.FeaturedImageID)
	}

	if len(changes) != 1 || len(changed) != 1 || changed[0] != "meta_description" {
		t.Fatalf("only meta_description should change, changes=%v changed=%v", changes, changed)
	}
}

func testUUID(t *testing.T, raw string) pgtype.UUID {
	t.Helper()

	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		t.Fatalf("scan uuid: %v", err)
	}

	return id
}

func genCreateContentParamsForTest() gen.CreateContentParams {
	return gen.CreateContentParams{}
}

func TestEnforceComposeLinkInventoryRemovesUnvalidatedURLs(t *testing.T) {
	t.Parallel()

	body := "Read [valid guide](/guide/valid), [invented guide](/guide/invented), [official](https://example.org/apply), [fabricated](https://evil.example/facts), and [platform invention](https://japa.to/guide/invented)."
	internal := []InternalLink{{Title: "Valid", URL: "/guide/valid"}}
	external := []externalLinkCandidate{{Title: testTitleOfficial, URL: testApplyURLFixture, Host: testHostExampleOrg}}

	out := enforceComposeLinkInventory(body, internal, external)
	for _, want := range []string{"[valid guide](/guide/valid)", "[official](https://example.org/apply)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("validated link missing %q: %s", want, out)
		}
	}

	for _, unwanted := range []string{"(/guide/invented)", "evil.example", "japa.to/guide/invented"} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("unvalidated target %q survived: %s", unwanted, out)
		}
	}

	for _, label := range []string{"invented guide", "fabricated", "platform invention"} {
		if !strings.Contains(out, label) {
			t.Fatalf("anchor text %q should remain as prose: %s", label, out)
		}
	}
}

func TestEnforceComposeLinkInventoryHandlesHTMLAnchors(t *testing.T) {
	t.Parallel()

	body := `<div data-type="faq"><details data-type="faq-item"><summary data-type="faq-question">Where?</summary><div data-type="faq-answer"><p>Use <a href="https://example.org/apply">the official page</a>, not <a href="https://invented.example/page">a fabricated page</a>.</p></div></details></div>`
	external := []externalLinkCandidate{{Title: testTitleOfficial, URL: testApplyURLFixture, Host: testHostExampleOrg}}

	out := enforceComposeLinkInventory(body, nil, external)
	if !strings.Contains(out, `href="https://example.org/apply"`) {
		t.Fatalf("validated HTML link removed: %s", out)
	}

	if strings.Contains(out, "invented.example") {
		t.Fatalf("unvalidated HTML link survived: %s", out)
	}

	if !strings.Contains(out, "a fabricated page") {
		t.Fatalf("invalid HTML anchor text should remain as prose: %s", out)
	}
}

func TestEnforceComposeLinkInventoryRemovesUnvalidatedBareURLs(t *testing.T) {
	t.Parallel()

	body := "Verify at https://example.org/apply. Never trust https://invented.example/facts, and keep [official](https://example.org/apply)."
	external := []externalLinkCandidate{{Title: testTitleOfficial, URL: testApplyURLFixture, Host: testHostExampleOrg}}

	out := enforceComposeLinkInventory(body, nil, external)
	if !strings.Contains(out, "https://example.org/apply.") {
		t.Fatalf("validated bare URL removed: %s", out)
	}

	if strings.Contains(out, "invented.example") {
		t.Fatalf("unvalidated bare URL survived: %s", out)
	}

	if !strings.Contains(out, "[official](https://example.org/apply)") {
		t.Fatalf("validated markdown target corrupted: %s", out)
	}
}

func TestStripComposeEmbeddedImagesRemovesModelHotlinks(t *testing.T) {
	t.Parallel()

	body := "Before ![hotlink](https://images.example/x.jpg) middle <img src=\"https://images.example/y.jpg\" alt=\"y\"> after"

	out := stripComposeEmbeddedImages(body)
	if strings.Contains(out, "images.example") || strings.Contains(out, "<img") || strings.Contains(out, "![hotlink]") {
		t.Fatalf("model hotlink survived: %s", out)
	}

	if !strings.Contains(out, "Before") || !strings.Contains(out, "after") {
		t.Fatalf("surrounding prose lost: %s", out)
	}
}

func TestRepairComposeLinksCountsValidatedBareURLs(t *testing.T) {
	t.Parallel()

	body := strings.Repeat("Useful grounded guidance. ", 20) + " Verify at https://example.org/apply and https://apply.example.org/start."
	external := []externalLinkCandidate{
		{Title: testTitleOfficial, URL: testApplyURLFixture, Host: testHostExampleOrg},
		{Title: "Portal", URL: "https://apply.example.org/start", Host: "apply.example.org"},
	}

	out := repairComposeLinks(body, nil, external)
	if strings.Contains(out, "## Official and external resources") {
		t.Fatalf("bare validated URLs were not counted as coverage:\n%s", out)
	}
}
