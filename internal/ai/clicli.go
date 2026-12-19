// Package ai — clicli.go implements the CLI-agent provider: subscription-backed
// agent turns executed by a headless Claude Code subprocess (spec
// 2026-12-21-cli-agent-provider).
//
// Claude Code cannot speak the executor's function-calling protocol — it IS a
// complete agent with its own tool loop. The provider therefore integrates as
// a one-shot agent turn: ChatStream spawns the subprocess and returns the
// agent's final text with no platform tool calls, so the executor loop
// terminates naturally after iteration 1. The agent's real work happens inside
// the subprocess through the japa-publisher MCP tools.
//
// Continuity is native: platform conversations map to claude session ids
// (ai_cli_session_links) and turns chain with --resume, so token cost is
// incremental and the same session can be opened interactively in the
// control-panel terminal. Never concurrently — that is the documented
// operator hazard.
//
// Cost safety: the provider is fallback-isolated in both directions
// (FallbackIsolator) — a failing cli turn never cascades into metered spend,
// and a failing metered provider never cascades into an agent subprocess.
//
// Ref: .jeos/specs/2026-12-21-cli-agent-provider.md
package ai

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/valkey-io/valkey-go/valkeycompat"
)

// CliCliProviderType is the ai_providers.provider_type discriminator.
const CliCliProviderType = "clicli"

// cliCliModelIDs are the pseudo-models the picker exposes. The empty-string
// mapping means "subscription default — no --model flag".
var cliCliModelIDs = []ModelInfo{
	{ID: "claude-code", Label: "Claude Code — subscription default"},
	{ID: "claude-code-sonnet", Label: "Claude Code — Sonnet"},
	{ID: "claude-code-opus", Label: "Claude Code — Opus"},
	{ID: "claude-code-haiku", Label: "Claude Code — Haiku"},
}

// cliModelFlag maps a pseudo-model id to the --model value, "" = default.
func cliModelFlag(id string) string {
	switch id {
	case "claude-code-sonnet":
		return "sonnet"
	case "claude-code-opus":
		return "opus"
	case "claude-code-haiku":
		return "haiku"
	default:
		return ""
	}
}

// CliCliRuntime carries the process-wide dependencies the provider factory
// cannot thread through NewProviderFromConfig (settings reader, session-link
// store, valkey gauge). Registered once at server startup before the first
// LoadAndRegisterProviders; the control-plane hot-reload path shares the same
// process, so reloads pick it up automatically.
type CliCliRuntime struct {
	Settings SettingsReader
	// Links reads/writes ai_cli_session_links via the write pool (turn-end
	// reads observe the turn's own writes).
	Links interface {
		GetCliSessionLink(ctx context.Context, conversationID pgtype.UUID) (gen.AiCliSessionLink, error)
		UpsertCliSessionLink(ctx context.Context, arg gen.UpsertCliSessionLinkParams) (gen.AiCliSessionLink, error)
	}
	// Gauge is the valkey counter client for jc:clicli:running. nil disables
	// the cap (documented degradation, not a default).
	Gauge CliGauge
}

// CliGauge is the minimal counter interface the concurrency cap needs.
type CliGauge interface {
	Incr(ctx context.Context, key string) (int64, error)
	Decr(ctx context.Context, key string) (int64, error)
	Expire(ctx context.Context, key string, ttl time.Duration) error
}

// cliGaugeAdapter bridges the valkey compat client onto the CliGauge
// interface. It holds the concrete compat type — Go method signatures are
// invariant, so a hand-rolled narrow interface cannot capture Incr's
// concrete *IntCmd return.
type cliGaugeAdapter struct{ c valkeycompat.Cmdable }

// NewCliGaugeAdapter bridges a valkeycompat.Cmdable onto the CliGauge
// interface the concurrency cap consumes. nil in, nil out.
func NewCliGaugeAdapter(c valkeycompat.Cmdable) CliGauge {
	if c == nil {
		return nil
	}
	return cliGaugeAdapter{c: c}
}

func (a cliGaugeAdapter) Incr(ctx context.Context, key string) (int64, error) {
	return a.c.Incr(ctx, key).Result()
}

func (a cliGaugeAdapter) Decr(ctx context.Context, key string) (int64, error) {
	return a.c.Decr(ctx, key).Result()
}

