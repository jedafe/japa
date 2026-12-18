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

## VPS disk hygiene (shared dev VPS)

The dev VPS disk filled to 100% once (2026-12-18) primarily from `~/.cache/go-build` (45GB). Remediation in place: a user-level Devin `SessionEnd` hook (`~/.config/devin/scripts/clean-go-cache.sh`) trims the cache when it exceeds 2GB, plus a pre-existing weekly cron (`crontab -l`) as a backstop. If disk pressure recurs, check `docker system df` and `du -sh ~/.cache/go-build` first; `go clean -cache` is always safe to run manually.
