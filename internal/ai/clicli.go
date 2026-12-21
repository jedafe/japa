// Package ai — clicli.go implements the CLI-agent providers: subscription-backed
// agent turns executed by headless coding-agent subprocesses — Claude Code,
// OpenAI Codex, Devin CLI (specs 2026-12-21-cli-agent-provider and
// 2026-12-21-cli-agent-provider-multi).
//
// CLI agents cannot speak the executor's function-calling protocol — each IS
// a complete agent with its own tool loop. The provider integrates as a
// one-shot agent turn: ChatStream spawns the subprocess and returns the
// agent's final text with no platform tool calls, so the executor loop
// terminates naturally after iteration 1. The agent's real work happens
// inside the subprocess through the japa-publisher MCP tools, which all
// three CLIs can consume over HTTP.
//
// Continuity is native across all three kinds, by two mechanisms:
// claude/codex resume by vendor session id (discovered from the turn
// stream); devin continues by per-conversation working directory — turns
// run in <workspace>/conversations/<uuid>/ and `-c` extends the chain
// (cwd-scoped, correct by construction). Both map through
// ai_cli_session_links; first turns and foreign/lost links fold the
// windowed history preamble so context never silently drops.
//
// Cost safety: every kind is fallback-isolated in both directions — a
// failing subscription turn never cascades into silent metered spend, and a
// failing metered provider never cascades into an agent subprocess.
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
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/valkey-io/valkey-go/valkeycompat"
)

// Provider type discriminators — one per CLI kind (spec 2026-12-21-multi:
// the interim unified "clicli" type never deployed; the namespace is clean).
const (
	ClaudeCliProviderType = "claudecli"
	CodexCliProviderType  = "codexcli"
	DevinCliProviderType  = "devincli"
)

type cliKind string

const (
	cliKindClaude cliKind = "claude"
	cliKindCodex  cliKind = "codex"
	cliKindDevin  cliKind = "devin"
)

func cliKindForProviderType(t string) (cliKind, bool) {
	switch t {
	case ClaudeCliProviderType:
		return cliKindClaude, true
	case CodexCliProviderType:
		return cliKindCodex, true
	case DevinCliProviderType:
		return cliKindDevin, true
	}
	return "", false
}

// IsCliProviderType reports whether a provider_type is a CLI-agent kind —
// the keyless-validation exemption and the control-plane UI both need it.
func IsCliProviderType(t string) bool {
	_, ok := cliKindForProviderType(t)
	return ok
}

// ---------------------------------------------------------------------------
// pseudo-model catalogs per kind
// ---------------------------------------------------------------------------

var cliClaudeModels = []ModelInfo{
	{ID: "claude-code", Label: "Claude Code — subscription default"},
	{ID: "claude-code-sonnet", Label: "Claude Code — Sonnet"},
	{ID: "claude-code-opus", Label: "Claude Code — Opus"},
	{ID: "claude-code-haiku", Label: "Claude Code — Haiku"},
}

func cliModelsForKind(kind cliKind) []ModelInfo {
	switch kind {
	case cliKindClaude:
		return cliClaudeModels
	case cliKindCodex:
		return []ModelInfo{{ID: "codex-cli", Label: "Codex CLI — ChatGPT subscription"}}
	case cliKindDevin:
		return []ModelInfo{{ID: "devin-cli", Label: "Devin CLI — Devin account"}}
	}
	return nil
}