func (a cliGaugeAdapter) Expire(ctx context.Context, key string, ttl time.Duration) error {
	_, err := a.c.Expire(ctx, key, ttl).Result()
	return err
}

var (
	cliCliRuntimeMu sync.RWMutex
	cliCliRuntime   *CliCliRuntime
)

// SetCliCliRuntime registers the process-wide CLI provider dependencies.
// Called once at server startup; safe to call again in tests.
func SetCliCliRuntime(rt *CliCliRuntime) {
	cliCliRuntimeMu.Lock()
	defer cliCliRuntimeMu.Unlock()
	cliCliRuntime = rt
}

func getCliCliRuntime() *CliCliRuntime {
	cliCliRuntimeMu.RLock()
	defer cliCliRuntimeMu.RUnlock()
	return cliCliRuntime
}

const cliGaugeKey = "jc:clicli:running"

// CliCliProvider implements Provider + ChatStreamer + FallbackIsolator for
// headless Claude Code subprocess turns.
type CliCliProvider struct {
	name string
}

// NewCliCliProvider constructs the provider from a DB row. No API key is
// involved — the subprocess inherits the service user's claude.ai login.
func NewCliCliProvider(name string) *CliCliProvider {
	if name == "" {
		name = CliCliProviderType
	}
	return &CliCliProvider{name: name}
}

func (p *CliCliProvider) Name() string           { return p.name }
func (p *CliCliProvider) SetName(n string)       { p.name = n }
func (p *CliCliProvider) FallbackIsolated() bool { return true }

// Models exposes the pseudo-models for catalog validation and pickers.
func (p *CliCliProvider) Models() []ModelInfo { return cliCliModelIDs }

// FetchModels mirrors Models — there is no remote catalog to query.
func (p *CliCliProvider) FetchModels(_ context.Context) ([]ModelInfo, error) {
	return cliCliModelIDs, nil
}

// ---------------------------------------------------------------------------
// stream-json event shapes (newline-delimited, one object per line)
// ---------------------------------------------------------------------------

type cliStreamEvent struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	// stream_event wrapper: the inner event follows the Anthropic streaming
	// shape — event.delta.type == "text_delta" carries token text.
	Event *struct {
		Type  string `json:"type"`
		Delta *struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	} `json:"event"`
	// init/result session metadata.
	SessionID string `json:"session_id"`
	// result fields.
	IsError      bool    `json:"is_error"`
	Result       string  `json:"result"`
	TotalCostUSD float64 `json:"total_cost_usd"`
	Usage        *struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

// cliRunResult accumulates what a subprocess turn produced.
type cliRunResult struct {
	text      string
	sessionID string
	usage     TokenUsage
	costUSD   float64
	isError   bool
	errText   string
}

// ---------------------------------------------------------------------------
// Provider interface implementations
// ---------------------------------------------------------------------------

// Send serves non-chat generation paths (content_generation): a self-contained
// one-shot turn with no session persistence — generation prompts carry their
// own context and continuity would only accumulate transcript noise. Follows
// the devin.go envelope conventions: prompt/context in the payload, generated
// text under Raw["text"] where extractAIText finds it.
func (p *CliCliProvider) Send(ctx context.Context, req Request) (Response, error) {
	rt := getCliCliRuntime()
	if rt == nil {
		return Response{}, errors.New("ai: cli provider runtime not configured")
	}

	prompt, _ := req.Payload["prompt"].(string)
	if prompt == "" {
		return Response{}, errors.New("clicli: prompt is required in payload")
	}

	if c, ok := req.Payload["context"].(string); ok && c != "" {
		prompt = c + "\n\n" + prompt
	}

	res, err := p.runTurn(ctx, rt, cliTurnParams{
		prompt:        prompt,
		noPersistence: true,
	})
	if err != nil {
		return Response{}, err
	}
	if res.isError {
		return Response{}, fmt.Errorf("ai: cli turn failed: %s", res.errText)
	}

	return Response{
		Status: "success",
		Raw: map[string]any{
			"text": res.text,
			"usage": map[string]any{
				"prompt_tokens":     res.usage.PromptTokens,
				"completion_tokens": res.usage.CompletionTokens,
				"total_tokens":      res.usage.TotalTokens,
			},
		},
	}, nil
}

