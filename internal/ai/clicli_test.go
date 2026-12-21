package ai

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
)

// --- extractCliTurnInput ---

func TestExtractCliTurnInput(t *testing.T) {
	t.Parallel()

	system, prompt, preamble := extractCliTurnInput([]ChatMessage{
		{Role: "system", Content: "page context block"},
		{Role: "user", Content: "first question"},
		{Role: "assistant", Content: "first answer"},
		{Role: "user", Content: "second question"},
	})

	if system != "page context block" {
		t.Errorf("system = %q, want the system block", system)
	}
	if prompt != "second question" {
		t.Errorf("prompt = %q, want latest user message only", prompt)
	}
	if !strings.Contains(preamble, "[user] first question") || !strings.Contains(preamble, "[assistant] first answer") {
		t.Errorf("preamble missing earlier exchange: %q", preamble)
	}
	if strings.Contains(preamble, "second question") {
		t.Errorf("preamble must not include the current message: %q", preamble)
	}

	// No user message → empty prompt signals caller error.
	if _, p2, _ := extractCliTurnInput([]ChatMessage{{Role: "system", Content: "s"}}); p2 != "" {
		t.Errorf("system-only input must yield empty prompt, got %q", p2)
	}

	// Single-turn: no preamble.
	if _, _, pre := extractCliTurnInput([]ChatMessage{{Role: "user", Content: "hi"}}); pre != "" {
		t.Errorf("single user message must yield no preamble, got %q", pre)
	}
}

// --- stream parsing ---

func TestParseClaudeStream(t *testing.T) {
	t.Parallel()

	stream := `{"type":"system","subtype":"init","session_id":"sess-abc-123"}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello"}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":" world"}}}
{"type":"assistant","message":{"content":[{"type":"text","text":"ignored duplicate"}]}}
{"type":"result","subtype":"success","is_error":false,"result":"Hello world","session_id":"sess-abc-123","total_cost_usd":0.0,"usage":{"input_tokens":120,"output_tokens":8}}
`
	var deltas []string
	res := parseClaudeStream(strings.NewReader(stream), func(d string) { deltas = append(deltas, d) })

	if strings.Join(deltas, "") != "Hello world" {
		t.Errorf("deltas = %q, want token streaming in order", strings.Join(deltas, ""))
	}
	if res.text != "Hello world" {
		t.Errorf("result text = %q", res.text)
	}
	if res.sessionID != "sess-abc-123" {
		t.Errorf("session id = %q", res.sessionID)
	}
	if res.isError {
		t.Error("successful result misread as error")
	}
	if res.usage.TotalTokens != 128 {
		t.Errorf("usage total = %d, want 128", res.usage.TotalTokens)
	}
}

func TestParseClaudeStreamErrorResult(t *testing.T) {
	t.Parallel()

	stream := `{"type":"result","subtype":"success","is_error":true,"result":"You've hit your session limit — resets at 14:00 UTC","session_id":"s1"}
`
	res := parseClaudeStream(strings.NewReader(stream), nil)
	if !res.isError {
		t.Fatal("is_error result must surface")
	}
	if !strings.Contains(res.errText, "session limit") {
		t.Errorf("errText = %q, want the honest rate-limit message", res.errText)
	}
}

func TestParseClaudeStreamNoiseTolerance(t *testing.T) {
	t.Parallel()

	// Non-JSON lines (stderr leakage, plugin noise) must never be fatal.
	stream := `not json at all
{"type":"result","is_error":false,"result":"done","session_id":"s2"}
`
	res := parseClaudeStream(strings.NewReader(stream), nil)
	if res.text != "done" {
		t.Errorf("text = %q after noise", res.text)
	}
}

// --- argv construction ---

func TestBuildArgvShape(t *testing.T) {
	t.Parallel()

	ws := t.TempDir()
	p := NewCliCliProvider("test", cliKindClaude)
	cfg := cliConfig{
		binaryPath:     "claude",
		workspaceDir:   ws,
		pluginDir:      "/opt/japa-publisher",
		allowedTools:   "mcp__japaconnect, Read",
		permissionMode: "acceptEdits",
	}

	argv, cleanup, err := p.buildArgv(cfg, cliTurnParams{
		prompt:       "the prompt",
		systemPrompt: "context block",
		resumeID:     "sess-9",
		model:        "opus",
	})
	if err != nil {
		t.Fatalf("buildArgv: %v", err)
	}
	defer cleanup()

	joined := strings.Join(argv, " ")
	for _, want := range []string{"-p", "--output-format stream-json", "--verbose", "--include-partial-messages", "--resume sess-9", "--model opus", "--plugin-dir /opt/japa-publisher", "--permission-mode acceptEdits", "mcp__japaconnect,Read"} {
		if !strings.Contains(joined, want) {
			t.Errorf("argv missing %q — got: %s", want, joined)
		}
	}
	// The prompt must NEVER appear in argv — stdin only, ps hygiene.
	if strings.Contains(joined, "the prompt") {
		t.Error("prompt must not travel on argv")
	}
	// System prompt goes through a workspace file, not argv either.
	if strings.Contains(joined, "context block") {
		t.Error("system prompt must not travel on argv")
	}
	var sysFile string
	for i, a := range argv {
		if a == "--append-system-prompt-file" && i+1 < len(argv) {
			sysFile = argv[i+1]
		}
	}
	if sysFile == "" {
		t.Fatal("missing --append-system-prompt-file")
	}
	content, err := os.ReadFile(sysFile)
	if err != nil || string(content) != "context block" {
		t.Errorf("sysfile content = %q err %v", content, err)
	}
	if !strings.HasPrefix(sysFile, ws) {
		t.Errorf("sysfile must live in the workspace, got %s", sysFile)
	}
	cleanup()
	if _, err := os.Stat(sysFile); !os.IsNotExist(err) {
		t.Error("cleanup must remove the sysprompt file")
	}
}

func TestBuildArgvNoPersistence(t *testing.T) {
	t.Parallel()

	p := NewCliCliProvider("test", cliKindClaude)
	argv, cleanup, err := p.buildArgv(cliConfig{workspaceDir: t.TempDir()}, cliTurnParams{prompt: "x", noPersistence: true})
	if err != nil {
		t.Fatalf("buildArgv: %v", err)
	}
	defer cleanup()
	found := false
	for _, a := range argv {
		if a == "--no-session-persistence" {
			found = true
		}
	}
	if !found {
		t.Error("one-shot Send turns must pass --no-session-persistence")
	}
}

// --- fallback isolation ---

type stubProvider struct {
	name    string
	models  []string
	isolate bool
}

func (s *stubProvider) Name() string { return s.name }
func (s *stubProvider) Send(context.Context, Request) (Response, error) {
	return Response{}, fmt.Errorf("stub")
}
func (s *stubProvider) ChatWithTools(context.Context, ChatWithToolsRequest) (ChatWithToolsResponse, error) {
	return ChatWithToolsResponse{}, fmt.Errorf("stub")
}
func (s *stubProvider) VerifyWebhookSignature([]byte, string) error { return nil }
func (s *stubProvider) Models() []ModelInfo {
	out := make([]ModelInfo, len(s.models))
	for i, m := range s.models {
		out[i] = ModelInfo{ID: m}
	}
	return out
}
func (s *stubProvider) FetchModels(context.Context) ([]ModelInfo, error) { return s.Models(), nil }
func (s *stubProvider) FallbackIsolated() bool                           { return s.isolate }

