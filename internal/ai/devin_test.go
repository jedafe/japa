// Package ai — devin_test.go verifies the Devin provider against a mock
// Devin v3 API server.
//
// Ref: japaconnect-engineering/sections/20-ai-core.md
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// waitForCondition polls cond until it holds or the deadline passes — the
// termination/cancellation regression assertions need this because cleanup
// is deliberately async so it never blocks the harvest return path.
func waitForCondition(cond func() bool, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}

		time.Sleep(2 * time.Millisecond)
	}

	return cond()
}

func TestDevinProvider_Send_StructuredOutput(t *testing.T) {
	pollCount := new(atomic.Int32)
	deleted := new(atomic.Bool)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v3/organizations/org-test/sessions":
			if r.Method != http.MethodPost {
				t.Fatalf("unexpected method for create: %s", r.Method)
			}

			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "sid-123",
				"status":     "new",
				"url":        "https://app.devin.ai/sessions/sid-123",
			})
		case "/v3/organizations/org-test/sessions/sid-123":
			if r.Method == http.MethodDelete {
				// Harvest terminates the session (amendment 8).
				deleted.Store(true)
				w.WriteHeader(http.StatusOK)

				return
			}

			if r.Method != http.MethodGet {
				t.Fatalf("unexpected method for poll: %s", r.Method)
			}

			c := pollCount.Add(1)
			if c < 2 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"session_id": "sid-123",
					"status":     "running",
					"url":        "https://app.devin.ai/sessions/sid-123",
				})

				return
			}

			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "sid-123",
				"status":     "exit",
				"url":        "https://app.devin.ai/sessions/sid-123",
				"structured_output": map[string]any{
					"title":     "Test Title",
					"body_html": "<p>Test body</p>",
				},
			})
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer server.Close()

	p := NewDevinProvider("devin-test", "cog_test", server.URL+"/v3/organizations/org-test", "")
	p.httpClient.Timeout = 5 * time.Second
	p.pollInterval = 10 * time.Millisecond
	p.pollTimeout = 1 * time.Second

	resp, err := p.Send(t.Context(), Request{
		Category: "content_generation",
		Payload: map[string]any{
			"prompt":          "write a blog post",
			"response_format": map[string]any{"type": "json_object"},
		},
	})
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	if resp.ProviderRef != "sid-123" {
		t.Errorf("ProviderRef = %q, want sid-123", resp.ProviderRef)
	}

	if resp.Status != "success" {
		t.Errorf("Status = %q, want success", resp.Status)
	}

	got, _ := resp.Raw["generated_text"].(string)

	var parsed map[string]any

	if err := json.Unmarshal([]byte(got), &parsed); err != nil {
		t.Fatalf("generated_text is not valid JSON: %v", err)
	}

	if parsed["title"] != "Test Title" {
		t.Errorf("title = %v, want %q", parsed["title"], "Test Title")
	}

	if parsed["body_html"] != "<p>Test body</p>" {
		t.Errorf("body_html = %v, want %q", parsed["body_html"], "<p>Test body</p>")
	}

	if pollCount.Load() < 2 {
		t.Errorf("poll count = %d, want at least 2", pollCount.Load())
	}

	if !waitForCondition(deleted.Load, 2*time.Second) {
		t.Error("harvested session was not terminated — the meter keeps running on captured output (amendment 8)")
	}
}

func TestDevinProvider_Send_MessagesFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v3/organizations/org-test/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "sid-456",
				"status":     "new",
				"url":        "https://app.devin.ai/sessions/sid-456",
			})
		case "/v3/organizations/org-test/sessions/sid-456":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "sid-456",
				"status":     "exit",
				"url":        "https://app.devin.ai/sessions/sid-456",
			})
		case "/v3/organizations/org-test/sessions/sid-456/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"event_id": "e1", "source": "user", "message": "hello", "created_at": 1},
					{"event_id": "e2", "source": "devin", "message": "Here is your answer.", "created_at": 2},
				},
				"has_next_page": false,
			})
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer server.Close()

	p := NewDevinProvider("devin-test", "cog_test", server.URL+"/v3/organizations/org-test", "")
	p.httpClient.Timeout = 5 * time.Second
	p.pollInterval = 10 * time.Millisecond
	p.pollTimeout = 1 * time.Second

	resp, err := p.Send(t.Context(), Request{
		Category: "chat",
		Payload: map[string]any{
			"prompt": "hello",
		},
	})
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	if resp.Status != "success" {
		t.Errorf("Status = %q, want success", resp.Status)
	}

	if got, _ := resp.Raw["reply"].(string); got != "Here is your answer." {
		t.Errorf("reply = %q, want %q", got, "Here is your answer.")
	}

	if got, _ := resp.Raw["generated_text"].(string); got != "Here is your answer." {
		t.Errorf("generated_text = %q, want %q", got, "Here is your answer.")
	}
}

