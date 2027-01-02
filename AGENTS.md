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

## Container registry operations (registry.japa.to)

The private registry is the dominant disk consumer on the VPS — it reached 86GB (44% of the disk) because CI pushes sha-tagged images plus a `buildcache` tag per repo and nothing was ever cleaned. Key operational facts, all hard-won on 2026-12-31:

- **Never run `garbage-collect -m` on `registry:2`.** Its untagged-manifest sweep does not walk OCI image indexes (every buildx push is an index pairing the image manifest with a provenance-attestation manifest), so it deletes child manifests referenced only through tagged indexes and destroys tagged content. This caused a full registry content loss on 2026-12-31; recovery was possible only because the local docker daemon still held the pulled images, which were re-pushed byte-identical. The registry now runs `registry:3` (upgraded in the Coolify service definition, DB id 3), which was validated against a faithful replication before the upgrade.
- **Retention is automated**: `scripts/registry_retention.py` runs from root cron Sunday 03:30 (log: `/var/log/japa-registry-retention.log`). It keeps the newest 3 sha tags per repo (age from image-config creation time — must cover the staging→production promotion lag), deletes `buildcache` tags weekly (user-approved trade: one cold CI build per repo per week caps the largest growth source), then GCs with `--delete-untagged` — mandatory, since deleting a tag leaves an untagged manifest a default GC keeps forever. It refuses to GC on any non-v3 registry image and blob-probes environment tags after every run.
- **The registry caches blob descriptors in memory.** After any GC, restart the registry container before pushing, or pushes skip uploads of "already existing" blobs that are actually gone — producing manifests that reference missing content.
- **Deleting a tag by digest deletes the manifest for every tag sharing that digest** — never assume one tag is affected.
- Registry v3's GC config path is `/etc/distribution/config.yml` (v2: `/etc/docker/registry/config.yml`); the edge blocks `_catalog` but the API is fully accessible on `127.0.0.1:5000` with the `ci` credentials from root's docker config.
- **Edge topology**: `registry.japa.to` was originally reachable only through the proxied `*.japa.to` wildcard, and Cloudflare's proxy caps upload bodies (~100MB) — pushes of large images (render: 2.14GB) failed with `413 Payload Too Large`. Fixed 2026-12-31 with an explicit DNS-only A record for `registry.japa.to` (exact match overrides the wildcard; the DNS-01 cert already covered direct serving). Both edges are now DNS-only and equivalent for push/pull; `registry-ci.japa.to:5443` remains the CI edge by convention and its provider-firewalled port adds exposure control.
- **Render is in the pipeline** since 2026-12-31 (`services/render/**` filter): env-agnostic like the api, it promotes by retag — but from `:staging` rather than the sha tag, because render changes rarely and the promote-commit sha tag usually does not exist for it. Deploy webhooks no-op gracefully when the per-environment `COOLIFY_WEBHOOK_RENDER[_STAGING]` secret is unset.
- Planned but deferred: migrating registry storage to Cloudflare R2 (zero egress — the structural fit for a pull-heavy deploy pipeline, ~$1.30/month at current sizes). With retention in place the pressure is lower but the migration remains the architectural fix.

## Production edge behavior (api.japa.to behind Cloudflare)

- **Browser Integrity Check is disabled for `api.japa.to` only** — Cloudflare's zone-wide BIC (error 1010, UA-signature blocking) is bypassed on the API host through a configuration rule in the zone `http_config_settings` ruleset `7728f2ba2f2748bd80dca5dcc90058e5` (`http.host eq "api.japa.to"` → `set_config bic:false`). Rationale: APIs serve machine clients — BIC blocks legitimate automation (MCP clients, scripts, mobile apps) while contributing nothing a real browser does not already pass. BIC remains active on all HTML surfaces (verified: stock-urllib probes of `japa.to` still draw 1010; probes of `api.japa.to` pass the edge). If machine clients ever report fresh 403s on the API host, check that this ruleset still exists before suspecting application auth — an edge 1010 looks exactly like an auth failure but the key is never evaluated.
- Production api containers are named `uyzm7p7h4wziludyzmdv98zb-<timestamp>` (Coolify service id), postgres is `postgres-il5vnpdzh6clq0oc03dopnto` (db `japaconnect`, user `japa`), and boot logs confirm the release sha in the `error tracking initialized release=<sha>` line — check it after every promotion.

## Mail operations (stalwart / newsletter pipeline)

