package server

import (
	"testing"

	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/promoter"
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