func TestDevinProvider_Send_ErrorStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v3/organizations/org-test/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "sid-err",
				"status":     "new",
				"url":        "https://app.devin.ai/sessions/sid-err",
			})
		case "/v3/organizations/org-test/sessions/sid-err":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id":    "sid-err",
				"status":        "error",
				"status_detail": "usage_limit_exceeded",
				"url":           "https://app.devin.ai/sessions/sid-err",
			})
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer server.Close()

	p := NewDevinProvider("devin-test", "cog_test", server.URL+"/v3/organizations/org-test", "")
	p.httpClient.Timeout = 5 * time.Second
	p.pollInterval = 10 * time.Millisecond
	p.pollTimeout = 1 * time.Second

	_, err := p.Send(t.Context(), Request{
		Category: "content_generation",
		Payload: map[string]any{
			"prompt": "write a blog post",
		},
	})
	if err == nil {
		t.Fatal("expected error for failed session")
	}

	if !strings.Contains(err.Error(), "usage_limit_exceeded") {
		t.Errorf("error = %q, want usage_limit_exceeded", err.Error())
	}
}

func TestDevinProvider_Send_ContextTimeout(t *testing.T) {
	callCount := new(atomic.Int32)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount.Add(1)

		switch r.URL.Path {
		case "/v3/organizations/org-test/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "sid-timeout",
				"status":     "new",
				"url":        "https://app.devin.ai/sessions/sid-timeout",
			})
		case "/v3/organizations/org-test/sessions/sid-timeout":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "sid-timeout",
				"status":     "running",
				"url":        "https://app.devin.ai/sessions/sid-timeout",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	p := NewDevinProvider("devin-test", "cog_test", server.URL+"/v3/organizations/org-test", "")
	p.httpClient.Timeout = 5 * time.Second
	p.pollInterval = 500 * time.Millisecond
	p.pollTimeout = 200 * time.Millisecond

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	// Poll interval is 500ms and context deadline is 100ms, so the context
	// should cancel before the first poll tick.
	_, err := p.Send(ctx, Request{
		Category: "content_generation",
		Payload: map[string]any{
			"prompt": "write a blog post",
		},
	})
	if err == nil {
		t.Fatal("expected timeout error")
	}

	if !strings.Contains(err.Error(), "did not complete") {
		t.Errorf("error = %q, want timeout message", err.Error())
	}

	if callCount.Load() < 1 {
		t.Errorf("create was not called, callCount = %d", callCount.Load())
	}
}

func TestDevinProvider_Models_ReturnsAllModes(t *testing.T) {
	p := NewDevinProvider("devin-test", "cog_test", "", "fast")

	models := p.Models()
	if len(models) != 5 {
		t.Fatalf("Models() returned %d modes, want 5", len(models))
	}

	ids := make(map[string]bool)
	for _, m := range models {
		ids[m.ID] = true
	}

	for _, want := range []string{"normal", "fast", "lite", "ultra", "fusion"} {
		if !ids[want] {
			t.Errorf("missing mode %q", want)
		}
	}
}

