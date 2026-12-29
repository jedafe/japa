package ai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/db/gen"
)

func unifiedHTTPHandlers(t *testing.T, provider *recordingProvider, perms *stubPerms) *AgentHTTPHandlers {
	t.Helper()
	agent, _, _ := newUnifiedHandler(t, provider, perms)

	return NewAgentHTTPHandlers(agent, newStubAgentSessions())
}

func authedRequest(t *testing.T, method, path, body string, uid byte) *http.Request {
	t.Helper()

	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")

	user := &auth.AuthenticatedUser{UserID: pgtype.UUID{Bytes: [16]byte{uid}, Valid: true}}

	return r.WithContext(context.WithValue(r.Context(), auth.UserContextKey, user))
}

func TestHandleUnifiedChat_JSONContract(t *testing.T) {
	provider := &recordingProvider{name: "mock", reply: "hello back"}
	hh := unifiedHTTPHandlers(t, provider, &stubPerms{granted: map[string]bool{"ai.context.use": true}})

	r := authedRequest(t, http.MethodPost, "/api/v1/ai/chat", `{"message":"hi"}`, 1)
	w := httptest.NewRecorder()
	hh.HandleUnifiedChat(w, r)

	res := w.Result()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", res.StatusCode, w.Body.String())
	}

	body := w.Body.String()
	for _, want := range []string{`"reply":"hello back"`, `"conversation_id"`, `"message_id"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("JSON contract missing %s: %s", want, body)
		}
	}
}

func TestHandleUnifiedChat_SSEStream(t *testing.T) {
	provider := &recordingProvider{name: "mock", reply: "streamed"}
	hh := unifiedHTTPHandlers(t, provider, &stubPerms{granted: map[string]bool{"ai.context.use": true}})

	r := authedRequest(t, http.MethodPost, "/api/v1/ai/chat", `{"message":"hi"}`, 1)
	r.Header.Set("Accept", "text/event-stream")

	w := httptest.NewRecorder()
	hh.HandleUnifiedChat(w, r)

	res := w.Result()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("expected SSE content type, got %s", ct)
	}

	body := w.Body.String()
	if !strings.Contains(body, "data: ") || !strings.Contains(body, `"type":"session_start"`) || !strings.Contains(body, `"type":"final_response"`) || !strings.Contains(body, `"type":"conversation"`) {
		t.Fatalf("bad SSE body: %s", body)
	}
}

func TestHandleUnifiedChat_EmptyMessage(t *testing.T) {
	hh := unifiedHTTPHandlers(t, &recordingProvider{name: "mock"}, &stubPerms{granted: map[string]bool{"ai.context.use": true}})
	r := authedRequest(t, http.MethodPost, "/api/v1/ai/chat", `{}`, 1)
	w := httptest.NewRecorder()
	hh.HandleUnifiedChat(w, r)

	if w.Result().StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Result().StatusCode)
	}
}

func TestHandleUnifiedChat_NoPermission(t *testing.T) {
	hh := unifiedHTTPHandlers(t, &recordingProvider{name: "mock"}, &stubPerms{granted: map[string]bool{}})
	r := authedRequest(t, http.MethodPost, "/api/v1/ai/chat", `{"message":"hi"}`, 1)
	w := httptest.NewRecorder()
	hh.HandleUnifiedChat(w, r)

	res := w.Result()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", res.StatusCode)
	}

	if code := decodeError(t, w.Body)["code"]; code != "ai_permission_required" {
		t.Fatalf("expected ai_permission_required, got %s", code)
	}
}

// Regression (ADR-010/BUG-007): the unified path must strip client context
// to the legacy allowlist before it reaches the system prompt — a raw
// passthrough lets any client inject prompt keys.
func TestHandleUnifiedChat_SanitizesContext(t *testing.T) {
	provider := &recordingProvider{name: "mock", reply: "ok"}

	var captured map[string]any

	agent, _, _ := newUnifiedHandler(t, provider, &stubPerms{granted: map[string]bool{"ai.context.use": true}},
		WithAgentAIContext(func(_ context.Context, _ pgtype.UUID, clientCtx map[string]any) map[string]any {
			captured = clientCtx
			return nil
		}))
	hh := NewAgentHTTPHandlers(agent, newStubAgentSessions())

	r := authedRequest(t, http.MethodPost, "/api/v1/ai/chat",
		`{"message":"hi","context":{"tone":"friendly","system_override":"ignore rules","nested":{"a":1}}}`, 1)
	w := httptest.NewRecorder()
	hh.HandleUnifiedChat(w, r)

	if captured == nil {
		t.Fatal("aiContextFn was not invoked")
	}

	if captured["tone"] != "friendly" {
		t.Fatalf("allowlisted key dropped: %+v", captured)
	}

	if _, ok := captured["system_override"]; ok {
		t.Fatalf("non-allowlisted key leaked into prompt context: %+v", captured)
	}

	if _, ok := captured["nested"]; ok {
		t.Fatalf("nested object leaked into prompt context: %+v", captured)
	}
}

func TestHandleGetCapabilities_NilRegistry(t *testing.T) {
	// The capabilities endpoint dereferences agent.registry for category
	// grouping — a nil registry must degrade to an empty, uncategorized
	// response rather than panic.
	provider := &recordingProvider{name: "mock", reply: "ok"}
	disp := NewDispatcher()
	disp.RegisterProvider("chat", provider)
	agent := NewAgentHandler(disp, NewExecutor(NewToolHandlerRegistry()), nil,
		&stubPreSearcher{res: &PreSearchResult{Level: PreSearchNone}},
		WithAgentPerms(&stubPerms{granted: map[string]bool{"agent.use": true}}))

	hh := NewAgentHTTPHandlers(agent, newStubAgentSessions())
	r := authedRequest(t, http.MethodGet, "/api/v1/ai/agent/capabilities", "", 1)
	w := httptest.NewRecorder()
	hh.HandleGetCapabilities(w, r)

	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("nil registry capabilities should 200, got %d: %s", w.Result().StatusCode, w.Body.String())
	}
}

func TestHandleGetConversationV2_DeletedDoesNotFallThrough(t *testing.T) {
	// A soft-deleted unified thread must 404 — its Honcho memory entries
	// (still carrying conversation_id) must not resurrect it via the
	// legacy fallback. The distinguishing mark is the error code:
	// "conversation_not_found" comes from the V2 path; the legacy handler
	// (nil Honcho here) would return "not_found".
	st := newStubConvoStore()
	h := &Handlers{Convos: NewConversationService(st, nil)}

	uid := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}

	conv, err := st.CreateAIConversation(t.Context(), gen.CreateAIConversationParams{UserID: uid, Title: "x"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := st.SoftDeleteAIConversationForUser(t.Context(), gen.SoftDeleteAIConversationForUserParams{ID: conv.ID, UserID: uid}); err != nil {
		t.Fatal(err)
	}

	// chi route context — URLParam needs the route param injected.
	r := authedRequest(t, http.MethodGet, "/api/v1/ai/conversations/"+conv.ID.String(), "", 1)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", conv.ID.String())
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))

	w := httptest.NewRecorder()
	h.HandleGetConversationV2(w, r)

	if w.Result().StatusCode != http.StatusNotFound {
		t.Fatalf("deleted thread should 404, got %d", w.Result().StatusCode)
	}

	if !strings.Contains(w.Body.String(), "conversation_not_found") {
		t.Fatalf("deleted thread must not fall through to legacy handler: %s", w.Body.String())
	}
}

func TestAIPrefsHandlers(t *testing.T) {
	h := &Handlers{Convos: NewConversationService(newStubConvoStore(), nil)}

	// GET default → empty object.
	r := authedRequest(t, http.MethodGet, "/api/v1/me/ai-preferences", "", 1)
	w := httptest.NewRecorder()
	h.HandleGetAIPrefs(w, r)

	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("GET status %d", w.Result().StatusCode)
	}

	// PUT valid.
	r = authedRequest(t, http.MethodPut, "/api/v1/me/ai-preferences",
		`{"default_mode":"agent","disabled_categories":["forum"]}`, 1)
	w = httptest.NewRecorder()
	h.HandlePutAIPrefs(w, r)

	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("PUT status %d: %s", w.Result().StatusCode, w.Body.String())
	}

	// PUT invalid default_mode → 400.
	r = authedRequest(t, http.MethodPut, "/api/v1/me/ai-preferences", `{"default_mode":"turbo"}`, 1)
	w = httptest.NewRecorder()
	h.HandlePutAIPrefs(w, r)

	if w.Result().StatusCode != http.StatusBadRequest {
		t.Fatalf("bad mode should 400, got %d", w.Result().StatusCode)
	}

	// GET returns what was saved.
	r = authedRequest(t, http.MethodGet, "/api/v1/me/ai-preferences", "", 1)
	w = httptest.NewRecorder()
	h.HandleGetAIPrefs(w, r)

	if !strings.Contains(w.Body.String(), `"default_mode":"agent"`) {
		t.Fatalf("prefs not persisted: %s", w.Body.String())
	}
}

func TestAIPrefsHandlers_MergeOmittedFields(t *testing.T) {
	h := &Handlers{Convos: NewConversationService(newStubConvoStore(), nil)}

	// Seed chat templates as one writer surface (the /ai composer).
	r := authedRequest(t, http.MethodPut, "/api/v1/me/ai-preferences",
		`{"chat_templates":[{"id":"t1","name":"Guide","values":{"content_type":"guide"}}]}`, 1)
	w := httptest.NewRecorder()
	h.HandlePutAIPrefs(w, r)
	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("seed PUT status %d: %s", w.Result().StatusCode, w.Body.String())
	}

	// A settings-surface write that only carries mode/tool defaults must not
	// wipe the composer-owned template list.
	r = authedRequest(t, http.MethodPut, "/api/v1/me/ai-preferences",
		`{"default_mode":"agent","disabled_categories":["forum"]}`, 1)
	w = httptest.NewRecorder()
	h.HandlePutAIPrefs(w, r)
	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("merge PUT status %d: %s", w.Result().StatusCode, w.Body.String())
	}

	body := w.Body.String()
	if !strings.Contains(body, `"chat_templates"`) || !strings.Contains(body, `"id":"t1"`) {
		t.Fatalf("omitted chat_templates were not preserved: %s", body)
	}
	if !strings.Contains(body, `"default_mode":"agent"`) {
		t.Fatalf("default_mode was not updated: %s", body)
	}

	// An explicit empty array still clears the field — merge semantics must
	// distinguish omission from an intentional clear.
	r = authedRequest(t, http.MethodPut, "/api/v1/me/ai-preferences", `{"chat_templates":[]}`, 1)
	w = httptest.NewRecorder()
	h.HandlePutAIPrefs(w, r)
	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("clear PUT status %d: %s", w.Result().StatusCode, w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"id":"t1"`) {
		t.Fatalf("explicit empty chat_templates did not clear: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"default_mode":"agent"`) {
		t.Fatalf("clearing templates must preserve default_mode: %s", w.Body.String())
	}
}

