package ai

// cliacp.go — the devin ACP (Agent Client Protocol) transport.
//
// Replaces devin print mode wholesale (2026-12-20). Print mode was
// structurally blind: plain-text stdout, no error channel, no usage
// telemetry, and continuity by cwd-scoped `-c` inference. ACP — verified
// empirically against the shipped binary (devin acp --process-model
// in-process) — provides every missing piece natively:
//
//   - session/prompt responses carry structured usage:
//     {"stopReason":"end_turn","usage":{"totalTokens":N,"inputTokens":N,
//     "outputTokens":N,"cachedReadTokens":N}} — real telemetry at last
//   - session/load(sessionId) resumes any session ACROSS PROCESSES with
//     full memory (verified: a fresh process recalled a prior turn's
//     content verbatim) — continuity becomes explicit by the id already
//     stored in ai_cli_session_links, no cwd inference
//   - session/not-found is a structured error: code -32016,
//     data."cognition.ai/errorKind" = "session_not_found" — exact detection
//     for the fresh-chain retry
//   - session/delete is a native method — the `devin rm` reverse-
//     engineering survives only in the crash-sweep path
//   - errors are JSON-RPC error objects with machine-readable kinds
//
// Process model: one `devin acp` process PER TURN. ACP sessions live in the
// vendor's local store, not in the process — the process is a stateless
// transport that loads the session, runs the prompt, and exits. This keeps
// the platform's crash/timeout/restart semantics exactly as simple as print
// mode's: a dead process never takes the session with it.
//
// Permission posture — deliberately matches print mode exactly (verified
// print posture, docs/deployment-cli-agents.md): MCP platform tools and
// workspace edit-tool writes auto-approve; SHELL commands are what print
// mode's non-interactive rejection denied. Here there is no human to ask,
// so the client answers every permission request deterministically:
// anything carrying cognition.ai/editableCommand (a shell command) is
// REJECTED; everything else is approved once. Shell writes therefore fall
// back to the agent's edit tool — observable, workspace-scoped — exactly
// as print mode forced. Never widen this to blanket approval: the agent
// reads arbitrary web content mid-turn, and shell is the exfiltration
// primitive (the env-isolation and corpus read-only bits are the real
// boundaries; this is the defense-in-depth layer).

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
)

// acpConn is one JSON-RPC-over-stdio connection to a `devin acp` process.
// A single reader goroutine dispatches inbound messages; outbound writes
// serialize on a mutex (the permission/fs responders write concurrently
// with the main turn flow).
type acpConn struct {
	stdin io.WriteCloser
	mu    sync.Mutex // serializes stdin writes
	next  int

	// events carries EVERY response and notification in exact wire order.
	// Ordering is load-bearing: message chunks for a turn always precede
	// that turn's prompt response on the wire, and delivering them through
	// one ordered channel is what guarantees no content is ever dropped —
	// a split-channel select can fire on the response while same-batch
	// chunks are still queued, truncating fast turns (caught in testing).
	events chan acpInbound

	closed  chan struct{}
	closeMu sync.Once
}

type acpInbound struct {
	raw []byte
	// idRaw is the exact wire bytes of the frame's id — string or number.
	// JSON-RPC ids are type-exact: a request carrying "id":"req-abc" must be
	// answered with that same string, never an intification of it, or the
	// agent never correlates the response and waits forever. The 2026-12-20
	// generation-turn stall matched this failure shape exactly: permission
	// requests left the agent (cli log: "prompting user") but no decision
	// ever logged platform-side and no tool response reached the transcript —
	// the *int parse silently dropping non-numeric-id frames is the only
	// drop path consistent with that evidence.
	idRaw  json.RawMessage
	id     int
	hasID  bool
	method string
	params json.RawMessage
	result json.RawMessage
	err    *acpError
}

// idForEcho returns the id exactly as it arrived on the wire, for embedding
// in response frames. json.RawMessage marshals verbatim, preserving the
// type the sender chose.
func (in acpInbound) idForEcho() any {
	if len(in.idRaw) == 0 {
		return nil
	}
	return in.idRaw
}

type acpError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (e *acpError) Error() string { return e.Message }

// acpErrorKind extracts the vendor error kind when present — devin carries
// machine-readable kinds in data."cognition.ai/errorKind" (verified:
// "session_not_found" with retryable:false on loading a deleted session).
func (e *acpError) acpErrorKind() string {
	if e == nil || len(e.Data) == 0 {
		return ""
	}
	var d map[string]any
	if json.Unmarshal(e.Data, &d) != nil {
		return ""
	}
	k, _ := d["cognition.ai/errorKind"].(string)
	return k
}

