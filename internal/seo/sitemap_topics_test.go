package seo

import (
	"strings"
	"testing"
)

func TestWikiSitemap_IncludesTopicsAndDirectory(t *testing.T) {
	entries := topicSitemapEntries("https://example.com", []categoryLastMod{
		{category: "cost_of_living", lastMod: "2026-01-01T00:00:00Z"},
		{category: "visas", lastMod: "2026-01-02T00:00:00Z"},
		{category: "", lastMod: "2026-01-03T00:00:00Z"}, // empty token must skip
	})

	locs := make([]string, 0, len(entries))
	for _, e := range entries {
		locs = append(locs, e.Loc)
	}

	joined := strings.Join(locs, "\n")
	for _, want := range []string{
		"https://example.com/wiki/destinations",
		"https://example.com/wiki/topics",
		"https://example.com/wiki/topics/cost_of_living",
		"https://example.com/wiki/topics/visas",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in sitemap entries:\n%s", want, joined)
		}
	}

	// Empty-token category must produce no entry.
	for _, loc := range locs {
		if strings.HasSuffix(loc, "/wiki/topics/") {
			t.Fatalf("empty category leaked into entries: %q", loc)
		}
	}

	// Zero categories → only the two static surfaces.
	bare := topicSitemapEntries("https://example.com", nil)
	if len(bare) != 2 {
		t.Fatalf("empty input must emit exactly the 2 static surfaces, got %d", len(bare))
	}
}