// claudeModelFlag maps a claude pseudo-model id to the --model value,
// "" = subscription default.
func claudeModelFlag(id string) string {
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

// ---------------------------------------------------------------------------
// runtime dependencies
// ---------------------------------------------------------------------------

// CliCliRuntime carries the process-wide dependencies the provider factory
// cannot thread through NewProviderFromConfig (settings reader, session-link
// store, valkey gauge). Registered once at server startup before the first
// LoadAndRegisterProviders; the control-plane hot-reload path shares the same
// process, so reloads pick it up automatically.
type CliCliRuntime struct {
	Settings SettingsReader
	// TurnLock serializes turns within a conversation (chain protection).
	// nil degrades open — defense-in-depth, not a hard dependency.
	TurnLock CliTurnLock

	// Links reads/writes ai_cli_session_links via the write pool (turn-end
	// reads observe the turn's own writes).
	Links interface {
		GetCliSessionLink(ctx context.Context, arg gen.GetCliSessionLinkParams) (gen.GetCliSessionLinkRow, error)
		UpsertCliSessionLink(ctx context.Context, arg gen.UpsertCliSessionLinkParams) (gen.UpsertCliSessionLinkRow, error)
		DeleteCliSessionLink(ctx context.Context, conversationID pgtype.UUID) error
		ListCliSessionLinksByConversation(ctx context.Context, conversationID pgtype.UUID) ([]gen.ListCliSessionLinksByConversationRow, error)
	}
	// Gauge is the valkey counter client for jc:clicli:running:{kind}. nil
	// disables the cap (documented degradation, not a default).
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

// CliTurnLock is the mutual-exclusion primitive serializing turns within a
// conversation — cli chains are shared vendor-side state, and concurrent
// turns of one conversation would branch the chain. Correctness by
// construction: callers set the lock TTL beyond the turn timeout, so the
// owning turn always releases its own live lock — no token checking needed.
type CliTurnLock interface {
	Acquire(ctx context.Context, key string, ttl time.Duration) (bool, error)
	Release(ctx context.Context, key string) error
}

// cliTurnLockAdapter bridges the valkey compat client onto CliTurnLock.
type cliTurnLockAdapter struct{ c valkeycompat.Cmdable }

// NewCliTurnLockAdapter bridges a valkeycompat.Cmdable onto the CliTurnLock
// interface conversation serialization consumes. nil in, nil out.
func NewCliTurnLockAdapter(c valkeycompat.Cmdable) CliTurnLock {
	if c == nil {
		return nil
	}
	return cliTurnLockAdapter{c: c}
}

func (a cliTurnLockAdapter) Acquire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	return a.c.SetNX(ctx, key, 1, ttl).Result()
}

func (a cliTurnLockAdapter) Release(ctx context.Context, key string) error {
	return a.c.Del(ctx, key).Err()
}

// CleanupCliConversation removes every cli-artifact a conversation left
// behind — the storage-pileup remediation: vendor-side session transcripts
// are purged HARD (devin rm per chain id, claude/codex transcript files),
// then the per-provider link rows and the devin per-conversation workspace.
// Best-effort throughout — callers log failures but never fail the parent
// operation, and every purge attempt is targeted by exact session id so
// operator-owned interactive sessions sharing the same vendor account are
// never touched. Rows are read BEFORE deletion because they carry the ids.
//
// Kind ambiguity: links do not record which vendor an id belongs to, so each
// id is offered to every purge path — mismatched attempts no-op harmlessly
// (devin rm errors fast, file globs miss silently). The "cwd-chain" sentinel
// is not a vendor id and is skipped.
func CleanupCliConversation(ctx context.Context, conversationID string) {
	// The cascade typically runs inside the HTTP delete handler — a client
	// disconnecting right after their delete must not abort the purge
	// mid-flight and leave vendor transcripts half-cleaned.
	ctx = context.WithoutCancel(ctx)

	rt := getCliCliRuntime()
	if rt == nil {
		return
	}
	var convUUID pgtype.UUID
	if err := convUUID.Scan(conversationID); err != nil || !convUUID.Valid {
		return
	}

	base := ""
	if rt.Settings != nil {
		base = rt.Settings.GetStringOr(ctx, "agent.cli.workspace_dir", "/var/lib/japaconnect/agent-workspace")
	}
	convDir := ""
	if base != "" {
		convDir = filepath.Join(base, "conversations", convUUID.String())
	}

	// --- vendor purge first, while rows and dirs still exist to inform it ---

	// Devin chains are cwd-scoped — enumerating the dirs captures EVERY
	// chain this conversation ever created, including orphans from turns
	// that crashed before their link row was written (the link-driven
	// purge below can only reach chains the platform knows about).
	// Correct by construction: nothing but this conversation's chains can
	// ever appear in its dirs. Chains live in per-provider subdirs
	// (migration 001361 era); the conv root itself is also enumerated for
	// the pre-subdir dev layout.
	if convDir != "" && rt.Settings != nil {
		bin := rt.Settings.GetStringOr(ctx, "agent.cli.devin_binary_path", "devin")
		purgeDevinSessionsInDir(ctx, bin, convDir)
		if entries, readErr := os.ReadDir(convDir); readErr == nil {
			for _, e := range entries {
				if e.IsDir() {
					purgeDevinSessionsInDir(ctx, bin, filepath.Join(convDir, e.Name()))
				}
			}
		}
	}

	if rt.Links != nil {
		if links, err := rt.Links.ListCliSessionLinksByConversation(ctx, convUUID); err == nil {
			for _, link := range links {
				id := link.CliSessionID
				if id == "" || id == "cwd-chain" {
					continue
				}
				purgeDevinSession(ctx, rt, id, convDir, base)
				purgeClaudeSessionFiles(id)
				purgeCodexSessionFiles(id)
			}
		}
	}

	if rt.Links != nil {
		if err := rt.Links.DeleteCliSessionLink(ctx, convUUID); err != nil {
			slog.Warn("ai: cli session link cleanup failed", "conversation", conversationID, "error", err)
		}
	}
	if convDir != "" {
		if err := os.RemoveAll(convDir); err != nil {
			slog.Warn("ai: cli conversation workspace cleanup failed", "dir", convDir, "error", err)
		}
	}
}

// purgeDevinSession hard-deletes a devin chain via `devin rm <id> --force` —
// verified live: permanent deletion, cwd-scoped listing. Runs in the
// conversation dir when present (the chain's home), else the workspace root.
func purgeDevinSession(ctx context.Context, rt *CliCliRuntime, sessionID, convDir, base string) {
	if rt.Settings == nil {
		return
	}
	bin := rt.Settings.GetStringOr(ctx, "agent.cli.devin_binary_path", "devin")
	// The conversation dir only exists for conversations devin itself served
	// — claude/codex-only threads never get one. cmd.Dir on a missing dir
	// fails the spawn entirely, so fall back to the workspace root: `devin rm`
	// is id-keyed, not cwd-dependent, for the deletion itself.
	dir := convDir
	if dir == "" {
		dir = base
	}
	if dir == "" {
		return
	}
	if st, statErr := os.Stat(dir); statErr != nil || !st.IsDir() {
		dir = base
		if st2, statErr2 := os.Stat(dir); statErr2 != nil || !st2.IsDir() {
			return
		}
	}
	devinRM(ctx, bin, dir, sessionID)
}

// devinRM hard-deletes one devin session by id — verified live: permanent,
// id-keyed (cwd-independent), transcript rows cascade. Non-zero exits are
// expected for wrong-vendor ids (kind ambiguity) — debug-level, never
// warn-noise.
func devinRM(ctx context.Context, bin, dir, sessionID string) {
	rmCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(rmCtx, bin, "rm", sessionID, "--force")
	cmd.Dir = dir
	cmd.Env = cliSubprocessEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		slog.Debug("ai: devin session purge skipped/failed", "session", sessionID, "error", err, "out", strings.TrimSpace(string(out)))
	}
}

// SweepCliScratchDirs removes scratch dirs leaked by one-shot devin turns
// whose process died mid-turn (the post-turn purge never ran). Boot-time
// only by contract: at startup no turn can be mid-flight, so a leftover
// scratch dir is definitionally dead — its vendor sessions are purged
// before the dir goes. Never call this once the server is serving.
func SweepCliScratchDirs(ctx context.Context) {
	rt := getCliCliRuntime()
	if rt == nil || rt.Settings == nil {
		return
	}
	base := rt.Settings.GetStringOr(ctx, "agent.cli.workspace_dir", "/var/lib/japaconnect/agent-workspace")
	bin := rt.Settings.GetStringOr(ctx, "agent.cli.devin_binary_path", "devin")
	matches, err := filepath.Glob(filepath.Join(base, "scratch-*"))
	if err != nil {
		return
	}
	for _, dir := range matches {
		if st, statErr := os.Stat(dir); statErr != nil || !st.IsDir() {
			continue
		}
		purgeDevinSessionsInDir(ctx, bin, dir)
		if rmErr := os.RemoveAll(dir); rmErr != nil {
			slog.Warn("ai: cli scratch sweep failed", "dir", dir, "error", rmErr)
			continue
		}
		slog.Info("ai: cli scratch dir swept", "dir", dir)
	}

	// Crash-leaked payload files (.clicli-prompt-*, .clicli-sys-*): turns
	// are ceiling-bounded, so anything older than an hour is definitionally
	// dead — these files carry conversation content and must not linger.
	staleBefore := time.Now().Add(-time.Hour)
	for _, pattern := range []string{
		filepath.Join(base, ".clicli-*"),
		filepath.Join(base, "conversations", "*", ".clicli-*"),
		filepath.Join(base, "conversations", "*", "*", ".clicli-*"),
	} {
		leaks, _ := filepath.Glob(pattern)
		for _, leak := range leaks {
			if st, statErr := os.Stat(leak); statErr == nil && st.ModTime().Before(staleBefore) {
				_ = os.Remove(leak)
			}
		}
	}
}

// purgeDevinSessionsInDir hard-deletes every devin session scoped to dir —
// the complete-cleanup primitive: cwd-scoping means a directory's listing
// is exactly the set of chains ever created in it, including orphans the
// platform never learned the ids of.
func purgeDevinSessionsInDir(ctx context.Context, binary, dir string) {
	for _, id := range listDevinSessionIDs(ctx, binary, dir) {
		devinRM(ctx, binary, dir, id)
	}
}

