# Deploying CLI-Agent Providers (claudecli / codexcli / devincli)

JEOS v1.22.0 · 2026-12-21
Refs: `.jeos/specs/2026-12-21-cli-agent-provider.md`,
`.jeos/specs/2026-12-21-cli-agent-provider-multi.md`,
`internal/ai/clicli.go`, `migrations/001358_cli_agent_provider.up.sql`,
`docs/mcp-agent-setup.md` (credential model)

The CLI-agent providers let operator-class chat turns and generation jobs
execute as headless coding-agent subprocesses on the service user's own
vendor subscriptions — Claude Code, OpenAI Codex, Devin CLI — instead of
metered API keys. The subprocess does its platform work through the
japaconnect MCP server (`/api/v1/mcp`); the provider only ferry carries the
prompt in and the final text out. This page is the deployment topology
reference: what must exist on the host that runs the API process, and why.

## What the API process needs at runtime

When a turn executes, `internal/ai/clicli.go` spawns
`<binary> <args>` as a child of the API process with `cwd =
agent.cli.workspace_dir`. Everything the subprocess needs must therefore
exist **in the API process's own environment and filesystem**:

| Requirement | claude | codex | devin |
|---|---|---|---|
| Binary on PATH (or absolute path in `agent.cli.<kind>_binary_path`) | `claude` | `codex` (needs `node` as launcher — a bun symlinked as `node` works) | `devin` |
| Vendor login | claude.ai login or `CLAUDE_CODE_OAUTH_TOKEN` | ChatGPT login (`codex login`) | Devin login (manual-token flow works on any plan) |
| MCP registration | `claude mcp add --transport http --scope user japaconnect https://api.japa.to/api/v1/mcp --header 'X-API-Key: ${JC_MCP_API_KEY}'` | `[mcp_servers.japaconnect]` in `~/.codex/config.toml` with `env_http_headers = { "X-API-Key" = "JC_MCP_API_KEY" }` | `~/.config/devin/mcp_config.json` — see below |
| Extra permission wiring | `--allowedTools`/`--permission-mode` argv (adapter handles) | sandbox argv (adapter handles) | **`permissions.allow: ["mcp__japaconnect__*"]` in `~/.config/devin/config.json` — load-bearing, see below** |
| `JC_MCP_API_KEY` in the API process env | yes | yes | yes |
| Workspace dir writable | yes | yes | yes |

`JC_MCP_API_KEY` is a lane-scoped `jc_live_*` key minted for the service
identity — see `docs/mcp-agent-setup.md` for scope design. It is referenced
by env interpolation in every MCP config; the literal key never appears in
any config file. docker-compose passes it into the go-api container env
(`JC_MCP_API_KEY: ${JC_MCP_API_KEY:-}`); a host-run API must be started with
the variable exported (e.g. `set -a; . ./.env; set +a`).

### Devin config blocks (verbatim)

`~/.config/devin/mcp_config.json`:

```json
{
  "mcpServers": {
    "japaconnect": {
      "url": "https://api.japa.to/api/v1/mcp",
      "transport": "http",
      "headers": { "X-API-Key": "${JC_MCP_API_KEY}" }
    }
  }
}
```

`~/.config/devin/config.json` — merge, don't overwrite:

```json
{ "permissions": { "allow": ["mcp__japaconnect__*"] } }
```

The permissions rule is not optional hardening — it is load-bearing.
Devin's `accept-edits` mode auto-approves workspace file edits but
**rejects MCP tool calls in non-interactive mode** (verified by live smoke
test 2026-12-21: `rejected a tool call that requires confirmation`).
With the rule, the posture matches the other two adapters exactly:
platform MCP tools auto-run, workspace edits auto-approve, Bash prompts —
which non-interactive mode rejects — so shell execution stays effectively
denied. **Never use `--permission-mode dangerous` to work around the
rejection**: it auto-approves Bash too, far past the publishing posture.

### Codex config block (verbatim)

`~/.codex/config.toml`:

```toml
[mcp_servers.japaconnect]
url = "https://api.japa.to/api/v1/mcp"
env_http_headers = { "X-API-Key" = "JC_MCP_API_KEY" }
required = true
```

MCP traffic is not filtered by codex's command sandbox; the per-turn
`--sandbox workspace-write` plus `sandbox_workspace_write.network_access`
(argv, adapter-managed) governs the agent's own shell commands.

## Topology: the container problem

The stock API image (`Dockerfile`, Alpine + static Go binary) contains **no
CLI binaries and no node runtime**. CLI-agent turns therefore cannot execute
inside the stock container regardless of configuration — the spawn fails
with "binary not found". Two supported topologies:

### A. Host-run API (dev / smoke testing)