func TestProvidersForModelIsolation(t *testing.T) {
	t.Parallel()

	d := NewDispatcher()
	metered := &stubProvider{name: "metered", models: []string{"gpt-x"}}
	cli := &stubProvider{name: "cli", models: []string{"claude-code"}, isolate: true}
	d.RegisterProvider("chat", metered)
	d.RegisterProvider("chat", cli)

	// 1. cli model requested → ONLY the cli provider, never the metered one.
	got := d.providersForModel("chat", "claude-code")
	if len(got) != 1 || got[0].Name() != "cli" {
		names := []string{}
		for _, p := range got {
			names = append(names, p.Name())
		}
		t.Errorf("cli model chain = %v, want [cli] alone — metered fallback must never serve it", names)
	}

	// 2. metered model requested → cli must NOT be in the chain.
	got = d.providersForModel("chat", "gpt-x")
	for _, p := range got {
		if p.Name() == "cli" {
			t.Error("metered fallback chain must never include the isolated cli provider")
		}
	}

	// 3. no model → cli excluded as well.
	got = d.providersForModel("chat", "")
	for _, p := range got {
		if p.Name() == "cli" {
			t.Error("default chain must never include the isolated cli provider")
		}
	}

	// 4. introspection for the permission gate.
	if !d.ModelServesIsolatedProvider("chat", "claude-code") {
		t.Error("ModelServesIsolatedProvider must report the cli model")
	}
	if d.ModelServesIsolatedProvider("chat", "gpt-x") {
		t.Error("metered model must not report as isolated")
	}
	if d.ModelServesIsolatedProvider("chat", "") {
		t.Error("empty model must not report as isolated")
	}
}

// --- end-to-end against a fake claude binary ---
// The real binary is a deployment gate; the entire subprocess/seam machinery
// is verifiable hermetically with a canned stream-json emitter.

