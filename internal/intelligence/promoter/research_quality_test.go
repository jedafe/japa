package promoter

import (
	"testing"

	"github.com/jedafe/japa/internal/ai"
)

func TestTopicResearchResultURL_FiltersSocialPlatforms(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}

	for _, raw := range []string{
		"https://www.instagram.com/reel/abc",
		"https://instagram.com/p/xyz",
		"https://www.tiktok.com/@user/video/123",
		"https://youtube.com/watch?v=abc",
		"https://fb.watch/xyz",
		"https://x.com/user/status/123",
		"https://pinterest.com/pin/123",
	} {
		if _, _, ok := topicResearchResultURL(raw, seen); ok {
			t.Fatalf("social/video platform must be filtered at the candidate gate: %s", raw)
		}
	}
}

func TestTopicResearchResultURL_AdmitsEditorialSources(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}

	for _, raw := range []string{
		"https://www.canada.ca/en/immigration.html",
		"https://idp.com/nigeria/blog/canada-winter",
		"https://www.blogto.com/city/toronto",
	} {
		if _, _, ok := topicResearchResultURL(raw, seen); !ok {
			t.Fatalf("editorial/official source must pass the candidate gate: %s", raw)
		}
	}
}

func TestPreferAuthoritativeResearchResults_StablePartition(t *testing.T) {
	t.Parallel()

	results := []ai.WebSearchResult{
		{URL: "https://aggregator-one.example.com/x"},
		{URL: "https://www.canada.ca/en/ircc/proof-of-funds"},
		{URL: "https://aggregator-two.example.com/y"},
		{URL: "https://cicnews.com/article"},
		{URL: "https://www.gov.uk/visa-guidance"},
	}

	ordered := preferAuthoritativeResearchResults(results)

	// Authoritative first, engine order preserved within each class.
	wantOrder := []string{
		"https://www.canada.ca/en/ircc/proof-of-funds",
		"https://www.gov.uk/visa-guidance",
		"https://aggregator-one.example.com/x",
		"https://aggregator-two.example.com/y",
		"https://cicnews.com/article",
	}

	if len(ordered) != len(wantOrder) {
		t.Fatalf("result count changed: %d vs %d", len(ordered), len(wantOrder))
	}

	for i, want := range wantOrder {
		if ordered[i].URL != want {
			t.Fatalf("position %d: got %s want %s", i, ordered[i].URL, want)
		}
	}
}

func TestAuthoritativeExternalHost_CanadaCorridor(t *testing.T) {
	t.Parallel()

	for _, host := range []string{"canada.ca", "www.canada.ca", "ircc.gc.ca", "www.gc.ca"} {
		if !authoritativeExternalHost(host) {
			t.Fatalf("%s must count as authoritative — it is the canonical source for canada-corridor facts", host)
		}
	}

	if authoritativeExternalHost("canada.ca.evil.example.com") {
		t.Fatal("suffix matching must not extend past the domain boundary")
	}
}