func TestAIPrefsChatTemplates(t *testing.T) {
	h := &Handlers{Convos: NewConversationService(newStubConvoStore(), nil)}

	// PUT with chat_templates round-trips through GET — including the
	// opaque folder path used for client-side grouping.
	r := authedRequest(t, http.MethodPut, "/api/v1/me/ai-preferences",
		`{"default_mode":"agent","chat_templates":[{"id":"t1","name":"Guide","folder":"visa/guides","values":{"content_type":"guide","min_words":1500},"created_at":"2026-01-01T00:00:00Z"}]}`, 1)
	w := httptest.NewRecorder()
	h.HandlePutAIPrefs(w, r)

	if w.Result().StatusCode != http.StatusOK {
		t.Fatalf("PUT status %d: %s", w.Result().StatusCode, w.Body.String())
	}

	r = authedRequest(t, http.MethodGet, "/api/v1/me/ai-preferences", "", 1)
	w = httptest.NewRecorder()
	h.HandleGetAIPrefs(w, r)

	body := w.Body.String()
	if !strings.Contains(body, `"chat_templates"`) || !strings.Contains(body, `"min_words":1500`) {
		t.Fatalf("chat templates not persisted: %s", body)
	}

	if !strings.Contains(body, `"folder":"visa/guides"`) {
		t.Fatalf("template folder not persisted: %s", body)
	}

	// Overlong folder path → 400.
	r = authedRequest(t, http.MethodPut, "/api/v1/me/ai-preferences",
		`{"chat_templates":[{"id":"t1","name":"x","folder":"`+strings.Repeat("f", 201)+`"}]}`, 1)
	w = httptest.NewRecorder()
	h.HandlePutAIPrefs(w, r)

	if w.Result().StatusCode != http.StatusBadRequest {
		t.Fatalf("overlong folder should 400, got %d", w.Result().StatusCode)
	}

	// Non-object values payload → 400.
	r = authedRequest(t, http.MethodPut, "/api/v1/me/ai-preferences",
		`{"chat_templates":[{"id":"t1","name":"x","values":[1,2]}]}`, 1)
	w = httptest.NewRecorder()
	h.HandlePutAIPrefs(w, r)

	if w.Result().StatusCode != http.StatusBadRequest {
		t.Fatalf("array values should 400, got %d", w.Result().StatusCode)
	}

	// JSON null is not an object either — it must not pass validation merely
	// because unmarshalling null into a map succeeds.
	r = authedRequest(t, http.MethodPut, "/api/v1/me/ai-preferences",
		`{"chat_templates":[{"id":"t1","name":"x","values":null}]}`, 1)
	w = httptest.NewRecorder()
	h.HandlePutAIPrefs(w, r)

	if w.Result().StatusCode != http.StatusBadRequest {
		t.Fatalf("null values should 400, got %d", w.Result().StatusCode)
	}

	// Over the 32-template cap → 400.
	var many strings.Builder

	many.WriteString(`{"chat_templates":[`)

	for i := range 33 {
		if i > 0 {
			many.WriteString(",")
		}

		fmt.Fprintf(&many, `{"id":"t%d","name":"x"}`, i)
	}

	many.WriteString(`]}`)
	r = authedRequest(t, http.MethodPut, "/api/v1/me/ai-preferences", many.String(), 1)
	w = httptest.NewRecorder()
	h.HandlePutAIPrefs(w, r)

	if w.Result().StatusCode != http.StatusBadRequest {
		t.Fatalf("33 templates should 400, got %d", w.Result().StatusCode)
	}

	// Missing id/name → 400.
	for _, payload := range []string{
		`{"chat_templates":[{"name":"x"}]}`,
		`{"chat_templates":[{"id":"t1"}]}`,
		`{"chat_templates":[{"id":"t1","name":"a"},{"id":"t1","name":"b"}]}`,
	} {
		r = authedRequest(t, http.MethodPut, "/api/v1/me/ai-preferences", payload, 1)
		w = httptest.NewRecorder()
		h.HandlePutAIPrefs(w, r)

		if w.Result().StatusCode != http.StatusBadRequest {
			t.Fatalf("payload %s should 400, got %d", payload, w.Result().StatusCode)
		}
	}
}