// VerifyWebhookSignature is a no-op — the cli provider is local subprocess
// execution; there are no webhooks.
func (p *CliCliProvider) VerifyWebhookSignature(_ []byte, _ string) error {
	return nil
}

// ChatWithTools delegates to ChatStream with a dropped sink.
func (p *CliCliProvider) ChatWithTools(ctx context.Context, req ChatWithToolsRequest) (ChatWithToolsResponse, error) {
	return p.ChatStream(ctx, req, nil)
}

// ChatStream runs the one-shot agent turn. Platform tool definitions are
// deliberately ignored: the subprocess carries the japa-publisher MCP toolset,
// a strict capability superset for publishing work, and emitting executor
// tool_calls is neither possible nor needed — the loop ends after iteration 1.
func (p *CliCliProvider) ChatStream(ctx context.Context, req ChatWithToolsRequest, sink DeltaSink) (ChatWithToolsResponse, error) {
	rt := getCliCliRuntime()
	if rt == nil {
		return ChatWithToolsResponse{}, errors.New("ai: cli provider runtime not configured")
	}

	system, prompt, firstTurnPreamble := extractCliTurnInput(req.Messages)
	if prompt == "" {
		return ChatWithToolsResponse{}, errors.New("ai: cli turn has no user message")
	}

	// --- Session continuity: resolve the conversation→claude-session link. ---
	var resumeID string
	var convUUID pgtype.UUID
	hasConv := false
	if req.ConversationID != "" {
		if err := convUUID.Scan(req.ConversationID); err == nil && convUUID.Valid {
			hasConv = true
		}
	}
	if hasConv && rt.Links != nil {
		if link, err := rt.Links.GetCliSessionLink(ctx, convUUID); err == nil && link.CliSessionID != "" {
			resumeID = link.CliSessionID
		}
	}

	// First turn on a conversation with pre-link history (migration case):
	// fold the transcript into the prompt — claude has never seen it.
	if resumeID == "" && firstTurnPreamble != "" {
		prompt = firstTurnPreamble + "\n\n" + prompt
	}

	res, err := p.runTurn(ctx, rt, cliTurnParams{
		prompt:       prompt,
		systemPrompt: system,
		resumeID:     resumeID,
		model:        cliModelFlag(req.Model),
		sink:         sink,
	})
	if err != nil {
		return ChatWithToolsResponse{}, err
	}
	if res.isError {
		return ChatWithToolsResponse{}, fmt.Errorf("ai: cli turn failed: %s", res.errText)
	}

	// Persist the session link for the next turn. The write pool read-after-
	// write keeps this consistent even on replica-lagged readers.
	if hasConv && rt.Links != nil && res.sessionID != "" {
		if _, err := rt.Links.UpsertCliSessionLink(ctx, gen.UpsertCliSessionLinkParams{
			ConversationID: convUUID,
			CliSessionID:   res.sessionID,
			ProviderName:   p.name,
		}); err != nil {
			slog.Warn("ai: cli session link persist failed — next turn starts fresh", "error", err)
		}
	}

	return ChatWithToolsResponse{
		Content:      res.text,
		FinishReason: "stop",
		Model:        req.Model,
		Usage:        res.usage,
	}, nil
}

// ---------------------------------------------------------------------------
// turn execution
// ---------------------------------------------------------------------------

type cliTurnParams struct {
	prompt        string
	systemPrompt  string
	resumeID      string
	model         string
	noPersistence bool
	sink          DeltaSink
}