func writeFakeClaude(t *testing.T, dir string) string {
	t.Helper()
	script := `#!/bin/bash
# Fake claude binary — canned stream-json, echoes stdin into the result.
PROMPT=$(cat)
SID="fake-session-$$"
echo "{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"$SID\"}"
echo '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"ans:"}}}'
# Emit the first 40 chars of the prompt as the answer body — proves stdin plumbing.
SNIP=$(echo "$PROMPT" | head -c 40 | tr -d '\n' | sed 's/"/\\"/g')
echo "{\"type\":\"stream_event\",\"event\":{\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"$SNIP\"}}}"
# Resume detection proves argv plumbing.
if [ "$FAKE_CLAUDE_DUMP_ARGV" = "1" ]; then echo "argv: $@" >&2; fi
echo "{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"result\":\"ans:$SNIP\",\"session_id\":\"$SID\",\"total_cost_usd\":0.0,\"usage\":{\"input_tokens\":10,\"output_tokens\":5}}"
`
	path := filepath.Join(dir, "claude")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// cliTestProduction marks the test environment as a production deployment —
// cli turns are production-only by operator invariant, so spawn tests must
// opt in explicitly (which also keeps the gate itself exercised everywhere).
func cliTestProduction(t *testing.T) {
	t.Helper()
	t.Setenv("JC_ENV", "production")
}

// testProviderRowID mints a deterministic valid uuid for wiring provider
// row identity into continuity tests.
func testProviderRowID(b byte) pgtype.UUID {
	var u pgtype.UUID
	for i := range u.Bytes {
		u.Bytes[i] = b
	}
	u.Valid = true
	return u
}

type fakeLinks struct {
	store map[string]gen.UpsertCliSessionLinkRow
}

func (f *fakeLinks) GetCliSessionLink(_ context.Context, arg gen.GetCliSessionLinkParams) (gen.GetCliSessionLinkRow, error) {
	if f.store == nil {
		return gen.GetCliSessionLinkRow{}, fmt.Errorf("not found")
	}
	link, ok := f.store[arg.ConversationID.String()+"|"+arg.ProviderID.String()]
	if !ok {
		return gen.GetCliSessionLinkRow{}, fmt.Errorf("not found")
	}
	return gen.GetCliSessionLinkRow{
		ConversationID: link.ConversationID,
		CliSessionID:   link.CliSessionID,
		ProviderID:     link.ProviderID,
	}, nil
}

func (f *fakeLinks) UpsertCliSessionLink(_ context.Context, arg gen.UpsertCliSessionLinkParams) (gen.UpsertCliSessionLinkRow, error) {
	if f.store == nil {
		f.store = map[string]gen.UpsertCliSessionLinkRow{}
	}
	link := gen.UpsertCliSessionLinkRow{
		ConversationID: arg.ConversationID,
		CliSessionID:   arg.CliSessionID,
		ProviderID:     arg.ProviderID,
	}
	f.store[arg.ConversationID.String()+"|"+arg.ProviderID.String()] = link
	return link, nil
}

func (f *fakeLinks) ListCliSessionLinksByConversation(_ context.Context, id pgtype.UUID) ([]gen.ListCliSessionLinksByConversationRow, error) {
	var out []gen.ListCliSessionLinksByConversationRow
	for k, link := range f.store {
		if strings.HasPrefix(k, id.String()+"|") {
			out = append(out, gen.ListCliSessionLinksByConversationRow{
				ConversationID: link.ConversationID,
				CliSessionID:   link.CliSessionID,
				ProviderID:     link.ProviderID,
			})
		}
	}
	return out, nil
}

func (f *fakeLinks) DeleteCliSessionLink(_ context.Context, id pgtype.UUID) error {
	for k := range f.store {
		if strings.HasPrefix(k, id.String()+"|") {
			delete(f.store, k)
		}
	}
	return nil
}

func TestCliCliEndToEndFakeBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}

	cliTestProduction(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeClaude(t, binDir)

	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.claude_binary_path": bin,
			"agent.cli.workspace_dir":      ws,
			"agent.cli.permission_mode":    "acceptEdits",
		}},
		Links: &fakeLinks{},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-cli", cliKindClaude)
	p.rowID = testProviderRowID(0xaa)
	convID := "11111111-1111-1111-1111-111111111111"

	// --- Turn 1: fresh session, deltas stream, link persisted. ---
	var deltas []string
	resp, err := p.ChatStream(context.Background(), ChatWithToolsRequest{
		Messages: []ChatMessage{
			{Role: "user", Content: "hello agent"},
		},
		Model:          "claude-code",
		ConversationID: convID,
	}, func(d string) { deltas = append(deltas, d) })
	if err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	if !strings.HasPrefix(resp.Content, "ans:") {
		t.Errorf("turn 1 content = %q", resp.Content)
	}
	if len(deltas) == 0 {
		t.Error("token deltas must stream through the sink")
	}
	if resp.Usage.TotalTokens != 15 {
		t.Errorf("usage = %+v, want 15 total", resp.Usage)
	}

	link, err := rt.Links.GetCliSessionLink(context.Background(), gen.GetCliSessionLinkParams{ConversationID: pgtype.UUID{Bytes: [16]byte{0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11}, Valid: true}, ProviderID: testProviderRowID(0xaa)})
	if err != nil || link.CliSessionID == "" {
		t.Fatalf("session link must persist after turn 1: %v %q", err, link.CliSessionID)
	}
	if !strings.HasPrefix(link.CliSessionID, "fake-session-") {
		t.Errorf("linked session = %q", link.CliSessionID)
	}

	// --- Turn 2: --resume carries the persisted session id. ---
	resp2, err := p.ChatStream(context.Background(), ChatWithToolsRequest{
		Messages: []ChatMessage{
			{Role: "user", Content: "first"},
			{Role: "assistant", Content: "ans:first"},
			{Role: "user", Content: "follow up"},
		},
		Model:          "claude-code",
		ConversationID: convID,
	}, nil)
	if err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	// The resume path means NO preamble fold-in: the prompt reaching the
	// subprocess is exactly the latest user message.
	if strings.Contains(resp2.Content, "first") {
		t.Errorf("resumed turn must not fold history into the prompt — content: %q", resp2.Content)
	}

	// --- Send: one-shot generation path. ---
	genResp, err := p.Send(context.Background(), Request{
		Category: "content_generation",
		Payload:  map[string]any{"prompt": "write a guide intro"},
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	text, _ := genResp.Raw["text"].(string)
	if !strings.HasPrefix(text, "ans:") {
		t.Errorf("send raw text = %q", text)
	}

	// --- Send with voice_prompt: the persona voice composes ahead of the
	// prompt exactly as the metered providers inject it (ADR-114 parity).
	voiceResp, err := p.Send(context.Background(), Request{
		Category: "content_generation",
		Payload: map[string]any{
			"prompt":       "write a guide intro",
			"voice_prompt": "voicepersona-of-test",
		},
	})
	if err != nil {
		t.Fatalf("send with voice: %v", err)
	}
	voiceText, _ := voiceResp.Raw["text"].(string)
	if !strings.HasPrefix(voiceText, "ans:voicepersona-of-test") {
		t.Errorf("voice prompt must compose ahead of the user prompt — raw text = %q", voiceText)
	}
}

type mapSettings struct {
	vals map[string]string
}

func (m *mapSettings) GetStringOr(_ context.Context, key, fallback string) string {
	if v, ok := m.vals[key]; ok {
		return v
	}
	return fallback
}
func (m *mapSettings) GetIntOr(_ context.Context, key string, fallback int) int {
	if v, ok := m.vals[key]; ok {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}
func (m *mapSettings) GetFloatOr(_ context.Context, key string, fallback float64) float64 {
	if v, ok := m.vals[key]; ok {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return fallback
}
func (m *mapSettings) GetBoolOr(_ context.Context, key string, fallback bool) bool {
	if v, ok := m.vals[key]; ok {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}

var _ = time.Now // keep time import if unused in future edits

// ---------------------------------------------------------------------------
// codex stream parsing
// ---------------------------------------------------------------------------

func TestParseCodexStream(t *testing.T) {
	stream := `{"type":"thread.started","thread_id":"thread-abc"}
{"type":"turn.started"}
{"type":"item.started","item":{"id":"item_1","type":"command_execution","status":"in_progress"}}
{"type":"item.completed","item":{"id":"item_2","type":"agent_message","text":"Checking the wiki structure now."}}
{"type":"item.completed","item":{"id":"item_3","type":"agent_message","text":"Done — the guide is drafted."}}
{"type":"turn.completed","usage":{"input_tokens":24763,"output_tokens":122}}
`
	var deltas []string
	res := parseCodexStream(strings.NewReader(stream), func(d string) { deltas = append(deltas, d) })

	if res.isError {
		t.Fatalf("clean stream must not error: %q", res.errText)
	}
	if res.sessionID != "thread-abc" {
		t.Errorf("session = %q, want thread-abc", res.sessionID)
	}
	// Final text is the LAST agent_message — the answer, not the narration.
	if res.text != "Done — the guide is drafted." {
		t.Errorf("final text = %q", res.text)
	}
	if len(deltas) != 2 {
		t.Errorf("coarse deltas = %d, want 2 (one per completed agent_message)", len(deltas))
	}
	if res.usage.TotalTokens != 24885 {
		t.Errorf("usage = %+v", res.usage)
	}
}

func TestParseCodexStreamFailure(t *testing.T) {
	// Documented failure shape: repeated error events then turn.failed.
	stream := `{"type":"thread.started","thread_id":"t-1"}
{"type":"turn.started"}
{"type":"error","message":"Reconnecting... 2/5"}
{"type":"turn.failed","error":{"message":"unexpected status 401 Unauthorized"}}
`
	res := parseCodexStream(strings.NewReader(stream), nil)
	if !res.isError {
		t.Fatal("turn.failed must surface as error")
	}
	if !strings.Contains(res.errText, "401") {
		t.Errorf("errText = %q", res.errText)
	}
}

func TestParseCodexStreamIncompleteIsError(t *testing.T) {
	// Stream dying mid-turn (no turn.completed) is a failure even with
	// partial narration — the answer never committed.
	stream := `{"type":"thread.started","thread_id":"t-2"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"i1","type":"agent_message","text":"partial narration"}}
`
	res := parseCodexStream(strings.NewReader(stream), nil)
	if !res.isError {
		t.Fatal("incomplete stream must error")
	}
	if res.text != "" {
		t.Errorf("partial narration must not become the response: %q", res.text)
	}
}

// ---------------------------------------------------------------------------
// devin output parsing — plain text passthrough
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// per-kind argv shapes
// ---------------------------------------------------------------------------

func TestBuildCodexArgv(t *testing.T) {
	p := NewCliCliProvider("test", cliKindCodex)
	argv, cleanup, err := p.buildArgv(cliConfig{workspaceDir: t.TempDir(), codexNetworkAccess: true}, cliTurnParams{
		prompt: "x", resumeID: "thread-9", model: "gpt-5",
	})
	defer cleanup()
	if err != nil {
		t.Fatalf("buildArgv: %v", err)
	}
	joined := strings.Join(argv, " ")
	for _, want := range []string{
		"exec", "resume thread-9", "--json", "--sandbox workspace-write",
		"--skip-git-repo-check",
		"sandbox_workspace_write.network_access=true", "--model gpt-5",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("codex argv missing %q: %v", want, argv)
		}
	}
	// Prompt rides stdin — "-" must be the final positional.
	if argv[len(argv)-1] != "-" {
		t.Errorf("final positional must be stdin marker: %v", argv)
	}
}

func TestBuildCodexArgvEphemeral(t *testing.T) {
	p := NewCliCliProvider("test", cliKindCodex)
	argv, cleanup, err := p.buildArgv(cliConfig{workspaceDir: t.TempDir()}, cliTurnParams{
		prompt: "x", noPersistence: true,
	})
	defer cleanup()
	if err != nil {
		t.Fatalf("buildArgv: %v", err)
	}
	found := false
	for _, a := range argv {
		if a == "--ephemeral" {
			found = true
		}
	}
	if !found {
		t.Errorf("one-shot turns must pass --ephemeral: %v", argv)
	}
	// No resume on a fresh turn.
	for i, a := range argv {
		if a == "resume" && i > 0 {
			t.Errorf("fresh turn must not resume: %v", argv)
		}
	}
}

// ---------------------------------------------------------------------------
// promptForKind — context folding for kinds without a system channel
// ---------------------------------------------------------------------------

func TestPromptForKind(t *testing.T) {
	// Claude keeps prompt and system channels separate.
	if got := promptForKind(cliKindClaude, "sys", "hi"); got != "hi" {
		t.Errorf("claude prompt must stay pure: %q", got)
	}
	// Codex folds system context into the body with attribution delimiters.
	got := promptForKind(cliKindCodex, "page: /studio/1", "publish this")
	if !strings.Contains(got, "page: /studio/1") || !strings.Contains(got, "publish this") {
		t.Errorf("codex fold incomplete: %q", got)
	}
	if !strings.Contains(got, "Platform context") {
		t.Errorf("fold must carry attribution framing: %q", got)
	}
	// Empty system is a no-op for every kind.
	if got := promptForKind(cliKindDevin, "", "hi"); got != "hi" {
		t.Errorf("empty system must not decorate: %q", got)
	}
}

// ---------------------------------------------------------------------------
// fake binaries + end-to-end per kind
// ---------------------------------------------------------------------------

func writeFakeCodex(t *testing.T, dir string) string {
	t.Helper()
	script := `#!/bin/bash
# Fake codex binary — canned --json event stream, echoes stdin.
PROMPT=$(cat)
TID="fake-thread-$$"
echo "{\"type\":\"thread.started\",\"thread_id\":\"$TID\"}"
echo '{"type":"turn.started"}'
SNIP=$(echo "$PROMPT" | head -c 40 | tr -d '\n' | sed 's/"/\\"/g')
echo "{\"type\":\"item.completed\",\"item\":{\"id\":\"i1\",\"type\":\"agent_message\",\"text\":\"codex-ans:$SNIP\"}}"
echo '{"type":"turn.completed","usage":{"input_tokens":100,"output_tokens":20}}'
`
	path := filepath.Join(dir, "codex")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeFakeDevin(t *testing.T, dir string) string {
	t.Helper()
	script := `#!/bin/bash
# Fake devin binary — ACP-speaking (JSON-RPC over stdio) since the print-mode
# retirement. Emulates three surface areas:
#   - legacy maintenance commands: "ls --format json" / "rm" (purge paths)
#   - the ACP session lifecycle: initialize / session/new / session/load /
#     session/prompt / session/delete
#   - every inbound request line is appended to acp-requests.jsonl in the
#     binary's dir so tests assert protocol shape precisely (which session
#     id was loaded, whether delete ran) rather than parsing answer text.
# Behavior keys off prompt content for failure shaping:
#   "TRIGGER-NOOUTPUT" → prompt resolves with usage but zero chunks.
if [ "$1" = "rm" ]; then
  echo "rm $2" >> "` + dir + `/devin-rm.log"
  exit 0
fi
if [ "$1" = "ls" ]; then
  echo '[{"id":"fake-devin-session","working_directory":"."}]'
  exit 0
fi
while IFS= read -r line; do
  case "$line" in *'"method"'*) echo "$line" >> "` + dir + `/acp-requests.jsonl";; esac
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p' | head -1)
  method=$(printf '%s' "$line" | sed -n 's/.*"method":"\([^"]*\)".*/\1/p' | head -1)
  [ -z "$id" ] && continue
  case "$method" in
    initialize)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}\n' "$id"
      ;;
    session/new)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"fake-acp-session"}}\n' "$id"
      ;;
    session/load)
      sid=$(printf '%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p' | head -1)
      if [ "$sid" = "sess-gone" ]; then
        printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32016,"message":"Session not found","data":{"cognition.ai/errorKind":"session_not_found","cognition.ai/retryable":false}}}\n' "$id"
      else
        printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      fi
      ;;
    session/prompt)
      snip=$(printf '%s' "$line" | sed -n 's/.*"text":"\([^"]\{1,60\}\).*/\1/p' | head -1)
      case "$snip" in
        TRIGGER-NOOUTPUT*)
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","usage":{"totalTokens":10,"inputTokens":9,"outputTokens":1}}}\n' "$id"
          ;;
        *)
          printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fake-acp-session","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"devin-ans:"}}}}\n'
          printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fake-acp-session","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"%s"}}}}\n' "$snip"
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","usage":{"totalTokens":120,"inputTokens":100,"outputTokens":20}}}\n' "$id"
          ;;
      esac
      ;;
    session/delete)
      sid=$(printf '%s' "$line" | sed -n 's/.*"sessionId":"\([^"]*\)".*/\1/p' | head -1)
      echo "delete $sid" >> "` + dir + `/devin-delete.log"
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *)
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"unknown method"}}\n' "$id"
      ;;
  esac
done
`
	path := filepath.Join(dir, "devin")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// One-shot devin turns (generation/extraction) must not pile up vendor
// sessions: the turn runs in a scratch dir, the session is purged, and the
// dir is removed when the turn ends.
func TestDevinOneShotScratchIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}

	cliTestProduction(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeDevin(t, binDir)

	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.devin_binary_path": bin,
			"agent.cli.workspace_dir":     ws,
		}},
		Links: &fakeLinks{},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-devin", cliKindDevin)
	resp, err := p.Send(context.Background(), Request{
		Category: "content_generation",
		Payload:  map[string]any{"prompt": "write a guide intro"},
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	text, _ := resp.Raw["text"].(string)
	if !strings.HasPrefix(text, "devin-ans:") {
		t.Errorf("one-shot text = %q", text)
	}

	// No scratch dir may survive the turn.
	scratchLeftovers, _ := filepath.Glob(filepath.Join(ws, "scratch-*"))
	if len(scratchLeftovers) != 0 {
		t.Errorf("scratch dirs must be removed after the turn: %v", scratchLeftovers)
	}
	// The turn's session must have been deleted natively in-turn — the ACP
	// transport knows the id explicitly, no enumeration needed.
	delLog, _ := os.ReadFile(filepath.Join(binDir, "devin-delete.log"))
	if !strings.Contains(string(delLog), "delete fake-acp-session") {
		t.Errorf("one-shot session must be deleted in-turn — delete log: %q", delLog)
	}
	// And no session link row may exist — one-shots have no conversation.
	if links, _ := rt.Links.ListCliSessionLinksByConversation(context.Background(), pgtype.UUID{}); len(links) != 0 {
		t.Errorf("one-shot turns must never write links: %d found", len(links))
	}
}

// The concurrency gauge expire must outlive the turn ceiling — a fixed
// short TTL kills the key mid-turn and silently undercounts the cap.
func TestCliGaugeExpireOutlivesTurnCeiling(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}

	cliTestProduction(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeDevin(t, binDir)

	gauge := &spyGauge{}
	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.devin_binary_path": bin,
			"agent.cli.workspace_dir":     ws,
		}},
		Links: &fakeLinks{},
		Gauge: gauge,
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-devin", cliKindDevin)
	if _, err := p.Send(context.Background(), Request{
		Category: "content_generation",
		Payload:  map[string]any{"prompt": "hi"},
	}); err != nil {
		t.Fatalf("send: %v", err)
	}

	// Default ceiling is 1800s; the expire must be ceiling + margin, not
	// the historical fixed 10 minutes that died mid-turn.
	if gauge.lastTTL < 1800*time.Second {
		t.Errorf("gauge expire ttl = %v — must outlive the 1800s turn ceiling", gauge.lastTTL)
	}
}

// Production-only invariant: cli turns refuse to execute outside
// JC_ENV=production — dev/staging must never burn subscription windows or
// read the private corpus. The escape hatch is operator-explicit.
func TestCliProductionOnlyGate(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeDevin(t, binDir)

	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.devin_binary_path": bin,
			"agent.cli.workspace_dir":     ws,
		}},
		Links: &fakeLinks{},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-devin", cliKindDevin)
	send := func() error {
		_, err := p.Send(context.Background(), Request{
			Category: "content_generation",
			Payload:  map[string]any{"prompt": "hi"},
		})
		return err
	}

	// Unset JC_ENV fails closed — an unconfigured deployment is not production.
	t.Setenv("JC_ENV", "")
	if err := send(); err == nil || !strings.Contains(err.Error(), "production-only") {
		t.Errorf("unset JC_ENV must refuse cli execution: %v", err)
	}
	t.Setenv("JC_ENV", "development")
	if err := send(); err == nil || !strings.Contains(err.Error(), "production-only") {
		t.Errorf("development must refuse cli execution: %v", err)
	}
	t.Setenv("JC_ENV", "staging")
	if err := send(); err == nil {
		t.Errorf("staging must refuse cli execution: %v", err)
	}
	t.Setenv("JC_ENV", "production")
	if err := send(); err != nil {
		t.Errorf("production must execute: %v", err)
	}
}

