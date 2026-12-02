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
	wantTypes := []string{"content", "wiki_page", "space"}
	for i, want := range wantTypes {
		if got[i].Type != want {
			t.Fatalf("type at position %d = %q, want %q", i, got[i].Type, want)
		}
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