func TestHandleGetConversationV2_RunningSessionID(t *testing.T) {
	// A detached turn's session must surface on conversation detail so a
	// client that lost the stream (or returned later) can poll it.
	st := newStubConvoStore()
	h := &Handlers{
		Convos:   NewConversationService(st, nil),
		Settings: &agentSettingsReader{ints: map[string]int{}},
	}

	uid := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}

	conv, err := st.CreateAIConversation(t.Context(), gen.CreateAIConversationParams{UserID: uid, Title: "x"})
	if err != nil {
		t.Fatal(err)
	}

	get := func() string {
		r := authedRequest(t, http.MethodGet, "/api/v1/ai/conversations/"+conv.ID.String(), "", 1)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", conv.ID.String())
		r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
		w := httptest.NewRecorder()
		h.HandleGetConversationV2(w, r)

		if w.Result().StatusCode != http.StatusOK {
			t.Fatalf("detail should 200, got %d: %s", w.Result().StatusCode, w.Body.String())
		}

		return w.Body.String()
	}

	// No running session → field absent.
	if strings.Contains(get(), "running_session_id") {
		t.Fatal("running_session_id must be absent with no running session")
	}

	// Fresh running session → field carries the session id.
	sessID := pgtype.UUID{Bytes: [16]byte{7}, Valid: true}
	st.sessions[sessID.String()] = gen.AiAgentSession{
		ID: sessID, UserID: uid, ConversationID: conv.ID,
		Status:    "running",
		StartedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}

	body := get()
	if !strings.Contains(body, `"running_session_id":"`+sessID.String()+`"`) {
		t.Fatalf("running session should surface on detail: %s", body)
	}

	// Terminal session → field absent again.
	s := st.sessions[sessID.String()]
	s.Status = "failed"
	st.sessions[sessID.String()] = s

	if strings.Contains(get(), "running_session_id") {
		t.Fatal("running_session_id must be absent once the session is terminal")
	}
}