// runTurn spawns the subprocess, streams parsed events, and returns the
// accumulated result. ctx cancellation kills the process tree.
func (p *CliCliProvider) runTurn(ctx context.Context, rt *CliCliRuntime, params cliTurnParams) (cliRunResult, error) {
	cfg := cliTurnConfig(ctx, rt)

	// --- Concurrency gauge: over-cap turns fail fast honestly. ---
	if rt.Gauge != nil && cfg.maxConcurrent > 0 {
		n, err := rt.Gauge.Incr(ctx, cliGaugeKey)
		if err == nil {
			_ = rt.Gauge.Expire(ctx, cliGaugeKey, 10*time.Minute)
			if n > int64(cfg.maxConcurrent) {
				_, _ = rt.Gauge.Decr(ctx, cliGaugeKey)
				return cliRunResult{}, fmt.Errorf("ai: cli agent busy — %d turns already running (cap %d); retry shortly", n-1, cfg.maxConcurrent)
			}
			defer func() { _, _ = rt.Gauge.Decr(context.WithoutCancel(ctx), cliGaugeKey) }()
		}
		// Gauge failure degrades open — the platform turn locks still bound
		// concurrency; the cap is defense-in-depth, not a hard dependency.
	}

	argv, cleanup, err := p.buildArgv(cfg, params)
	if err != nil {
		return cliRunResult{}, err
	}
	defer cleanup()

	timeout := time.Duration(cfg.turnTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	turnCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(turnCtx, cfg.binaryPath, argv...)
	cmd.Dir = cfg.workspaceDir
	cmd.Stdin = strings.NewReader(params.prompt)
	var stderr strings.Builder
	cmd.Stderr = &stderr

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return cliRunResult{}, fmt.Errorf("ai: cli stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return cliRunResult{}, fmt.Errorf("ai: spawning cli agent (binary %q — installed? logged in?): %w", cfg.binaryPath, err)
	}

	res := parseCliStream(stdout, params.sink)

	waitErr := cmd.Wait()
	if waitErr != nil && res.text == "" && !res.isError {
		errDetail := strings.TrimSpace(stderr.String())
		if errDetail == "" {
			errDetail = waitErr.Error()
		}
		if errors.Is(turnCtx.Err(), context.DeadlineExceeded) {
			return cliRunResult{}, fmt.Errorf("ai: cli turn exceeded the %ds turn ceiling", cfg.turnTimeoutSeconds)
		}
		return cliRunResult{}, fmt.Errorf("ai: cli agent exited: %s", errDetail)
	}

	return res, nil
}

type cliConfig struct {
	binaryPath         string
	workspaceDir       string
	pluginDir          string
	allowedTools       string
	permissionMode     string
	maxConcurrent      int
	turnTimeoutSeconds int
}

func cliTurnConfig(ctx context.Context, rt *CliCliRuntime) cliConfig {
	cfg := cliConfig{
		binaryPath:         "claude",
		workspaceDir:       "/var/lib/japaconnect/agent-workspace",
		allowedTools:       "mcp__japaconnect",
		permissionMode:     "acceptEdits",
		maxConcurrent:      2,
		turnTimeoutSeconds: 1800,
	}
	if rt.Settings == nil {
		return cfg
	}
	cfg.binaryPath = rt.Settings.GetStringOr(ctx, "agent.cli.binary_path", cfg.binaryPath)
	cfg.workspaceDir = rt.Settings.GetStringOr(ctx, "agent.cli.workspace_dir", cfg.workspaceDir)
	cfg.pluginDir = rt.Settings.GetStringOr(ctx, "agent.cli.plugin_dir", cfg.pluginDir)
	cfg.allowedTools = rt.Settings.GetStringOr(ctx, "agent.cli.allowed_tools", cfg.allowedTools)
	cfg.permissionMode = rt.Settings.GetStringOr(ctx, "agent.cli.permission_mode", cfg.permissionMode)
	cfg.maxConcurrent = rt.Settings.GetIntOr(ctx, "agent.cli.max_concurrent", cfg.maxConcurrent)
	cfg.turnTimeoutSeconds = rt.Settings.GetIntOr(ctx, "agent.cli.turn_timeout_seconds", cfg.turnTimeoutSeconds)
	return cfg
}

// buildArgv assembles the argument vector — structured argv only, never
// shell interpolation (Rule 4 discipline). The prompt itself travels on
// stdin: argv would expose it in the host process list.
func (p *CliCliProvider) buildArgv(cfg cliConfig, params cliTurnParams) ([]string, func(), error) {
	cleanup := func() {}
	argv := []string{
		"-p",
		"--output-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
	}

	if params.noPersistence {
		argv = append(argv, "--no-session-persistence")
	}
	if params.resumeID != "" {
		argv = append(argv, "--resume", params.resumeID)
	}
	if params.model != "" {
		argv = append(argv, "--model", params.model)
	}
	if cfg.pluginDir != "" {
		argv = append(argv, "--plugin-dir", cfg.pluginDir)
	}
	if cfg.allowedTools != "" {
		argv = append(argv, "--allowedTools", strings.ReplaceAll(cfg.allowedTools, " ", ""))
	}
	if cfg.permissionMode != "" {
		argv = append(argv, "--permission-mode", cfg.permissionMode)
	}

	// System context rides in a per-turn file rather than argv — page
	// context and project instructions are internal data and argv is
	// world-visible in the host process list.
	if params.systemPrompt != "" {
		f, err := os.CreateTemp(cfg.workspaceDir, ".clicli-sys-*")
		if err != nil {
			// Workspace unwritable is a deployment defect — fail loudly.
			return nil, cleanup, fmt.Errorf("ai: cli workspace %q not writable: %w", cfg.workspaceDir, err)
		}
		if _, err := f.WriteString(params.systemPrompt); err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
			return nil, cleanup, fmt.Errorf("ai: writing cli system prompt file: %w", err)
		}
		_ = f.Close()
		argv = append(argv, "--append-system-prompt-file", f.Name())
		path := f.Name()
		cleanup = func() { _ = os.Remove(path) }
	}

	return argv, cleanup, nil
}

