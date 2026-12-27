package promoter

// researcher_test.go — the exported topic-research pipeline contract
// (spec 2026-12-23 §5): search-then-fetch evidence assembly, per-query
// degradation, citation dedup, and honest error posture.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jedafe/japa/internal/ai"
)

// fixtureResearcher builds a TopicResearcher whose search returns the given
// results and whose fetch client talks to the test server.
func fixtureResearcher(srv *httptest.Server, results []ai.WebSearchResult, searchErr error) *TopicResearcher {
	r := NewTopicResearcher(func(_ context.Context, _ string, _ int) ([]ai.WebSearchResult, error) {
		return results, searchErr
	})
	r.builder = &composeContextBuilder{client: srv.Client()}

	return r
}

func researchPageHTML(body string) string {
	return `<html><body><main><p>` + body + `</p></main></body></html>`
}

func TestTopicResearcherFetchesPassages(t *testing.T) {
	t.Parallel()

	filler := strings.Repeat("Visa fees increased in January 2026. ", 30)

	mux := http.NewServeMux()
	mux.HandleFunc("/canada-fees", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(researchPageHTML(filler)))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	r := fixtureResearcher(srv, []ai.WebSearchResult{
		{Title: "Canada fee update", URL: srv.URL + "/canada-fees"},
	}, nil)

	passages, err := r.Research(context.Background(), "canada visa fees 2026")
	if err != nil {
		t.Fatalf("research error: %v", err)
	}

	if len(passages) != 1 {
		t.Fatalf("passages = %d, want 1", len(passages))
	}

	if !strings.Contains(passages[0].Text, "Visa fees increased") {
		t.Fatalf("passage missing fetched text: %.120s", passages[0].Text)
	}

	if !strings.HasPrefix(passages[0].URL, srv.URL) {
		t.Fatalf("citation URL = %q", passages[0].URL)
	}
}

func TestTopicResearcherSearchErrorPropagates(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.NewServeMux())
	defer srv.Close()

	r := fixtureResearcher(srv, nil, errors.New("provider down"))

	_, err := r.Research(context.Background(), "x")
	if err == nil {
		t.Fatalf("expected search error to propagate")
	}
}

func TestTopicResearcherEmptyQueryNoOp(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.NewServeMux())
	defer srv.Close()

	r := fixtureResearcher(srv, []ai.WebSearchResult{{URL: srv.URL}}, nil)

	passages, err := r.Research(context.Background(), "   ")
	if err != nil || len(passages) != 0 {
		t.Fatalf("empty query: passages=%d err=%v, want no-op", len(passages), err)
	}
}

func TestResearchQueriesAssemblesAndDedups(t *testing.T) {
	t.Parallel()

	filler := strings.Repeat("Evidence text. ", 40)
	html := researchPageHTML(filler)

	mux := http.NewServeMux()
	mux.HandleFunc("/a", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(html)) })

	srv := httptest.NewServer(mux)
	defer srv.Close()

	// Both queries return the same page — citations must dedup.
	r := NewTopicResearcher(func(_ context.Context, _ string, _ int) ([]ai.WebSearchResult, error) {
		return []ai.WebSearchResult{{Title: "t", URL: srv.URL + "/a"}}, nil
	})
	r.builder = &composeContextBuilder{client: srv.Client()}

	section, citations, err := r.ResearchQueries(context.Background(), []string{"q1", "q2"}, "HEADER\n\n")
	if err != nil {
		t.Fatalf("research queries error: %v", err)
	}

	if !strings.HasPrefix(section, "HEADER") {
		t.Fatalf("section missing caller header: %.60s", section)
	}

	if len(citations) != 1 {
		t.Fatalf("citations = %d, want 1 (deduplicated)", len(citations))
	}

	if !strings.Contains(section, "Sources:\n") {
		t.Fatalf("section missing source list")
	}
}

func TestResearchQueriesPerQuerySoftFailure(t *testing.T) {
	t.Parallel()

	filler := strings.Repeat("Evidence text. ", 40)
	html := researchPageHTML(filler)

	mux := http.NewServeMux()
	mux.HandleFunc("/good", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(html)) })

	srv := httptest.NewServer(mux)
	defer srv.Close()

	// First query errors, second succeeds — partial evidence must survive.
	r := NewTopicResearcher(func(_ context.Context, query string, _ int) ([]ai.WebSearchResult, error) {
		if query == "bad" {
			return nil, errors.New("provider timeout")
		}

		return []ai.WebSearchResult{{Title: "t", URL: srv.URL + "/good"}}, nil
	})
	r.builder = &composeContextBuilder{client: srv.Client()}

	section, citations, err := r.ResearchQueries(context.Background(), []string{"bad", "good"}, "H\n\n")
	if err != nil {
		t.Fatalf("partial failure should not error: %v", err)
	}

	if len(citations) != 1 || section == "" {
		t.Fatalf("partial evidence lost: citations=%d section=%d chars", len(citations), len(section))
	}
}

func TestResearchQueriesTotalFailureReturnsError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.NewServeMux())
	defer srv.Close()

	r := fixtureResearcher(srv, nil, errors.New("provider down"))

	section, _, err := r.ResearchQueries(context.Background(), []string{"q1"}, "H\n\n")
	if err == nil {
		t.Fatalf("total failure should surface the error")
	}

	if section != "" {
		t.Fatalf("section should be empty on total failure")
	}
}

func TestFormatPassagesSectionCapsExcerpts(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("x", passageExcerptCap+500)
	section := FormatPassagesSection("q", []TopicPassage{{URL: "https://example.com/a", Text: long}})

	if len(section) > passageExcerptCap+300 {
		t.Fatalf("excerpt not capped: section = %d chars", len(section))
	}

	if !strings.Contains(section, "https://example.com/a") {
		t.Fatalf("citation URL missing")
	}
}
