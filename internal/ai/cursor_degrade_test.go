// Package ai — cursor_degrade_test.go verifies the empty-tools ChatWithTools
// degradation for the Cursor agent provider against a mock API server.
//
// Ref: japaconnect-engineering/sections/20-ai-core.md
package ai

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestCursorProvider_VoicePromptPrecedesContext(t *testing.T) {
	t.Parallel()

	var capturedPrompt string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.Method == http.MethodPost && r.URL.Path == "/agents" {
			var body map[string]any

			_ = json.NewDecoder(r.Body).Decode(&body)

			if prompt, ok := body["prompt"].(string); ok {
				capturedPrompt = prompt
			} else if nested, ok := body["prompt"].(map[string]any); ok {
				capturedPrompt, _ = nested["text"].(string)
			}

			_, _ = w.Write([]byte(`{"agent":{"id":"agent-1","url":"https://cursor.test/agent-1"},"run":{"id":"run-1","status":"RUNNING"}}`))

			return
		}

		_, _ = w.Write([]byte(`{"id":"run-1","status":"FINISHED","result":"done"}`))
	}))
	defer server.Close()

	p := NewCursorProvider("test", "key", server.URL, "")
	p.pollInterval = 10 * time.Millisecond
	p.pollTimeout = 2 * time.Second

	_, err := p.Send(t.Context(), Request{
		Category: assistCategory,
		Payload: map[string]any{
			cursorPayloadKeyPrompt: "write the comment",
			payloadKeyContext:      "platform grounding",
			"voice_prompt":         "You are Adaeze, a warm but precise nurse who relocated to Winnipeg.",
		},
	})
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	voiceIdx := strings.Index(capturedPrompt, "You are Adaeze")
	ctxIdx := strings.Index(capturedPrompt, "platform grounding")
	promptIdx := strings.Index(capturedPrompt, "write the comment")

	if voiceIdx < 0 {
		t.Fatalf("voice prompt missing from agent prompt: %q", capturedPrompt)
	}

	if ctxIdx < 0 || promptIdx < 0 {
		t.Fatalf("context or prompt missing: %q", capturedPrompt)
	}

	if voiceIdx >= ctxIdx || ctxIdx >= promptIdx {
		t.Errorf("expected voice before context before prompt, got ordering voice=%d ctx=%d prompt=%d", voiceIdx, ctxIdx, promptIdx)
	}
}