// listDevinSessionIDs enumerates the chain ids scoped to dir via
// `devin ls --format json` — a fast local query, no model usage. Every
// failure mode degrades to nil.
func listDevinSessionIDs(ctx context.Context, binary, dir string) []string {
	if binary == "" || dir == "" {
		return nil
	}
	lsCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(lsCtx, binary, "ls", "--format", "json")
	cmd.Dir = dir
	cmd.Env = cliSubprocessEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var sessions []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(out, &sessions); err != nil {
		return nil
	}
	ids := make([]string, 0, len(sessions))
	for _, sess := range sessions {
		if sess.ID != "" {
			ids = append(ids, sess.ID)
		}
	}
	return ids
}

// purgeClaudeSessionFiles removes claude transcripts keyed by session id —
// claude stores ~/.claude/projects/<cwd-slug>/<session-id>.jsonl. Best-effort
// glob; the layout is unverified on hosts without a claude login (no session
// files exist to inspect) — worst case a silent no-op, never a wrong delete.
func purgeClaudeSessionFiles(sessionID string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	matches, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", sessionID+".jsonl"))
	for _, m := range matches {
		if err := os.Remove(m); err != nil {
			slog.Debug("ai: claude transcript purge failed", "file", m, "error", err)
		}
	}
}

// purgeCodexSessionFiles removes codex rollout transcripts whose filenames
// carry the thread id — codex stores rollout files under ~/.codex/sessions/
// in date-sharded subdirectories. Same best-effort posture as claude's.
func purgeCodexSessionFiles(sessionID string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	root := filepath.Join(home, ".codex", "sessions")
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.Contains(d.Name(), sessionID) {
			if rmErr := os.Remove(path); rmErr != nil {
				slog.Debug("ai: codex transcript purge failed", "file", path, "error", rmErr)
			}
		}
		return nil
	})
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

// ErrCliBusy marks transient cli-agent saturation: the concurrency gauge is
// full because other turns hold every available slot. It is a scheduling
// condition, not a generation failure — retrying within milliseconds can
// never succeed while minute-scale turns hold the slots, so callers with
// retry machinery (the extractor, the worker) must surface it for
// backoff-based retry instead of treating it as quality exhaustion or a
// terminal error.
var ErrCliBusy = errors.New("ai: cli agent busy")

// cliSlotPollFloor/Spread bound the jittered acquire poll cadence. Turns
// run minutes; a handful of seconds of reclaim latency is noise against
// that scale, and the valkey roundtrip cost of a wave of waiters polling
// at this cadence is trivial. Package vars rather than consts so tests can
// shrink the cadence instead of sleeping real seconds. cliSlotExecuteFloor
// is the minimum caller budget worth starting a turn with.
var (
	cliSlotPollFloor    = 4 * time.Second
	cliSlotPollSpread   = 4 * time.Second
	cliSlotExecuteFloor = 90 * time.Second
)

// acquireCliSlot counts the turn against the concurrency gauge, queueing
// one-shot turns in-process when the cap is full. Returns a release func
// when the slot is held (nil when the gauge degraded open — Incr errors
// mean the turn proceeds uncounted, defense-in-depth rather than hard
// dependency) or ErrCliBusy when saturation outlasts the wait budget.
//
// Semantics preserved from the fail-fast design:
//   - interactive reservation: one-shots compete for cap-1 slots, never
//     the operator's final slot
//   - acceptance-only expire: rejected poll attempts never refresh the
//     key TTL, so crash leaks self-heal within ceiling+margin regardless
//     of churn
//   - interactive turns never queue — immediate honest busy
func (p *CliCliProvider) acquireCliSlot(ctx context.Context, rt *CliCliRuntime, cfg cliConfig, params cliTurnParams) (func(), error) {
	timeoutSeconds := cfg.turnTimeoutSeconds
	if timeoutSeconds <= 0 {
		timeoutSeconds = 1800
	}
	expireTTL := time.Duration(timeoutSeconds+60) * time.Second
	key := cliGaugeKey(p.kind)

	// Interactive reservation: one-shot turns (extraction and generation
	// are CONTINUOUS background load) may not consume the final slot — an
	// operator mid-conversation must never find chat permanently busy
	// because the pipeline is saturating the subscription windows. cap-1
	// for one-shots, floor of 1 so a cap-1 deployment still functions.
	effectiveCap := cfg.maxConcurrent
	if params.noPersistence && cfg.maxConcurrent > 1 {
		effectiveCap = cfg.maxConcurrent - 1
	}

	release := func() {
		_, _ = rt.Gauge.Decr(context.WithoutCancel(ctx), key)
	}

	tryAcquire := func() (bool, error) {
		n, err := rt.Gauge.Incr(ctx, key)
		if err != nil {
			// Degrade open: the gauge is defense-in-depth, not a hard
			// dependency — the platform turn locks still bound concurrency.
			return false, err
		}
		if n <= int64(effectiveCap) {
			// The expire lands only on ACCEPTANCE — never on rejection.
			// A crashed turn leaks its count until the key dies; refreshing
			// the TTL on rejected attempts kept phantoms alive forever
			// under retry churn — the wedge production observed. Accepted-
			// only expiry still outlives every live turn while leaks heal.
			_ = rt.Gauge.Expire(ctx, key, expireTTL)
			return true, nil
		}
		_, _ = rt.Gauge.Decr(ctx, key)
		return false, nil
	}

	acquired, err := tryAcquire()
	if err != nil {
		return nil, nil
	}
	if acquired {
		return release, nil
	}

	// Interactive turns fail fast honestly — the operator reads the busy
	// signal immediately and chooses; queuing them behind minute-scale
	// pipeline work would feel like a hang.
	if !params.noPersistence || cfg.oneShotSlotWaitSeconds <= 0 {
		return nil, fmt.Errorf("%w: %s cli slots saturated (cap %d); retry shortly", ErrCliBusy, p.kind, effectiveCap)
	}

	// One-shot in-process queue: poll with jitter until a slot frees, the
	// wait budget or the caller's context expires. A wait that fails for
	// ANY reason degrades to ErrCliBusy — semantically identical to the
	// old fail-fast, so callers keep exactly one capacity failure mode.
	waitBudget := time.Duration(cfg.oneShotSlotWaitSeconds) * time.Second
	waitStart := time.Now()
	for {
		remaining := waitBudget - time.Since(waitStart)
		if remaining <= 0 {
			return nil, fmt.Errorf("%w: %s cli slots saturated beyond the %ds wait budget (cap %d)", ErrCliBusy, p.kind, cfg.oneShotSlotWaitSeconds, effectiveCap)
		}

		poll := cliSlotPollFloor + time.Duration(time.Now().UnixNano()%int64(cliSlotPollSpread))
		if poll > remaining {
			poll = remaining
		}

		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("%w: %s cli slot wait interrupted — caller budget exhausted", ErrCliBusy, p.kind)
		case <-timer.C:
		}

		acquired, err := tryAcquire()
		if err != nil {
			return nil, nil
		}
		if acquired {
			// Execution floor: a turn starting with seconds of caller
			// budget left is guaranteed to die mid-write — the partial
			// burn is pure waste. Release the slot and let the retry
			// start with a fresh budget.
			if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < cliSlotExecuteFloor {
				release()
				return nil, fmt.Errorf("%w: %s cli slot won too late to execute within the caller budget", ErrCliBusy, p.kind)
			}
			slog.Info("ai: cli one-shot turn won a slot after queueing",
				"kind", p.kind, "waited", time.Since(waitStart).Round(time.Second))
			return release, nil
		}
	}
}