// parseCliStream consumes newline-delimited stream-json events. Text deltas
// go to the sink; the result event carries the final text, usage, and error
// state. Non-text events never reach the sink.
func parseCliStream(stdout io.Reader, sink DeltaSink) cliRunResult {
	res := cliRunResult{}
	scanner := bufio.NewScanner(stdout)
	// Agentic final texts can be long — 1 MiB line headroom.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var ev cliStreamEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			continue // non-JSON noise — never fatal
		}

		if ev.SessionID != "" {
			res.sessionID = ev.SessionID
		}

		switch ev.Type {
		case "stream_event":
			if sink != nil && ev.Event != nil && ev.Event.Delta != nil &&
				ev.Event.Delta.Type == "text_delta" && ev.Event.Delta.Text != "" {
				sink(ev.Event.Delta.Text)
			}
		case "result":
			res.isError = ev.IsError
			res.text = ev.Result
			res.costUSD = ev.TotalCostUSD
			if ev.Usage != nil {
				res.usage = TokenUsage{
					PromptTokens:     ev.Usage.InputTokens,
					CompletionTokens: ev.Usage.OutputTokens,
					TotalTokens:      ev.Usage.InputTokens + ev.Usage.OutputTokens,
				}
			}
			if ev.IsError {
				res.errText = ev.Result
				if res.errText == "" {
					res.errText = "unknown cli agent error"
				}
			}
		}
	}

	return res
}

// extractCliTurnInput splits the replayed executor history into what a
// resume-chained cli turn actually needs: the system/context blocks (fresh
// every turn), the LATEST user message (the prompt), and — only relevant
// when no claude session exists yet — a compact transcript preamble for
// conversations that predate the link.
func extractCliTurnInput(messages []ChatMessage) (system string, prompt string, preamble string) {
	var sysParts []string
	lastUser := -1
	for i, m := range messages {
		if m.Role == "system" && strings.TrimSpace(m.Content) != "" {
			sysParts = append(sysParts, m.Content)
		}
		if m.Role == "user" {
			lastUser = i
		}
	}
	if lastUser < 0 {
		return strings.Join(sysParts, "\n\n"), "", ""
	}
	prompt = messages[lastUser].Content

	// Earlier user/assistant exchanges form the migration preamble — compact
	// role-tagged rendering, tool noise excluded.
	var lines []string
	for i, m := range messages {
		if i >= lastUser {
			break
		}
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("[%s] %s", m.Role, content))
	}
	if len(lines) > 0 {
		preamble = "Earlier in this conversation:\n" + strings.Join(lines, "\n")
	}
	return strings.Join(sysParts, "\n\n"), prompt, preamble
}

// Ensure interfaces are satisfied at compile time.
var (
	_ Provider         = (*CliCliProvider)(nil)
	_ ChatStreamer     = (*CliCliProvider)(nil)
	_ FallbackIsolator = (*CliCliProvider)(nil)
)
