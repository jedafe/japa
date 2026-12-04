// Package ai — agent_handlers_test.go covers the Phase 6 HTTP handlers
// (Section 103, ADR-111).
//
// Tests verify:
//   - SSE streaming: headers, event format, channel drain.
//   - Capabilities: RBAC-filtered catalog + geo context.
//   - Session history: pagination, platform/user scoping.
//   - Session detail: ownership enforcement, tool call inclusion.
//   - Session cancellation: ownership, already-completed conflict, Valkey flag.
//   - Authorship reassignment: provenance merge, ownership, UUID validation.
//   - AI privacy GET/PUT: entity types, ownership enforcement.
//   - Admin routes: session list/detail, tool stats, cost report.
//   - Error format: {error:{code,message}} per Rule 5.
//
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (API Routes)
// Ref: japaconnect-engineering/roadmaps/ROADMAP-AI-AGENT.md (Phase 6, tasks 6.01-6.10)
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/db/gen"
)

// ---------------------------------------------------------------------------
// Test stubs — AgentSessionQueries + ContentAuthorQueries implementations
// ---------------------------------------------------------------------------

// stubAgentSessions implements AgentSessionQueries for handler tests.
type stubAgentSessions struct {
	// Session storage keyed by ID.
	sessions  map[string]gen.AiAgentSession
	toolCalls map[string][]gen.AiAgentToolCall
	// Privacy flags.
	userExempt    bool
	contentExempt bool
	cfvExempt     bool
	// CFV entity ownership lookup (keyed by CFV ID).
	cfvEntities map[string]gen.GetCustomFieldValueEntityRow
	// Privacy inventory rows returned by the ownership-scoped queries.
	privacyContent []gen.ListAIPrivacyContentForUserRow
	privacyCFVs    []gen.ListAIPrivacyCustomFieldValuesForUserRow
	// Admin aggregates.
	toolStats  []gen.GetAgentToolStatsRow
	costReport []gen.GetAgentCostReportRow
	// Tracking.
	cancelledID *pgtype.UUID
	cancelRace  bool // if true, CancelAgentSession returns ErrNoRows even for running sessions
	// Last inventory params let tests verify pagination/can_view propagation.
	lastContentListParams gen.ListAIPrivacyContentForUserParams
	lastCFVListParams     gen.ListAIPrivacyCustomFieldValuesForUserParams
	userExemptReads       int
	contentListCalls      int
	cfvListCalls          int
}

func newStubAgentSessions() *stubAgentSessions {
	return &stubAgentSessions{
		sessions:    make(map[string]gen.AiAgentSession),
		toolCalls:   make(map[string][]gen.AiAgentToolCall),
		cfvEntities: make(map[string]gen.GetCustomFieldValueEntityRow),
	}
}

func (s *stubAgentSessions) GetAgentSessionForUser(_ context.Context, arg gen.GetAgentSessionForUserParams) (gen.AiAgentSession, error) {
	sess, ok := s.sessions[arg.ID.String()]
	if !ok || sess.UserID != arg.UserID {
		return gen.AiAgentSession{}, pgx.ErrNoRows
	}

	return sess, nil
}

func (s *stubAgentSessions) ListAgentSessionsByUser(_ context.Context, arg gen.ListAgentSessionsByUserParams) ([]gen.AiAgentSession, error) {
	var out []gen.AiAgentSession

	for _, sess := range s.sessions {
		if sess.UserID == arg.UserID {
			out = append(out, sess)
		}
	}

	return out, nil
}

func (s *stubAgentSessions) CountAgentSessionsByUser(_ context.Context, userID pgtype.UUID) (int64, error) {
	rows, _ := s.ListAgentSessionsByUser(context.Background(), gen.ListAgentSessionsByUserParams{
		UserID: userID,
	})

	return int64(len(rows)), nil
}

func (s *stubAgentSessions) ListAgentToolCallsBySession(_ context.Context, sessionID pgtype.UUID) ([]gen.AiAgentToolCall, error) {
	return s.toolCalls[sessionID.String()], nil
}

func (s *stubAgentSessions) CancelAgentSession(_ context.Context, id pgtype.UUID) (gen.AiAgentSession, error) {
	sess, ok := s.sessions[id.String()]
	if !ok {
		return gen.AiAgentSession{}, pgx.ErrNoRows
	}

	if s.cancelRace {
		return gen.AiAgentSession{}, pgx.ErrNoRows
	}

	if sess.Status != "running" {
		return gen.AiAgentSession{}, pgx.ErrNoRows
	}

	sess.Status = "cancelled"
	s.sessions[id.String()] = sess
	s.cancelledID = &id

	return sess, nil
}

func (s *stubAgentSessions) GetAgentSession(_ context.Context, id pgtype.UUID) (gen.AiAgentSession, error) {
	sess, ok := s.sessions[id.String()]
	if !ok {
		return gen.AiAgentSession{}, pgx.ErrNoRows
	}

	return sess, nil
}

func (s *stubAgentSessions) ListAgentSessionsForAdmin(_ context.Context, arg gen.ListAgentSessionsForAdminParams) ([]gen.AiAgentSession, error) {
	var out []gen.AiAgentSession

	for _, sess := range s.sessions {
		if arg.StatusFilter != "" && sess.Status != arg.StatusFilter {
			continue
		}

		out = append(out, sess)
	}

	return out, nil
}

func (s *stubAgentSessions) CountAgentSessionsForAdmin(_ context.Context, statusFilter string) (int64, error) {
	rows, _ := s.ListAgentSessionsForAdmin(context.Background(), gen.ListAgentSessionsForAdminParams{
		StatusFilter: statusFilter,
	})

	return int64(len(rows)), nil
}

func (s *stubAgentSessions) GetAgentToolStats(_ context.Context, _ gen.GetAgentToolStatsParams) ([]gen.GetAgentToolStatsRow, error) {
	return s.toolStats, nil
}

func (s *stubAgentSessions) GetAgentCostReport(_ context.Context, _ gen.GetAgentCostReportParams) ([]gen.GetAgentCostReportRow, error) {
	return s.costReport, nil
}

func (s *stubAgentSessions) GetContentAIExempt(_ context.Context, id pgtype.UUID) (bool, error) {
	_ = id
	return s.contentExempt, nil
}

func (s *stubAgentSessions) GetCustomFieldValueAIExempt(_ context.Context, id pgtype.UUID) (bool, error) {
	_ = id
	return s.cfvExempt, nil
}

func (s *stubAgentSessions) GetCustomFieldValueEntity(_ context.Context, id pgtype.UUID) (gen.GetCustomFieldValueEntityRow, error) {
	if row, ok := s.cfvEntities[id.String()]; ok {
		return row, nil
	}

	return gen.GetCustomFieldValueEntityRow{}, pgx.ErrNoRows
}

func (s *stubAgentSessions) GetUserAIExempt(_ context.Context, id pgtype.UUID) (bool, error) {
	_ = id
	s.userExemptReads++
	return s.userExempt, nil
}

