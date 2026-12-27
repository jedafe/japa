package server

import (
	"testing"

	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/promoter"
	"github.com/jedafe/japa/internal/stock"
)

func TestCanonicalContentRouteFamilies(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		content.TypeGuide: "/guide/canada-guide",
		"blog_post":       "/blog/canada-guide",
		"news":            "/news/canada-guide",
		"job_listing":     "/jobs/canada-guide",
		"service_listing": "/services/canada-guide",
		"unknown_type":    "/content/canada-guide",
	}

	for contentType, want := range tests {
		if got := canonicalContentRoute(contentType, "canada-guide"); got != want {
			t.Errorf("%s route = %q, want %q", contentType, got, want)
		}
	}
}

func TestNormalizeLinkKeywordsFiltersAmbiguousGenericTerms(t *testing.T) {
	t.Parallel()

	got := normalizeLinkKeywords([]string{"CAN", "how", "Germany", "  Express   Entry  "})
	want := []string{"germany", "express entry"}

	if len(got) != len(want) {
		t.Fatalf("normalizeLinkKeywords = %v, want %v", got, want)
	}

	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("normalizeLinkKeywords = %v, want %v", got, want)
		}
	}
}

func TestScoreInternalLinkCandidateExactWordAndPhraseMatching(t *testing.T) {
	t.Parallel()

	row := gen.ListInternalLinkCandidatesRow{
		Title:       "Canada Express Entry: proof of funds",
		ContentType: content.TypeGuide,
		Excerpt:     "A practical settlement guide for skilled workers.",
	}

	if score := scoreInternalLinkCandidate(row, []string{"canada", "express entry"}, schemas.EntityTypeScholarship, ""); score <= 0 {
		t.Fatalf("specific country/phrase keywords should score positively, got %d", score)
	}

	if score := scoreInternalLinkCandidate(row, []string{"can"}, schemas.EntityTypeScholarship, ""); score != 0 {
		t.Fatalf("exact-word matching must not turn the modal can into a Canada hit, got %d", score)
	}

	unrelated := gen.ListInternalLinkCandidatesRow{
		Title:       "Usability testing for community posts",
		ContentType: content.TypeGuide,
		Excerpt:     "Interface research notes.",
	}
	if score := scoreInternalLinkCandidate(unrelated, []string{"usa"}, schemas.EntityTypeScholarship, ""); score != 0 {
		t.Fatalf("substring matching must not turn usability into a USA hit, got %d", score)
	}

	if score := scoreInternalLinkCandidate(unrelated, nil, content.TypeGuide, ""); score != 0 {
		t.Fatalf("same content type alone must not qualify an irrelevant row, got %d", score)
	}
}

func TestScoreInternalLinkCandidateGuideCategoryCanQualify(t *testing.T) {
	t.Parallel()

	category := schemas.EntityTypeScholarship
	row := gen.ListInternalLinkCandidatesRow{
		Title:         "Funding your first semester abroad",
		ContentType:   content.TypeGuide,
		GuideCategory: &category,
	}

	if score := scoreInternalLinkCandidate(row, nil, schemas.EntityTypeScholarship, schemas.EntityTypeScholarship); score <= 0 {
		t.Fatalf("matching guide category should qualify the candidate, got %d", score)
	}
}

func TestComposeStockQueriesBroadenFallbacks(t *testing.T) {
	t.Parallel()

	queries := composeStockQueries(promoter.ComposeImageRequest{Query: "DAAD scholarship Germany scholarship", EntityType: schemas.EntityTypeScholarship, Title: "DAAD Scholarship"}, 4)
	if len(queries) < 3 {
		t.Fatalf("expected broadened fallback queries, got %v", queries)
	}

	if queries[0] != "DAAD scholarship Germany scholarship" {
		t.Fatalf("planned query should stay first, got %v", queries)
	}
}

func TestComposeStockQueries_TruncationCascade(t *testing.T) {
	t.Parallel()

	queries := composeStockQueries(promoter.ComposeImageRequest{
		Query:      "nigerian students arriving toronto winter",
		Title:      "ignored prose title",
		EntityType: "freeform",
	}, 5)

	// Distilled full first, then progressive truncation, entity subject last —
	// and never the raw prose title.
	want := []string{
		"nigerian students arriving toronto winter",
		"nigerian students arriving",
		"nigerian students",
		"migration journey",
	}

	if len(queries) < len(want) {
		t.Fatalf("cascade too short: %v", queries)
	}

	for i, w := range want {
		if queries[i] != w {
			t.Fatalf("position %d: got %q want %q (full cascade %v)", i, queries[i], w, queries)
		}
	}

	for _, q := range queries {
		if q == "ignored prose title" {
			t.Fatalf("raw prose title must never re-enter the cascade: %v", queries)
		}
	}
}

// testStockProviderOpenverse mirrors the provider name the stock service
// returns for Openverse hits.
const testStockProviderOpenverse = "openverse"