// Subprocess environment hygiene: the agent turn must NOT inherit the API
// process's secret surface — only the allowlisted basics, the deliberate
// MCP credential, and vendor CLI namespaces cross.
func TestCliSubprocessEnvSanitized(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://secret")
	t.Setenv("JWT_SECRET", "secret")
	t.Setenv("SMTP_PASSWORD", "secret")
	t.Setenv("JC_MCP_API_KEY", "jc_test_deliberate")
	t.Setenv("DEVIN_AUTH_TOKEN", "vendor-cli-config")
	t.Setenv("PATH", "/usr/bin")

	env := cliSubprocessEnv()
	joined := strings.Join(env, "\n")
	for _, banned := range []string{"DATABASE_URL", "JWT_SECRET", "SMTP_PASSWORD"} {
		if strings.Contains(joined, banned) {
			t.Errorf("%s must never cross into agent subprocesses", banned)
		}
	}
	for _, wanted := range []string{"JC_MCP_API_KEY", "DEVIN_AUTH_TOKEN", "PATH"} {
		if !strings.Contains(joined, wanted) {
			t.Errorf("%s is legitimately needed and must survive the allowlist", wanted)
		}
	}
}

// Strict exit handling: a devin turn that writes partial stdout and then
// dies non-zero must FAIL — the partial text is never a presentable
// answer. Verified vendor shape: runtime errors exit non-zero with empty
// stdout; partial output means a dead mid-flight turn.
func TestDevinACPProcessDeathMidTurn(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}

	cliTestProduction(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	// A binary that dies instantly without answering anything: the ACP
	// transport must surface process death as a turn error, never as a
	// silent empty answer.
	script := `#!/bin/bash
echo 'Error: died mid-turn' >&2
exit 1
`
	bin := filepath.Join(binDir, "devin")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.devin_binary_path": bin,
			"agent.cli.workspace_dir":     ws,
		}},
		Links: &fakeLinks{},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-devin", cliKindDevin)
	_, err := p.Send(context.Background(), Request{
		Category: "content_generation",
		Payload:  map[string]any{"prompt": "hi"},
	})
	if err == nil {
		t.Fatal("a dead-before-answer devin acp process must fail the turn")
	}
}