func privacyFilterMatches(exemptFilter *bool, exempt bool, q *string, haystacks ...string) bool {
	if exemptFilter != nil && exempt != *exemptFilter {
		return false
	}
	if q != nil {
		needle := strings.ToLower(*q)
		matched := false
		for _, value := range haystacks {
			if strings.Contains(strings.ToLower(value), needle) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func (s *stubAgentSessions) filteredPrivacyContent(arg gen.ListAIPrivacyContentForUserParams) []gen.ListAIPrivacyContentForUserRow {
	out := make([]gen.ListAIPrivacyContentForUserRow, 0, len(s.privacyContent))
	for _, row := range s.privacyContent {
		if privacyFilterMatches(arg.Exempt, row.AiExempt, arg.Q, row.Title, row.ContentType) {
			out = append(out, row)
		}
	}
	return out
}

func testPageSlice[T any](rows []T, offset, limit int32) []T {
	if offset >= int32(len(rows)) {
		return []T{}
	}
	end := int(offset) + int(limit)
	if end > len(rows) {
		end = len(rows)
	}
	return rows[int(offset):end]
}

func (s *stubAgentSessions) ListAIPrivacyContentForUser(_ context.Context, arg gen.ListAIPrivacyContentForUserParams) ([]gen.ListAIPrivacyContentForUserRow, error) {
	s.lastContentListParams = arg
	s.contentListCalls++
	return testPageSlice(s.filteredPrivacyContent(arg), arg.PageOffset, arg.PageLimit), nil
}

func (s *stubAgentSessions) CountAIPrivacyContentForUser(_ context.Context, arg gen.CountAIPrivacyContentForUserParams) (int64, error) {
	rows := s.filteredPrivacyContent(gen.ListAIPrivacyContentForUserParams{Exempt: arg.Exempt, Q: arg.Q})
	return int64(len(rows)), nil
}

func (s *stubAgentSessions) filteredPrivacyCFVs(arg gen.ListAIPrivacyCustomFieldValuesForUserParams) []gen.ListAIPrivacyCustomFieldValuesForUserRow {
	out := make([]gen.ListAIPrivacyCustomFieldValuesForUserRow, 0, len(s.privacyCFVs))
	for _, row := range s.privacyCFVs {
		if privacyFilterMatches(arg.Exempt, row.AiExempt, arg.Q, row.FieldLabel, row.FieldKey, row.ParentTitle) {
			out = append(out, row)
		}
	}
	return out
}

func (s *stubAgentSessions) ListAIPrivacyCustomFieldValuesForUser(_ context.Context, arg gen.ListAIPrivacyCustomFieldValuesForUserParams) ([]gen.ListAIPrivacyCustomFieldValuesForUserRow, error) {
	s.lastCFVListParams = arg
	s.cfvListCalls++
	return testPageSlice(s.filteredPrivacyCFVs(arg), arg.PageOffset, arg.PageLimit), nil
}

func (s *stubAgentSessions) CountAIPrivacyCustomFieldValuesForUser(_ context.Context, arg gen.CountAIPrivacyCustomFieldValuesForUserParams) (int64, error) {
	rows := s.filteredPrivacyCFVs(gen.ListAIPrivacyCustomFieldValuesForUserParams{Exempt: arg.Exempt, Q: arg.Q})
	return int64(len(rows)), nil
}

// Admin privacy inventory stubs — platform-wide rows reuse the same in-memory
// fixtures; admin filtering is handler-agnostic so no extra logic is needed.
func (s *stubAgentSessions) AdminListAIPrivacyContent(_ context.Context, arg gen.AdminListAIPrivacyContentParams) ([]gen.AdminListAIPrivacyContentRow, error) {
	out := make([]gen.AdminListAIPrivacyContentRow, 0, len(s.privacyContent))
	for _, row := range s.filteredPrivacyContent(gen.ListAIPrivacyContentForUserParams{Exempt: arg.Exempt, Q: arg.Q}) {
		out = append(out, gen.AdminListAIPrivacyContentRow{
			ID: row.ID, Title: row.Title, ContentType: row.ContentType, Status: row.Status,
			AiExempt: row.AiExempt, UpdatedAt: row.UpdatedAt, CreatedAt: row.CreatedAt,
			OwnerUsername: "owner",
		})
	}
	return testPageSlice(out, arg.PageOffset, arg.PageLimit), nil
}

func (s *stubAgentSessions) AdminCountAIPrivacyContent(_ context.Context, arg gen.AdminCountAIPrivacyContentParams) (int64, error) {
	rows := s.filteredPrivacyContent(gen.ListAIPrivacyContentForUserParams{Exempt: arg.Exempt, Q: arg.Q})
	return int64(len(rows)), nil
}

func (s *stubAgentSessions) AdminListAIPrivacyCustomFieldValues(_ context.Context, arg gen.AdminListAIPrivacyCustomFieldValuesParams) ([]gen.AdminListAIPrivacyCustomFieldValuesRow, error) {
	out := make([]gen.AdminListAIPrivacyCustomFieldValuesRow, 0, len(s.privacyCFVs))
	for _, row := range s.filteredPrivacyCFVs(gen.ListAIPrivacyCustomFieldValuesForUserParams{Exempt: arg.Exempt, Q: arg.Q}) {
		out = append(out, gen.AdminListAIPrivacyCustomFieldValuesRow{
			ID: row.ID, ParentEntityType: row.ParentEntityType, ParentEntityID: row.ParentEntityID,
			FieldLabel: row.FieldLabel, FieldKey: row.FieldKey, ParentTitle: row.ParentTitle,
			ValuePreview: row.ValuePreview, AiExempt: row.AiExempt, UpdatedAt: row.UpdatedAt,
			CreatedAt: row.CreatedAt, OwnerUsername: "owner",
		})
	}
	return testPageSlice(out, arg.PageOffset, arg.PageLimit), nil
}

func (s *stubAgentSessions) AdminCountAIPrivacyCustomFieldValues(_ context.Context, arg gen.AdminCountAIPrivacyCustomFieldValuesParams) (int64, error) {
	rows := s.filteredPrivacyCFVs(gen.ListAIPrivacyCustomFieldValuesForUserParams{Exempt: arg.Exempt, Q: arg.Q})
	return int64(len(rows)), nil
}

func (s *stubAgentSessions) AdminListAIPrivacyUsers(_ context.Context, arg gen.AdminListAIPrivacyUsersParams) ([]gen.AdminListAIPrivacyUsersRow, error) {
	return []gen.AdminListAIPrivacyUsersRow{}, nil
}

func (s *stubAgentSessions) AdminCountAIPrivacyUsers(_ context.Context, arg gen.AdminCountAIPrivacyUsersParams) (int64, error) {
	return 0, nil
}

func (s *stubAgentSessions) SetContentAIExempt(_ context.Context, arg gen.SetContentAIExemptParams) (gen.SetContentAIExemptRow, error) {
	return gen.SetContentAIExemptRow{ID: arg.ID, AiExempt: arg.AiExempt}, nil
}

func (s *stubAgentSessions) SetCustomFieldValueAIExempt(_ context.Context, arg gen.SetCustomFieldValueAIExemptParams) (gen.SetCustomFieldValueAIExemptRow, error) {
	return gen.SetCustomFieldValueAIExemptRow{ID: arg.ID, FieldID: pgtype.UUID{}, AiExempt: arg.AiExempt}, nil
}

func (s *stubAgentSessions) SetUserAIExempt(_ context.Context, arg gen.SetUserAIExemptParams) (gen.SetUserAIExemptRow, error) {
	return gen.SetUserAIExemptRow{ID: arg.ID, AiExempt: arg.AiExempt}, nil
}

// trackingPrivacyWrites records which privacy-write surface the handler used.
// It guards the split-pool wiring regression where mutations were sent to the
// reader pool (read-only replicas reject UPDATE).
type trackingPrivacyWrites struct {
	userCalls    int
	contentCalls int
	cfvCalls     int
}

func (s *trackingPrivacyWrites) SetContentAIExempt(_ context.Context, arg gen.SetContentAIExemptParams) (gen.SetContentAIExemptRow, error) {
	s.contentCalls++
	return gen.SetContentAIExemptRow{ID: arg.ID, AiExempt: arg.AiExempt}, nil
}

func (s *trackingPrivacyWrites) SetCustomFieldValueAIExempt(_ context.Context, arg gen.SetCustomFieldValueAIExemptParams) (gen.SetCustomFieldValueAIExemptRow, error) {
	s.cfvCalls++
	return gen.SetCustomFieldValueAIExemptRow{ID: arg.ID, AiExempt: arg.AiExempt}, nil
}

func (s *trackingPrivacyWrites) SetUserAIExempt(_ context.Context, arg gen.SetUserAIExemptParams) (gen.SetUserAIExemptRow, error) {
	s.userCalls++
	return gen.SetUserAIExemptRow{ID: arg.ID, AiExempt: arg.AiExempt}, nil
}

// stubContentStore implements ContentAuthorQueries for handler tests.
type stubContentStore struct {
	contents map[string]gen.GetContentByIDRow
	users    map[string]gen.GetUserByIDRow // keyed by user ID string
}

func newStubContentStore() *stubContentStore {
	return &stubContentStore{
		contents: make(map[string]gen.GetContentByIDRow),
		users:    make(map[string]gen.GetUserByIDRow),
	}
}

func (s *stubContentStore) GetContentByID(_ context.Context, id pgtype.UUID) (gen.GetContentByIDRow, error) {
	row, ok := s.contents[id.String()]
	if !ok {
		return gen.GetContentByIDRow{}, pgx.ErrNoRows
	}

	return row, nil
}

func (s *stubContentStore) GetUserByID(_ context.Context, userID pgtype.UUID) (gen.GetUserByIDRow, error) {
	row, ok := s.users[userID.String()]
	if !ok {
		return gen.GetUserByIDRow{}, pgx.ErrNoRows
	}

	return row, nil
}

func (s *stubContentStore) ReassignSingleContentAuthor(_ context.Context, arg gen.ReassignSingleContentAuthorParams) (gen.ReassignSingleContentAuthorRow, error) {
	row, ok := s.contents[arg.ID.String()]
	if !ok {
		return gen.ReassignSingleContentAuthorRow{}, pgx.ErrNoRows
	}

	row.AuthorID = arg.AuthorID
	row.FieldValues = arg.FieldValues
	s.contents[arg.ID.String()] = row

	return gen.ReassignSingleContentAuthorRow{
		ID: row.ID,

		AuthorID: row.AuthorID,
	}, nil
}

// stubCache implements CacheClient for handler tests.
type stubCache struct {
	values map[string]string
}

func newStubCache() *stubCache {
	return &stubCache{values: make(map[string]string)}
}

func (c *stubCache) Get(_ context.Context, key string) (string, error) {
	v, ok := c.values[key]
	if !ok {
		return "", pgx.ErrNoRows
	}

	return v, nil
}

func (c *stubCache) Set(_ context.Context, key, value string, _ int) error {
	c.values[key] = value
	return nil
}

// ---------------------------------------------------------------------------
// Test helpers
// ---------------------------------------------------------------------------

// testPlatform is a minimal test stand-in for the removed platform type.
type testPlatform struct {
	ID   pgtype.UUID
	Name string
	Slug string
}

// testUserAndPlatform creates a test user + platform and returns them.
func testUserAndPlatform() (*auth.AuthenticatedUser, *testPlatform) {
	uid := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	tid := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}

	return &auth.AuthenticatedUser{UserID: uid, SessionID: "test-jti"},
		&testPlatform{ID: tid, Name: "Test", Slug: "test"}
}

// withAuthContext returns a request with the user + platform injected into
// the context, simulating what RequireAuth + platform middleware do.
func withAuthContext(r *http.Request, user *auth.AuthenticatedUser, t *testPlatform) *http.Request {
	ctx := context.WithValue(r.Context(), auth.UserContextKey, user)
	ctx = context.WithValue(ctx, struct{}{}, t)

	return r.WithContext(ctx)
}

// newTestAgentHTTPHandlers builds a handler set with stub deps for testing.
func newTestAgentHTTPHandlers(t *testing.T) (*AgentHTTPHandlers, *stubAgentSessions, *stubContentStore, *stubCache) {
	t.Helper()

	provider := &mockAgentProvider{name: "mock"}
	agent := newTestAgentHandler(t, provider)
	sessions := newStubAgentSessions()
	content := newStubContentStore()
	cache := newStubCache()
	h := NewAgentHTTPHandlers(
		agent, sessions,
		WithAgentContentStore(content),
		WithAgentHTTPCache(cache),
	)

	return h, sessions, content, cache
}

// decodeError extracts the error object from a JSON response body.
func decodeError(t *testing.T, body io.Reader) map[string]string {
	t.Helper()

	var wrapper struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}

	if err := json.NewDecoder(body).Decode(&wrapper); err != nil {
		t.Fatalf("decoding error response: %v", err)
	}

	return map[string]string{"code": wrapper.Error.Code, "message": wrapper.Error.Message}
}

// ---------------------------------------------------------------------------
// Task 6.03 — Session history pagination
// ---------------------------------------------------------------------------

func TestHandleListSessions_Pagination(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	// Seed 3 sessions for the user.
	for range 3 {
		id := randomUUID()
		sessions.sessions[id.String()] = gen.AiAgentSession{
			ID: id,

			UserID: user.UserID,
			Prompt: "test",
			Status: "completed",
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/ai/agent/sessions?page_size=2&page_offset=0", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleListSessions(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}

	var resp struct {
		Data []map[string]any `json:"data"`
		Meta struct {
			Total int64 `json:"total"`
		} `json:"meta"`
	}

	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decoding response: %v", err)
	}

	if resp.Meta.Total != 3 {
		t.Errorf("total = %d, want 3", resp.Meta.Total)
	}
}

func TestHandleListSessions_NoAuth(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)

	req := httptest.NewRequest(http.MethodGet, "/ai/agent/sessions", nil)
	w := httptest.NewRecorder()
	h.HandleListSessions(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestHandleListSessions_UserScoping(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()
	otherUser := randomUUID()

	// Seed a session for a different user.
	otherID := randomUUID()
	sessions.sessions[otherID.String()] = gen.AiAgentSession{
		ID: otherID,

		UserID: otherUser,
		Prompt: "other",
	}

	// Seed a session for the current user.
	myID := randomUUID()
	sessions.sessions[myID.String()] = gen.AiAgentSession{
		ID: myID,

		UserID: user.UserID,
		Prompt: "mine",
	}

	req := httptest.NewRequest(http.MethodGet, "/ai/agent/sessions", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleListSessions(w, req)

	var resp struct {
		Data []map[string]any `json:"data"`
		Meta struct {
			Total int64 `json:"total"`
		} `json:"meta"`
	}

	json.NewDecoder(w.Body).Decode(&resp)

	if resp.Meta.Total != 1 {
		t.Errorf("total = %d, want 1 (user scoping failed)", resp.Meta.Total)
	}
}

// ---------------------------------------------------------------------------
// Task 6.04 — Session detail + tool calls
// ---------------------------------------------------------------------------

func TestHandleGetSession_NotFound(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	// Use chi router to set URL params.
	r := chi.NewRouter()
	r.Get("/ai/agent/sessions/{id}", h.HandleGetSession)

	req := httptest.NewRequest(http.MethodGet, "/ai/agent/sessions/"+randomUUID().String(), nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotFound)
	}

	err := decodeError(t, w.Body)
	if err["code"] != "session_not_found" {
		t.Errorf("error code = %q, want %q", err["code"], "session_not_found")
	}
}

func TestHandleGetSession_WithToolCalls(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	sessID := randomUUID()
	sessions.sessions[sessID.String()] = gen.AiAgentSession{
		ID: sessID,

		UserID: user.UserID,
		Prompt: "test",
		Status: "completed",
	}
	sessions.toolCalls[sessID.String()] = []gen.AiAgentToolCall{
		{ID: randomUUID(), SessionID: sessID, ToolName: "content.search", Status: "success", Arguments: []byte(`{"query":"go"}`), Result: []byte(`{"results":[]}`)},
	}

	r := chi.NewRouter()
	r.Get("/ai/agent/sessions/{id}", h.HandleGetSession)

	req := httptest.NewRequest(http.MethodGet, "/ai/agent/sessions/"+sessID.String(), nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}

	var resp struct {
		Data struct {
			Session   map[string]any   `json:"session"`
			ToolCalls []map[string]any `json:"tool_calls"`
		} `json:"data"`
	}

	json.NewDecoder(w.Body).Decode(&resp)

	if len(resp.Data.ToolCalls) != 1 {
		t.Errorf("tool_calls count = %d, want 1", len(resp.Data.ToolCalls))
	}

	if resp.Data.ToolCalls[0]["tool_name"] != "content.search" {
		t.Errorf("tool_name = %v, want content.search", resp.Data.ToolCalls[0]["tool_name"])
	}
}

func TestHandleGetSession_OwnershipEnforced(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	// A session owned by a different user.
	otherUID := pgtype.UUID{Bytes: [16]byte{8}, Valid: true}
	sessID := randomUUID()
	sessions.sessions[sessID.String()] = gen.AiAgentSession{
		ID: sessID,

		UserID: otherUID,
		Prompt: "not yours",
	}

	r := chi.NewRouter()
	r.Get("/ai/agent/sessions/{id}", h.HandleGetSession)

	req := httptest.NewRequest(http.MethodGet, "/ai/agent/sessions/"+sessID.String(), nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d (ownership not enforced)", w.Code, http.StatusNotFound)
	}
}

func TestHandleGetSession_InvalidUUID(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	r := chi.NewRouter()
	r.Get("/ai/agent/sessions/{id}", h.HandleGetSession)

	req := httptest.NewRequest(http.MethodGet, "/ai/agent/sessions/not-a-uuid", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}

	err := decodeError(t, w.Body)
	if err["code"] != "validation_error" {
		t.Errorf("error code = %q, want %q", err["code"], "validation_error")
	}
}

// ---------------------------------------------------------------------------
// Task 6.05 — Session cancellation
// ---------------------------------------------------------------------------

func TestHandleCancelSession_Success(t *testing.T) {
	t.Parallel()
	h, sessions, _, cache := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	sessID := randomUUID()
	sessions.sessions[sessID.String()] = gen.AiAgentSession{
		ID: sessID,

		UserID: user.UserID,
		Status: "running",
	}

	r := chi.NewRouter()
	r.Post("/ai/agent/sessions/{id}/cancel", h.HandleCancelSession)

	req := httptest.NewRequest(http.MethodPost, "/ai/agent/sessions/"+sessID.String()+"/cancel", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}
	// Verify the Valkey cancel flag was set.
	flagKey := "jc:agent:session:" + sessID.String()
	if v, _ := cache.Get(t.Context(), flagKey); v != "cancelled" {
		t.Errorf("Valkey cancel flag = %q, want %q", v, "cancelled")
	}
}

func TestHandleCancelSession_AlreadyCompleted(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	sessID := randomUUID()
	sessions.sessions[sessID.String()] = gen.AiAgentSession{
		ID: sessID,

		UserID: user.UserID,
		Status: "completed",
	}

	r := chi.NewRouter()
	r.Post("/ai/agent/sessions/{id}/cancel", h.HandleCancelSession)

	req := httptest.NewRequest(http.MethodPost, "/ai/agent/sessions/"+sessID.String()+"/cancel", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusConflict {
		t.Errorf("status = %d, want %d", w.Code, http.StatusConflict)
	}

	err := decodeError(t, w.Body)
	if err["code"] != "session_not_running" {
		t.Errorf("error code = %q, want %q", err["code"], "session_not_running")
	}
}

func TestHandleCancelSession_NotOwner(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	otherUID := pgtype.UUID{Bytes: [16]byte{8}, Valid: true}
	sessID := randomUUID()
	sessions.sessions[sessID.String()] = gen.AiAgentSession{
		ID: sessID,

		UserID: otherUID,
		Status: "running",
	}

	r := chi.NewRouter()
	r.Post("/ai/agent/sessions/{id}/cancel", h.HandleCancelSession)

	req := httptest.NewRequest(http.MethodPost, "/ai/agent/sessions/"+sessID.String()+"/cancel", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d (not owner)", w.Code, http.StatusNotFound)
	}
}

// TestHandleCancelSession_RaceCompleted simulates the race where the
// session completes between the ownership check and the CancelAgentSession
// DB call. The ownership check sees status="running" (passes), but
// CancelAgentSession returns ErrNoRows (the row's status changed between
// the two calls). The handler should return 409.
func TestHandleCancelSession_RaceCompleted(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	sessID := randomUUID()
	sessions.sessions[sessID.String()] = gen.AiAgentSession{
		ID: sessID,

		UserID: user.UserID,
		Status: "running",
	}
	// Set the race flag: CancelAgentSession will return ErrNoRows even
	// though the session appears "running" to GetAgentSessionForUser.
	sessions.cancelRace = true

	r := chi.NewRouter()
	r.Post("/ai/agent/sessions/{id}/cancel", h.HandleCancelSession)

	req := httptest.NewRequest(http.MethodPost, "/ai/agent/sessions/"+sessID.String()+"/cancel", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusConflict {
		t.Errorf("status = %d, want %d (race completed)", w.Code, http.StatusConflict)
	}

	err := decodeError(t, w.Body)
	if err["code"] != "session_not_running" {
		t.Errorf("error code = %q, want %q", err["code"], "session_not_running")
	}
}

// ---------------------------------------------------------------------------
// Task 6.06 — Authorship reassignment
// ---------------------------------------------------------------------------

func TestHandleReassignAuthor_Success(t *testing.T) {
	t.Parallel()
	h, _, content, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	contentID := randomUUID()
	content.contents[contentID.String()] = gen.GetContentByIDRow{
		ID: contentID,

		AuthorID:    user.UserID,
		FieldValues: []byte(`{"title":"Test"}`),
	}

	newAuthorID := randomUUID()
	// Seed the target author in the user store so the validity check passes.
	content.users[newAuthorID.String()] = gen.GetUserByIDRow{
		ID:       newAuthorID,
		Username: "newauthor",
	}

	r := chi.NewRouter()
	r.Post("/content/{id}/reassign-author", h.HandleReassignAuthor)

	body := bytes.NewBufferString(`{"new_author_id":"` + newAuthorID.String() + `","reason":"AI reassignment"}`)
	req := httptest.NewRequest(http.MethodPost, "/content/"+contentID.String()+"/reassign-author", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}

	// Verify the author was updated.
	updated := content.contents[contentID.String()]
	if updated.AuthorID != newAuthorID {
		t.Errorf("author_id = %v, want %v", updated.AuthorID, newAuthorID)
	}

	// Verify provenance was merged into field_values.
	var fv map[string]any

	json.Unmarshal(updated.FieldValues, &fv)

	prov, ok := fv["_ai_provenance"].(map[string]any)
	if !ok {
		t.Fatal("missing _ai_provenance in field_values")
	}

	if prov["author_assigned_by"] != user.UserID.String() {
		t.Errorf("author_assigned_by = %v, want %v", prov["author_assigned_by"], user.UserID.String())
	}

	if prov["author_assignment_reason"] != "AI reassignment" {
		t.Errorf("author_assignment_reason = %v, want %q", prov["author_assignment_reason"], "AI reassignment")
	}
}

func TestHandleReassignAuthor_ContentNotFound(t *testing.T) {
	t.Parallel()
	h, _, content, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	newAuthorID := randomUUID()
	// Seed the author so the validity check passes; the content lookup
	// should then fail with 404.
	content.users[newAuthorID.String()] = gen.GetUserByIDRow{
		ID:       newAuthorID,
		Username: "newauthor",
	}

	r := chi.NewRouter()
	r.Post("/content/{id}/reassign-author", h.HandleReassignAuthor)

	body := bytes.NewBufferString(`{"new_author_id":"` + newAuthorID.String() + `"}`)
	req := httptest.NewRequest(http.MethodPost, "/content/"+randomUUID().String()+"/reassign-author", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotFound)
	}

	err := decodeError(t, w.Body)
	if err["code"] != "content_not_found" {
		t.Errorf("error code = %q, want %q", err["code"], "content_not_found")
	}
}

func TestHandleReassignAuthor_InvalidAuthor(t *testing.T) {
	t.Parallel()
	h, _, content, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	contentID := randomUUID()
	content.contents[contentID.String()] = gen.GetContentByIDRow{
		ID: contentID,

		AuthorID: user.UserID,
	}
	// Do NOT seed the new author — the validity check should fail.
	newAuthorID := randomUUID()

	r := chi.NewRouter()
	r.Post("/content/{id}/reassign-author", h.HandleReassignAuthor)

	body := bytes.NewBufferString(`{"new_author_id":"` + newAuthorID.String() + `"}`)
	req := httptest.NewRequest(http.MethodPost, "/content/"+contentID.String()+"/reassign-author", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}

	err := decodeError(t, w.Body)
	if err["code"] != "invalid_author" {
		t.Errorf("error code = %q, want %q", err["code"], "invalid_author")
	}
}

func TestHandleReassignAuthor_MissingNewAuthorID(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	r := chi.NewRouter()
	r.Post("/content/{id}/reassign-author", h.HandleReassignAuthor)

	body := bytes.NewBufferString(`{}`)
	req := httptest.NewRequest(http.MethodPost, "/content/"+randomUUID().String()+"/reassign-author", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleReassignAuthor_InvalidUUID(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	r := chi.NewRouter()
	r.Post("/content/{id}/reassign-author", h.HandleReassignAuthor)

	body := bytes.NewBufferString(`{"new_author_id":"not-a-uuid"}`)
	req := httptest.NewRequest(http.MethodPost, "/content/"+randomUUID().String()+"/reassign-author", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestMergeAuthorProvenance_EmptyFieldValues(t *testing.T) {
	t.Parallel()

	userID := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}

	out, err := mergeAuthorProvenance(nil, userID, "test reason")
	if err != nil {
		t.Fatalf("mergeAuthorProvenance: %v", err)
	}

	var fv map[string]any
	if err := json.Unmarshal(out, &fv); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	prov, ok := fv["_ai_provenance"].(map[string]any)
	if !ok {
		t.Fatal("missing _ai_provenance")
	}

	if prov["author_assigned_by"] != userID.String() {
		t.Errorf("author_assigned_by = %v, want %v", prov["author_assigned_by"], userID.String())
	}

	if prov["author_assignment_reason"] != "test reason" {
		t.Errorf("reason = %v, want %q", prov["author_assignment_reason"], "test reason")
	}
}

func TestMergeAuthorProvenance_PreservesExistingFields(t *testing.T) {
	t.Parallel()

	userID := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	existing := []byte(`{"title":"My Post","_ai_provenance":{"ai_generated":true}}`)

	out, err := mergeAuthorProvenance(existing, userID, "")
	if err != nil {
		t.Fatalf("mergeAuthorProvenance: %v", err)
	}

	var fv map[string]any

	json.Unmarshal(out, &fv)

	if fv["title"] != "My Post" {
		t.Errorf("title = %v, want %q", fv["title"], "My Post")
	}

	prov := fv["_ai_provenance"].(map[string]any)
	if prov["ai_generated"] != true {
		t.Error("existing ai_generated flag was overwritten")
	}

	if prov["author_assigned_by"] != userID.String() {
		t.Errorf("author_assigned_by = %v, want %v", prov["author_assigned_by"], userID.String())
	}
}

// ---------------------------------------------------------------------------
// Task 6.07 — AI privacy GET/PUT
// ---------------------------------------------------------------------------

func TestHandleGetAIPrivacy_Success(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()
	sessions.userExempt = true

	req := httptest.NewRequest(http.MethodGet, "/me/ai-privacy", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleGetAIPrivacy(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}

	var resp struct {
		Data struct {
			ProfileAIExempt bool `json:"profile_ai_exempt"`
		} `json:"data"`
	}

	json.NewDecoder(w.Body).Decode(&resp)

	if !resp.Data.ProfileAIExempt {
		t.Error("profile_ai_exempt = false, want true")
	}
}

func TestHandleGetAIPrivacy_IncludesExemptInventory(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()
	sessions.userExempt = true

	exemptContentID := randomUUID()
	visibleContentID := randomUUID()
	sessions.privacyContent = []gen.ListAIPrivacyContentForUserRow{
		{ID: exemptContentID, Title: "Private visa notes", ContentType: "post", Status: "published", AiExempt: true},
		{ID: visibleContentID, Title: "Public guide", ContentType: "guide", Status: "published", AiExempt: false},
	}
	exemptCFVID := randomUUID()
	sessions.privacyCFVs = []gen.ListAIPrivacyCustomFieldValuesForUserRow{
		{
			ID:               exemptCFVID,
			ParentEntityType: "user_profile",
			ParentEntityID:   randomUUID(),
			FieldLabel:       "Medical notes",
			FieldKey:         "medical_notes",
			ParentTitle:      "Profile",
			ValuePreview:     "private",
			AiExempt:         true,
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/me/ai-privacy", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleGetAIPrivacy(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}

	var resp struct {
		Data struct {
			ProfileAIExempt bool `json:"profile_ai_exempt"`
			Content         struct {
				Items []struct {
					ID       string `json:"id"`
					Title    string `json:"title"`
					AIExempt bool   `json:"ai_exempt"`
				} `json:"items"`
				Meta struct {
					Total int64 `json:"total"`
				} `json:"meta"`
			} `json:"content_exemptions"`
			CFVs struct {
				Items []struct {
					ID          string `json:"id"`
					FieldLabel  string `json:"field_label"`
					ParentTitle string `json:"parent_title"`
				} `json:"items"`
				Meta struct {
					Total int64 `json:"total"`
				} `json:"meta"`
			} `json:"custom_field_value_exemptions"`
		} `json:"data"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if !resp.Data.ProfileAIExempt {
		t.Error("profile_ai_exempt = false, want true")
	}
	if resp.Data.Content.Meta.Total != 1 || len(resp.Data.Content.Items) != 1 {
		t.Fatalf("content inventory total/items = %d/%d, want 1/1", resp.Data.Content.Meta.Total, len(resp.Data.Content.Items))
	}
	if got := resp.Data.Content.Items[0].ID; got != exemptContentID.String() {
		t.Errorf("exempt content id = %q, want %q", got, exemptContentID.String())
	}
	if resp.Data.CFVs.Meta.Total != 1 || len(resp.Data.CFVs.Items) != 1 {
		t.Fatalf("cfv inventory total/items = %d/%d, want 1/1", resp.Data.CFVs.Meta.Total, len(resp.Data.CFVs.Items))
	}
	if got := resp.Data.CFVs.Items[0].ID; got != exemptCFVID.String() {
		t.Errorf("exempt cfv id = %q, want %q", got, exemptCFVID.String())
	}
}

func TestHandleListAIPrivacyContent_Filters(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()
	matchID := randomUUID()
	sessions.privacyContent = []gen.ListAIPrivacyContentForUserRow{
		{ID: matchID, Title: "Family sponsorship notes", ContentType: "post", AiExempt: true},
		{ID: randomUUID(), Title: "Public housing guide", ContentType: "guide", AiExempt: false},
	}

	req := httptest.NewRequest(http.MethodGet, "/me/ai-privacy/content?exempt=true&q=sponsorship&page_size=10", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleListAIPrivacyContent(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}
	var resp struct {
		Data []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"data"`
		Meta struct {
			Total int64 `json:"total"`
		} `json:"meta"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Meta.Total != 1 || len(resp.Data) != 1 || resp.Data[0].ID != matchID.String() {
		t.Fatalf("filtered content inventory = %+v total %d, want only %s", resp.Data, resp.Meta.Total, matchID.String())
	}
}

func TestHandleListAIPrivacyContent_InvalidExempt(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	req := httptest.NewRequest(http.MethodGet, "/me/ai-privacy/content?exempt=maybe", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleListAIPrivacyContent(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusBadRequest, w.Body.String())
	}
	if got := decodeError(t, w.Body)["code"]; got != "validation_error" {
		t.Errorf("error code = %q, want validation_error", got)
	}
}

func TestHandleListAIPrivacyCustomFieldValues_Filters(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()
	matchID := randomUUID()
	sessions.privacyCFVs = []gen.ListAIPrivacyCustomFieldValuesForUserRow{
		{
			ID:               matchID,
			ParentEntityType: "content",
			ParentEntityID:   randomUUID(),
			FieldLabel:       "Case number",
			FieldKey:         "case_number",
			ParentTitle:      "Visa application",
			ValuePreview:     "RC123",
			AiExempt:         false,
		},
		{
			ID:               randomUUID(),
			ParentEntityType: "user_profile",
			ParentEntityID:   randomUUID(),
			FieldLabel:       "Medical notes",
			FieldKey:         "medical_notes",
			ParentTitle:      "Profile",
			ValuePreview:     "private",
			AiExempt:         true,
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/me/ai-privacy/custom-field-values?exempt=false&q=case", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleListAIPrivacyCustomFieldValues(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}
	var resp struct {
		Data []struct {
			ID               string `json:"id"`
			ParentEntityType string `json:"parent_entity_type"`
			FieldLabel       string `json:"field_label"`
		} `json:"data"`
		Meta struct {
			Total int64 `json:"total"`
		} `json:"meta"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Meta.Total != 1 || len(resp.Data) != 1 || resp.Data[0].ID != matchID.String() {
		t.Fatalf("filtered cfv inventory = %+v total %d, want only %s", resp.Data, resp.Meta.Total, matchID.String())
	}
}

func TestHandleSetAIPrivacy_Profile(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	body := bytes.NewBufferString(`{"entity_type":"profile","entity_id":"` + user.UserID.String() + `","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/me/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleSetAIPrivacy(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}
}

func TestHandleSetAIPrivacy_UsesInjectedWriteQueries(t *testing.T) {
	t.Parallel()

	provider := &mockAgentProvider{name: "mock"}
	agent := newTestAgentHandler(t, provider)
	sessions := newStubAgentSessions()
	writes := &trackingPrivacyWrites{}
	h := NewAgentHTTPHandlers(agent, sessions, WithAgentSessionWrites(writes))
	user, tn := testUserAndPlatform()

	body := bytes.NewBufferString(`{"entity_type":"profile","entity_id":"` + user.UserID.String() + `","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/me/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleSetAIPrivacy(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}

	if writes.userCalls != 1 {
		t.Fatalf("injected writer calls = %d, want 1", writes.userCalls)
	}
}

func TestHandleSetAIPrivacy_ProfileNotOwner(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()
	otherID := randomUUID()

	body := bytes.NewBufferString(`{"entity_type":"profile","entity_id":"` + otherID.String() + `","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/me/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleSetAIPrivacy(w, req)

	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", w.Code, http.StatusForbidden)
	}

	err := decodeError(t, w.Body)
	if err["code"] != "not_owner" {
		t.Errorf("error code = %q, want %q", err["code"], "not_owner")
	}
}

func TestHandleSetAIPrivacy_ContentNotOwner(t *testing.T) {
	t.Parallel()
	h, _, content, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()
	otherUID := pgtype.UUID{Bytes: [16]byte{8}, Valid: true}

	contentID := randomUUID()
	content.contents[contentID.String()] = gen.GetContentByIDRow{
		ID: contentID,

		AuthorID: otherUID, // owned by someone else
	}

	body := bytes.NewBufferString(`{"entity_type":"content","entity_id":"` + contentID.String() + `","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/me/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleSetAIPrivacy(w, req)

	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", w.Code, http.StatusForbidden)
	}
}

func TestHandleSetAIPrivacy_CFV_UserEntityOwner(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	cfvID := randomUUID()
	sessions.cfvEntities[cfvID.String()] = gen.GetCustomFieldValueEntityRow{
		EntityType:  "user",
		EntityID:    user.UserID, // owned by the user
		OwnerUserID: user.UserID,
	}

	body := bytes.NewBufferString(`{"entity_type":"custom_field_value","entity_id":"` + cfvID.String() + `","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/me/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleSetAIPrivacy(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}
}

func TestHandleSetAIPrivacy_CFV_UserEntityNotOwner(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()
	otherUID := pgtype.UUID{Bytes: [16]byte{8}, Valid: true}

	cfvID := randomUUID()
	sessions.cfvEntities[cfvID.String()] = gen.GetCustomFieldValueEntityRow{
		EntityType:  "user",
		EntityID:    otherUID, // owned by someone else
		OwnerUserID: otherUID,
	}

	body := bytes.NewBufferString(`{"entity_type":"custom_field_value","entity_id":"` + cfvID.String() + `","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/me/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleSetAIPrivacy(w, req)

	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d (not owner)", w.Code, http.StatusForbidden)
	}

	err := decodeError(t, w.Body)
	if err["code"] != "not_owner" {
		t.Errorf("error code = %q, want %q", err["code"], "not_owner")
	}
}

func TestHandleSetAIPrivacy_CFV_ContentEntityOwner(t *testing.T) {
	t.Parallel()
	h, sessions, content, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	contentID := randomUUID()
	content.contents[contentID.String()] = gen.GetContentByIDRow{
		ID: contentID,

		AuthorID: user.UserID,
	}

	cfvID := randomUUID()
	sessions.cfvEntities[cfvID.String()] = gen.GetCustomFieldValueEntityRow{
		EntityType:  "content",
		EntityID:    contentID,
		OwnerUserID: user.UserID,
	}

	body := bytes.NewBufferString(`{"entity_type":"custom_field_value","entity_id":"` + cfvID.String() + `","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/me/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleSetAIPrivacy(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}
}

func TestHandleSetAIPrivacy_CFV_ContentEntityNotOwner(t *testing.T) {
	t.Parallel()
	h, sessions, content, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()
	otherUID := pgtype.UUID{Bytes: [16]byte{8}, Valid: true}

	contentID := randomUUID()
	content.contents[contentID.String()] = gen.GetContentByIDRow{
		ID: contentID,

		AuthorID: otherUID, // owned by someone else
	}

	cfvID := randomUUID()
	sessions.cfvEntities[cfvID.String()] = gen.GetCustomFieldValueEntityRow{
		EntityType:  "content",
		EntityID:    contentID,
		OwnerUserID: otherUID,
	}

	body := bytes.NewBufferString(`{"entity_type":"custom_field_value","entity_id":"` + cfvID.String() + `","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/me/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleSetAIPrivacy(w, req)

	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d (not owner)", w.Code, http.StatusForbidden)
	}
}

func TestHandleSetAIPrivacy_CFV_UserProfileEntityOwner(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	// Regression coverage for ADR-064a: profile custom-field values attach to
	// user_profiles.id, so entity_id intentionally differs from users.id. The
	// SQL ownership lookup resolves the profile owner through user_profiles.
	profileID := randomUUID()
	cfvID := randomUUID()
	sessions.cfvEntities[cfvID.String()] = gen.GetCustomFieldValueEntityRow{
		EntityType:  "user_profile",
		EntityID:    profileID,
		OwnerUserID: user.UserID,
	}

	body := bytes.NewBufferString(`{"entity_type":"custom_field_value","entity_id":"` + cfvID.String() + `","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/me/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleSetAIPrivacy(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}
}

func TestHandleSetAIPrivacy_CFV_NotFound(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	cfvID := randomUUID()
	// Don't seed cfvEntities — the lookup should return ErrNoRows.

	body := bytes.NewBufferString(`{"entity_type":"custom_field_value","entity_id":"` + cfvID.String() + `","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/me/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleSetAIPrivacy(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotFound)
	}

	err := decodeError(t, w.Body)
	if err["code"] != "field_value_not_found" {
		t.Errorf("error code = %q, want %q", err["code"], "field_value_not_found")
	}
}

func TestHandleSetAIPrivacy_CFV_UnknownEntityType(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	cfvID := randomUUID()
	sessions.cfvEntities[cfvID.String()] = gen.GetCustomFieldValueEntityRow{
		EntityType: "space", // unknown entity type — should be denied
		EntityID:   randomUUID(),
	}

	body := bytes.NewBufferString(`{"entity_type":"custom_field_value","entity_id":"` + cfvID.String() + `","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/me/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleSetAIPrivacy(w, req)

	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d (unknown entity type should be denied)", w.Code, http.StatusForbidden)
	}
}

func TestHandleSetAIPrivacy_InvalidEntityType(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	body := bytes.NewBufferString(`{"entity_type":"invalid","entity_id":"` + user.UserID.String() + `","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/me/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleSetAIPrivacy(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}

	err := decodeError(t, w.Body)
	if err["code"] != "validation_error" {
		t.Errorf("error code = %q, want %q", err["code"], "validation_error")
	}
}

func TestHandleSetAIPrivacy_MissingEntityID(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	body := bytes.NewBufferString(`{"entity_type":"profile","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/me/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleSetAIPrivacy(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

// ---------------------------------------------------------------------------
// Task 6.08 — Admin routes
// ---------------------------------------------------------------------------

func TestHandleAdminListSessions_Success(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	// Seed sessions for the platform.
	for range 2 {
		id := randomUUID()
		sessions.sessions[id.String()] = gen.AiAgentSession{
			ID: id,

			UserID: user.UserID,
			Status: "completed",
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/admin/agent/sessions", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleAdminListSessions(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}

	var resp struct {
		Data []map[string]any `json:"data"`
		Meta struct {
			Total int64 `json:"total"`
		} `json:"meta"`
	}

	json.NewDecoder(w.Body).Decode(&resp)

	if resp.Meta.Total != 2 {
		t.Errorf("total = %d, want 2", resp.Meta.Total)
	}
}

func TestHandleAdminListSessions_StatusFilter(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	sessions.sessions[randomUUID().String()] = gen.AiAgentSession{ID: randomUUID(), UserID: user.UserID, Status: "running"}
	sessions.sessions[randomUUID().String()] = gen.AiAgentSession{ID: randomUUID(), UserID: user.UserID, Status: "completed"}

	req := httptest.NewRequest(http.MethodGet, "/admin/agent/sessions?status=running", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleAdminListSessions(w, req)

	var resp struct {
		Meta struct {
			Total int64 `json:"total"`
		} `json:"meta"`
	}

	json.NewDecoder(w.Body).Decode(&resp)

	if resp.Meta.Total != 1 {
		t.Errorf("total = %d, want 1 (status filter failed)", resp.Meta.Total)
	}
}

func TestHandleAdminGetSession_Success(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	sessID := randomUUID()
	sessions.sessions[sessID.String()] = gen.AiAgentSession{
		ID: sessID,

		UserID: user.UserID,
		Status: "completed",
	}
	sessions.toolCalls[sessID.String()] = []gen.AiAgentToolCall{
		{ID: randomUUID(), SessionID: sessID, ToolName: "rag.search", Status: "success"},
	}

	r := chi.NewRouter()
	r.Get("/admin/agent/sessions/{id}", h.HandleAdminGetSession)

	req := httptest.NewRequest(http.MethodGet, "/admin/agent/sessions/"+sessID.String(), nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}

	var resp struct {
		Data struct {
			ToolCalls []map[string]any `json:"tool_calls"`
		} `json:"data"`
	}

	json.NewDecoder(w.Body).Decode(&resp)

	if len(resp.Data.ToolCalls) != 1 {
		t.Errorf("tool_calls = %d, want 1", len(resp.Data.ToolCalls))
	}
}

func TestHandleAdminGetSession_NotFound(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	r := chi.NewRouter()
	r.Get("/admin/agent/sessions/{id}", h.HandleAdminGetSession)

	req := httptest.NewRequest(http.MethodGet, "/admin/agent/sessions/"+randomUUID().String(), nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotFound)
	}
}

func TestHandleAdminToolStats_Success(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	sessions.toolStats = []gen.GetAgentToolStatsRow{
		{ToolName: "content.search", TotalCalls: 10, SuccessCount: 8, ErrorCount: 2},
	}

	req := httptest.NewRequest(http.MethodGet, "/admin/agent/tool-stats", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleAdminToolStats(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}

	var resp struct {
		Data []map[string]any `json:"data"`
	}

	json.NewDecoder(w.Body).Decode(&resp)

	if len(resp.Data) != 1 {
		t.Fatalf("stats count = %d, want 1", len(resp.Data))
	}

	if resp.Data[0]["success_rate"] != 0.8 {
		t.Errorf("success_rate = %v, want 0.8", resp.Data[0]["success_rate"])
	}
}

func TestHandleAdminToolStats_DateRange(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	req := httptest.NewRequest(http.MethodGet, "/admin/agent/tool-stats?from=2024-01-01&to=2024-12-31", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleAdminToolStats(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", w.Code, http.StatusOK)
	}
}

func TestHandleAdminToolStats_InvalidDateRange(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	req := httptest.NewRequest(http.MethodGet, "/admin/agent/tool-stats?from=not-a-date", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleAdminToolStats(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleAdminCostReport_Success(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	username := "testuser"
	sessions.costReport = []gen.GetAgentCostReportRow{
		{UserID: user.UserID, Username: &username, SessionCount: 5, TotalTokens: int64(1000), TotalToolCalls: int64(20), TotalCostUsd: 0.15},
	}

	req := httptest.NewRequest(http.MethodGet, "/admin/agent/cost-report", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleAdminCostReport(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
	}

	var resp struct {
		Data []map[string]any `json:"data"`
	}

	json.NewDecoder(w.Body).Decode(&resp)

	if len(resp.Data) != 1 {
		t.Fatalf("report rows = %d, want 1", len(resp.Data))
	}

	if resp.Data[0]["username"] != "testuser" {
		t.Errorf("username = %v, want testuser", resp.Data[0]["username"])
	}
}

// ---------------------------------------------------------------------------
// Utility helper tests
// ---------------------------------------------------------------------------

func TestParseURLUUID_Valid(t *testing.T) {
	t.Parallel()

	id := randomUUID()
	r := chi.NewRouter()

	var captured pgtype.UUID

	r.Get("/{id}", func(w http.ResponseWriter, r *http.Request) {
		var ok bool

		captured, ok = parseURLUUID(w, r, "id")
		if !ok {
			t.Error("parseURLUUID returned ok=false for valid UUID")
		}
	})

	req := httptest.NewRequest(http.MethodGet, "/"+id.String(), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if !captured.Valid || captured.String() != id.String() {
		t.Errorf("captured = %v, want %v", captured, id)
	}
}

func TestParseURLUUID_Invalid(t *testing.T) {
	t.Parallel()

	r := chi.NewRouter()
	r.Get("/{id}", func(w http.ResponseWriter, r *http.Request) {
		_, ok := parseURLUUID(w, r, "id")
		if ok {
			t.Error("parseURLUUID returned ok=true for invalid UUID")
		}
	})

	req := httptest.NewRequest(http.MethodGet, "/not-a-uuid", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestParseDateRange_Valid(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequest(http.MethodGet, "/?from=2024-01-15&to=2024-06-30", nil)

	from, to, ok := parseDateRange(httptest.NewRecorder(), req)
	if !ok {
		t.Fatal("parseDateRange returned ok=false for valid dates")
	}

	if !from.Valid || from.Time.Year() != 2024 {
		t.Errorf("from = %v, want 2024-01-15", from)
	}

	if !to.Valid || to.Time.Year() != 2024 {
		t.Errorf("to = %v, want 2024-07-01", to)
	}
}

func TestParseDateRange_Empty(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequest(http.MethodGet, "/", nil)

	from, to, ok := parseDateRange(httptest.NewRecorder(), req)
	if !ok {
		t.Fatal("parseDateRange returned ok=false for empty dates")
	}

	if from.Valid || to.Valid {
		t.Error("expected both dates to be invalid when not provided")
	}
}

func TestParseDateRange_InvalidFrom(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequest(http.MethodGet, "/?from=bad", nil)
	w := httptest.NewRecorder()

	_, _, ok := parseDateRange(w, req)
	if ok {
		t.Error("expected ok=false for invalid 'from' date")
	}

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestToFloat(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input any
		want  float64
	}{
		{float64(3.14), 3.14},
		{int64(42), 42.0},
		{int(7), 7.0},
		{nil, 0.0},
		{string("1.5"), 1.5},
	}
	for _, tt := range tests {
		if got := toFloat(tt.input); got != tt.want {
			t.Errorf("toFloat(%v) = %v, want %v", tt.input, got, tt.want)
		}
	}
}

func TestToInt64(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input any
		want  int64
	}{
		{int64(42), 42},
		{int(7), 7},
		{float64(3.9), 3},
		{nil, 0},
		{string("100"), 100},
	}
	for _, tt := range tests {
		if got := toInt64(tt.input); got != tt.want {
			t.Errorf("toInt64(%v) = %v, want %v", tt.input, got, tt.want)
		}
	}
}

type stubPrivacyAdminPerms struct{ super bool }

func (s stubPrivacyAdminPerms) HasPermission(context.Context, pgtype.UUID, string) bool { return false }
func (s stubPrivacyAdminPerms) IsSuperAdmin(context.Context, pgtype.UUID) bool {
	return s.super
}

func TestHandleListAIPrivacyContent_PaginationParamsAndPages(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()
	sessions.privacyContent = []gen.ListAIPrivacyContentForUserRow{
		{ID: randomUUID(), Title: "one"},
		{ID: randomUUID(), Title: "two"},
		{ID: randomUUID(), Title: "three"},
	}

	req := httptest.NewRequest(http.MethodGet, "/me/ai-privacy/content?page_size=1&page_offset=1", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleListAIPrivacyContent(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data []struct {
			Title string `json:"title"`
		} `json:"data"`
		Meta struct {
			Total      int64 `json:"total"`
			PageSize   int32 `json:"page_size"`
			PageOffset int32 `json:"page_offset"`
		} `json:"meta"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Data) != 1 || resp.Data[0].Title != "two" {
		t.Fatalf("page rows = %+v, want only second row", resp.Data)
	}
	if resp.Meta.Total != 3 || resp.Meta.PageSize != 1 || resp.Meta.PageOffset != 1 {
		t.Errorf("meta = %+v, want total=3 page_size=1 page_offset=1", resp.Meta)
	}
	// The handler fetches limit+1 rows to detect whether next_cursor applies.
	if sessions.lastContentListParams.PageLimit != 2 || sessions.lastContentListParams.PageOffset != 1 {
		t.Errorf("backend params = %+v, want limit/offset 2/1", sessions.lastContentListParams)
	}
}

func TestHandleListAIPrivacyContent_RejectsOversizedQuery(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	req := httptest.NewRequest(http.MethodGet, "/me/ai-privacy/content?q="+strings.Repeat("a", maxAIPrivacySearchLength+1), nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleListAIPrivacyContent(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestHandleListAIPrivacyCFVs_SuperAdminCanViewAllPropagates(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	h.perms = stubPrivacyAdminPerms{super: true}
	user, tn := testUserAndPlatform()

	req := httptest.NewRequest(http.MethodGet, "/me/ai-privacy/custom-field-values", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleListAIPrivacyCustomFieldValues(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	if !sessions.lastCFVListParams.CanViewAll {
		t.Error("CanViewAll = false, want true for super-admin")
	}
}

func TestAIPrivacyQueriesUseInjectedPrimaryReadSurface(t *testing.T) {
	t.Parallel()
	provider := &mockAgentProvider{name: "mock"}
	agent := newTestAgentHandler(t, provider)
	replica := newStubAgentSessions()
	primary := newStubAgentSessions()
	h := NewAgentHTTPHandlers(agent, replica, WithAgentPrivacyReads(primary))
	user, tn := testUserAndPlatform()

	req := httptest.NewRequest(http.MethodGet, "/me/ai-privacy", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleGetAIPrivacy(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	if primary.userExemptReads == 0 || primary.contentListCalls == 0 || primary.cfvListCalls == 0 {
		t.Errorf("primary privacy reads not used: %+v", primary)
	}
	if replica.userExemptReads != 0 || replica.contentListCalls != 0 || replica.cfvListCalls != 0 {
		t.Errorf("replica privacy reads used: user=%d content=%d cfv=%d", replica.userExemptReads, replica.contentListCalls, replica.cfvListCalls)
	}
}

func TestAIPrivacySQLUsesStableOrderingAndCFVTimestamp(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../db/queries/ai_agent.sql")
	if err != nil {
		t.Fatalf("read ai_agent.sql: %v", err)
	}
	querySQL := string(raw)
	if !strings.Contains(querySQL, "ORDER BY created_at DESC, id DESC") {
		t.Error("privacy inventory must use stable created_at ordering")
	}
	if !strings.Contains(querySQL, "SET ai_exempt = @ai_exempt, updated_at = now()") {
		t.Error("CFV exemption mutation must update updated_at")
	}
	if !strings.Contains(querySQL, "JOIN custom_field_values cfv ON cfv.entity_type = oe.entity_type AND cfv.entity_id = oe.entity_id") {
		t.Error("CFV inventory must look up owned entity coordinates directly")
	}
}

func TestHandleAdminSetAIPrivacy_BypassesOwnership(t *testing.T) {
	t.Parallel()
	h, _, contentStore, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()
	otherOwner := randomUUID()
	contentID := randomUUID()
	contentStore.contents[contentID.String()] = gen.GetContentByIDRow{ID: contentID, AuthorID: otherOwner}

	body := bytes.NewBufferString(`{"entity_type":"content","entity_id":"` + contentID.String() + `","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/admin/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleAdminSetAIPrivacy(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("admin status = %d, want 200: %s", w.Code, w.Body.String())
	}

	body = bytes.NewBufferString(`{"entity_type":"content","entity_id":"` + contentID.String() + `","ai_exempt":true}`)
	req = httptest.NewRequest(http.MethodPut, "/me/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w = httptest.NewRecorder()
	h.HandleSetAIPrivacy(w, req)
	if w.Code != http.StatusForbidden {
		t.Errorf("user status = %d, want 403", w.Code)
	}
}

func TestHandleAdminSetAIPrivacy_CFVUnknownParentAllowed(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()
	cfvID := randomUUID()

	body := bytes.NewBufferString(`{"entity_type":"custom_field_value","entity_id":"` + cfvID.String() + `","ai_exempt":true}`)
	req := httptest.NewRequest(http.MethodPut, "/admin/ai-privacy", body)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleAdminSetAIPrivacy(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("admin status = %d, want 200: %s", w.Code, w.Body.String())
	}
}

func TestAIPrivacyCursorRoundTrip(t *testing.T) {
	t.Parallel()
	ts := pgtype.Timestamptz{}
	if err := ts.Scan(time.Date(2026, 3, 4, 5, 6, 7, 123456789, time.UTC)); err != nil {
		t.Fatalf("scan ts: %v", err)
	}
	id := randomUUID()
	encoded := encodeAIPrivacyCursor(ts, id)
	if encoded == "" {
		t.Fatal("empty cursor")
	}
	gotTS, gotID, ok := decodeAIPrivacyCursor(encoded)
	if !ok {
		t.Fatal("decode failed")
	}
	if gotID != id {
		t.Errorf("id = %v, want %v", gotID, id)
	}
	if !gotTS.Time.Equal(ts.Time) {
		t.Errorf("ts = %v, want %v", gotTS.Time, ts.Time)
	}
}

func TestAIPrivacyCursorRejectsGarbage(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"not-base64!!", "aGVsbG8", "MTIzfA=="} {
		if _, _, ok := decodeAIPrivacyCursor(raw); ok {
			t.Errorf("decoded garbage cursor %q", raw)
		}
	}
}

func TestHandleListAIPrivacyContent_InvalidCursor400(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	req := httptest.NewRequest(http.MethodGet, "/me/ai-privacy/content?cursor=garbage!!", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleListAIPrivacyContent(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestHandleListAIPrivacyContent_EmitsNextCursorOnlyWhenMoreRows(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()
	now := pgtype.Timestamptz{}
	_ = now.Scan(time.Now())
	sessions.privacyContent = []gen.ListAIPrivacyContentForUserRow{
		{ID: randomUUID(), Title: "one", CreatedAt: now},
		{ID: randomUUID(), Title: "two", CreatedAt: now},
		{ID: randomUUID(), Title: "three", CreatedAt: now},
	}

	req := httptest.NewRequest(http.MethodGet, "/me/ai-privacy/content?page_size=2", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleListAIPrivacyContent(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data []struct{ Title string } `json:"data"`
		Meta struct {
			NextCursor *string `json:"next_cursor"`
		} `json:"meta"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Data) != 2 {
		t.Fatalf("rows = %d, want 2 (limit+1 probe row must be trimmed)", len(resp.Data))
	}
	if resp.Meta.NextCursor == nil || *resp.Meta.NextCursor == "" {
		t.Fatal("next_cursor missing despite more rows")
	}

	req = httptest.NewRequest(http.MethodGet, "/me/ai-privacy/content?page_size=3", nil)
	req = withAuthContext(req, user, tn)
	w = httptest.NewRecorder()
	h.HandleListAIPrivacyContent(w, req)
	resp.Meta.NextCursor = nil
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Meta.NextCursor != nil {
		t.Errorf("next_cursor = %v, want null when exhausted", *resp.Meta.NextCursor)
	}
}

func TestHandleGetAIPrivacy_IncludeInventoriesFalse(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	req := httptest.NewRequest(http.MethodGet, "/me/ai-privacy?include_inventories=false", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleGetAIPrivacy(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if sessions.contentListCalls != 0 || sessions.cfvListCalls != 0 {
		t.Errorf("inventory queries ran despite include_inventories=false: content=%d cfv=%d",
			sessions.contentListCalls, sessions.cfvListCalls)
	}
}

func TestHandleAdminListAIPrivacyContent_ReturnsOwnerRows(t *testing.T) {
	t.Parallel()
	h, sessions, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()
	sessions.privacyContent = []gen.ListAIPrivacyContentForUserRow{
		{ID: randomUUID(), Title: "other-user-post", AiExempt: true},
	}

	req := httptest.NewRequest(http.MethodGet, "/admin/ai-privacy/content", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleAdminListAIPrivacyContent(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data []struct {
			Title         string `json:"title"`
			OwnerUsername string `json:"owner_username"`
		} `json:"data"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Data) != 1 || resp.Data[0].OwnerUsername != "owner" {
		t.Errorf("unexpected rows: %+v", resp.Data)
	}
}

func TestHandleAdminListAIPrivacyUsers_Shape(t *testing.T) {
	t.Parallel()
	h, _, _, _ := newTestAgentHTTPHandlers(t)
	user, tn := testUserAndPlatform()

	req := httptest.NewRequest(http.MethodGet, "/admin/ai-privacy/users", nil)
	req = withAuthContext(req, user, tn)
	w := httptest.NewRecorder()
	h.HandleAdminListAIPrivacyUsers(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
}
