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

## The production-only invariant

**CLI sessions execute only when `JC_ENV=production` — never in dev or
staging** (operator invariant, 2026-12-19). The gate fails closed: an
unset or unrecognized `JC_ENV` refuses too, because failing open would
silently violate the invariant on every unconfigured deployment while
failing closed surfaces as an immediate, diagnosable error. The reasons
are the two things cli turns consume: the operator's personal subscription
windows, and read access to the platform's private engineering corpus —
neither belongs to non-production traffic.

The escape hatch is `agent.cli.allow_nonproduction` (default `false`) —
deliberately a control-plane setting rather than an env var so enabling it
is a visible operator act. It exists for exactly one purpose: deliberate
end-to-end verification of the integration on a dev host. Dev and staging
deployments should otherwise serve chat and generation through metered
providers; anything cli-shaped there fails fast with an honest error
naming the invariant.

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

Post-ACP, permission enforcement lives in the platform's client
implementation (see the transport section) — shell rejected, edits and
MCP approved once. These user-level config blocks remain worthwhile:
the MCP registration is redundant-but-harmless belt-and-suspenders (ACP
sessions receive the server explicitly), and the permissions rule covers
any interactive `devin` use the operator does on the same host. Do not
rely on them for the platform posture, and **never use a dangerous/bypass
permission mode anywhere in user-level config**: it would weaken
interactive use far past the publishing posture.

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
baked into the image, hence volumes.

### C. Host-mounted binaries into the stock container — the production shape (live since 2026-12-20)

The deployed production topology. The stock image stays untouched; the
devin CLI is a **static self-contained ELF binary** (no node runtime
needed), so everything arrives as host bind mounts attached through
Coolify *file storages* (`type=file`, `is_directory=true`) on the
`japa-api` application:

| Host path | Container path | Purpose |
|---|---|---|
| `~/.local/share/devin/cli/_versions` | `/opt/devin-versions` | versioned devin binaries (read-only usage) |
| `/var/lib/japaconnect/prod-devin-share` | `/home/japa/.local/share/devin` | credentials + writable cli data dir |
| `/var/lib/japaconnect/prod-devin-config-cli` | `/home/japa/.config/devin` | cli config dir |
| `/var/lib/japaconnect/prod-agent-workspace` | `/var/lib/japaconnect/agent-workspace` | turn workspace (default setting path — no override) |
| `/var/lib/japaconnect/prod-agent-knowledge` | `/var/lib/japaconnect/agent-knowledge` | pre-synced corpus copy (default setting path) |

Operational facts proven during provisioning (2026-12-20):

- The api container runs as **uid 100 (japa) / gid 101**, HOME=`/home/japa`.
  Every writable host dir must be owned `100:100` — on a host without a
  matching uid, recursive chown is a one-liner through a throwaway root
  container: `docker run --rm -v /var/lib/japaconnect:/x alpine chown -R 100:100 /x/<dir>`
- The vendor login is **copied, not shared**: `credentials.toml` (mode
  0600) lives in `prod-devin-share`, keeping the host login independent.
- The production corpus is a **copy** of the dev-synced corpus, chowned
  to uid 100. Refreshing it is a deliberate re-sync act, not automatic —
  the prod container runs with `agent.cli.knowledge_source_dir` empty
  (sync disabled) by design, since mounting the live repo checkout would
  expose `.env`-shaped files to agent-readable paths.
- `agent.cli.devin_binary_path` must be set to
  `/opt/devin-versions/current/bin/devin` (system settings) — the stock
  image has no `devin` on PATH.
- The whole shape was verified before first deploy by running a real ACP
  turn inside a scratch container with exactly these mounts as uid 100:
  session lifecycle, usage telemetry, and native delete all clean.
- claude/codex are bun/node-shaped installs — heavier to mount; devin is
  the first production kind deliberately. Adding them later follows the
  same pattern (mount the install tree + login state dirs).
- Coolify file storages attach at container creation — they take effect
  on the next redeploy, no restart of the running container needed.

## Production rollout checklist