// A prompt resolving with usage but zero content chunks is never a
// presentable answer — the transport fails it honestly.
func TestDevinACPSilentTurnIsError(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}

	cliTestProduction(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeDevin(t, binDir)

	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.devin_binary_path": bin,
			"agent.cli.workspace_dir":     ws,
		}},
		Links: &fakeLinks{},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-devin", cliKindDevin)
	_, err := p.Send(context.Background(), Request{
		Category: "content_generation",
		Payload:  map[string]any{"prompt": "TRIGGER-NOOUTPUT silently"},
	})
	if err == nil {
		t.Fatal("a usage-bearing but contentless turn must fail")
	}
	if !strings.Contains(err.Error(), "no output") {
		t.Errorf("error must name the silence: %v", err)
	}
}

type spyGauge struct {
	lastTTL time.Duration
}

func (g *spyGauge) Incr(_ context.Context, _ string) (int64, error) { return 1, nil }
func (g *spyGauge) Decr(_ context.Context, _ string) (int64, error) { return 0, nil }
func (g *spyGauge) Expire(_ context.Context, _ string, ttl time.Duration) error {
	g.lastTTL = ttl
	return nil
}

func TestCodexCliEndToEndFakeBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}

	cliTestProduction(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeCodex(t, binDir)

	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.codex_binary_path": bin,
			"agent.cli.workspace_dir":     ws,
		}},
		Links: &fakeLinks{},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-codex", cliKindCodex)
	p.rowID = testProviderRowID(0xbb)
	convID := "22222222-2222-2222-2222-222222222222"

	resp, err := p.ChatStream(context.Background(), ChatWithToolsRequest{
		Messages: []ChatMessage{
			{Role: "system", Content: "page context here"},
			{Role: "user", Content: "hello codex"},
		},
		Model:          "codex-cli",
		ConversationID: convID,
	}, nil)
	if err != nil {
		t.Fatalf("codex turn: %v", err)
	}
	if !strings.HasPrefix(resp.Content, "codex-ans:") {
		t.Errorf("content = %q", resp.Content)
	}
	// System context must have folded INTO the stdin prompt (visible in the
	// echoed answer snippet) — codex has no separate channel.
	if !strings.Contains(resp.Content, "Platform context") && !strings.Contains(resp.Content, "page context") {
		t.Errorf("context fold missing from codex prompt: %q", resp.Content)
	}
	if resp.Usage.TotalTokens != 120 {
		t.Errorf("usage = %+v, want 120", resp.Usage)
	}

	// Thread id must persist for the next turn.
	link, err := rt.Links.GetCliSessionLink(context.Background(), gen.GetCliSessionLinkParams{ConversationID: pgtype.UUID{Bytes: [16]byte{0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22, 0x22}, Valid: true}, ProviderID: testProviderRowID(0xbb)})
	if err != nil || !strings.HasPrefix(link.CliSessionID, "fake-thread-") {
		t.Fatalf("codex thread link must persist: %v %q", err, link.CliSessionID)
	}
}

func TestDevinCliEndToEndFakeBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}

	cliTestProduction(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeDevin(t, binDir)

	knowledgeDir := t.TempDir()
	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.devin_binary_path": bin,
			"agent.cli.workspace_dir":     ws,
			"agent.cli.knowledge_dir":     knowledgeDir,
		}},
		Links: &fakeLinks{},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-devin", cliKindDevin)
	p.rowID = testProviderRowID(0xcc)
	convID := "33333333-3333-3333-3333-333333333333"
	convUUID := pgtype.UUID{Bytes: [16]byte{0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33, 0x33}, Valid: true}

	// --- Turn 1: no link yet — fresh chain, preamble folds the windowed
	// history into the first turn so the new chain starts with context. ---
	resp, err := p.ChatStream(context.Background(), ChatWithToolsRequest{
		Messages: []ChatMessage{
			{Role: "user", Content: "first"},
			{Role: "assistant", Content: "ans:first"},
			{Role: "user", Content: "publish the guide"},
		},
		Model:          "devin-cli",
		ConversationID: convID,
	}, nil)
	if err != nil {
		t.Fatalf("devin turn 1: %v", err)
	}
	if !strings.HasPrefix(resp.Content, "devin-ans:") {
		t.Errorf("turn 1 answer malformed: %q", resp.Content)
	}
	if !strings.Contains(resp.Content, "Earlier in this conversation") {
		t.Errorf("first turn must fold the history preamble: %q", resp.Content)
	}
	// The ACP prompt response carries authoritative usage — the print-era
	// blindness is over. The fake reports 100/20/120.
	if resp.Usage.TotalTokens != 120 || resp.Usage.PromptTokens != 100 || resp.Usage.CompletionTokens != 20 {
		t.Errorf("usage must flow from the acp prompt response: %+v", resp.Usage)
	}

	// Per-conversation directory created under the workspace root.
	convDir := filepath.Join(ws, "conversations", convID, testProviderRowID(0xcc).String())
	if st, err := os.Stat(convDir); err != nil || !st.IsDir() {
		t.Errorf("conversation workspace must exist at %q: %v", convDir, err)
	}
	// Prompt files must be cleaned up after the turn — the dir may hold only
	// the seeded orientation files and the knowledge symlink.
	if entries, _ := os.ReadDir(convDir); len(entries) != 0 {
		allowed := map[string]bool{"CLAUDE.md": true, "AGENTS.md": true, "knowledge": true}
		for _, e := range entries {
			if !allowed[e.Name()] {
				t.Errorf("unexpected artifact in conv dir: %q — prompt files must be cleaned up", e.Name())
			}
		}
	}
	// Grounding artifacts: orientation files + knowledge symlink.
	for _, name := range []string{"CLAUDE.md", "AGENTS.md"} {
		if _, err := os.Stat(filepath.Join(convDir, name)); err != nil {
			t.Errorf("orientation %s must seed the conv dir: %v", name, err)
		}
	}
	knowledgeLink := filepath.Join(convDir, "knowledge")
	linkTarget, err := os.Readlink(knowledgeLink)
	if err != nil {
		t.Errorf("knowledge symlink must exist in conv dir: %v", err)
	} else if linkTarget != knowledgeDir {
		t.Errorf("knowledge symlink target = %q, want the corpus root OUTSIDE the workspace", linkTarget)
	}

	// Link persisted — the session id the ACP session/new response itself
	// returned, no post-turn discovery involved.
	link, err := rt.Links.GetCliSessionLink(context.Background(), gen.GetCliSessionLinkParams{ConversationID: convUUID, ProviderID: testProviderRowID(0xcc)})
	if err != nil || link.CliSessionID == "" {
		t.Fatalf("devin chain link must persist after turn 1: %v %q", err, link.CliSessionID)
	}
	if link.CliSessionID != "fake-acp-session" {
		t.Errorf("link id = %q, want the session/new id", link.CliSessionID)
	}
	// Protocol shape so far: exactly one session/new, zero session/load —
	// a fresh chain by explicit construction, not cwd inference.
	log1, _ := os.ReadFile(filepath.Join(binDir, "acp-requests.jsonl"))
	if !strings.Contains(string(log1), `"method":"session/new"`) {
		t.Errorf("turn 1 must create a new session — log: %q", log1)
	}
	if strings.Contains(string(log1), `"method":"session/load"`) {
		t.Errorf("turn 1 must never load — no chain exists yet — log: %q", log1)
	}

	// --- Turn 2: link present — `-c` continuation, NO preamble fold: the
	// chain itself carries the memory now. ---
	resp2, err := p.ChatStream(context.Background(), ChatWithToolsRequest{
		Messages: []ChatMessage{
			{Role: "user", Content: "first"},
			{Role: "assistant", Content: "ans:first"},
			{Role: "user", Content: "follow up now"},
		},
		Model:          "devin-cli",
		ConversationID: convID,
	}, nil)
	if err != nil {
		t.Fatalf("devin turn 2: %v", err)
	}
	if !strings.HasPrefix(resp2.Content, "devin-ans:") {
		t.Errorf("turn 2 answer malformed: %q", resp2.Content)
	}
	if strings.Contains(resp2.Content, "Earlier in this conversation") {
		t.Errorf("continued turn must not fold the preamble — the chain has the memory: %q", resp2.Content)
	}
	// Continuity is now EXPLICIT: turn 2 must session/load the exact id
	// turn 1 stored — the ACP migration's core upgrade over cwd inference.
	log2, _ := os.ReadFile(filepath.Join(binDir, "acp-requests.jsonl"))
	if !strings.Contains(string(log2), `"method":"session/load"`) || !strings.Contains(string(log2), "fake-acp-session") {
		t.Errorf("turn 2 must session/load the stored chain id — log: %q", log2)
	}
}