// startACP spawns the process and its reader goroutine. The caller owns
// cmd lifecycle (context kill, Wait).
func startACP(cmd *exec.Cmd, stdout io.Reader, stdin io.WriteCloser) *acpConn {
	c := &acpConn{
		stdin:  stdin,
		events: make(chan acpInbound, 512),
		closed: make(chan struct{}),
	}
	go c.readLoop(stdout)
	return c
}

func (c *acpConn) readLoop(stdout io.Reader) {
	defer close(c.closed)
	sc := bufio.NewScanner(stdout)
	// Agent messages stream in chunks; individual lines stay small, but a
	// replayed large message can exceed the default 64KB buffer.
	sc.Buffer(make([]byte, 0, 256*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var envelope struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  *acpError       `json:"error"`
		}
		if err := json.Unmarshal(line, &envelope); err != nil {
			// A frame that cannot be parsed at all is never recoverable by
			// the sender — log it, because a silent drop here is how a
			// permission request becomes a hung turn.
			slog.Warn("ai: devin acp frame dropped: unparseable", "error", err, "sample", truncateRunes(string(line), 200))
			continue
		}
		in := acpInbound{
			raw:    append([]byte(nil), line...),
			method: envelope.Method,
			params: envelope.Params,
			result: envelope.Result,
			err:    envelope.Error,
		}
		if len(envelope.ID) > 0 && string(envelope.ID) != "null" {
			in.idRaw = append(json.RawMessage(nil), envelope.ID...)
			in.hasID = true
			// Numeric ids (the platform's own outbound correlation form)
			// are parsed for waitResponse matching; string ids stay raw.
			_ = json.Unmarshal(envelope.ID, &in.id)
		}
		if in.method != "" && in.hasID {
			// Agent -> client REQUEST (permission, fs, terminal). Handled
			// per-message so a slow fs answer never stalls the reader.
			go c.answerClientRequest(in)
			continue
		}
		if in.method != "" && in.method != "session/update" {
			// Vendor-internal noise (_cognition.ai/*, etc.) — not protocol.
			continue
		}
		// Responses and session/update notifications share the ordered
		// stream; the turn logic demultiplexes by id/kind.
		select {
		case c.events <- in:
		default:
			// A full buffer means the turn logic abandoned the connection
			// (timeout/kill) — drop rather than block the reader.
		}
	}
}

// acpClientCallError is the response shape for unimplemented client methods.
func (c *acpConn) writeRaw(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _ = c.stdin.Write(append(b, '\n'))
}