func TestDevinProvider_devinMode(t *testing.T) {
	tests := []struct {
		name       string
		configMode string
		payload    map[string]any
		want       string
	}{
		{"empty defaults to normal", "", map[string]any{}, "normal"},
		{"config mode used", "fast", map[string]any{}, "fast"},
		{"payload overrides config", "fast", map[string]any{"model": "lite"}, "lite"},
		{"invalid payload falls back", "fast", map[string]any{"model": "not-a-mode"}, "fast"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := NewDevinProvider("devin-test", "cog_test", "", tc.configMode)

			got := p.devinMode(Request{Payload: tc.payload})
			if got != tc.want {
				t.Errorf("devinMode() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDevinProvider_ChatWithTools_EmptyToolsDegrades(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v3/organizations/org-test/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "sid-cwt",
				"status":     "new",
				"url":        "https://app.devin.ai/sessions/sid-cwt",
			})
		case "/v3/organizations/org-test/sessions/sid-cwt":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "sid-cwt",
				"status":     "exit",
				"url":        "https://app.devin.ai/sessions/sid-cwt",
				"structured_output": map[string]any{
					"reply": "composed article text",
				},
			})
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer server.Close()

	p := NewDevinProvider("devin-test", "cog_test", server.URL+"/v3/organizations/org-test", "")
	p.httpClient.Timeout = 5 * time.Second
	p.pollInterval = 10 * time.Millisecond
	p.pollTimeout = 1 * time.Second

	resp, err := p.ChatWithTools(t.Context(), ChatWithToolsRequest{
		Messages: []ChatMessage{
			{Role: "system", Content: "You write grounded articles."},
			{Role: "user", Content: "Write the article."},
		},
		Model: "lite",
	})
	if err != nil {
		t.Fatalf("empty-tools request must degrade to plain completion, got: %v", err)
	}

	if resp.Content != "composed article text" {
		t.Fatalf("unexpected content: %q", resp.Content)
	}

	if resp.ProviderRef != "sid-cwt" {
		t.Fatalf("provider ref must carry the session id, got %q", resp.ProviderRef)
	}
}

func TestDevinProvider_ChatWithTools_NonEmptyToolsStillRejects(t *testing.T) {
	p := NewDevinProvider("devin-test", "cog_test", "http://unused/v3/organizations/org-test", "")

	_, err := p.ChatWithTools(t.Context(), ChatWithToolsRequest{
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
		Tools:    []LLMToolDefinition{{Name: "content.create"}},
	})
	if !errors.Is(err, ErrFunctionCallingUnsupported) {
		t.Fatalf("non-empty tools must keep the hard rejection, got: %v", err)
	}
}

func TestResolvePollTimeout_EnvOverride(t *testing.T) {
	t.Setenv("JC_DEVIN_POLL_TIMEOUT", "25m")

	if got := resolvePollTimeout(); got != 25*time.Minute {
		t.Fatalf("env override must win, got %s", got)
	}
}

func TestResolvePollTimeout_DefaultAndInvalid(t *testing.T) {
	t.Setenv("JC_DEVIN_POLL_TIMEOUT", "")

	if got := resolvePollTimeout(); got != DevinPollTimeout {
		t.Fatalf("empty env must fall back to default, got %s", got)
	}

	t.Setenv("JC_DEVIN_POLL_TIMEOUT", "not-a-duration")

	if got := resolvePollTimeout(); got != DevinPollTimeout {
		t.Fatalf("invalid env must fall back to default, got %s", got)
	}
}

func TestDevinProvider_SuspendedInactivityExtractsMessages(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"session_id":"sid-susp","status":"new","url":"https://app.devin.ai/sessions/sid-susp"}`))
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/messages"):
			_, _ = w.Write([]byte(`{"items":[{"event_id":"e1","source":"user","message":"write it"},{"event_id":"e2","source":"devin","message":"the finished article body"},{"event_id":"e3","source":"devin","message":""}],"has_next_page":false}`))
		default:
			_, _ = w.Write([]byte(`{"session_id":"sid-susp","status":"suspended","status_detail":"inactivity","url":"https://app.devin.ai/sessions/sid-susp"}`))
		}
	}))
	defer server.Close()

	p := NewDevinProvider("devin-test", "cog_test", server.URL+"/v3/organizations/org-test", "")
	p.httpClient.Timeout = 5 * time.Second
	p.pollInterval = 10 * time.Millisecond
	p.pollTimeout = 1 * time.Second

	resp, err := p.Send(t.Context(), Request{
		Category: assistCategory,
		Payload:  map[string]any{"prompt": "write it"},
	})
	if err != nil {
		t.Fatalf("inactivity suspension with substantive output must succeed, got: %v", err)
	}

	text, _ := resp.Raw["generated_text"].(string)
	if text != "the finished article body" {
		t.Fatalf("extraction must skip trailing empty messages, got %q", text)
	}
}

func TestDevinProvider_SuspendedWithoutOutputFails(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"session_id":"sid-empty","status":"new"}`))
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/messages"):
			_, _ = w.Write([]byte(`{"items":[{"event_id":"e1","source":"user","message":"write it"}],"has_next_page":false}`))
		default:
			_, _ = w.Write([]byte(`{"session_id":"sid-empty","status":"suspended","status_detail":"inactivity"}`))
		}
	}))
	defer server.Close()

	p := NewDevinProvider("devin-test", "cog_test", server.URL+"/v3/organizations/org-test", "")
	p.httpClient.Timeout = 5 * time.Second
	p.pollInterval = 10 * time.Millisecond
	p.pollTimeout = 1 * time.Second

	_, err := p.Send(t.Context(), Request{
		Category: assistCategory,
		Payload:  map[string]any{"prompt": "write it"},
	})
	if err == nil {
		t.Fatal("suspension without any output must fail honestly, not report pending with nil error")
	}

	if !strings.Contains(err.Error(), "suspended without producing output") {
		t.Fatalf("error must name the cause, got: %v", err)
	}
}