// Round-trip restoration: links are per (conversation, provider row), so
// switching kinds mid-conversation writes a PARALLEL row rather than
// destroying the first chain — switching back resumes the original vendor
// session. Regression cover for migration 001360 semantics.
func TestCliCliSessionLinkRoundTripRestore(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}

	cliTestProduction(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeClaude(t, binDir)

	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.claude_binary_path": bin,
			"agent.cli.workspace_dir":      ws,
			"agent.cli.permission_mode":    "acceptEdits",
		}},
		Links: &fakeLinks{},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	// Two provider rows of the same kind stand in for the kind-switch shape —
	// the per-row keying is what matters, and same-kind rows exercise it
	// without needing a second fake binary flavor.
	rowA := NewCliCliProvider("row-a", cliKindClaude)
	rowA.rowID = testProviderRowID(0xa1)
	rowB := NewCliCliProvider("row-b", cliKindClaude)
	rowB.rowID = testProviderRowID(0xb1)
	convID := "55555555-5555-5555-5555-555555555555"
	convUUID := pgtype.UUID{Bytes: [16]byte{0x55, 0x55, 0x55, 0x55, 0x55, 0x55, 0x55, 0x55, 0x55, 0x55, 0x55, 0x55, 0x55, 0x55, 0x55, 0x55}, Valid: true}

	turn := func(p *CliCliProvider) string {
		t.Helper()
		resp, err := p.ChatStream(context.Background(), ChatWithToolsRequest{
			Messages: []ChatMessage{
				{Role: "user", Content: "earlier"},
				{Role: "assistant", Content: "ans:earlier"},
				{Role: "user", Content: "latest message here"},
			},
			Model:          "claude-code",
			ConversationID: convID,
		}, nil)
		if err != nil {
			t.Fatalf("turn: %v", err)
		}
		return resp.Content
	}

	// Turn 1 on row A: fresh chain (bare message echo, preamble folded).
	c1 := turn(rowA)
	linkA1, err := rt.Links.GetCliSessionLink(context.Background(), gen.GetCliSessionLinkParams{ConversationID: convUUID, ProviderID: testProviderRowID(0xa1)})
	if err != nil || !strings.HasPrefix(linkA1.CliSessionID, "fake-session-") {
		t.Fatalf("row A chain must persist: %v %q", err, linkA1.CliSessionID)
	}
	sessionA := linkA1.CliSessionID

	// Turn 2 on row B: its own fresh chain — row A's link untouched.
	_ = turn(rowB)
	linkA2, err := rt.Links.GetCliSessionLink(context.Background(), gen.GetCliSessionLinkParams{ConversationID: convUUID, ProviderID: testProviderRowID(0xa1)})
	if err != nil {
		t.Fatalf("row A link must survive row B's turn: %v", err)
	}
	if linkA2.CliSessionID != sessionA {
		t.Errorf("row B's turn must not overwrite row A's chain: %q vs %q", linkA2.CliSessionID, sessionA)
	}
	linkB, err := rt.Links.GetCliSessionLink(context.Background(), gen.GetCliSessionLinkParams{ConversationID: convUUID, ProviderID: testProviderRowID(0xb1)})
	if err != nil || !strings.HasPrefix(linkB.CliSessionID, "fake-session-") {
		t.Fatalf("row B chain must persist in parallel: %v %q", err, linkB.CliSessionID)
	}

	// Turn 3 back on row A: resumes A's ORIGINAL session — the round-trip
	// restoration. The fake binary emits a fresh fake-session-$$ per spawn;
	// resume shape is proven by the absence of the preamble fold: the prompt
	// reaching the subprocess is the bare latest message, not history.
	c3 := turn(rowA)
	if strings.Contains(c3, "Earlier in this conversation") {
		t.Errorf("round-trip turn must resume, not fold preamble: %q", c3)
	}
	linkA3, err := rt.Links.GetCliSessionLink(context.Background(), gen.GetCliSessionLinkParams{ConversationID: convUUID, ProviderID: testProviderRowID(0xa1)})
	if err != nil {
		t.Fatal(err)
	}
	// The link still names a session in row A's chain — continuity survived
	// the round trip structurally.
	if !strings.HasPrefix(linkA3.CliSessionID, "fake-session-") {
		t.Errorf("row A chain link after round trip: %q", linkA3.CliSessionID)
	}
	_ = c1
}

// --- conversation turn lock + cleanup ---

type fakeTurnLock struct {
	held map[string]bool
}

func (f *fakeTurnLock) Acquire(_ context.Context, key string, _ time.Duration) (bool, error) {
	if f.held == nil {
		f.held = map[string]bool{}
	}
	if f.held[key] {
		return false, nil
	}
	f.held[key] = true
	return true, nil
}

func (f *fakeTurnLock) Release(_ context.Context, key string) error {
	delete(f.held, key)
	return nil
}

// Concurrent turns of one conversation must not both run: the second fails
// fast with an honest error rather than branching the vendor-side chain.
func TestCliCliTurnLockContention(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}

	cliTestProduction(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeClaude(t, binDir)

	lock := &fakeTurnLock{}
	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.claude_binary_path": bin,
			"agent.cli.workspace_dir":      ws,
			"agent.cli.permission_mode":    "acceptEdits",
		}},
		Links:    &fakeLinks{},
		TurnLock: lock,
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-cli", cliKindClaude)
	convID := "66666666-6666-6666-6666-666666666666"
	lockKey := "jc:clicli:convturn:" + convID

	req := ChatWithToolsRequest{
		Messages:       []ChatMessage{{Role: "user", Content: "hello"}},
		Model:          "claude-code",
		ConversationID: convID,
	}

	// Simulate an in-flight turn holding the lock.
	if ok, _ := lock.Acquire(context.Background(), lockKey, time.Minute); !ok {
		t.Fatal("pre-acquire must succeed")
	}
	if _, err := p.ChatStream(context.Background(), req, nil); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Errorf("contended turn must fail fast honestly, got: %v", err)
	}

	// Lock released → the turn runs; and after it completes the lock is free
	// again (release happened even on the success path).
	lock.Release(context.Background(), lockKey)
	if _, err := p.ChatStream(context.Background(), req, nil); err != nil {
		t.Fatalf("uncontended turn: %v", err)
	}
	if lock.held[lockKey] {
		t.Error("turn completion must release the conversation lock")
	}
}

// Conversation deletion cascade: link rows and the devin workspace dir go
// with the conversation.
func TestCleanupCliConversation(t *testing.T) {
	ws := t.TempDir()

	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.workspace_dir":     ws,
			"agent.cli.devin_binary_path": "/nonexistent-devin",
		}},
		Links: &fakeLinks{},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	convUUID := pgtype.UUID{Bytes: [16]byte{0x77, 0x77, 0x77, 0x77, 0x77, 0x77, 0x77, 0x77, 0x77, 0x77, 0x77, 0x77, 0x77, 0x77, 0x77, 0x77}, Valid: true}
	convID := convUUID.String()

	// Seed: parallel per-provider links + a devin conversation workspace.
	for _, row := range []pgtype.UUID{testProviderRowID(0x71), testProviderRowID(0x72)} {
		if _, err := rt.Links.UpsertCliSessionLink(context.Background(), gen.UpsertCliSessionLinkParams{
			ConversationID: convUUID, CliSessionID: "sess", ProviderID: row,
		}); err != nil {
			t.Fatal(err)
		}
	}
	convDir := filepath.Join(ws, "conversations", convID, testProviderRowID(0xcc).String())
	if err := os.MkdirAll(convDir, 0o755); err != nil {
		t.Fatal(err)
	}

	CleanupCliConversation(context.Background(), convID)

	for _, row := range []pgtype.UUID{testProviderRowID(0x71), testProviderRowID(0x72)} {
		if _, err := rt.Links.GetCliSessionLink(context.Background(), gen.GetCliSessionLinkParams{ConversationID: convUUID, ProviderID: row}); err == nil {
			t.Errorf("link for %v must be deleted", row)
		}
	}
	if _, err := os.Stat(convDir); !os.IsNotExist(err) {
		t.Errorf("conversation workspace must be removed, stat err: %v", err)
	}
}

