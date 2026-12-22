package promoter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/jedafe/japa/internal/ai"
)

func TestSelectDetailLinksRanksApplyFirst(t *testing.T) {
	html := `<html><body>
		<a href="/scholarships/">Home</a>
		<a href="/news/latest">News</a>
		<a href="/scholarships/who-can-apply/">Who can apply</a>
		<a href="/scholarships/application-timeline/">Timeline</a>
		<a href="/scholarships/what-does-it-cover/">Coverage</a>
		<a href="/login">Login</a>
		<a href="https://other-site.example.com/apply">External</a>
		<a href="/files/brochure.pdf">PDF</a>
		<a href="/wp-json/wp/v2/pages">API</a>
	</body></html>`

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse("https://www.chevening.org/scholarships/")

	links := selectDetailLinks(doc, base, 4, "Chevening Scholarships")

	if len(links) == 0 {
		t.Fatal("no detail links selected")
	}
	for _, l := range links {
		if strings.Contains(l, "login") || strings.Contains(l, ".pdf") || strings.Contains(l, "wp-json") {
			t.Errorf("non-content link selected: %s", l)
		}
		if strings.Contains(l, "other-site") {
			t.Errorf("external link selected: %s", l)
		}
	}
	// application-timeline and who-can-apply outrank coverage; the landing page never appears.
	joined := strings.Join(links, " ")
	if !strings.Contains(joined, "application-timeline") {
		t.Error("application timeline must be selected")
	}
	if strings.Contains(joined, "/scholarships/#") || joined == base.String() {
		t.Error("landing page must be excluded")
	}
}

func TestSelectDetailLinksEmptyDoc(t *testing.T) {
	base, _ := url.Parse("https://example.org/")
	if got := selectDetailLinks(nil, base, 4, ""); got != nil {
		t.Error("nil doc must yield no links")
	}
}

func TestNormalizeLinkStripsFragment(t *testing.T) {
	u, _ := url.Parse("https://example.org/apply/#section")
	got := normalizeLink(u)
	if strings.Contains(got, "#") {
		t.Errorf("fragment survived: %s", got)
	}
}

func TestBuildTopicBundleFetchesSearchResultsBeforeUse(t *testing.T) {
	t.Parallel()

	longText := strings.Repeat("Official guidance explains the requirement, the evidence, the deadline, and the verification step in concrete detail. ", 12)
	mux := http.NewServeMux()
	mux.HandleFunc("/one", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><main><p>` + longText + `</p><a href="https://official.example.org/guidance">Official guidance</a></main></body></html>`))
	})
	mux.HandleFunc("/two", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><main><p>` + longText + `</p></main></body></html>`))
	})
	mux.HandleFunc("/thin", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><p>thin</p></body></html>`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	builder := &composeContextBuilder{client: srv.Client()}
	bundle := builder.buildTopicBundle(context.Background(), []ai.WebSearchResult{
		{Title: "First research page", URL: srv.URL + "/one"},
		{Title: "Thin page", URL: srv.URL + "/thin"},
		{Title: "Second research page", URL: srv.URL + "/two"},
		{Title: "Platform page", URL: "https://japa.to/guide/internal"},
	})

	if len(bundle.Passages) != 2 {
		t.Fatalf("passages = %d, want 2 fetched substantive pages", len(bundle.Passages))
	}

	for _, passage := range bundle.Passages {
		if strings.Contains(passage.URL, "thin") || strings.Contains(passage.URL, "japa.to") {
			t.Fatalf("unusable search result became a passage: %s", passage.URL)
		}
	}

	var sawResult, sawOutbound bool

	for _, link := range bundle.ExternalLinks {
		if strings.Contains(link.URL, "/one") {
			sawResult = true
		}

		if strings.Contains(link.URL, "official.example.org/guidance") {
			sawOutbound = true
		}
	}

	if !sawResult || !sawOutbound {
		t.Fatalf("external inventory missing fetched result/outbound: %+v", bundle.ExternalLinks)
	}
}
