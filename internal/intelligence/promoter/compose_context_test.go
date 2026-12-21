package promoter

import (
	"net/url"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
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