The integration was built and verified on the dev host, but cli sessions
are production-only by invariant — production is where they must actually
work. Execute in order; every step is verifiable before moving on.

**1. Host prerequisites (the API process's own host or container image)**

- [ ] `devin` binary installed and `devin acp` present (`devin acp --help`
      mentions `--process-model`) — print mode is gone; no acp, no turns
- [ ] `claude` / `codex` binaries if those kinds are wanted (codex needs
      `node` — a bun symlink works)
- [ ] Interactive logins completed as the service user — `devin` was the
      only verified login at build time; run one live trivial turn per
      kind after login before trusting it (`claude` and `codex` stream/
      resume shapes are verify-after-login by design)
- [ ] `JC_ENV=production` in the API process environment — the gate keys
      on exactly this string; staging-shaped values refuse
- [ ] `JC_MCP_API_KEY` exported (lane-scoped key per
      `docs/mcp-agent-setup.md`) — the ACP transport hands it to sessions
      explicitly; no key means corpus-only agents. **Verify the key itself,
      not just its presence** — a `jc_live_*` value whose row is missing or
      revoked in `api_keys` fails silently at session time:
      `curl -i -X POST https://api.japa.to/api/v1/mcp -H "X-API-Key: $JC_MCP_API_KEY"
      -H "Content-Type: application/json" -H "Accept: application/json, text/event-stream"
      -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"probe","version":"0"}}}'`
      must not return 401 (the 2026-12-20 production bring-up found exactly
      this stale-key defect — env var present, row absent)
- [ ] `agent.cli.mcp_url` set if production's MCP endpoint differs from
      `https://api.japa.to/api/v1/mcp`

**2. Filesystem provisioning**

- [ ] `agent.cli.workspace_dir` (default `/var/lib/japaconnect/agent-workspace`)
      exists, owner-only (0700), writable by the API process user
- [ ] `agent.cli.knowledge_dir` (default `/var/lib/japaconnect/agent-knowledge`)
      exists — the sync creates/refreshes it; corpus source available per
      the knowledge-grounding section (a git checkout or mounted copy of
      the repo for `.jeos`/`docs`/`internal`/`apps`/`migrations`)
- [ ] `agent.cli.knowledge_source_dir` pointed at the checkout — the
      hourly healing sync keeps the corpus within an hour of shipped code

**3. Verification (before routing any real traffic)**

- [ ] One chat turn per enabled kind in an operator conversation — expect
      minutes, not seconds; confirm the answer arrives and
      `ai_usage` shows non-zero tokens for it
- [ ] A continuity check: follow up in the same conversation and confirm
      the agent recalls turn one (devin: explicit `session/load`; the
      link row carries the vendor session id)
- [ ] Confirm refusal in non-production: any staging/dev deployment
      answering cli turns means `JC_ENV` is wrong or the escape hatch is
      on — both are misconfigurations. Note the gate keys on the exact
      string `production`: a staging deployment whose `JC_ENV` is set to
      `production` for config-parity reasons *passes* the gate — keep
      staging unprovisioned (no binary mounts, no provider rows) or give
      it a distinct `JC_ENV` if the hard invariant is wanted there

**4. Operational readiness**

- [ ] `agent.cli.max_concurrent` reviewed against subscription windows
      (default 2/kind; interactive chat can never be starved below one
      slot by background load)
- [ ] Extraction/generation pipelines pointed at cli models only after
      step 3 passes — they run continuously and will consume windows
      at pipeline pace
- [ ] Storage hygiene understood (vendor transcripts section below): the
      platform purges on conversation deletion and deletes one-shot
      sessions in-turn; crash residue is boot-swept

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

## The devin ACP transport (post-print-mode)

devin turns no longer use print mode at all (retired 2026-12-20). Each
turn spawns `devin acp --process-model in-process` and speaks the Agent
Client Protocol (JSON-RPC over stdio). What the migration bought, all
verified empirically against the shipped binary:

- **Structured usage** — the `session/prompt` response carries
  `usage{inputTokens,outputTokens,totalTokens,cachedReadTokens}`; the
  platform records real per-turn consumption instead of zeros
- **Explicit continuity** — `session/load(sessionId)` resumes any session
  across processes with full memory (the id lives in
  `ai_cli_session_links` exactly like claude/codex); the cwd-scoped `-c`
  inference and post-turn `devin ls` discovery are gone
- **Structured errors** — failures are JSON-RPC error objects with
  machine-readable kinds (`session_not_found` = code −32016 drives the
  fresh-chain retry); partial output can never masquerade as an answer
- **Native deletion** — one-shot turns end with `session/delete(id)`;
  no enumeration reverse-engineering in the hot path
- **Explicit MCP wiring** — the platform passes the japaconnect MCP
  server (endpoint + credential) per-session in `session/new` instead of
  relying on user-level config files

**Permission posture — print parity, enforced client-side.** In ACP the
agent asks the client for permission decisions; there is no human to ask,
so the platform answers deterministically: requests carrying a shell
command (`cognition.ai/editableCommand`) are **rejected** — exactly what
print mode's non-interactive rejection did — everything else (edit-tool
writes, MCP calls) is approved once. Shell writes fall back to the agent's
edit tool: observable, workspace-scoped. Every decision logs its rule.
Never widen this to blanket approval: shell is the exfiltration primitive,
and the agent reads arbitrary web content mid-turn. The real boundaries
remain env isolation, the corpus read-only bits, and workspace scoping —
this layer is defense-in-depth.

