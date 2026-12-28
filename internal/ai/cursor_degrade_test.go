// Package ai — cursor_degrade_test.go verifies the empty-tools ChatWithTools
// degradation for the Cursor agent provider against a mock API server.
//
// Ref: japaconnect-engineering/sections/20-ai-core.md
package ai

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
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

func TestCursorProvider_SendExtractableByExtractText(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"agent":{"id":"agent-1","url":"https://cursor.test/agent-1"},"run":{"id":"run-1","status":"RUNNING"}}`))

			return
		}

		_, _ = w.Write([]byte(`{"id":"run-1","status":"FINISHED","result":"the persona comment body"}`))
	}))
	defer server.Close()

	p := NewCursorProvider("test", "key", server.URL, "")

	resp, err := p.Send(t.Context(), Request{
		Category: assistCategory,
		Payload:  map[string]any{cursorPayloadKeyPrompt: "Write a short comment."},
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}

	// The plain-Dispatch consumer contract: persona comments, tool-guide
	// services, and every other legacy-path generation read their text
	// through ai.ExtractText — the response must carry the canonical keys.
	if got := ExtractText(resp); got != "the persona comment body" {
		t.Errorf("ExtractText(Send response) = %q, want the run result", got)
	}
}

func TestCursorProvider_CancelsAbandonedRun(t *testing.T) {
	t.Parallel()

	cancelled := make(chan bool, 1)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/agents":
			_, _ = w.Write([]byte(`{"agent":{"id":"agent-1","url":"https://cursor.test/agent-1"},"run":{"id":"run-1","status":"RUNNING"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/agents/agent-1/runs/run-1/cancel":
			cancelled <- true

			_, _ = w.Write([]byte(`{"id":"run-1"}`))
		default:
			// The run never finishes on its own — the poll must time out.
			_, _ = w.Write([]byte(`{"id":"run-1","status":"RUNNING"}`))
		}
	}))
	defer server.Close()

	p := NewCursorProvider("test", "key", server.URL, "")
	p.pollInterval = 10 * time.Millisecond
	p.pollTimeout = 50 * time.Millisecond

	_, err := p.Send(t.Context(), Request{
		Category: assistCategory,
		Payload:  map[string]any{cursorPayloadKeyPrompt: "compose the orphan-cancellation probe article"},
	})
	if err == nil {
		t.Fatal("expected a poll-timeout error")
	}

	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("abandoned run was not cancelled — the meter keeps running on output nobody will read")
	}
}
