package search

import (
	"encoding/json"
	"testing"
)

func autocompleteHit(fields map[string]string) Hit {
	h := Hit{}
	for k, v := range fields {
		raw, _ := json.Marshal(v)
		h[k] = raw
	}
	return h
}

func TestMapAutocompleteResultsKeepsWikiInLeadingGroup(t *testing.T) {
	t.Parallel()

	results := []IndexResult{
		{IndexUID: IndexSpaces, Hits: []Hit{autocompleteHit(map[string]string{"id": "space-1", "title": "Finland", "url": "/spaces/finland"})}},
		{IndexUID: IndexWikiPages, Hits: []Hit{autocompleteHit(map[string]string{"id": "wiki-1", "title": "Finland Overview", "url": "/wiki/finland/overview", "category": "overview", "space_name": "Finland"})}},
		{IndexUID: IndexPosts, Hits: []Hit{autocompleteHit(map[string]string{"id": "post-1", "title": "Finland thread", "url": "/thread/finland"})}},
	}

	got := mapAutocompleteResults(results)
	if len(got) != 3 {
		t.Fatalf("len(suggestions) = %d, want 3", len(got))
	}
	if got[2].Type != "space" {
		t.Fatalf("third type = %q, want space after canonical read surfaces", got[2].Type)
	}
	leading := map[string]bool{got[0].Type: true, got[1].Type: true}
	if !leading["content"] || !leading["wiki_page"] {
		t.Fatalf("leading types = %q, %q; want content and wiki_page", got[0].Type, got[1].Type)
	}
	var wiki AutocompleteSuggestion
	for _, suggestion := range got {
		if suggestion.Type == "wiki_page" {
			wiki = suggestion
		}
	}
	if wiki.Category != "overview" || wiki.SpaceName != "Finland" {
		t.Fatalf("wiki metadata not mapped: %+v", wiki)
	}
}