// Vendor-session-gone fallback: a continued turn that fails with the
// missing-session shape must retry once as a fresh chain with the history
// preamble folded — continuity degrades to the window instead of dying.
func TestDevinCliSessionGoneFallback(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}

	cliTestProduction(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeDevin(t, binDir)

	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.devin_binary_path": bin,
			"agent.cli.workspace_dir":     ws,
		}},
		Links: &fakeLinks{},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-devin", cliKindDevin)
	p.rowID = testProviderRowID(0xdd)
	convUUID := pgtype.UUID{Bytes: [16]byte{0x88, 0x88, 0x88, 0x88, 0x88, 0x88, 0x88, 0x88, 0x88, 0x88, 0x88, 0x88, 0x88, 0x88, 0x88, 0x88}, Valid: true}
	convID := convUUID.String()

	// Seed an established chain link whose vendor side has been purged —
	// the fake answers session/load("sess-gone") with the verified
	// structured not-found shape (code -32016, kind session_not_found).
	if _, err := rt.Links.UpsertCliSessionLink(context.Background(), gen.UpsertCliSessionLinkParams{
		ConversationID: convUUID, CliSessionID: "sess-gone", ProviderID: testProviderRowID(0xdd),
	}); err != nil {
		t.Fatal(err)
	}

	resp, err := p.ChatStream(context.Background(), ChatWithToolsRequest{
		Messages: []ChatMessage{
			{Role: "user", Content: "earlier question"},
			{Role: "assistant", Content: "earlier answer"},
			{Role: "user", Content: "are you still there"},
		},
		Model:          "devin-cli",
		ConversationID: convID,
	}, nil)
	if err != nil {
		t.Fatalf("fallback must rescue the turn, got error: %v", err)
	}
	if !strings.Contains(resp.Content, "Earlier in this conversation") {
		t.Errorf("fallback turn must fold the history preamble: %q", resp.Content)
	}

	// Protocol shape: the first process attempted session/load(sess-gone);
	// the retry created a fresh session instead.
	log, _ := os.ReadFile(filepath.Join(binDir, "acp-requests.jsonl"))
	lines := strings.Split(strings.TrimSpace(string(log)), "\n")
	sawLoadGone, sawNew := false, false
	for _, l := range lines {
		if strings.Contains(l, `"method":"session/load"`) && strings.Contains(l, "sess-gone") {
			sawLoadGone = true
		}
		if strings.Contains(l, `"method":"session/new"`) {
			sawNew = true
		}
	}
	if !sawLoadGone {
		t.Errorf("first attempt must session/load the stored id — log: %q", log)
	}
	if !sawNew {
		t.Errorf("retry must session/new a fresh chain — log: %q", log)
	}

	// The link must now point at the fresh chain, not the dead one.
	link, err := rt.Links.GetCliSessionLink(context.Background(), gen.GetCliSessionLinkParams{ConversationID: convUUID, ProviderID: testProviderRowID(0xdd)})
	if err != nil || link.CliSessionID != "fake-acp-session" {
		t.Errorf("link must re-point at the fresh session: %v %q", err, link.CliSessionID)
	}
}

// Vendor purge cascade: conversation deletion hard-deletes vendor-side
// transcripts (devin rm per chain id, claude/codex transcript files) before
// the link rows and workspace go — targeted by exact id only.
func TestCleanupCliConversationVendorPurge(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)

	binDir := t.TempDir()
	capture := filepath.Join(binDir, "rm-capture.txt")
	// Fake devin: records rm invocations; exits non-zero for unknown ids the
	// way the real binary does — the purge must tolerate that silently.
	// ls emits an ORPHAN chain the platform never linked — the enumeration
	// purge must reach it because cwd-scoping makes the dir authoritative.
	script := `#!/bin/bash
if [ "$1" = "rm" ]; then
  echo "rm $2" >> "` + capture + `"
  exit 1
fi
if [ "$1" = "ls" ]; then
  echo '[{"id":"orphan-chain-never-linked"},{"id":"devin-chain-id-1"}]'
  exit 0
fi
echo unexpected >&2; exit 2
`
	bin := filepath.Join(binDir, "devin")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.workspace_dir":     ws,
			"agent.cli.devin_binary_path": bin,
		}},
		Links: &fakeLinks{},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	convUUID := pgtype.UUID{Bytes: [16]byte{0x99, 0x99, 0x99, 0x99, 0x99, 0x99, 0x99, 0x99, 0x99, 0x99, 0x99, 0x99, 0x99, 0x99, 0x99, 0x99}, Valid: true}
	convID := convUUID.String()

	devinID := "devin-chain-id-1"
	claudeID := "claude-chain-id-2"
	codexID := "codex-chain-id-3"
	for i, id := range []string{devinID, claudeID, codexID, "cwd-chain"} {
		if _, err := rt.Links.UpsertCliSessionLink(context.Background(), gen.UpsertCliSessionLinkParams{
			ConversationID: convUUID, CliSessionID: id, ProviderID: testProviderRowID(byte(0x61 + i)),
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Fake vendor transcript layouts in the fake HOME.
	// The devin conversation workspace must exist for enumeration purging.
	convDir := filepath.Join(ws, "conversations", convID, testProviderRowID(0xcc).String())
	if err := os.MkdirAll(convDir, 0o755); err != nil {
		t.Fatal(err)
	}

	claudeFile := filepath.Join(home, ".claude", "projects", "-workspace", claudeID+".jsonl")
	codexFile := filepath.Join(home, ".codex", "sessions", "2026", "12", "19", "rollout-"+codexID+".jsonl")
	for _, f := range []string{claudeFile, codexFile} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("transcript"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// An operator-interactive transcript that must survive — different id.
	survivor := filepath.Join(home, ".claude", "projects", "-workspace", "operator-interactive.jsonl")
	if err := os.WriteFile(survivor, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	CleanupCliConversation(context.Background(), convID)

	// Vendor transcripts purged by exact id.
	if _, err := os.Stat(claudeFile); !os.IsNotExist(err) {
		t.Error("claude transcript must be purged")
	}
	if _, err := os.Stat(codexFile); !os.IsNotExist(err) {
		t.Error("codex transcript must be purged")
	}
	// devin rm attempted for every non-sentinel id (kind ambiguity — the
	// wrong-vendor attempts no-op harmlessly in production).
	captureBytes, _ := os.ReadFile(capture)
	for _, id := range []string{devinID, claudeID, codexID} {
		if !strings.Contains(string(captureBytes), "rm "+id) {
			t.Errorf("devin rm must be attempted for %q: capture %q", id, captureBytes)
		}
	}
	if strings.Contains(string(captureBytes), "cwd-chain") {
		t.Error("the sentinel id must never reach the vendor")
	}
	// Orphan chains — created by turns that crashed before their link row
	// was written — must be purged via the cwd enumeration even though no
	// link row ever referenced them.
	if !strings.Contains(string(captureBytes), "rm orphan-chain-never-linked") {
		t.Errorf("orphan chain must be purged via dir enumeration: capture %q", captureBytes)
	}
	// Operator-interactive data untouched.
	if _, err := os.Stat(survivor); err != nil {
		t.Error("operator-interactive transcript must survive the purge")
	}
	// Link rows gone.
	if links, _ := rt.Links.ListCliSessionLinksByConversation(context.Background(), convUUID); len(links) != 0 {
		t.Errorf("all link rows must be deleted, %d remain", len(links))
	}
}

// countGauge reports a fixed post-incr count so tests can simulate gauge
// saturation precisely.
type countGauge struct {
	incr int64
}

func (g *countGauge) Incr(_ context.Context, _ string) (int64, error)           { return g.incr, nil }
func (g *countGauge) Decr(_ context.Context, _ string) (int64, error)           { return g.incr - 1, nil }
func (g *countGauge) Expire(_ context.Context, _ string, _ time.Duration) error { return nil }

func TestCliOneShotInteractiveReservation(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}
	cliTestProduction(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeDevin(t, binDir)

	// One turn already running (incr reports 2) against the default cap of
	// 2: a conversational turn fits exactly in the final slot, but a
	// one-shot background turn must never acquire it — the reservation
	// exists so pipeline waves can never starve a concurrent operator
	// conversation. One-shots now queue in-process rather than failing
	// fast, so the test pins the wait budget to one second: refusal
	// arrives as busy only after the queue window closes.
	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.devin_binary_path":         bin,
			"agent.cli.workspace_dir":             ws,
			"agent.cli.oneshot_slot_wait_seconds": "1",
		}},
		Links: &fakeLinks{},
		Gauge: &countGauge{incr: 2},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-devin", cliKindDevin)
	p.rowID = testProviderRowID(0xab)

	t.Run("one-shot refused at cap-1", func(t *testing.T) {
		_, err := p.ChatWithTools(context.Background(), ChatWithToolsRequest{
			Messages: []ChatMessage{{Role: "user", Content: "extract this"}},
			Model:    "devin-cli",
			OneShot:  true,
		})
		if err == nil {
			t.Fatal("expected busy error for one-shot at cap-1")
		}
		if !errors.Is(err, ErrCliBusy) {
			t.Fatalf("expected ErrCliBusy, got %v", err)
		}
	})

	t.Run("conversational allowed in final slot", func(t *testing.T) {
		_, err := p.ChatWithTools(context.Background(), ChatWithToolsRequest{
			Messages: []ChatMessage{{Role: "user", Content: "hello operator"}},
			Model:    "devin-cli",
		})
		if err != nil {
			t.Fatalf("conversational turn must fit the final slot: %v", err)
		}
	})
}

// Regression: rejected (over-cap) attempts must never refresh the gauge
// TTL. Production observed the inverse wedge — a deploy restart killed a
// mid-flight turn, the leaked count then kept every retry rejected, and
// each rejection refreshed the expiry, so the phantom slot never died.
// Acceptance-only expiry self-heals the leak within ceiling+margin.
func TestCliGaugeRejectedAttemptsDoNotRefreshExpire(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}

	cliTestProduction(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeDevin(t, binDir)

	gauge := &overCapGauge{}
	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.devin_binary_path":         bin,
			"agent.cli.workspace_dir":             ws,
			"agent.cli.oneshot_slot_wait_seconds": "1",
		}},
		Links: &fakeLinks{},
		Gauge: gauge,
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-devin", cliKindDevin)
	_, err := p.Send(context.Background(), Request{
		Category: "content_generation",
		Payload:  map[string]any{"prompt": "hi"},
	})
	if !errors.Is(err, ErrCliBusy) {
		t.Fatalf("err = %v, want ErrCliBusy", err)
	}
	if gauge.expireCalls != 0 {
		t.Errorf("expire calls = %d — rejected attempts must not refresh the gauge TTL", gauge.expireCalls)
	}
}

