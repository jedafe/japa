package ai

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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

func TestParseCliStream(t *testing.T) {
	t.Parallel()

	stream := `{"type":"system","subtype":"init","session_id":"sess-abc-123"}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello"}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":" world"}}}
{"type":"assistant","message":{"content":[{"type":"text","text":"ignored duplicate"}]}}
{"type":"result","subtype":"success","is_error":false,"result":"Hello world","session_id":"sess-abc-123","total_cost_usd":0.0,"usage":{"input_tokens":120,"output_tokens":8}}
`
	var deltas []string
	res := parseCliStream(strings.NewReader(stream), func(d string) { deltas = append(deltas, d) })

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

func TestParseCliStreamErrorResult(t *testing.T) {
	t.Parallel()

	stream := `{"type":"result","subtype":"success","is_error":true,"result":"You've hit your session limit — resets at 14:00 UTC","session_id":"s1"}
`
	res := parseCliStream(strings.NewReader(stream), nil)
	if !res.isError {
		t.Fatal("is_error result must surface")
	}
	if !strings.Contains(res.errText, "session limit") {
		t.Errorf("errText = %q, want the honest rate-limit message", res.errText)
	}
}

func TestParseCliStreamNoiseTolerance(t *testing.T) {
	t.Parallel()

	// Non-JSON lines (stderr leakage, plugin noise) must never be fatal.
	stream := `not json at all
{"type":"result","is_error":false,"result":"done","session_id":"s2"}
`
	res := parseCliStream(strings.NewReader(stream), nil)
	if res.text != "done" {
		t.Errorf("text = %q after noise", res.text)
	}
}

// --- argv construction ---

func TestBuildArgvShape(t *testing.T) {
	t.Parallel()

	ws := t.TempDir()
	p := NewCliCliProvider("test")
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

	p := NewCliCliProvider("test")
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

type fakeLinks struct {
	store map[string]gen.AiCliSessionLink
}

func (f *fakeLinks) GetCliSessionLink(_ context.Context, id pgtype.UUID) (gen.AiCliSessionLink, error) {
	if f.store == nil {
		return gen.AiCliSessionLink{}, fmt.Errorf("not found")
	}
	link, ok := f.store[id.String()]
	if !ok {
		return gen.AiCliSessionLink{}, fmt.Errorf("not found")
	}
	return link, nil
}

func (f *fakeLinks) UpsertCliSessionLink(_ context.Context, arg gen.UpsertCliSessionLinkParams) (gen.AiCliSessionLink, error) {
	if f.store == nil {
		f.store = map[string]gen.AiCliSessionLink{}
	}
	link := gen.AiCliSessionLink{
		ConversationID: arg.ConversationID,
		CliSessionID:   arg.CliSessionID,
		ProviderName:   arg.ProviderName,
	}
	f.store[arg.ConversationID.String()] = link
	return link, nil
}

func TestCliCliEndToEndFakeBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}

	binDir := t.TempDir()
	ws := t.TempDir()
	bin := writeFakeClaude(t, binDir)

	rt := &CliCliRuntime{
		Settings: &mapSettings{vals: map[string]string{
			"agent.cli.binary_path":     bin,
			"agent.cli.workspace_dir":   ws,
			"agent.cli.permission_mode": "acceptEdits",
		}},
		Links: &fakeLinks{},
	}
	SetCliCliRuntime(rt)
	defer SetCliCliRuntime(nil)

	p := NewCliCliProvider("test-cli")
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

	link, err := rt.Links.GetCliSessionLink(context.Background(), pgtype.UUID{Bytes: [16]byte{0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11}, Valid: true})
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
func (m *mapSettings) GetIntOr(_ context.Context, key string, fallback int) int { return fallback }
func (m *mapSettings) GetFloatOr(_ context.Context, key string, fallback float64) float64 {
	return fallback
}
func (m *mapSettings) GetBoolOr(_ context.Context, key string, fallback bool) bool {
	return fallback
}

var _ = time.Now // keep time import if unused in future edits