The minimum devin CLI version is whatever ships `devin acp` with
`session/load` support — verified on the dev host 2026-12-20
(`loadSession: true` in the initialize capabilities).

## Operational truths to know before relying on it

- **Latency is minutes, not seconds.** Agentic subprocess turns are not
  interactive-chat-shaped. Keep a metered or BYOK model for quick Q&A;
  cli models are for real work.
- **Session continuity chains natively for all three kinds**
  (`ai_cli_session_links`, one CLI session per platform conversation).
  devin continuity is explicit by session id since the ACP migration
  (2026-12-20): `session/load(id)` resumes the exact vendor session in a
  fresh process — verified live end-to-end (a fresh turn recalled a
  codeword planted two processes earlier).
- **Concurrency cap.** `agent.cli.max_concurrent` (default 2) per kind via
  the `jc:clicli:running:<kind>` Valkey gauge (catalog-ref:
  `conventions/valkey-keys-catalog.md`). Over-cap turns fail fast honestly
  rather than queueing into the subscription window.
- **Usage windows are the vendor's.** Heavy batches hit the
  subscription's own rate windows (claude: 5-hour/7-day; codex/devin:
  plan-dependent). Errors surface honestly in chat.
- **Usage telemetry is real for all three kinds.** devin's ACP prompt
  response carries authoritative per-turn input/output/total tokens
  (plus cached-read tokens in the vendor meta) — the print-era blindness
  is over; consumption against subscription windows is visible in the
  platform's normal usage accounting.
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
| `agent.cli.turn_timeout_seconds` | `1800` | hard ceiling per turn. INVARIANT: the §103 agent loop budget (`agent.timeout_seconds`) must EXCEED this value with margin — a CLI turn internalizes the whole agentic workflow (research, tool calls, generation) in one platform-level iteration, so a loop budget below the turn ceiling kills every substantive task mid-turn with a misleading spawn/context error at exactly the deadline. Production runs `agent.timeout_seconds = 2000` (1800 + iteration overhead margin); the §103 default of 60–300s is correct only for metered-API providers whose iterations are seconds each |
| `agent.cli.knowledge_dir` | `/var/lib/japaconnect/agent-knowledge` | corpus location — deliberately outside the workspace (write-scope isolation); read-only between syncs |
| `agent.cli.allow_nonproduction` | `false` | escape hatch for the production-only invariant — see below. Enable ONLY for deliberate dev verification |
| `agent.cli.mcp_url` | empty (= `https://api.japa.to/api/v1/mcp`) | MCP endpoint the devin ACP transport hands each session explicitly; credential is `JC_MCP_API_KEY` |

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