// overCapGauge always reports one over the cap so every attempt rejects.
type overCapGauge struct {
	expireCalls int
}

func (g *overCapGauge) Incr(_ context.Context, _ string) (int64, error) { return 99, nil }
func (g *overCapGauge) Decr(_ context.Context, _ string) (int64, error) { return 98, nil }
func (g *overCapGauge) Expire(_ context.Context, _ string, _ time.Duration) error {
	g.expireCalls++
	return nil
}

// contestableGauge reports over-cap for the first `rejections` increments,
// then accepts — simulating a slot that frees mid-wait.
type contestableGauge struct {
	calls      int
	rejections int
	expires    int
}

func (g *contestableGauge) Incr(_ context.Context, _ string) (int64, error) {
	g.calls++
	if g.calls <= g.rejections {
		return 99, nil
	}
	return 1, nil
}
func (g *contestableGauge) Decr(_ context.Context, _ string) (int64, error) { return 0, nil }
func (g *contestableGauge) Expire(_ context.Context, _ string, _ time.Duration) error {
	g.expires++
	return nil
}

func shrinkSlotPollCadence(t *testing.T) {
	t.Helper()
	floor, spread, execFloor := cliSlotPollFloor, cliSlotPollSpread, cliSlotExecuteFloor
	cliSlotPollFloor = 20 * time.Millisecond
	cliSlotPollSpread = 20 * time.Millisecond
	cliSlotExecuteFloor = time.Millisecond
	t.Cleanup(func() {
		cliSlotPollFloor, cliSlotPollSpread, cliSlotExecuteFloor = floor, spread, execFloor
	})
}

// The core of the slot-waiting design: a one-shot turn that finds the gauge
// full queues in-process and proceeds when a slot frees — no ErrCliBusy, no
// asynq retry churn, no burned retry budget.
func TestCliOneShotWaitsAndWinsSlot(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}
	cliTestProduction(t)
	shrinkSlotPollCadence(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeDevin(t, binDir)

	gauge := &contestableGauge{rejections: 3}
	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.devin_binary_path":         bin,
			"agent.cli.workspace_dir":             ws,
			"agent.cli.oneshot_slot_wait_seconds": "30",
		}},
		Links: &fakeLinks{},
		Gauge: gauge,
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-devin", cliKindDevin)
	start := time.Now()
	_, err := p.Send(context.Background(), Request{
		Category: "content_generation",
		Payload:  map[string]any{"prompt": "hi"},
	})
	if err != nil {
		t.Fatalf("waited turn must proceed once a slot frees: %v", err)
	}
	if gauge.calls < 4 {
		t.Fatalf("gauge calls = %d — expected the initial rejection plus polls", gauge.calls)
	}
	if gauge.expires != 1 {
		t.Fatalf("expires = %d — only the winning acquire may refresh the TTL", gauge.expires)
	}
	t.Logf("turn completed after %v of in-process queueing", time.Since(start).Round(50*time.Millisecond))
}

// Saturation beyond the wait budget degrades to ErrCliBusy — the same
// single capacity failure mode callers had under fail-fast, preserving
// asynq retry as the deep-overload escape.
func TestCliOneShotWaitBudgetExhausts(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}
	cliTestProduction(t)
	shrinkSlotPollCadence(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeDevin(t, binDir)

	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.devin_binary_path":         bin,
			"agent.cli.workspace_dir":             ws,
			"agent.cli.oneshot_slot_wait_seconds": "1",
		}},
		Links: &fakeLinks{},
		Gauge: &overCapGauge{},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-devin", cliKindDevin)
	start := time.Now()
	_, err := p.Send(context.Background(), Request{
		Category: "content_generation",
		Payload:  map[string]any{"prompt": "hi"},
	})
	if !errors.Is(err, ErrCliBusy) {
		t.Fatalf("err = %v, want ErrCliBusy after the wait budget closes", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("wait lasted %v — should close near the 1s budget", elapsed)
	}
}

// Interactive turns never queue: the operator reads the busy signal
// immediately even when a generous one-shot wait budget is configured.
func TestCliInteractiveNeverWaits(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}
	cliTestProduction(t)
	shrinkSlotPollCadence(t)

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeDevin(t, binDir)

	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.devin_binary_path":         bin,
			"agent.cli.workspace_dir":             ws,
			"agent.cli.oneshot_slot_wait_seconds": "300",
		}},
		Links: &fakeLinks{},
		Gauge: &overCapGauge{},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-devin", cliKindDevin)
	p.rowID = testProviderRowID(0xcd)
	start := time.Now()
	_, err := p.ChatWithTools(context.Background(), ChatWithToolsRequest{
		Messages: []ChatMessage{{Role: "user", Content: "operator here"}},
		Model:    "devin-cli",
	})
	if err == nil {
		t.Fatal("expected immediate busy for the interactive turn")
	}
	if !errors.Is(err, ErrCliBusy) {
		t.Fatalf("err = %v, want ErrCliBusy", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("interactive busy took %v — must be immediate, never queued", elapsed)
	}
}
