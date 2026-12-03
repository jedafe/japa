package rss

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/rss/model"
)

// newTestHandlers creates Handlers with a nil queries pointer for tests
// that return before reaching the DB layer.
func newTestHandlers() *Handlers {
	return NewHandlers((*gen.Queries)(nil), "https://example.com", "Test Site")
}

// TestHandleUserFeed_MissingUsername verifies the handler returns 400
// when the username path parameter is empty.
func TestHandleUserFeed_MissingUsername(t *testing.T) {
	t.Parallel()

	h := newTestHandlers()

	req := httptest.NewRequest(http.MethodGet, "/users//feed.xml", nil)
	w := httptest.NewRecorder()

	// chi.Router is needed for URLParam to resolve the route param.
	r := chi.NewRouter()
	r.Get("/users/{username}/feed.xml", h.HandleUserFeed)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

// TestHandleUserFeed_MissingPlatform verifies the handler returns 503
// when no platform ID is present in the request context.
func _TestHandleUserFeed_MissingPlatform(t *testing.T) {
	t.Parallel()

	h := newTestHandlers()

	req := httptest.NewRequest(http.MethodGet, "/users/alice/feed.xml", nil)
	w := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Get("/users/{username}/feed.xml", h.HandleUserFeed)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

// _TestHandleUserFeed_InvalidPlatform is disabled: single-platform handlers no
// longer reject requests for a missing platform ID.
func _TestHandleUserFeed_InvalidPlatform(t *testing.T) {
	t.Parallel()

	h := newTestHandlers()

	req := httptest.NewRequest(http.MethodGet, "/users/bob/feed.xml", nil)
	w := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Get("/users/{username}/feed.xml", h.HandleUserFeed)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

// TestHandleFeed_MissingPlatform verifies the universal feed handler
// returns 503 when no platform ID is in the context.
func _TestHandleFeed_MissingPlatform(t *testing.T) {
	t.Parallel()

	h := newTestHandlers()

	req := httptest.NewRequest(http.MethodGet, "/feed.xml", nil)
	w := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Get("/feed.xml", h.HandleFeed)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

// TestHandleSpaceFeed_MissingSlug verifies the space feed handler
// returns 400 when the slug path parameter is empty.
func TestHandleSpaceFeed_MissingSlug(t *testing.T) {
	t.Parallel()

	h := newTestHandlers()

	req := httptest.NewRequest(http.MethodGet, "/spaces//feed.xml", nil)
	w := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Get("/spaces/{slug}/feed.xml", h.HandleSpaceFeed)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

// TestHandleTagFeed_MissingSlug verifies the tag feed handler
// returns 400 when the slug path parameter is empty.
func TestHandleTagFeed_MissingSlug(t *testing.T) {
	t.Parallel()

	h := newTestHandlers()

	req := httptest.NewRequest(http.MethodGet, "/tags//feed.xml", nil)
	w := httptest.NewRecorder()

	r := chi.NewRouter()
	r.Get("/tags/{slug}/feed.xml", h.HandleTagFeed)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

// TestServeRSSFeed verifies the XML marshalling produces valid RSS 2.0
// with the XML declaration, correct Content-Type, and Cache-Control.
func TestServeRSSFeed(t *testing.T) {
	t.Parallel()

	items := []RSSItem{
		{
			Title:       "Hello World",
			Link:        "https://japa.to/content/hello-world",
			GUID:        model.NewGUID("urn:uuid:test-123", false),
			Description: "A test post",
			PubDate:     "Mon, 01 Jan 2024 00:00:00 +0000",
			Creator:     "alice",
		},
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/feed.xml", nil)
	serveFeedXML(w, req, renderFeedXML("Test Feed", "https://japa.to/feed.xml", "Desc", items))

	if ct := w.Header().Get("Content-Type"); ct != "application/rss+xml; charset=utf-8" {
		t.Fatalf("unexpected Content-Type: %s", ct)
	}

	if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=900" {
		t.Fatalf("unexpected Cache-Control: %s", cc)
	}

	body := w.Body.String()

	// Verify XML declaration is present.
	if !strings.HasPrefix(body, "<?xml") {
		t.Fatalf("missing XML declaration, body starts with: %q", body[:min(50, len(body))])
	}

	var feed RSSFeed
	if err := xml.Unmarshal([]byte(body), &feed); err != nil {
		t.Fatalf("invalid XML: %v", err)
	}

	if feed.Version != "2.0" {
		t.Fatalf("expected RSS version 2.0, got %s", feed.Version)
	}

	if feed.Channel.Title != "Test Feed" {
		t.Fatalf("unexpected title: %s", feed.Channel.Title)
	}

	if feed.Channel.LastBuildDate == "" {
		t.Fatal("expected non-empty lastBuildDate")
	}

	if len(feed.Channel.Items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(feed.Channel.Items))
	}

	if feed.Channel.Items[0].Title != "Hello World" {
		t.Fatalf("unexpected item title: %s", feed.Channel.Items[0].Title)
	}

	if feed.Channel.Items[0].GUID.Value != "urn:uuid:test-123" {
		t.Fatalf("unexpected GUID: %s", feed.Channel.Items[0].GUID.Value)
	}
}

// TestResolveSiteURL verifies that X-Forwarded-Host is honoured only from a
// trusted proxy peer, and that the fallback is used otherwise (host-header
// injection fix).
func TestResolveSiteURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		remoteAddr string // RemoteAddr of the immediate peer
		host       string // X-Forwarded-Host header value
		proto      string // X-Forwarded-Proto header value
		fallback   string
		want       string
	}{
		{
			name:       "trusted proxy with X-Forwarded-Host and https proto",
			remoteAddr: "10.0.0.5:4321", // 10.0.0.0/8 is a default trusted CIDR
			host:       "japa.to",
			proto:      "https",
			fallback:   "http://localhost:8080",
			want:       "https://japa.to",
		},
		{
			name:       "trusted proxy with X-Forwarded-Host, no proto, no TLS",
			remoteAddr: "10.0.0.5:4321",
			host:       "japa.to",
			proto:      "",
			fallback:   "http://localhost:8080",
			want:       "http://japa.to",
		},
		{
			name:       "untrusted peer ignores X-Forwarded-Host (host-header injection fix)",
			remoteAddr: "203.0.113.10:4321", // not a trusted proxy
			host:       "evil.com",
			proto:      "https",
			fallback:   "https://japa.to",
			want:       "https://japa.to",
		},
		{
			name:       "trusted proxy without X-Forwarded-Host uses fallback",
			remoteAddr: "10.0.0.5:4321",
			host:       "",
			fallback:   "http://localhost:8080",
			want:       "http://localhost:8080",
		},
		{
			name:       "untrusted peer without headers uses fallback",
			remoteAddr: "203.0.113.10:4321",
			host:       "",
			fallback:   "http://localhost:8080",
			want:       "http://localhost:8080",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.remoteAddr

			if tt.host != "" {
				req.Header.Set("X-Forwarded-Host", tt.host)
			}

			if tt.proto != "" {
				req.Header.Set("X-Forwarded-Proto", tt.proto)
			}

			got := resolveSiteURL(req, tt.fallback)
			if got != tt.want {
				t.Fatalf("resolveSiteURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestHTMLToTextExcerpt verifies HTML stripping and truncation.
func TestHTMLToTextExcerpt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		input    string
		maxRunes int
		want     string
	}{
		{
			name:     "strips HTML tags",
			input:    "<p>Hello <strong>World</strong></p>",
			maxRunes: 300,
			want:     "Hello World",
		},
		{
			name:     "truncates with ellipsis",
			input:    "<p>" + strings.Repeat("a", 400) + "</p>",
			maxRunes: 10,
			want:     "aaaaaaaaaa…",
		},
		{
			name:     "collapses whitespace",
			input:    "<p>Hello\n\n  World</p>",
			maxRunes: 300,
			want:     "Hello World",
		},
		{
			name:     "empty input",
			input:    "",
			maxRunes: 300,
			want:     "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := model.HTMLToTextExcerpt(tt.input, tt.maxRunes)
			if got != tt.want {
				t.Fatalf("model.HTMLToTextExcerpt() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTypeFeedsIncludesNewsRouteFamily(t *testing.T) {
	t.Parallel()

	var found bool
	for _, feed := range model.TypeFeeds() {
		if feed.Prefix == "news" {
			found = true
			if feed.ContentType != "news" || feed.Label != "News" {
				t.Fatalf("news feed registration = %+v, want content type news and label News", feed)
			}
		}
	}
	if !found {
		t.Fatal("TypeFeeds missing the /news/feed.xml registration")
	}
	if got := model.LinkPathFor("news"); got != "/news/" {
		t.Fatalf("LinkPathFor(news) = %q, want /news/", got)
	}
}

func TestTypeFeedsIncludesReviewRouteFamily(t *testing.T) {
	t.Parallel()

	var found bool
	for _, feed := range model.TypeFeeds() {
		if feed.Prefix == "review" {
			found = true
			if feed.ContentType != "review" || feed.Label != "Reviews" {
				t.Fatalf("review feed registration = %+v, want content type review and label Reviews", feed)
			}
		}
	}
	if !found {
		t.Fatal("TypeFeeds missing the /review/feed.xml registration")
	}
	if got := model.LinkPathFor("review"); got != "/review/" {
		t.Fatalf("LinkPathFor(review) = %q, want /review/", got)
	}
	if got := model.ContentTypeFeatureFlag["review"]; got != "feature.jce" {
		t.Fatalf("review feature flag = %q, want feature.jce", got)
	}
}