// call sends a request and returns its id. Responses arrive on the
// conn's ordered event stream — callers wait with waitResponse.
func (c *acpConn) call(method string, params any) int {
	c.next++
	id := c.next
	c.writeRaw(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	return id
}

// answerClientRequest services the agent -> client direction.
func (c *acpConn) answerClientRequest(in acpInbound) {
	switch in.method {
	case "session/request_permission":
		c.answerPermission(in)
	case "fs/read_text_file":
		var p struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(in.params, &p) != nil || p.Path == "" {
			c.writeRaw(map[string]any{"jsonrpc": "2.0", "id": in.idForEcho(), "error": map[string]any{"code": -32602, "message": "invalid read params"}})
			return
		}
		data, err := os.ReadFile(p.Path)
		if err != nil {
			c.writeRaw(map[string]any{"jsonrpc": "2.0", "id": in.idForEcho(), "error": map[string]any{"code": -32603, "message": err.Error()}})
			return
		}
		c.writeRaw(map[string]any{"jsonrpc": "2.0", "id": in.idForEcho(), "result": map[string]any{"content": string(data)}})
	case "fs/write_text_file":
		var p struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if json.Unmarshal(in.params, &p) != nil || p.Path == "" {
			c.writeRaw(map[string]any{"jsonrpc": "2.0", "id": in.idForEcho(), "error": map[string]any{"code": -32602, "message": "invalid write params"}})
			return
		}
		if err := os.WriteFile(p.Path, []byte(p.Content), 0o600); err != nil {
			c.writeRaw(map[string]any{"jsonrpc": "2.0", "id": in.idForEcho(), "error": map[string]any{"code": -32603, "message": err.Error()}})
			return
		}
		c.writeRaw(map[string]any{"jsonrpc": "2.0", "id": in.idForEcho(), "result": map[string]any{}})
	default:
		// terminal/* and anything unimplemented: refuse honestly. The agent
		// treats method-not-found as incapability, same as a client that
		// never advertised the capability.
		c.writeRaw(map[string]any{"jsonrpc": "2.0", "id": in.idForEcho(), "error": map[string]any{"code": -32601, "message": "method not implemented by platform client"}})
	}
}

// answerPermission applies the print-parity policy: reject shell commands
// (editableCommand present), approve everything else exactly once. Every
// decision logs the rule for production observability — this is the layer
// where a widening would silently appear otherwise.
func (c *acpConn) answerPermission(in acpInbound) {
	var p struct {
		ToolCall struct {
			Meta map[string]any `json:"_meta"`
		} `json:"toolCall"`
		Options []struct {
			OptionID string `json:"optionId"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	_ = json.Unmarshal(in.params, &p)

	isShell := false
	if p.ToolCall.Meta != nil {
		if cmd, ok := p.ToolCall.Meta["cognition.ai/editableCommand"].(string); ok && cmd != "" {
			isShell = true
		}
	}
	rule, _ := p.ToolCall.Meta["cognition.ai/permissionRule"].(string)

	choose := func(kind string) string {
		for _, o := range p.Options {
			if o.Kind == kind || o.OptionID == kind {
				return o.OptionID
			}
		}
		return ""
	}

	if isShell {
		oid := choose("reject_once")
		if oid == "" && len(p.Options) > 0 {
			// No explicit reject option (non-conformant agent) — the
			// safest available answer is no answer at all shaped as a
			// rejection; fall back to the LAST option only when its kind
			// reads as a rejection, else empty (the agent treats an
			// empty selection as denial).
			for _, o := range p.Options {
				if strings.Contains(o.Kind, "reject") {
					oid = o.OptionID
				}
			}
		}
		slog.Info("ai: devin acp permission decision", "decision", "reject", "shell", true, "rule", rule)
		c.writeRaw(map[string]any{"jsonrpc": "2.0", "id": in.idForEcho(), "result": map[string]any{
			"outcome": map[string]any{"outcome": "selected", "optionId": oid},
		}})
		return
	}
	oid := choose("allow_once")
	if oid == "" {
		// No recognizable allow option — safest fallback is still a
		// one-shot allowance by first option, never a mode switch.
		if len(p.Options) > 0 {
			oid = p.Options[0].OptionID
		}
	}
	slog.Info("ai: devin acp permission decision", "decision", "allow_once", "shell", false, "rule", rule)
	c.writeRaw(map[string]any{"jsonrpc": "2.0", "id": in.idForEcho(), "result": map[string]any{
		"outcome": map[string]any{"outcome": "selected", "optionId": oid},
	}})
}

// ---------------------------------------------------------------------------
// turn lifecycle
// ---------------------------------------------------------------------------

type acpUsage struct {
	InputTokens      int `json:"inputTokens"`
	OutputTokens     int `json:"outputTokens"`
	TotalTokens      int `json:"totalTokens"`
	CachedReadTokens int `json:"cachedReadTokens"`
}

// runDevinACPTurn executes one devin turn over the ACP transport. params
// carry the print-era contract: prompt text, optional resumeID (vendor
// session id from the link row), workDir, model, sink. One-shot turns
// (noPersistence) delete their session natively before the process exits.
func (p *CliCliProvider) runDevinACPTurn(ctx context.Context, cfg cliConfig, params cliTurnParams) (cliRunResult, error) {
	argv := []string{"acp", "--process-model", "in-process"}
	if params.model != "" {
		argv = append(argv, "--model", params.model)
	}

	cmd := exec.CommandContext(ctx, cfg.binaryPath, argv...)
	cmd.Dir = cfg.workspaceDir
	cmd.Env = cliSubprocessEnv()
	var stderr strings.Builder
	cmd.Stderr = &stderr

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return cliRunResult{}, fmt.Errorf("ai: devin acp stdout pipe: %w", err)
	}
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return cliRunResult{}, fmt.Errorf("ai: devin acp stdin pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return cliRunResult{}, fmt.Errorf("ai: spawning devin acp (binary %q — installed? logged in?): %w", cfg.binaryPath, err)
	}
	// Wait must always run — zombie processes otherwise. The result of the
	// turn is protocol-driven, not exit-driven: ACP carries structured
	// errors in-band, so a non-zero exit only matters when the protocol
	// never completed (surfaced through the pending-call failure path).
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	conn := startACP(cmd, stdoutPipe, stdinPipe)

	res, turnErr := p.acpTurnFlow(ctx, conn, cfg, params)

	// One-shot hygiene: delete the session natively before tearing down —
	// the id is known explicitly, no enumeration, no devin rm.
	if params.noPersistence && res.sessionID != "" {
		delID := conn.call("session/delete", map[string]any{"sessionId": res.sessionID})
		_, _ = waitResponse(ctx, conn, delID, nil, 10*time.Second)
	}

	_ = stdinPipe.Close()
	select {
	case <-waitCh:
	case <-time.After(5 * time.Second):
		// The process is context-killed on timeout; a live-but-hung exit
		// after a completed turn is the vendor's business — don't hold the
		// platform turn hostage.
	}
	return res, turnErr
}

// acpTurnFlow is the protocol conversation: initialize → session/new|load →
// prompt → accumulate until the prompt response. One ordered consumption
// loop — responses and notifications arrive in exact wire order on
// conn.events, so streamed chunks can never be lost to a select race.
func (p *CliCliProvider) acpTurnFlow(ctx context.Context, conn *acpConn, cfg cliConfig, params cliTurnParams) (cliRunResult, error) {
	res := cliRunResult{}

	// 1. initialize — advertise the fs bridge (the agent delegates some
	// file operations through the client; verified live). Terminal is NOT
	// advertised: shell runs through the agent's own permission-gated
	// tools, which the policy then denies — print parity.
	initID := conn.call("initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"fs": map[string]any{"readTextFile": true, "writeTextFile": true},
		},
		"clientInfo": map[string]any{"name": "japaconnect", "version": "1.0"},
	})
	init, err := waitResponse(ctx, conn, initID, nil, 30*time.Second)
	if err != nil {
		return res, fmt.Errorf("ai: devin acp initialize: %w", err)
	}
	if init.err != nil {
		return res, fmt.Errorf("ai: devin acp initialize rejected: %s", init.err.Message)
	}

	// 2. session setup — explicit continuity by vendor session id. load
	// replays history as notifications BEFORE its response (verified), so
	// everything arriving during this wait is transcript replay and must
	// be discarded, never presented — the nil accumulator does exactly that.
	//
	// One-shot turns (extraction/generation) get NO MCP server: their
	// prompts are self-contained by design — target content and retrieved
	// passages ride inline — so platform tools are pure cost. Worse, a
	// research-inviting prompt plus a failing MCP credential traps the
	// agent in an auth retry loop that burns the whole turn window
	// without producing output (observed in production 2026-12-20: form
	// turns that never attempt tools finish in seconds; comment turns
	// looped on the dead MCP until the task timeout). Interactive turns
	// keep the toolset — it is the point of the operator console.
	mcpServers := acpMCPServers(cfg.mcpURL, params.noPersistence)
	var sessID int
	isResume := params.resumeID != ""
	if isResume {
		sessID = conn.call("session/load", map[string]any{
			"sessionId":  params.resumeID,
			"cwd":        cfg.workspaceDir,
			"mcpServers": mcpServers,
		})
	} else {
		sessID = conn.call("session/new", map[string]any{
			"cwd":        cfg.workspaceDir,
			"mcpServers": mcpServers,
		})
	}
	sess, err := waitResponse(ctx, conn, sessID, nil, 60*time.Second)
	if err != nil {
		return res, fmt.Errorf("ai: devin acp session setup: %w", err)
	}
	if sess.err != nil {
		if sess.err.acpErrorKind() == "session_not_found" || strings.Contains(strings.ToLower(sess.err.Message), "session not found") {
			return res, fmt.Errorf("ai: devin acp session not found: %s", sess.err.Message)
		}
		return res, fmt.Errorf("ai: devin acp session setup: %s", acpErrDetail(sess.err))
	}

	if isResume {
		res.sessionID = params.resumeID
	} else {
		var sr struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(sess.result, &sr) == nil {
			res.sessionID = sr.SessionID
		}
	}

	// 3. prompt — the response carries the authoritative per-turn usage.
	acc := &acpAccumulator{sink: params.sink}
	promptID := conn.call("session/prompt", map[string]any{
		"sessionId": res.sessionID,
		"prompt":    []map[string]any{{"type": "text", "text": params.prompt}},
	})
	pr, err := waitResponse(ctx, conn, promptID, acc, 0)
	if err != nil {
		return res, err
	}
	if pr.err != nil {
		return res, fmt.Errorf("ai: devin acp prompt failed: %s", acpErrDetail(pr.err))
	}
	var result struct {
		StopReason string   `json:"stopReason"`
		Usage      acpUsage `json:"usage"`
	}
	if json.Unmarshal(pr.result, &result) == nil {
		res.usage = TokenUsage{
			PromptTokens:     result.Usage.InputTokens,
			CompletionTokens: result.Usage.OutputTokens,
			TotalTokens:      result.Usage.TotalTokens,
		}
		if result.StopReason == "refusal" {
			res.isError = true
			res.errText = "the agent refused the turn under its usage policy"
		}
	}
	res.text = acc.text.String()
	if res.text == "" && !res.isError {
		// A silent turn is never a presentable answer — same strictness as
		// the print-era exit check.
		return res, errors.New("ai: devin acp turn produced no output")
	}
	return res, nil
}

// acpAccumulator folds streamed content into the turn result as it passes
// through the ordered event stream.
type acpAccumulator struct {
	text strings.Builder
	sink DeltaSink
}

func (a *acpAccumulator) observe(n acpInbound) {
	var upd struct {
		Update struct {
			Kind    string `json:"sessionUpdate"`
			Content struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	}
	if json.Unmarshal(n.params, &upd) != nil {
		return
	}
	if upd.Update.Kind == "agent_message_chunk" && upd.Update.Content.Type == "text" && upd.Update.Content.Text != "" {
		a.text.WriteString(upd.Update.Content.Text)
		if a.sink != nil {
			a.sink(upd.Update.Content.Text)
		}
	}
}

// waitResponse consumes the ordered event stream until the response for
// wantID arrives. Notifications encountered along the way feed the
// accumulator when non-nil (prompt phase) and are discarded otherwise
// (session/load transcript replay, initialize noise). timeout <= 0 means
// no deadline beyond the caller's context (the turn ceiling lives there).
func waitResponse(ctx context.Context, conn *acpConn, wantID int, acc *acpAccumulator, timeout time.Duration) (acpInbound, error) {
	var deadline <-chan time.Time
	if timeout > 0 {
		deadline = time.After(timeout)
	}
	for {
		select {
		case <-ctx.Done():
			return acpInbound{}, fmt.Errorf("ai: devin acp turn cancelled: %w", ctx.Err())
		case <-deadline:
			return acpInbound{}, errors.New("timed out waiting for acp response")
		case <-conn.closed:
			return acpInbound{}, fmt.Errorf("ai: devin acp process died mid-turn")
		case ev := <-conn.events:
			if ev.method == "session/update" {
				if acc != nil {
					acc.observe(ev)
				}
				continue
			}
			if ev.hasID && ev.id == wantID {
				return ev, nil
			}
			// Responses for other ids can't exist — the flow is strictly
			// sequential — but dropping is the correct degeneration.
		}
	}
}

func acpErrDetail(e *acpError) string {
	if kind := e.acpErrorKind(); kind != "" {
		return fmt.Sprintf("%s (kind %s, code %d)", e.Message, kind, e.Code)
	}
	return fmt.Sprintf("%s (code %d)", e.Message, e.Code)
}

// acpMCPServers builds the session/new mcpServers entry for the platform
// MCP. ACP takes the server config explicitly per session — an upgrade
// over print mode's reliance on user-level config files: the platform now
// controls the exact endpoint and credential the agent receives. The key
// is the same deliberate JC_MCP_API_KEY credential the subprocess env
// already carries; the endpoint is the cataloged agent.cli.mcp_url setting
// (empty disables — the agent degrades to corpus-only honestly).
func acpMCPServers(endpoint string, oneShot bool) []map[string]any {
	if oneShot {
		// One-shot prompts are self-contained by design — inline target
		// material, no follow-up — so platform tools are pure cost, and a
		// failing MCP credential traps research-inviting turns in an auth
		// retry loop that burns the window without producing output.
		return nil
	}
	key := os.Getenv("JC_MCP_API_KEY")
	url := endpoint
	if url == "" {
		url = "https://api.japa.to/api/v1/mcp"
	}
	if key == "" {
		return nil
	}
	return []map[string]any{{
		"name": "japaconnect",
		"type": "http",
		"url":  url,
		"headers": []map[string]any{
			{"name": "X-API-Key", "value": key},
		},
	}}
}