Run the API directly on a host where the CLIs are installed and logged in:

```bash
cd ~/japaconnect && set -a; . ./.env; set +a
go run ./cmd/api    # or the host-run flow you already use
```

Everything the subprocesses need (binaries, login state under the user's
home, user-scope MCP configs, the key in `.env`) is inherited naturally.
This is the fastest path to a working smoke test and the reference
environment in which the integration was verified (dev VPS, 2026-12-21:
devin print mode + `--prompt-file` + MCP `agent.capabilities` round-trip).

### B. CLIs inside the API container (prod-shaped)

The image must gain: a node-compatible runtime, the three CLI binaries,
and volume-mounted persistent state — vendor login credentials
(`~/.claude`, `~/.codex`, `~/.config/devin`), the MCP configs, and the
workspace dir. Login state is interactive and per-identity; it cannot be
baked into the image, hence volumes. This topology is deliberately not yet
implemented in the stock `Dockerfile` — it is a conscious deployment
decision (image weight, credential-volume operations) to make after the
host-run path has proven operational value. A third shape — a small
host-side executor service the API delegates spawning to — is the likely
long-term prod answer but is undesigned as of this writing.

## Platform-side setup (once the host is ready)

1. Control → AI Providers → create a row per CLI: type **Claude Code CLI**,
   **Codex CLI**, or **Devin CLI**. No API key — the type is keyless by
   design. Categories: `chat` for chat surfaces; add `content_generation`
   if studio generation should also run on subscription.
2. Members never see these models: the picker filters them without
   `agent.cli.use` (seeded to super-admin in migration 001358), and the
   send-time gate rejects them regardless.
3. **Never set a cli pseudo-model as `ai.model.default.chat`** — members
   would hit the permission gate on every send.
4. Pseudo-model ids: `claude-code` (+ `-sonnet`/`-opus`/`-haiku`),
   `codex-cli`, `devin-cli`.

## Operational truths to know before relying on it

- **Latency is minutes, not seconds.** Agentic subprocess turns are not
  interactive-chat-shaped. Keep a metered or BYOK model for quick Q&A;
  cli models are for real work.
- **Session continuity differs by kind.** claude/codex chain turns natively
  (`ai_cli_session_links`, one CLI session per platform conversation).
  devin is stateless in v1: every turn re-feeds the windowed history —
  the multi spec documents the upgrade path.
- **Concurrency cap.** `agent.cli.max_concurrent` (default 2) per kind via
  the `jc:clicli:running:<kind>` Valkey gauge (catalog-ref:
  `conventions/valkey-keys-catalog.md`). Over-cap turns fail fast honestly
  rather than queueing into the subscription window.
- **Usage windows are the vendor's.** Heavy batches hit the
  subscription's own rate windows (claude: 5-hour/7-day; codex/devin:
  plan-dependent). Errors surface honestly in chat.
- **Fallback isolation is invariant.** A failing cli turn never cascades
  into metered spend, and vice versa — enforced in the gateway, test-proven
  in both directions (`internal/ai/clicli_test.go`).
- **Writes are review-gated or not by the key owner's identity**, exactly
  as for any MCP client — probe `agent.capabilities`. An identity with
  `agent_skip_hitl: true` publishes directly; unattended automation should
  use a lane-scoped review-preserving identity (see
  `docs/mcp-agent-setup.md`).

## Subprocess environment isolation