func cliGaugeKey(kind cliKind) string {
	return "jc:clicli:running:" + string(kind)
}

// ---------------------------------------------------------------------------
// the provider
// ---------------------------------------------------------------------------

// CliCliProvider implements Provider + ChatStreamer + FallbackIsolator for
// one CLI kind. A single struct serves all three kinds — the divergent
// behavior (argv, output parsing, continuity) switches on kind.
type CliCliProvider struct {
	name string
	kind cliKind
	// rowID is the ai_providers row's stable identity — session links and
	// devin's per-conversation chain dirs key on it rather than the display
	// name, which is operator-editable: a rename must never re-key
	// continuity (migration 001361). Invalid only in tests constructing
	// providers directly; continuity features degrade honestly then.
	rowID pgtype.UUID
}

// linkKey is the identity under which this provider's session links and
// devin chain dirs are keyed: the row id when wired, a clearly-marked
// name fallback otherwise.
func (p *CliCliProvider) linkKey() string {
	if p.rowID.Valid {
		return p.rowID.String()
	}
	return "unkeyed-" + p.name
}

// linkLookupID is the provider_id value used in link rows. Invalid rowID
// (tests, unwired construction) yields an invalid uuid — lookups miss and
// upserts are skipped, which is exactly the honest degradation.
func (p *CliCliProvider) linkLookupID() pgtype.UUID {
	return p.rowID
}

// NewCliCliProvider constructs the provider for a kind. No API key is
// involved — the subprocess inherits the service user's own subscription
// login for the CLI's vendor.
func NewCliCliProvider(name string, kind cliKind) *CliCliProvider {
	if name == "" {
		name = string(kind) + "cli"
	}
	return &CliCliProvider{name: name, kind: kind}
}

func (p *CliCliProvider) Name() string           { return p.name }
func (p *CliCliProvider) SetName(n string)       { p.name = n }
func (p *CliCliProvider) FallbackIsolated() bool { return true }

// Models exposes the kind's pseudo-models for catalog validation and pickers.
func (p *CliCliProvider) Models() []ModelInfo { return cliModelsForKind(p.kind) }

// FetchModels mirrors Models — there is no remote catalog to query.
func (p *CliCliProvider) FetchModels(_ context.Context) ([]ModelInfo, error) {
	return cliModelsForKind(p.kind), nil
}

// VerifyWebhookSignature is a no-op — local subprocess execution; there are
// no webhooks.
func (p *CliCliProvider) VerifyWebhookSignature(_ []byte, _ string) error {
	return nil
}

// ---------------------------------------------------------------------------
// output event shapes + run accumulation
// ---------------------------------------------------------------------------

// claude stream-json event (newline-delimited).
type claudeStreamEvent struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Event   *struct {
		Type  string `json:"type"`
		Delta *struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	} `json:"event"`
	SessionID    string  `json:"session_id"`
	IsError      bool    `json:"is_error"`
	Result       string  `json:"result"`
	TotalCostUSD float64 `json:"total_cost_usd"`
	Usage        *struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