Production mail is self-hosted Stalwart (`stalwart-vskbbofvjg7ofoxnblrhck6g`, compose in Coolify service `vskbbofvjg7ofoxnblrhck6g`). The December 2026 silent-outage incident produced these hard-won facts — read before touching anything in this pipeline:

- **The suppression taxonomy incident (root-cause chain)**: a DNSSEC resolution failure window (~Dec 21–29 2026, docker→systemd-resolved chain opacity) made Stalwart unable to resolve any recipient MX. Deliveries retried for days, exhausted 9 attempts, and emitted `Status: 5.0.0` permanent-failure DSNs. The `newsletter:poll_bounces` processor (pre-fix) treated any 5.x as a recipient-permanent bounce and mass-suppressed every gmail subscriber within hours — a one-way ratchet with zero operator visibility. Deliverability "recovery" does NOT heal subscriber rows: check `newsletter_subscribers.status` for `bounced` rows whose bounces were infrastructure-caused and rehabilitate manually (UPDATE back to `'subscribed'`; the `5.1.1` genuine mailbox-not-found rows must stay).
- **Suppression is now classified** (fix commit `6d1e9645a`, spec §62 amendment): only `5.1.x` and `5.2.0`/`5.2.1` mark subscribers bounced; everything else (5.0.0, 5.3–5.7.x, 4.x, bare `Action: failed`) logs a `bounce_infra_event` WARN without suppressing — that WARN stream is the ops canary: a burst means the transport is broken, not the recipients. `X-Failed-Recipients` is a fallback processed AFTER delivery-status evidence, which wins the dedupe.
- **DNS hardening**: the stalwart container now carries `dns: [1.1.1.1, 1.0.0.1]` in its Coolify compose — systemd-resolved (which strips DNSSEC records and once cost the multi-week outage) is out of the resolution path. Docker's embedded proxy remains (mandatory on user-defined networks) but passes DNSSEC records when forwarding to direct upstreams — verified by RRSIG pass-through tests. If editing the compose: update the Coolify DB `services.docker_compose_raw` (base64-mediated UPDATE) AND redeploy through the API; editing only the on-disk compose does not survive.
- **Mail health monitor**: `/opt/japa-ops/mail-health-check.py` runs from root cron every 15min. It scans stalwart's json log for perm-fail DSNs + DNS errors, actively probes MX resolution and SMTP submission, and alerts to `/var/log/japa-mail-health.log` + stderr + an optional webhook (`JAPA_MAIL_HEALTH_WEBHOOK` in `/opt/japa-ops/mail-health.env` — **currently unset: pick a channel (ntfy/Slack/Discord/Telegram) and set it** — until then alerts are file-only).
- **Stalwart v1.x has no REST management API** — `/api/*` 404s by design. Management is JMAP at `https://127.0.0.1:8443/jmap/` with basic auth (recovery admin creds in the compose env): `x:Domain/get`, `x:DkimSignature/get`, `x:DnsServer/get` etc. DKIM is fully automatic (dual-algorithm RSA+Ed25519, Cloudflare-published selectors of form `v1-{algo}-YYYYMMDD._domainkey`) — verify with `dig TXT v1-ed25519-20261120._domainkey.japa.to`-style exact selectors, not the conventional `default`/`mail` ones.
- **`docker logs` can go stale on long-lived containers** (broken stdout pipe — the pre-recreate stalwart showed nothing after Dec 27 while the process kept serving). The truth is always in the json log file: `docker inspect <c> --format '{{.LogPath}}'`, tail it directly. Recreating the container fixes the pipe.
- **The digest pipeline timing** (§84): generate Sundays 22:00 UTC → 1h review window → hourly `digest:auto_publish` sweep at top-of-hour publishes editions whose `scheduled_for` has passed → `digest:send_email` fan-out to `newsletter_subscribers WHERE status='subscribed' AND digest_enabled`. No catch-up for missed crons. Feature gates: `digest.enabled` (generation — silence if off, it was accidentally flipped off Dec 22–Jan 1), `digest.email` system setting (send channel). Manual generation: enqueue `digest:generate` payload `{"manual":"true"}` — bypasses cadence/leader-lock but NOT the feature gate.
- **Empty editions are normal** while the community is quiet: `{"events": null, "new_members": null, "top_threads": null}` — matches pre-incident baseline, not a regression.
- Port 25 egress is open from this host and its containers (both v4 and v6). Failure signatures in stalwart logs: `delivery.delivered` should appear within seconds of any submission; `delivery.connect-error` timeouts or `DNS resolution error` repeats mean the path is regressing.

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