func TestSelectComposeStockPhotoRejectsArchival(t *testing.T) {
	t.Parallel()

	photos := []stock.StockPhoto{
		{ID: "archival", Provider: testStockProviderOpenverse, Description: "ASC Leiden - Joe Skyscraper, President Nigerian Students and friends - Zaria, Northern Nigeria - January 18-21, 1962"},
		{ID: "modern", Provider: testStockProviderOpenverse, Description: "Students walking through a snowy Toronto campus in winter coats"},
	}

	photo, ok := selectComposeStockPhoto(photos, map[string]bool{}, "seed", "nigerian students toronto winter clothing")
	if !ok {
		t.Fatal("expected a selection")
	}

	if photo.ID != "modern" {
		t.Errorf("selected %q, want the modern non-archival photo", photo.ID)
	}
}

func TestSelectComposeStockPhotoAllArchivalYieldsNone(t *testing.T) {
	t.Parallel()

	photos := []stock.StockPhoto{
		{ID: "a", Provider: testStockProviderOpenverse, Description: "Lagos street scene, 1974"},
		{ID: "b", Provider: testStockProviderOpenverse, Description: "Students at Zaria campus - 1962"},
	}

	if photo, ok := selectComposeStockPhoto(photos, map[string]bool{}, "seed", "nigerian students"); ok {
		t.Errorf("expected no selection when every hit is archival, got %q", photo.ID)
	}
}

func TestSelectComposeStockPhotoPrefersSubjectOverlap(t *testing.T) {
	t.Parallel()

	// Both hits satisfy the AND-matched query, but only one carries the
	// visual subject terms from the untruncated distilled set.
	photos := []stock.StockPhoto{
		{ID: "audience-only", Provider: testStockProviderOpenverse, Description: "Nigerian students at a campus event"},
		{ID: "subject-rich", Provider: testStockProviderOpenverse, Description: "Nigerian students wearing winter clothing in Toronto snow"},
	}

	for _, seed := range []string{"seed-a", "seed-b", "seed-c"} {
		photo, ok := selectComposeStockPhoto(photos, map[string]bool{}, seed, "nigerian students toronto winter clothing")
		if !ok {
			t.Fatal("expected a selection")
		}

		if photo.ID != "subject-rich" {
			t.Errorf("seed %q: selected %q, want the subject-overlapping hit regardless of rotation", seed, photo.ID)
		}
	}
}

func TestComposeStockTermMatchingIsTokenBounded(t *testing.T) {
	t.Parallel()

	// Substring matching inflated scores through unrelated words — "can"
	// inside "canada" is the canonical false positive.
	if composeStockTermMatchesTokenSet("can", composeStockTitleTokens("Skating in Canada at dusk")) {
		t.Error("term 'can' must not match the token 'canada'")
	}

	if !composeStockTermMatchesTokenSet("canada", composeStockTitleTokens("Skating in Canada at dusk")) {
		t.Error("term 'canada' must match the token 'canada'")
	}

	// Plural inflection counts in both directions — stock titles oscillate
	// freely between singular and plural.
	if !composeStockTermMatchesTokenSet("student", composeStockTitleTokens("Nigerian students in winter coats")) {
		t.Error("singular term must match plural token 'students'")
	}

	if !composeStockTermMatchesTokenSet("boots", composeStockTitleTokens("A winter boot on ice")) {
		t.Error("plural term must match singular token 'boot'")
	}

	if composeStockTermMatchesTokenSet("winter", composeStockTitleTokens("Summertime in Lagos")) {
		t.Error("absent term must not match")
	}
}

func TestSelectComposeStockPhotoShortTermsCannotInflate(t *testing.T) {
	t.Parallel()

	// Replays the observation defect: a hit whose only term hits are
	// substring accidents must lose to a genuine subject match.
	photos := []stock.StockPhoto{
		{ID: "accidental", Provider: testStockProviderOpenverse, Description: "A candlelit scene in Canada"},
		{ID: "genuine", Provider: testStockProviderOpenverse, Description: "A student in winter clothing"},
	}

	photo, ok := selectComposeStockPhoto(photos, map[string]bool{}, "seed", "can student winter clothing")
	if !ok {
		t.Fatal("expected a selection")
	}

	if photo.ID != "genuine" {
		t.Errorf("selected %q — substring accidents must not outscore genuine subject overlap", photo.ID)
	}
}

func TestSelectComposeStockPhotoRotatesWithinTiedCohort(t *testing.T) {
	t.Parallel()

	photos := []stock.StockPhoto{
		{ID: "one", Provider: testStockProviderOpenverse, Description: "Winter coat on a snowy street"},
		{ID: "two", Provider: testStockProviderOpenverse, Description: "Winter boots near a frozen lake"},
	}

	seen := map[string]bool{}

	for _, seed := range []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta", "eta", "theta"} {
		photo, ok := selectComposeStockPhoto(photos, map[string]bool{}, seed, "winter clothing")
		if !ok {
			t.Fatal("expected a selection")
		}

		seen[photo.ID] = true
	}

	if len(seen) != 2 {
		t.Errorf("rotation across tied cohort should reach both photos, got %v", seen)
	}
}

func TestSelectComposeStockPhotoEmptyTermsPreservesRotation(t *testing.T) {
	t.Parallel()

	photos := []stock.StockPhoto{
		{ID: "one", Provider: testStockProviderOpenverse, Description: "City skyline"},
		{ID: "two", Provider: testStockProviderOpenverse, Description: "Campus walkway"},
	}

	if _, ok := selectComposeStockPhoto(photos, map[string]bool{}, "seed", ""); !ok {
		t.Error("empty score terms must not disable selection")
	}
}