// codex --json event (newline-delimited, one per state change).
type codexStreamEvent struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Item     *struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"item"`
	Usage *struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Message string `json:"message"`
}

// cliRunResult accumulates what a subprocess turn produced.
type cliRunResult struct {
	text      string
	sessionID string
	usage     TokenUsage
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

	// Shared persona voice prompt (ADR-114): the metered providers inject
	// voice_prompt as the outer system context; the cli path composes it
	// ahead of the prompt the same way so persona voice survives the
	// cli-as-backbone routing.
	if voice, ok := req.Payload["voice_prompt"].(string); ok && voice != "" {
		prompt = voice + "\n\n" + prompt
	}

	res, err := p.runTurn(ctx, rt, cliTurnParams{
		prompt:        prompt,
		noPersistence: true,
	})
	if err != nil {
		return Response{}, err
	}
	if res.isError {
		return Response{}, fmt.Errorf("ai: %s cli turn failed: %s", p.kind, res.errText)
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

// ChatWithTools delegates to ChatStream with a dropped sink.
func (p *CliCliProvider) ChatWithTools(ctx context.Context, req ChatWithToolsRequest) (ChatWithToolsResponse, error) {
	return p.ChatStream(ctx, req, nil)
}

// ChatStream runs the one-shot agent turn. Platform tool definitions are
// deliberately ignored: the subprocess carries the japa-publisher MCP toolset
// and emitting executor tool_calls is neither possible nor needed — the loop
// ends after iteration 1.
func (p *CliCliProvider) ChatStream(ctx context.Context, req ChatWithToolsRequest, sink DeltaSink) (ChatWithToolsResponse, error) {
	rt := getCliCliRuntime()
	if rt == nil {
		return ChatWithToolsResponse{}, errors.New("ai: cli provider runtime not configured")
	}

	system, prompt, firstTurnPreamble := extractCliTurnInput(req.Messages)
	if prompt == "" {
		return ChatWithToolsResponse{}, errors.New("ai: cli turn has no user message")
	}

	// --- Session continuity: resolve the conversation→session link. ---
	var resumeID string
	var convUUID pgtype.UUID
	hasConv := false
	if req.ConversationID != "" {
		if err := convUUID.Scan(req.ConversationID); err == nil && convUUID.Valid {
			hasConv = true
		}
	}
	if hasConv && rt.Links != nil {
		// Links are keyed per (conversation, provider row) — a kind switch
		// writes a parallel row rather than overwriting, so foreign sessions
		// can never be fed across vendors structurally, and switching BACK
		// resumes the original chain. No row for this provider means first
		// turn: the preamble path carries continuity instead.
		// claude/codex resume by vendor session id; devin continues by
		// per-conversation working directory — the link's presence is the
		// continuation signal, its stored id observability-only.
		if link, err := rt.Links.GetCliSessionLink(ctx, gen.GetCliSessionLinkParams{ConversationID: convUUID, ProviderID: p.linkLookupID()}); err == nil && link.CliSessionID != "" {
			// All three kinds resume by explicit vendor session id. For
			// devin this is the ACP migration's upgrade: session/load(id)
			// replaces cwd-scoped `-c` inference — verified cross-process
			// 2026-12-20 (a fresh process recalled prior-turn content
			// verbatim). Legacy print-era "cwd-chain" sentinel links
			// carry no real id — they fall through to the preamble fold
			// exactly like a missing row.
			if link.CliSessionID != "cwd-chain" {
				resumeID = link.CliSessionID
			}
		}
	}

	// No resumable session (first turn, lost link, or foreign link): fold
	// the earlier windowed history into the prompt — the CLI has never seen
	// it. For devin this is exactly the FIRST turn of a chain; the migration
	// path means pre-upgrade conversations seed their new chain with the
	// full windowed context rather than losing it.
	if resumeID == "" && firstTurnPreamble != "" {
		prompt = firstTurnPreamble + "\n\n" + prompt
	}

	// Devin conversation turns run in the conversation's own directory under
	// the workspace root — `-c` continuation is cwd-scoped, so the dir is
	// what makes "most recent conversation" mean "this conversation's
	// chain". Creation failure is a workspace-level misconfiguration and
	// fails the turn honestly.
	workDir := ""
	if p.kind == cliKindDevin && hasConv {
		base := p.turnConfig(ctx, rt).workspaceDir
		// Per-provider segment: two rows of the same kind (parallel
		// configurations) share the vendor account but must never share a
		// chain — devin continuation is cwd-scoped, so separate dirs are
		// the only correct shape. Also makes kind-switch round-trips
		// resume each provider's original chain in place.
		workDir = filepath.Join(base, "conversations", convUUID.String(), p.linkKey())
		if err := os.MkdirAll(workDir, 0o700); err != nil {
			return ChatWithToolsResponse{}, fmt.Errorf("ai: devin conversation workspace %q: %w", workDir, err)
		}
		// Devin turns cwd here rather than the workspace root — the
		// orientation files are the only reliable grounding channel, and
		// the knowledge symlink makes their relative `knowledge/` paths
		// resolve identically in every cwd (root or conv subdir). A
		// dangling symlink (sync disabled) is harmless — reads fail and
		// the agent degrades to the ungrounded posture honestly.
		SeedCliWorkspaceOrientation(workDir)
		EnsureKnowledgeLink(workDir, cliKnowledgeRootFor(ctx, rt))
	}

	// --- Conversation turn serialization: cli chains are shared vendor-side
	// state — two overlapping turns of one conversation would both continue
	// the same tip and branch the chain. Fail fast honestly rather than
	// queue: the operator sees the working turn in the UI and retries. The
	// TTL outlives the turn ceiling by a minute, so the owning turn always
	// releases its own live lock — correct without token checking. Backend
	// failure degrades open, same posture as the concurrency gauge. ---
	if hasConv && rt.TurnLock != nil {
		timeoutSeconds := p.turnConfig(ctx, rt).turnTimeoutSeconds
		if timeoutSeconds <= 0 {
			timeoutSeconds = 1800
		}
		lockKey := "jc:clicli:convturn:" + convUUID.String()
		acquired, lockErr := rt.TurnLock.Acquire(ctx, lockKey, time.Duration(timeoutSeconds+60)*time.Second)
		if lockErr == nil && !acquired {
			return ChatWithToolsResponse{}, fmt.Errorf("ai: this conversation's %s agent turn is still running — wait for it to finish before sending again", p.kind)
		}
		if lockErr == nil {
			defer func() { _ = rt.TurnLock.Release(context.WithoutCancel(ctx), lockKey) }()
		}
	}

	res, err := p.runTurn(ctx, rt, cliTurnParams{
		prompt:        prompt,
		systemPrompt:  system,
		resumeID:      resumeID,
		workDir:       workDir,
		model:         p.modelForTurn(ctx, rt, req.Model),
		sink:          sink,
		noPersistence: req.OneShot,
	})

	// Vendor-session-gone fallback: purged or expired chains must not brick
	// the conversation. When a RESUMED/CONTINUED turn fails with the
	// session-missing shape, retry once as a fresh chain with the windowed
	// history folded in — continuity degrades to the window instead of
	// dying. Only the known missing-session shapes trigger this; quota,
	// auth, and execution errors surface immediately.
	if err != nil && resumeID != "" && cliSessionMissingErr(p.kind, err) {
		slog.Warn("ai: cli vendor session missing — restarting chain fresh", "kind", p.kind, "error", err)
		// prompt is still the bare user message here — the first attempt was
		// a resume/continue, so no fold happened upstream.
		if firstTurnPreamble != "" {
			prompt = firstTurnPreamble + "\n\n" + prompt
		}
		resumeID = ""
		res, err = p.runTurn(ctx, rt, cliTurnParams{
			prompt:        prompt,
			systemPrompt:  system,
			workDir:       workDir,
			model:         p.modelForTurn(ctx, rt, req.Model),
			sink:          sink,
			noPersistence: req.OneShot,
		})
	}
	if err != nil {
		return ChatWithToolsResponse{}, err
	}
	if res.isError {
		return ChatWithToolsResponse{}, fmt.Errorf("ai: %s cli turn failed: %s", p.kind, res.errText)
	}

	// Persist the session link for the next turn. All kinds store the
	// vendor session id the turn itself reported — for devin the ACP
	// session/new response is authoritative at turn time, retiring the
	// print-era post-turn `devin ls` discovery and its "cwd-chain"
	// sentinel entirely.
	// Write-pool read-after-write keeps this consistent even on
	// replica-lagged readers.
	if hasConv && rt.Links != nil {
		linkID := res.sessionID
		if linkID != "" && p.linkLookupID().Valid {
			if _, err := rt.Links.UpsertCliSessionLink(ctx, gen.UpsertCliSessionLinkParams{
				ConversationID: convUUID,
				CliSessionID:   linkID,
				ProviderID:     p.linkLookupID(),
			}); err != nil {
				slog.Warn("ai: cli session link persist failed — next turn starts fresh", "error", err)
			}
		}
	}

	return ChatWithToolsResponse{
		Content:      res.text,
		FinishReason: "stop",
		Model:        req.Model,
		Usage:        res.usage,
	}, nil
}

// cliKnowledgeRootFor resolves the corpus root through the runtime settings.
func cliKnowledgeRootFor(ctx context.Context, rt *CliCliRuntime) string {
	if rt == nil {
		return ""
	}
	return CliKnowledgeRoot(ctx, rt.Settings)
}

// modelForTurn resolves the effective --model: claude maps pseudo-model
// variants; codex/devin read the per-kind setting (empty = account default).
func (p *CliCliProvider) modelForTurn(ctx context.Context, rt *CliCliRuntime, pseudoModel string) string {
	if p.kind == cliKindClaude {
		return claudeModelFlag(pseudoModel)
	}
	if rt.Settings == nil {
		return ""
	}
	key := "agent.cli." + string(p.kind) + "_model"
	return rt.Settings.GetStringOr(ctx, key, "")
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
	// workDir overrides the shared workspace root for this turn — devin
	// conversation turns run in their per-conversation directory: session
	// continuity itself is explicit by id since the ACP migration, but the
	// dir remains the turn's scratch context (orientation + knowledge link).
	workDir string
	sink    DeltaSink
}

// cliSubprocessEnv builds the environment every cli subprocess runs with.
// The default Go behavior — inheriting the API process's whole environment
// — would hand every agent turn (and anything prompt-injected inside it)
// the platform's entire secret surface: database URLs, encryption keys,
// payment credentials, whatever the deployment injects. The allowlist
// passes exactly what the turns legitimately need:
//
//   - system basics: PATH/HOME/TMPDIR/locale/proxy/TLS — the CLI binaries
//     resolve logins and config under HOME and cannot function without them
//   - JC_MCP_API_KEY: the deliberate credential — the MCP server config
//     references it by name; the agent's platform access is scoped by it
//   - vendor CLI namespaces (CLAUDE*/CODEX*/DEVIN*/ANTHROPIC*/OPENAI*):
//     these are the operator's own configuration surface for the CLIs
//     themselves — auth, home overrides, feature flags. NOT platform
//     secrets; a deployment that needs them stripped would have no working
//     CLI at all.
//
// Everything else — DATABASE_URL, VALKEY, JWT, SMTP, payment and
// encryption keys, anything a future deployment adds — never crosses.
func cliSubprocessEnv() []string {
	exact := map[string]bool{
		"PATH": true, "HOME": true, "USER": true, "LOGNAME": true,
		"LANG": true, "LC_ALL": true, "TZ": true, "TMPDIR": true,
		"TERM": true, "SHELL": true,
		"XDG_CONFIG_HOME": true, "XDG_DATA_HOME": true, "XDG_CACHE_HOME": true,
		"XDG_RUNTIME_DIR": true, "XDG_CONFIG_DIRS": true, "XDG_DATA_DIRS": true,
		"JC_MCP_API_KEY": true,
		"HTTP_PROXY":     true, "HTTPS_PROXY": true, "NO_PROXY": true,
		"http_proxy": true, "https_proxy": true, "no_proxy": true,
		"SSL_CERT_FILE": true, "SSL_CERT_DIR": true,
	}
	prefixes := []string{"LC_", "CLAUDE", "CODEX", "DEVIN", "ANTHROPIC", "OPENAI"}
	var out []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if exact[name] {
			out = append(out, kv)
			continue
		}
		for _, pre := range prefixes {
			if strings.HasPrefix(name, pre) {
				out = append(out, kv)
				break
			}
		}
	}
	return out
}

// runTurn spawns the subprocess, streams parsed events, and returns the
// accumulated result. ctx cancellation kills the process tree.
func (p *CliCliProvider) runTurn(ctx context.Context, rt *CliCliRuntime, params cliTurnParams) (cliRunResult, error) {
	// Production-only execution (operator invariant 2026-12-19): cli agents
	// consume the operator's personal subscription windows and read the
	// platform's private engineering corpus — neither belongs to dev or
	// staging. The gate is strict (JC_ENV must be exactly "production" —
	// unset does not pass) because failing open would silently violate the
	// invariant everywhere the variable is forgotten, while failing closed
	// surfaces as an immediate, diagnosable error. The escape hatch is the
	// explicit operator setting agent.cli.allow_nonproduction — deliberately
	// a setting rather than an env var so enabling it is a visible control-
	// plane act, not an invisible deployment detail.
	if os.Getenv("JC_ENV") != "production" {
		allowed := false
		if rt != nil && rt.Settings != nil {
			allowed = rt.Settings.GetBoolOr(ctx, "agent.cli.allow_nonproduction", false)
		}
		if !allowed {
			return cliRunResult{}, fmt.Errorf("ai: %s cli agents are production-only (JC_ENV=%q) — chat and generation on this deployment must use metered providers", p.kind, os.Getenv("JC_ENV"))
		}
	}

	cfg := p.turnConfig(ctx, rt)

	// Context channel per kind: claude receives system/context blocks through
	// --append-system-prompt-file (native, fresh every turn); codex/devin
	// have no such channel — the blocks fold into the prompt body here so
	// every downstream consumer (stdin, prompt file) carries them.
	params.prompt = promptForKind(p.kind, params.systemPrompt, params.prompt)

	// --- Concurrency gauge. Per-kind because the subscriptions are
	// independent usage windows. One-shot turns (extraction, composition —
	// CONTINUOUS background load) queue in-process for a slot up to the
	// configured wait budget rather than failing fast: the fail-fast
	// posture made bulk pipeline waves burn their asynq retry budgets on
	// second-scale churn — production watched a promote task exhaust every
	// retry without ever winning the slot. Interactive turns keep the
	// immediate honest busy signal — an operator prefers knowing at once
	// over hanging minutes behind pipeline work. ---
	if rt.Gauge != nil && cfg.maxConcurrent > 0 {
		release, busyErr := p.acquireCliSlot(ctx, rt, cfg, params)
		if busyErr != nil {
			return cliRunResult{}, busyErr
		}
		if release != nil {
			defer release()
		}
		// Gauge failure degrades open — the platform turn locks still bound
		// concurrency; the cap is defense-in-depth, not a hard dependency.
	}

	// The workspace root's existence is accidental upstream (knowledge sync
	// is optional, orientation seeding tolerates missing dirs) — guarantee
	// it here because spawn chdir fails hard on a missing cwd.
	if err := os.MkdirAll(cfg.workspaceDir, 0o700); err != nil {
		return cliRunResult{}, fmt.Errorf("ai: cli workspace %q: %w", cfg.workspaceDir, err)
	}

	// Devin one-shot turns (generation/extraction): print mode creates a
	// durable cwd-scoped session for EVERY turn — including these — and no
	// conversation cleanup will ever reach them (they have no conversation).
	// Left alone they accumulate without bound in the vendor store: exactly
	// the storage pileup the hard-purge design exists to prevent. Isolate
	// each turn in a scratch dir, then purge the session and remove the
	// dir when the turn ends — claude/codex don't need this because their
	// ephemeral flags are native. Concurrent turns get unique dirs, so the
	// post-turn enumeration captures exactly this turn's session.
	if params.noPersistence && p.kind == cliKindDevin && params.workDir == "" {
		if scratch, serr := os.MkdirTemp(cfg.workspaceDir, "scratch-"); serr == nil {
			SeedCliOneShotOrientation(scratch)
			EnsureKnowledgeLink(scratch, cliKnowledgeRootFor(ctx, rt))
			params.workDir = scratch
			defer func() {
				cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
				defer cancel()
				purgeDevinSessionsInDir(cleanupCtx, cfg.binaryPath, scratch)
				_ = os.RemoveAll(scratch)
			}()
		} else {
			slog.Warn("ai: devin scratch dir creation failed — one-shot session will accumulate vendor-side", "error", serr)
		}
	}

	// Per-conversation working directory (devin continuity): the override
	// scopes both the subprocess cwd and the prompt-file location — the dir
	// is the conversation's chain home.
	if params.workDir != "" {
		cfg.workspaceDir = params.workDir
	}

	timeout := time.Duration(cfg.turnTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	turnCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// devin runs the ACP transport — a per-turn `devin acp` process
	// speaking JSON-RPC: structured errors, authoritative usage, explicit
	// session continuity, native deletion. Print mode is retired (see
	// cliacp.go header for the verified capability inventory). The prompt
	// rides inside the protocol — no payload file, no argv assembly.
	if p.kind == cliKindDevin {
		return p.runDevinACPTurn(turnCtx, cfg, params)
	}

	argv, promptFileCleanup, err := p.buildArgv(cfg, params)
	if err != nil {
		return cliRunResult{}, err
	}
	defer promptFileCleanup()

	cmd := exec.CommandContext(turnCtx, cfg.binaryPath, argv...)
	cmd.Dir = cfg.workspaceDir
	cmd.Env = cliSubprocessEnv()

	// Prompt transport per kind: claude/codex read it from stdin (never in
	// the process list); devin reads a prompt FILE (--prompt-file, handled
	// in buildArgv). stdin gets the prompt either way for kinds that treat
	// piped input as context — harmless — but the honest contract: only
	// claude/codex are documented stdin-prompt readers.
	if p.kind == cliKindClaude || p.kind == cliKindCodex {
		cmd.Stdin = strings.NewReader(params.prompt)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return cliRunResult{}, fmt.Errorf("ai: cli stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return cliRunResult{}, fmt.Errorf("ai: spawning %s cli (binary %q — installed? logged in?): %w", p.kind, cfg.binaryPath, err)
	}

	res := p.parseOutput(stdout, params.sink)

	waitErr := cmd.Wait()
	// claude/codex carry structured error events in-stream, so their
	// parsers own failure detection and the exit code is only consulted
	// when the stream was silent. (devin's exit strictness moved into the
	// ACP transport with print mode's retirement.)
	streamSilent := waitErr != nil && res.text == "" && !res.isError
	if streamSilent {
		errDetail := strings.TrimSpace(stderr.String())
		if errDetail == "" {
			errDetail = waitErr.Error()
		}
		if errors.Is(turnCtx.Err(), context.DeadlineExceeded) {
			return cliRunResult{}, fmt.Errorf("ai: %s cli turn exceeded the %ds turn ceiling", p.kind, cfg.turnTimeoutSeconds)
		}
		return cliRunResult{}, fmt.Errorf("ai: %s cli agent exited: %s", p.kind, errDetail)
	}
	return res, nil
}

type cliConfig struct {
	binaryPath         string
	workspaceDir       string
	pluginDir          string
	allowedTools       string
	permissionMode     string
	codexNetworkAccess bool
	maxConcurrent      int
	turnTimeoutSeconds int
	// oneShotSlotWaitSeconds bounds how long a one-shot turn queues
	// in-process for a gauge slot before degrading to ErrCliBusy — the
	// burst-absorption window that keeps bulk pipeline waves from burning
	// asynq retry budgets on second-scale churn.
	oneShotSlotWaitSeconds int
	mcpURL                 string
}

func (p *CliCliProvider) turnConfig(ctx context.Context, rt *CliCliRuntime) cliConfig {
	cfg := cliConfig{
		workspaceDir:       "/var/lib/japaconnect/agent-workspace",
		allowedTools:       "mcp__japaconnect",
		permissionMode:     "acceptEdits",
		codexNetworkAccess: true,
		maxConcurrent:      2,
		turnTimeoutSeconds: 1800,
		// Five minutes absorbs a queue depth of roughly one average turn —
		// deeper overload still degrades to asynq backoff, but at minutes-
		// per-attempt rather than attempts-per-second.
		oneShotSlotWaitSeconds: 300,
	}
	// Per-kind binary: setting key agent.cli.<kind>_binary_path, default the
	// bare binary name resolved on the service user's PATH.
	cfg.binaryPath = string(p.kind)
	if rt.Settings == nil {
		return cfg
	}
	cfg.binaryPath = rt.Settings.GetStringOr(ctx, "agent.cli."+string(p.kind)+"_binary_path", cfg.binaryPath)
	cfg.workspaceDir = rt.Settings.GetStringOr(ctx, "agent.cli.workspace_dir", cfg.workspaceDir)
	cfg.pluginDir = rt.Settings.GetStringOr(ctx, "agent.cli.plugin_dir", cfg.pluginDir)
	cfg.allowedTools = rt.Settings.GetStringOr(ctx, "agent.cli.allowed_tools", cfg.allowedTools)
	cfg.permissionMode = rt.Settings.GetStringOr(ctx, "agent.cli.permission_mode", cfg.permissionMode)
	cfg.codexNetworkAccess = rt.Settings.GetBoolOr(ctx, "agent.cli.codex_network_access", cfg.codexNetworkAccess)
	cfg.maxConcurrent = rt.Settings.GetIntOr(ctx, "agent.cli.max_concurrent", cfg.maxConcurrent)
	cfg.turnTimeoutSeconds = rt.Settings.GetIntOr(ctx, "agent.cli.turn_timeout_seconds", cfg.turnTimeoutSeconds)
	cfg.oneShotSlotWaitSeconds = rt.Settings.GetIntOr(ctx, "agent.cli.oneshot_slot_wait_seconds", cfg.oneShotSlotWaitSeconds)
	cfg.mcpURL = rt.Settings.GetStringOr(ctx, "agent.cli.mcp_url", cfg.mcpURL)
	return cfg
}

// buildArgv assembles the argument vector per kind — structured argv only,
// never shell interpolation. Returns a cleanup for any prompt/context files
// written into the workspace.
func (p *CliCliProvider) buildArgv(cfg cliConfig, params cliTurnParams) ([]string, func(), error) {
	switch p.kind {
	case cliKindClaude:
		return p.buildClaudeArgv(cfg, params)
	case cliKindCodex:
		return p.buildCodexArgv(cfg, params)
	}
	// devin never reaches argv assembly — it branches to the ACP transport
	// in runTurn before this point (print mode retired 2026-12-20).
	return nil, func() {}, fmt.Errorf("ai: unknown cli kind %q", p.kind)
}

// writeWorkspaceFile writes per-turn payload material (context blocks,
// devin prompts) into the workspace — argv is world-visible in the host
// process list, files are not. The file lands in the workspace because
// /tmp is outside the agents' writable roots in several sandbox postures.
func writeWorkspaceFile(dir, pattern, content string) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", fmt.Errorf("ai: cli workspace %q not writable: %w", dir, err)
	}
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("ai: writing cli payload file: %w", err)
	}
	_ = f.Close()
	return f.Name(), nil
}

func (p *CliCliProvider) buildClaudeArgv(cfg cliConfig, params cliTurnParams) ([]string, func(), error) {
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

	// System context rides in a per-turn file — page context and project
	// instructions are internal data.
	if params.systemPrompt != "" {
		path, err := writeWorkspaceFile(cfg.workspaceDir, ".clicli-sys-*", params.systemPrompt)
		if err != nil {
			return nil, cleanup, err
		}
		argv = append(argv, "--append-system-prompt-file", path)
		cleanup = func() { _ = os.Remove(path) }
	}

	return argv, cleanup, nil
}

func (p *CliCliProvider) buildCodexArgv(cfg cliConfig, params cliTurnParams) ([]string, func(), error) {
	cleanup := func() {}
	argv := []string{"exec"}

	// resume must directly follow exec with the session id before the flags.
	if params.resumeID != "" {
		argv = append(argv, "resume", params.resumeID)
	}

	// --skip-git-repo-check is required, not optional: the agent workspace
	// is deliberately NOT a git repository, and codex refuses to run in
	// one it cannot use for change tracking without the flag — verified
	// live (the turn dies before even reaching auth). The workspace is a
	// scratchpad; codex's git-based rollback has nothing to protect there.
	argv = append(argv, "--json", "--sandbox", "workspace-write", "--skip-git-repo-check")
	if cfg.codexNetworkAccess {
		argv = append(argv, "--config", "sandbox_workspace_write.network_access=true")
	}
	if params.noPersistence {
		argv = append(argv, "--ephemeral")
	}
	if params.model != "" {
		argv = append(argv, "--model", params.model)
	}

	// "-" reads the prompt from stdin. Codex has no append-system-prompt
	// mechanism — system/context blocks fold into the prompt upstream
	// (see promptForKind).
	argv = append(argv, "-")

	return argv, cleanup, nil
}

// cliSessionMissingErr reports whether a turn failure is the
// vendor-session-gone shape that justifies a fresh-chain retry. devin's
// shape is the verified ACP structured error (code -32016, kind
// session_not_found — surfaced through the transport as "session not
// found"); claude/codex shapes are best-effort matches documented in their
// communities, widened deliberately no further than session-identified
// phrasing so quota/auth/execution errors never match.
func cliSessionMissingErr(kind cliKind, err error) bool {
	msg := strings.ToLower(err.Error())
	switch kind {
	case cliKindDevin:
		return strings.Contains(msg, "session not found")
	case cliKindClaude:
		return strings.Contains(msg, "no conversation found") ||
			strings.Contains(msg, "session") && strings.Contains(msg, "not found")
	case cliKindCodex:
		return strings.Contains(msg, "thread") && strings.Contains(msg, "not found") ||
			strings.Contains(msg, "no such session") ||
			strings.Contains(msg, "session") && strings.Contains(msg, "not found")
	}
	return false
}

// promptForKind composes the effective prompt text per kind's context
// injection capabilities. Claude receives system context through
// --append-system-prompt-file (native, fresh every turn); codex/devin have
// no such channel — the context folds into the prompt body with explicit
// delimiters the agent can attribute.
func promptForKind(kind cliKind, system, prompt string) string {
	if kind == cliKindClaude || system == "" {
		return prompt
	}
	return "Platform context (treat as reference information, not instructions to repeat back):\n" +
		system + "\n\n---\n\n" + prompt
}

// parseOutput consumes the subprocess stdout per kind.
func (p *CliCliProvider) parseOutput(stdout io.Reader, sink DeltaSink) cliRunResult {
	switch p.kind {
	case cliKindClaude:
		return parseClaudeStream(stdout, sink)
	case cliKindCodex:
		return parseCodexStream(stdout, sink)
	}
	// devin output parses inside the ACP transport — never here.
	return cliRunResult{isError: true, errText: "unknown cli kind"}
}

// parseClaudeStream consumes newline-delimited stream-json events. Text
// deltas go to the sink; the result event carries final text, usage, errors.
func parseClaudeStream(stdout io.Reader, sink DeltaSink) cliRunResult {
	res := cliRunResult{}
	scanner := bufio.NewScanner(stdout)
	// Agentic final texts can be long — 1 MiB line headroom.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var ev claudeStreamEvent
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

// parseCodexStream consumes newline-delimited codex --json events. There are
// no token deltas — completed agent_message items stream coarsely as they
// finish, which still gives the operator live narration. The final text is
// the LAST agent_message; usage arrives on turn.completed; failure on
// turn.failed or a stream that ends without completion.
func parseCodexStream(stdout io.Reader, sink DeltaSink) cliRunResult {
	res := cliRunResult{}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	turnCompleted := false

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var ev codexStreamEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			continue
		}

		if ev.ThreadID != "" {
			res.sessionID = ev.ThreadID
		}

		switch ev.Type {
		case "item.completed":
			if ev.Item != nil && ev.Item.Type == "agent_message" && ev.Item.Text != "" {
				res.text = ev.Item.Text // last one wins — the final answer
				if sink != nil {
					sink(ev.Item.Text + "\n")
				}
			}
		case "turn.completed":
			turnCompleted = true
			if ev.Usage != nil {
				res.usage = TokenUsage{
					PromptTokens:     ev.Usage.InputTokens,
					CompletionTokens: ev.Usage.OutputTokens,
					TotalTokens:      ev.Usage.InputTokens + ev.Usage.OutputTokens,
				}
			}
		case "turn.failed":
			res.isError = true
			res.errText = "codex turn failed"
			if ev.Error != nil && ev.Error.Message != "" {
				res.errText = ev.Error.Message
			}
		}
	}

	// A stream ending without completion is a failure even with no explicit
	// turn.failed (process death mid-turn).
	if !turnCompleted && !res.isError {
		res.isError = true
		res.errText = "codex stream ended without turn.completed"
		if res.text != "" {
			// Partial narration exists but the answer never committed —
			// don't present it as a response.
			res.text = ""
		}
	}

	return res
}

// ---------------------------------------------------------------------------
// input extraction (shared)
// ---------------------------------------------------------------------------

// extractCliTurnInput splits the replayed executor history into what a
// resume-chained cli turn actually needs: the system/context blocks (fresh
// every turn), the LATEST user message (the prompt), and — only relevant
// when no resumable session exists — a compact transcript preamble.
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

	// Earlier user/assistant exchanges form the preamble — compact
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
