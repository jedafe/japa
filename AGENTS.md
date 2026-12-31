# JapaConnect Monorepo

## Package management

- **Bun only, at the repo root.** Run `bun install` in the repo root — never inside `apps/*` or `packages/*`. A standalone install creates a per-app lockfile + isolated `node_modules` that drifts from the shared store.
- Per-app `bun.lock` files must not exist (root `bun.lock` is the only lockfile).
- **Do not mix in pnpm/npm.** Every app and package must resolve `svelte` to the single `.bun` store copy — a second `svelte/internal/client` in a bundle crashes hydration with `TypeError: Cannot read properties of undefined (reading 'call')` in `get_next_sibling`. All five `apps/*/vite.config.ts` carry `resolve.dedupe: ['svelte']` as a guard; keep it.

## Dev servers

| App | Port |
|---|---|
| apps/main | 3000 |
| apps/admin | 3001 |
| apps/control | 3002 |
| apps/academy | 3003 |
| apps/docs | 3004 |

Start per app: `cd apps/<app> && bunx vite dev --port <port>`. Backend API target for host-run dev proxies: `http://localhost:${JC_API_HOST_PORT:-8080}`. On the shared dev VPS `JC_API_HOST_PORT=8181` because Coolify owns `:8080` — `localhost:8080` is not the JapaConnect API there. The containerized dev servers use the compose-internal `http://go-api:8080` target instead.

## Git / committing

- After every fix, implementation, or pass, agents must always commit their work to `main`.
- Commit on `main` only; do not leave changes uncommitted or on feature branches.
- Write concise commit messages matching the repo style (see recent `git log --oneline`).

## Go formatting and lint

- `.golangci.yml` enables **both `gofmt` and `gofumpt`** — plain `gofmt -w` is not sufficient. gofumpt additionally requires stdlib imports grouped separately from external ones; running only gofmt over a drifted file can sort imports into a single mixed block that gofumpt then rejects. Use `golangci-lint run --fix ./internal/<pkg>/` (it autofixes both) rather than hand-formatting.
- The lint ratchet reports findings only on diff lines, so touching a file can surface pre-existing `goconst`/`gofumpt` drift in it — fixing that fallout is part of touching the file.

## VPS disk hygiene (shared dev VPS)

The dev VPS disk filled to 100% twice — once (2026-12-18) primarily from `~/.cache/go-build` (45GB), and again (2026-12-28) mid-session from go-build cache regrowth (16GB — the hook only fires at session end) plus docker build cache (12.7GB), which broke Coolify deployments with errno=28. Remediation in place: a user-level Devin `SessionEnd` hook (`~/.config/devin/scripts/clean-go-cache.sh`) trims the go cache when it exceeds 2GB, plus a pre-existing weekly cron (`crontab -l`) as a backstop. If disk pressure recurs, check `docker system df` and `du -sh ~/.cache/go-build` first; `go clean -cache` and `docker builder prune -f` are always safe to run manually — the build cache is regenerable, it only slows the next build. Do NOT prune docker volumes blindly: they hold the live dev/production databases.

## Integration test hygiene (DB-backed tests)

Two pitfalls have caused silent fixture leakage into the shared dev database —
both are invisible because cleanup failures don't fail the test:

1. **`t.Context()` is cancelled before `t.Cleanup` functions run.** Any cleanup
   DB work using it silently no-ops. Use `context.WithoutCancel(t.Context())`
   inside cleanup closures.
2. **`defer database.Close()` runs before `t.Cleanup` functions.** Cleanup
   deletes then hit a closed pool and fail silently. Register the pool close as
   the *first* `t.Cleanup` instead — LIFO ordering then runs it last, after
   fixture cleanups.

Env-var gating convention: `JC_DATABASE_URL` for tests safe against the dev
database; `JC_TEST_DATABASE_URL` (scratch db `japa_test`) for suites that do
not fully clean up by design (e.g. internal/wiki store ops). The scratch DB
drifts behind on migrations — apply them with
`JC_DATABASE_URL=<scratch-dsn> go run ./cmd/migrate/`.

## Production promotion pipeline

`deploy-production.yml` promotes by exact commit sha: `promote-api` retags
`registry-ci.japa.to:5443/japa-api:{sha}` to `:production`, so the sha-tagged
api image must already exist — it is only built by a Deploy Staging run whose
build matrix included `api`. For frontend-only trains this is easy to miss:
dispatching staging with `apps: main` builds no api image, and the production
promotion then fails at `Retag api staging → production` with `not found`.
Rule of thumb: before promoting sha S to production, confirm a staging run at
S built the api (dispatch staging with `apps: api,main` — or `all` — even when
only frontends changed; the api image content is unchanged but the sha tag is
the promotion contract).
