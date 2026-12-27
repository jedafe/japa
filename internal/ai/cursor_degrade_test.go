// Package ai — cursor_degrade_test.go verifies the empty-tools ChatWithTools
// degradation for the Cursor agent provider against a mock API server.
//
// Ref: japaconnect-engineering/sections/20-ai-core.md
package ai

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCursorProvider_ChatWithTools_EmptyToolsDegrades(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"agent":{"id":"agent-1","url":"https://cursor.test/agent-1"},"run":{"id":"run-1","status":"RUNNING"}}`))

			return
		}

		_, _ = w.Write([]byte(`{"id":"run-1","status":"FINISHED","result":"cursor composed text"}`))
	}))
	defer server.Close()

	p := NewCursorProvider("test", "key", server.URL, "")

	resp, err := p.ChatWithTools(t.Context(), ChatWithToolsRequest{
		Messages: []ChatMessage{
			{Role: chatRoleSystem, Content: "You write grounded articles."},
			{Role: chatRoleUser, Content: "Write the article."},
		},
	})
	if err != nil {
		t.Fatalf("empty-tools request must degrade to plain completion, got: %v", err)
	}

	if resp.Content != "cursor composed text" {
		t.Fatalf("unexpected content: %q", resp.Content)
	}
}