func TestDevinProvider_TerminatesAbandonedSession(t *testing.T) {
	t.Parallel()

	deleted := new(atomic.Bool)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v3/organizations/org-test/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "sid-orphan",
				"status":     "new",
				"url":        "https://app.devin.ai/sessions/sid-orphan",
			})
		case "/v3/organizations/org-test/sessions/sid-orphan":
			if r.Method == http.MethodDelete {
				deleted.Store(true)
				w.WriteHeader(http.StatusOK)

				return
			}

			// The session never terminates on its own — the poll must time out.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "sid-orphan",
				"status":     "running",
				"url":        "https://app.devin.ai/sessions/sid-orphan",
			})
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer server.Close()

	p := NewDevinProvider("devin-test", "cog_test", server.URL+"/v3/organizations/org-test", "")
	p.httpClient.Timeout = 5 * time.Second
	p.pollInterval = 10 * time.Millisecond
	p.pollTimeout = 50 * time.Millisecond

	_, err := p.Send(t.Context(), Request{
		Category: assistCategory,
		Payload:  map[string]any{"prompt": "write a blog post"},
	})
	if err == nil {
		t.Fatal("expected a poll-timeout error")
	}

	if !waitForCondition(deleted.Load, 2*time.Second) {
		t.Fatal("abandoned session was not terminated — the meter keeps running on output nobody will read")
	}
}

func TestDevinProvider_VoicePromptPrecedesContext(t *testing.T) {
	t.Parallel()

	var capturedPrompt string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v3/organizations/org-test/sessions":
			if r.Method == http.MethodPost {
				var body map[string]any

				_ = json.NewDecoder(r.Body).Decode(&body)
				capturedPrompt, _ = body["prompt"].(string)

				_ = json.NewEncoder(w).Encode(map[string]any{
					"session_id": "sid-voice",
					"status":     "exit",
					"url":        "https://app.devin.ai/sessions/sid-voice",
					"structured_output": map[string]any{
						"reply": "voice probe complete",
					},
				})

				return
			}

			w.WriteHeader(http.StatusOK)
		default:
			if r.Method == http.MethodDelete {
				w.WriteHeader(http.StatusOK)

				return
			}

			_ = json.NewEncoder(w).Encode(map[string]any{
				"session_id": "sid-voice",
				"status":     "exit",
				"url":        "https://app.devin.ai/sessions/sid-voice",
				"structured_output": map[string]any{
					"reply": "voice probe complete",
				},
			})
		}
	}))
	defer server.Close()

	p := NewDevinProvider("devin-test", "cog_test", server.URL+"/v3/organizations/org-test", "")
	p.httpClient.Timeout = 5 * time.Second
	p.pollInterval = 10 * time.Millisecond
	p.pollTimeout = 2 * time.Second

	_, err := p.Send(t.Context(), Request{
		Category: assistCategory,
		Payload: map[string]any{
			"prompt":          "write the comment — voice ordering probe",
			payloadKeyContext: "platform grounding",
			"voice_prompt":    "You are Adaeze, a warm but precise nurse who relocated to Winnipeg.",
		},
	})
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	voiceIdx := strings.Index(capturedPrompt, "You are Adaeze")
	ctxIdx := strings.Index(capturedPrompt, "platform grounding")
	promptIdx := strings.Index(capturedPrompt, "write the comment")

	if voiceIdx < 0 {
		t.Fatalf("voice prompt missing from session prompt: %q", capturedPrompt)
	}

	if ctxIdx < 0 || promptIdx < 0 {
		t.Fatalf("context or prompt missing: %q", capturedPrompt)
	}

	if voiceIdx >= ctxIdx || ctxIdx >= promptIdx {
		t.Errorf("expected voice before context before prompt, got ordering voice=%d ctx=%d prompt=%d", voiceIdx, ctxIdx, promptIdx)
	}
}