Agent subprocesses do NOT inherit the API process's environment. The
platform passes an explicit allowlist: system basics (PATH/HOME/locale/
proxy/TLS), the deliberate `JC_MCP_API_KEY` credential, and vendor CLI
configuration namespaces (`CLAUDE*`/`CODEX*`/`DEVIN*`/`ANTHROPIC*`/
`OPENAI*` — the operator's own CLI configuration surface). Everything
else — database URLs, encryption keys, payment credentials, anything a
deployment injects — never crosses into the agent's hands, closing the
prompt-injection → secret-exfiltration channel at the environment level.

## Settings reference

All keys live in Control → Settings (catalog: `internal/control/settings_catalog.go`,
`conventions/system-settings-catalog.md`):

| key | default | notes |
|---|---|---|
| `agent.cli.claude_binary_path` | `claude` | per-kind binary path or bare name |
| `agent.cli.codex_binary_path` | `codex` | |
| `agent.cli.devin_binary_path` | `devin` | |
| `agent.cli.workspace_dir` | `/var/lib/japaconnect/agent-workspace` | subprocess cwd; must be writable by the API process user |
| `agent.cli.plugin_dir` | empty | claude-only `--plugin-dir` for japa-publisher; empty relies on user installation |
| `agent.cli.allowed_tools` | `mcp__japaconnect` | claude-only; Bash deliberately absent |
| `agent.cli.permission_mode` | `acceptEdits` | claude-only |
| `agent.cli.codex_model` | empty | `--model` override; empty = account default |
| `agent.cli.devin_model` | empty | same |
| `agent.cli.codex_network_access` | `true` | sandbox network for research |
| `agent.cli.max_concurrent` | `2` | per kind. Interactive reservation: one-shot turns (extraction/generation) may use at most cap−1 slots, so continuous background load can never starve chat of the last slot. Raise to 3+ if extraction throughput matters more |
| `agent.cli.turn_timeout_seconds` | `1800` | hard ceiling per turn |
| `agent.cli.knowledge_dir` | `/var/lib/japaconnect/agent-knowledge` | corpus location — deliberately outside the workspace (write-scope isolation); read-only between syncs |

## Storage hygiene

CLI vendors persist full session transcripts (the agent's entire working
process, not just the visible chat) in the service user's home. This is the
dominant storage cost of the integration — measured on the dev VPS:
`~/.local/share/devin` at 5GB after light use, of which 3.6GB is the
session transcript database.

**Conversation deletion purges.** Deleting a chat conversation hard-purges
its vendor transcripts: `devin rm` per chain id, claude/codex transcript
files by exact-id match — targeted strictly by the ids the platform itself
created, so interactive sessions on the same vendor account are never
touched. For devin the purge is enumeration-complete: cwd-scoping makes
`devin ls` in the conversation dir the authoritative set of chains,
catching even orphans whose link rows were never written. Purged chains
degrade gracefully even if they disappear out from under a live link: the
next turn restarts the chain fresh with the windowed history rather than
erroring.

**One-shot turns self-purge.** Generation and extraction turns have no
conversation, so conversation deletion could never reach them — and devin
print mode creates a durable vendor session for every turn, ephemeral
flags being claude/codex-only. Each devin one-shot therefore runs in a
per-turn scratch dir; when the turn ends its session is hard-purged and
the dir removed. Boot-time sweeping removes scratch leftovers from
process crashes. Without this, continuous intel extraction alone would
accumulate ~1,400 vendor sessions per day.

**What the platform does not do:**

- SQLite freelist reuse means devin's `sessions.db` caps its growth once
  purging happens, but the file does not shrink without a VACUUM — that is
  devin-tooling maintenance, deliberately not performed by the platform
  against the operator's own database
- `~/.local/share/devin/cli/_versions` accumulates superseded CLI binaries
  (1.1GB observed) — devin updater hygiene, prune per vendor documentation
- claude/codex file-based purge assumes their documented transcript layouts;
  unverifiable before first login on a host — worst case a silent no-op,
  never a wrong delete

## Workspace knowledge grounding

The cli agents arrive with zero japa.to internals knowledge — left
ungrounded, feature guides come out plausible-sounding but shallow or
wrong. The platform syncs the authoritative corpus at API startup (and
hourly thereafter) into `agent.cli.knowledge_dir` — default
`/var/lib/japaconnect/agent-knowledge`, deliberately OUTSIDE the agent
workspace — with orientation files (CLAUDE.md/AGENTS.md) teaching agents
to grep it. Agents reach it through `knowledge` symlinks in their working
directories.

Why outside the workspace: the workspace is the agents' writable
scratchpad and codex's workspace-write sandbox is cwd-scoped — a corpus
inside it is inside the agents' write scope; outside it is not. A
prompt-injected turn (e.g. through malicious content fetched during
research) therefore cannot poison the specs future turns read through
the sandboxed write paths. Layered on top: the tree is read-only (a-w)
between syncs, the hourly re-sync heals any tampering (and picks up
mid-day spec/code changes), and the orientation forbids writes. The
read-only bits are a speed bump, not a boundary — same-uid processes can
chmod them back; a true boundary would require running agents under a
separate uid.

The corpus: `.jeos/` + `docs/` (specs, authoritative) plus `internal/`,
`cmd/`, `migrations/`, `apps/`, `packages/` (implementation truth) —
~109MB, first sync seconds-scale, re-syncs near-instant (unchanged files
skip on size+mtime). Dependency trees, build outputs, generated sqlc,
migration archives, and `.env*` files are excluded — the last is
load-bearing: per-app `.env` files exist inside the repo tree, and the
filename exclusion is the only barrier keeping them out of the agent's
reading tools. Never narrow it.

Set `agent.cli.knowledge_source_dir` to the repo checkout path on the API
host (dev VPS: `/home/japa/japaconnect`). Empty disables grounding —
the correct state for container deployments without the repo mounted
unless the image bakes or volume-mounts a checkout. Re-syncs are hourly;
spec and code changes reach agents within the hour without a restart.
