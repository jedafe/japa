package seo

import (
	"strings"
	"testing"
)

func TestWikiStaticSitemapEntries_ExcludeRetiredTopics(t *testing.T) {
	entries := wikiStaticSitemapEntries("https://example.com")
	if len(entries) != 1 {
		t.Fatalf("static wiki sitemap entries = %d, want exactly the directory", len(entries))
	}
	if entries[0].Loc != "https://example.com/wiki/destinations" {
		t.Fatalf("static wiki sitemap entry = %q, want destinations directory", entries[0].Loc)
	}

	var joined strings.Builder
	for _, entry := range entries {
		joined.WriteString(entry.Loc)
		joined.WriteByte('\n')
	}
	if strings.Contains(joined.String(), "/wiki/topics") {
		t.Fatalf("retired topics route leaked into static wiki sitemap entries: %s", joined.String())
	}
}
