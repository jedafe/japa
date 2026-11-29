package communitylocator

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func orgJSON(id int) map[string]any {
	return map[string]any{
		"id":           fmt.Sprintf("11111111-2222-3333-4444-%012d", id),
		"name":         fmt.Sprintf("Org %03d", id),
		"slug":         fmt.Sprintf("org-%03d", id),
		"org_type":     "association",
		"country_code": "GB",
		"city":         "London",
	}
}

func cursoredPage(items []any, next string) []byte {
	raw, _ := json.Marshal(map[string]any{"data": map[string]any{"items": items, "next_cursor": next}})
	return raw
}

func TestFetchDirectoryRealPaths(t *testing.T) {
	cases := []struct {
		name         string
		handler      func(requests *int) http.HandlerFunc
		wantComplete bool
		wantErr      bool
		wantCount    int
		maxRequests  int
	}{
		{
			name: "cursored two pages ends complete",
			handler: func(requests *int) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					*requests++
					if r.URL.Query().Get("cursor") == "" {
						items := make([]any, 100)
						for i := range items {
							items[i] = orgJSON(i)
						}
						w.Write(cursoredPage(items, "cursor-page-2"))
						return
					}
					items := make([]any, 30)
					for i := range items {
						items[i] = orgJSON(100 + i)
					}
					w.Write(cursoredPage(items, ""))
				}
			},
			wantComplete: true,
			wantCount:    130,
			maxRequests:  2,
		},
		{
			name: "exact multiple — empty final cursored page is complete",
			handler: func(requests *int) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					*requests++
					if r.URL.Query().Get("cursor") == "" {
						items := make([]any, 100)
						for i := range items {
							items[i] = orgJSON(i)
						}
						w.Write(cursoredPage(items, "cursor-more"))
						return
					}
					w.Write(cursoredPage([]any{}, ""))
				}
			},
			wantComplete: true,
			wantCount:    100,
			maxRequests:  2,
		},
		{
			name: "legacy non-advancing terminates truncated — the F1 regression",
			handler: func(requests *int) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					*requests++
					items := make([]any, 100)
					for i := range items {
						items[i] = orgJSON(i) // same rows every time — params ignored
					}
					page, _ := json.Marshal(map[string]any{"data": items})
					w.Write(page)
				}
			},
			wantComplete: false,
			wantCount:    100,
			maxRequests:  2, // first page + one duplicate page proves non-advancement
		},
		{
			name: "legacy short page ends complete",
			handler: func(requests *int) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					*requests++
					items := make([]any, 40)
					for i := range items {
						items[i] = orgJSON(i)
					}
					page, _ := json.Marshal(map[string]any{"data": items})
					w.Write(page)
				}
			},
			wantComplete: true,
			wantCount:    40,
			maxRequests:  1,
		},
		{
			name: "undecodable body errors",
			handler: func(requests *int) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					*requests++
					w.Write([]byte("not json"))
				}
			},
			wantErr:     true,
			maxRequests: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			srv := httptest.NewServer(tc.handler(&requests))
			defer srv.Close()
			svc := NewSyncService(nil, nil, nil, nil, nil)
			svc.httpClient = srv.Client()

			orgs, complete, err := svc.fetchDirectory(context.Background(), srv.URL)
			if tc.wantErr && err == nil {
				t.Error("expected error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if err == nil {
				if complete != tc.wantComplete {
					t.Errorf("complete = %v, want %v", complete, tc.wantComplete)
				}
				if len(orgs) != tc.wantCount {
					t.Errorf("fetched %d orgs, want %d", len(orgs), tc.wantCount)
				}
			}
			if requests > tc.maxRequests {
				t.Errorf("%d requests — want at most %d (loop did not terminate promptly)", requests, tc.maxRequests)
			}
		})
	}
}