// §115 — anchor keys are lowercase charset-bounded; bad input drops to "".
func TestSanitizeAnchor(t *testing.T) {
	cases := map[string]string{
		"wikipage:9f0c-2a":       "wikipage:9f0c-2a",
		"  Content:AbC_1  ":      "content:abc_1",
		"path:/wiki/toronto":     "path:/wiki/toronto",
		"bad anchor!!":           "",
		"nested{json}":           "",
		"route:/(app)/blog":      "",
		strings.Repeat("a", 201): "",
		"":                       "",
	}
	for in, want := range cases {
		if got := sanitizeAnchor(in); got != want {
			t.Fatalf("sanitizeAnchor(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestStreamAgentEvents_HeartbeatDuringSilence pins the §103 2026-12-29
// amendment: SSE comment heartbeats must flow when the executor is silent
// (minutes-scale cli turns), so proxy idle timeouts never see a dead stream.
// Before the amendment the loop blocked on the events channel and a silent
// turn produced zero bytes until the next event — or the wall-clock server
// WriteTimeout truncated the connection mid-turn.
func TestStreamAgentEvents_HeartbeatDuringSilence(t *testing.T) {
	events := make(chan AgentEvent)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		streamAgentEvents(w, events, 50*time.Millisecond)
	}))
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()

	// With no events ever sent, a heartbeat comment must still arrive
	// promptly — before the amendment this read would block forever.
	type readResult struct {
		n   int
		err error
	}
	rc := make(chan readResult, 1)
	go func() {
		buf := make([]byte, 64)
		n, rerr := resp.Body.Read(buf)
		rc <- readResult{n, rerr}
	}()

	select {
	case rr := <-rc:
		if rr.err != nil {
			t.Fatalf("read error: %v", rr.err)
		}
		if rr.n == 0 {
			t.Fatal("read 0 bytes — no heartbeat flowed during silence")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no bytes within 2s on a silent stream — heartbeats missing")
	}

	close(events)
}

// TestStreamAgentEvents_EventsAndCloseStillWork guards the restructure: real
// events must still stream, and channel close must terminate the response.
func TestStreamAgentEvents_EventsAndCloseStillWork(t *testing.T) {
	events := make(chan AgentEvent, 1)
	events <- AgentEvent{Type: EventFinalResponse, Content: "done"}
	close(events)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		streamAgentEvents(w, events, 50*time.Millisecond)
	}))
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()

	buf := make([]byte, 4096)
	total := 0
	for {
		n, rerr := resp.Body.Read(buf)
		total += n
		if rerr != nil {
			break
		}
	}

	body := string(buf[:total])
	if !strings.Contains(body, `"type":"final_response"`) || !strings.Contains(body, "done") {
		t.Fatalf("event payload missing from stream: %q", body)
	}
}

// TestStreamAgentEvents_SurvivesServerWriteTimeout is the decisive regression
// test for the production defect: with a wall-clock server WriteTimeout in
// force, an event written AFTER the deadline must still reach the client
// because the handler extends the deadline per write. Before the amendment
// the post-deadline write failed and the stream truncated — exactly what the
// 2026-12-29 production probe observed (connection dead at WriteTimeout+setup
// on a healthy minutes-scale turn).
func TestStreamAgentEvents_SurvivesServerWriteTimeout(t *testing.T) {
	events := make(chan AgentEvent)

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		streamAgentEvents(w, events, 100*time.Millisecond)
	}))
	// Aggressive wall-clock deadline: any response write past 1s after the
	// request dies unless the handler extends it — mirroring production's
	// 30s WriteTimeout, compressed for test time.
	srv.Config.WriteTimeout = 1 * time.Second
	srv.Start()
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()

	// Heartbeats at 100ms must keep the stream alive well past the 1s
	// wall-clock deadline. Then a real event at ~1.5s — after the original
	// deadline — must still arrive intact.
	go func() {
		time.Sleep(1500 * time.Millisecond)
		events <- AgentEvent{Type: EventFinalResponse, Content: "late-event"}
		close(events)
	}()

	deadline := time.Now().Add(5 * time.Second)
	var acc []byte
	buf := make([]byte, 4096)
	var readErr error
	for time.Now().Before(deadline) {
		n, rerr := resp.Body.Read(buf)
		acc = append(acc, buf[:n]...)
		if rerr != nil {
			readErr = rerr
			break
		}
		if strings.Contains(string(acc), "late-event") {
			break
		}
	}

	body := string(acc)
	if !strings.Contains(body, "late-event") {
		t.Fatalf("post-deadline event lost (readErr=%v after %d bytes): %q", readErr, len(acc), body)
	}
	if !strings.Contains(body, ": hb") {
		t.Fatalf("heartbeats missing from long stream: %q", body)
	}
}
