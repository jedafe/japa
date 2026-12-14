# Coolify Deployment

JapaConnect deploys to Coolify as **N separate containers** — nothing is bundled.
Each app builds its own Dockerfile; infra services run as their own images on the
shared project network (reachable by service name).

## Application services

| Coolify app | Dockerfile | Notes |
|---|---|---|
| `api` | root `Dockerfile` | **HTTP + Asynq worker + scheduler run in one process** (`cmd/api/main.go` starts all three). One container covers web + background jobs. |
| `worker` *(optional)* | root `Dockerfile` | Worker-only node: same binary with `JC_HTTP_ENABLED=0`. Deploy when job load grows — see "Scaling the api" below. |
| `main` | `apps/main/Dockerfile` | |
| `admin` | `apps/admin/Dockerfile` | |
| `control` | `apps/control/Dockerfile` | |
| `academy` | `apps/academy/Dockerfile` | |
| `docs` | `apps/docs/Dockerfile` | |

There is no `cmd/worker` binary — the worker shares `cmd/api`, gated by env flags.

### Scaling the api

All-in-one (default) is fine at launch. When job load grows, split out workers:

| Replica | `JC_HTTP_ENABLED` | `JC_SCHEDULER_ENABLED` |
|---|---|---|
| api ×N | *(set)* | `0` on all but one |
| worker ×N | `0` | `0` |

Only ONE process may run the scheduler (duplicate schedulers enqueue duplicate
periodic tasks). Workers/HTTP scale freely — Asynq distributes tasks.

## Infra services (Coolify "Docker Image" resources)

| Service | Image | Volume | Env |
|---|---|---|---|
| postgres | `pgvector/pgvector:pg18` | yes | `POSTGRES_PASSWORD` etc. |
| valkey | `valkey/valkey:9-alpine` | yes | `valkey-server --appendonly yes` |
| meilisearch | `getmeili/meilisearch:v1.45` | yes | `MEILI_MASTER_KEY` |
| seaweedfs | `chrislusf/seaweedfs:latest` | yes | `server -s3 -dir=/data` |
| imgproxy | `darthsim/imgproxy` | no | `IMGPROXY_KEY`/`IMGPROXY_SALT` |
| glitchtip | `glitchtip/glitchtip:latest` | yes | `DATABASE_URL`, `REDIS_URL`, `SECRET_KEY` |
| umami | `ghcr.io/umami-software/umami:postgresql-v2.20.2` | yes | `DATABASE_URL`, `APP_SECRET` |
| embeddings | `ghcr.io/huggingface/text-embeddings-inference:cpu-1.9.4` | yes | internal only; see below |

### Embedding provider service

RAG and spec search need one OpenAI-compatible embedding endpoint. Run Text
Embeddings Inference as an internal service on the shared Coolify network —
no public domain, no published host port. It is stateless, so one constrained
container can serve staging and production; the model cache volume is the
only state.

```
docker volume create japa-embeddings-models
docker run -d --name japa-embeddings --restart unless-stopped \
  --network coolify --network-alias japa-embeddings \
  --memory 2g --cpus 1.5 \
  -v japa-embeddings-models:/data \
  ghcr.io/huggingface/text-embeddings-inference:cpu-1.9.4 \
  --model-id sentence-transformers/all-MiniLM-L6-v2
```

Then configure the single embedding row in each environment's `ai_providers`
as type `ollama`/`custom` (both use the OpenAI-compatible client),
`base_url=http://japa-embeddings/v1`,
`model=sentence-transformers/all-MiniLM-L6-v2`, enabled. Keep
`rag.embedding_model` equal to the same model. HTTP is acceptable here only
because the endpoint is a single-label private container-service hostname;
bare private IPs and dotted internal hostnames are still rejected by the api
SSRF guard (§20 container-local provider amendment). If `API_KEY` is enabled
on TEI later, store that key in the provider row rather than reusing any
external provider credential.

After changing the embedding model or restoring a broken provider, reindex
both corpora: `POST /api/v1/admin/rag/reindex` for platform content and
`POST /api/v1/admin/rag/reindex-specs` (or `cmd/jeos-indexer`) for the JEOS
spec corpus. Embeddings from different models are not comparable, so a model
change is always a full-reindex event.

**Optional:** `postgres-replica` (read replica — dev stack has it; deploy if you
want read scaling), `honcho` (no published image — build from the Plastic Labs
repo; leave `JC_HONCHO_URL` unset until it's up).

**Do NOT deploy from `docker-compose.yml`** — it's dev-only (`trust` auth,
`mailpit`, `nginx` — Coolify's Traefik already fronts the apps).

## Env wiring (api service)

Same-project services resolve by name — `.env.example` defaults already use
these hostnames:

```
JC_DATABASE_URL=postgres://japa:<pw>@postgres:5432/japaconnect
JC_VALKEY_ADDR=valkey:6379
JC_MEILISEARCH_URL=http://meilisearch:7700
JC_MEILISEARCH_KEY=<master key>
JC_S3_ENDPOINT=http://seaweedfs:8333
JC_S3_BUCKET=japaconnect
JC_S3_ACCESS_KEY=<key from seaweedfs s3.json identity>
JC_S3_SECRET_KEY=<secret from seaweedfs s3.json identity>
JC_API_PUBLIC_URL=https://api.<domain>        # public API host — media serve/upload URLs
JC_IMGPROXY_KEY / JC_IMGPROXY_SALT            # must match IMGPROXY_KEY/SALT on the imgproxy service
JC_IMGPROXY_BASE_URL=https://img.<domain>     # public imgproxy FQDN — browsers fetch these URLs
JC_GLITCHTIP_DSN=https://<key>@glitchtip.<domain>/<id>
JC_SMTP_HOST=<real SMTP — mailpit is dev-only>
JC_HONCHO_URL=                    # leave unset unless you deploy Honcho
JC_VAPID_PUBLIC_KEY / JC_VAPID_PRIVATE_KEY / JC_VAPID_SUBJECT
JC_STRIPE_SECRET_KEY / webhook / price ids…
```

## GitHub → private registry → Coolify image deploys

Images are built on the self-hosted CI runner and pushed to a private
`registry:2` container on the Coolify host — no GitHub Packages quota,
no public registry, images never leave your infra. Each app's
**Deployment Type** is **Docker Image**:

- staging apps track `<registry-host>/japa-<app>:staging`
- production apps track `<registry-host>/japa-<app>:production`

### The registry container

Deploy `registry:2` in the Coolify project as a **Docker Image** service:

- domain: `registry.japa.to` → container port `5000` (Traefik issues TLS)
- volume: `/var/lib/registry` (blob storage — size it generously)
- auth (htpasswd — required, it's internet-facing):
  ```
  REGISTRY_AUTH=htpasswd
  REGISTRY_AUTH_HTPASSWD_REALM=japa-registry
  REGISTRY_AUTH_HTPASSWD_PATH=/auth/htpasswd
  REGISTRY_HTTP_SECRET=<random 64+ chars>
  ```
  Mount an htpasswd file at `/auth/htpasswd`:
  `docker run --rm httpd:2-alpine htpasswd -Bbn ci <password> > htpasswd`
  (the `ci` user = `REGISTRY_USERNAME`/`REGISTRY_PASSWORD` repo secrets)

Coolify app pulls authenticate once via **Settings → Registries** →
`registry.japa.to` + the same credentials. Deploy webhooks then pull
the tag and roll the container.

### Two flows

- **Staging** (`deploy.yml`, manual dispatch): builds only the changed
  apps (`apps` input: `changed`/`all`/comma list) with the `staging`
  environment's `PUBLIC_*` variables, tags `:<sha>` + `:staging`, calls
  each deployed app's webhook.
- **Production** (`deploy-production.yml`, manual dispatch): retags the
  api image `:staging`→`:production` registry-side (it is env-agnostic —
  all config is runtime `JC_*` env), builds the 6 frontends with the
  `production` environment's `PUBLIC_*` variables (vite inlines them at
  build time, so frontend images are per-environment builds from the
  same commit), then calls the prod webhooks.

The `PUBLIC_*` build args live as **environment variables** on the
`staging`/`production` GitHub environments — same names as the
Dockerfiles' `ARG`s (`PUBLIC_JC_API_URL`, `PUBLIC_JC_WS_URL`,
`PUBLIC_JC_ENV`, `PUBLIC_JC_SITE_URL`, `PUBLIC_JC_GLITCHTIP_DSN`,
`PUBLIC_MAIN_ORIGIN`, `PUBLIC_ADMIN_ORIGIN`, `PUBLIC_DOCS_ORIGIN`,
`PUBLIC_JC_ACADEMY_ORIGIN`, `PUBLIC_JC_TOOLS_ORIGIN`). Deploy webhook
URLs are **environment secrets** (`COOLIFY_WEBHOOK_*` on `production`,
`*_STAGING` on `staging`). Registry credentials are repo secrets
(`REGISTRY_USERNAME`/`REGISTRY_PASSWORD`); `REGISTRY_HOST` is a repo
variable. The api image also packages the private `.jeos` spec corpus for
`spec.search`. Because `GITHUB_TOKEN` cannot read a second private
repository, add repo secret `JEOS_SUBMODULE_TOKEN` as a least-privilege
fine-grained PAT with **Contents: read** on `jedafe/japaconnect-engineering`
only. Without it the api build still succeeds, but the packaged corpus is
empty and the workflow emits a warning.

Until that least-privilege token exists, the Coolify api applications use a
read-corpus bind mount instead: the host checkout at
`/home/japa/japaconnect/.jeos` is mounted at `/app/.jeos` for both staging
and production, and each app's post-deployment command is
`/app/japa-migrate && /app/japa-jeos-indexer`. This is deliberately a host
operational fallback, not a replacement for the immutable-image design —
the corpus is private and must not be copied into the public application
repository. If the checkout moves, update both Coolify directory mounts or
configure `JEOS_SUBMODULE_TOKEN` and remove the fallback.

The bind mount is read-write because Coolify persistent volumes have no
read-only flag — hardening it to `:ro` is not expressible in
`local_persistent_volumes`, and hand-editing the generated compose does not
survive redeploys. This is acceptable because the mount is read-only in
practice (the indexer only reads; no container code writes `.jeos`) and
host-side editing/git operations are unaffected either way — but it is one
more reason the immutable-image design is the proper end state: once the
corpus is packaged into the image there is no mutable host path to harden
at all.

### RAG space backfill

The api image also packages `/app/japa-rag-space-backfill`, the synchronous
operator backfill for the `space` branch of the RAG corpus (Ref:
`.jeos/sections/69-rag-knowledge-layer.md`). It is intentionally not part of
the post-deployment command: a full space corpus can contain ~100k rows and
the run may take tens of minutes even with the local embedding provider.
Run it deliberately after deploys or corpus resets, for example:

```sh
docker exec <api-container> /app/japa-rag-space-backfill -workers 4 -progress-every 1000
```

Use `-max-entities 25` first for smoke validation. The command upserts
chunks idempotently and can be rerun safely; individual row failures are
counted in its final `failed` total.

### The CI registry path: direct edge on `registry-ci.japa.to:5443`

CI pushes images **directly** to `registry-ci.japa.to:5443` — no SSH
tunnels. The edge is a Caddy container (`/data/registry-edge` on the
VPS, compose-managed) that reverse-proxies to the registry container's
native `htpasswd` auth, terminating TLS with a Let's Encrypt
certificate issued via DNS-01 against a scoped Cloudflare API token
(Zone.DNS Write + Zone Read on `japa.to` only). The DNS record is
grey-cloud/direct; Cloudflare is involved only as the DNS-01 API — the
zone's free-plan proxy cannot carry pushes at all (its ~100 MB upload
ceiling rejects realistic image layers with `413 Payload Too Large`,
verified through both the proxied hostname and a cloudflared tunnel).

The hostname sits on dedicated port **5443** because ports 80/443/8080
are CFLOCK4-restricted to Cloudflare IPs and the provider network
whitelists inbound ports — **TCP 5443 must stay open in the provider
firewall** (opened 2026-12-12). If pushes ever time out from CI while
the edge is healthy locally, check that provider rule first. Renewal is
automatic (Caddy + DNS-01, no inbound web ports needed); the edge
container is `restart: unless-stopped` and independent of coolify.

Historical evidence trail (2026-12-11): before the provider port was
opened, every alternative was eliminated — Cloudflare-proxied pushes
(413), cloudflared tunnels (same 413), direct ports (provider filtered
everything except 22/80/443), opening 443 to non-CF sources (breaks
the CFLOCK4 security model). SSH tunnels were the only path, and some
GitHub runner IPs are silently blackholed upstream of the VPS on port
22 — SYNs never reach sshd, sticky per runner. That failure class is
now eliminated at the root: no SSH anywhere in the deploy path.

Residual resilience:

- the per-app build matrices remain **collapsed into single jobs** that
  build all required apps with capped in-job parallelism (3-way; vite
  peaks single-threaded so a 4-core runner saturates without memory
  pressure) — fewer jobs means simpler failure semantics and wall time
  matches the old matrix
- `deploy-watchdog.yml` — a `workflow_run` trigger that automatically
  re-runs failed jobs exactly once when a deploy run fails or times out
  on its first attempt (`run_attempt == 1` is the loop guard; a
  deliberate `cancelled` never re-runs). The all-or-nothing deploy gate
  means a re-run can never produce partial state, and webhook re-fires
  are idempotent image pulls.
- per-app build logs are captured to files inside the consolidated jobs
  and printed in full only for failed apps, so one failure is debuggable
  without wading through interleaved output.

If a deploy fails twice in a row (attempt 2 red), read the job logs
before re-running again.

Retention: `registry-retention.yml` deletes all but the newest 10 `sha`
tags weekly. Reclaim blob space with a weekly cron on the VPS:
`docker exec <registry> registry garbage-collect /etc/docker/registry/config.yml`
followed by `docker system prune -f`.

**Update flow (manual staging, gated production):** a maintainer runs
`Deploy Staging` from Actions — path-filtered, so only apps whose source
changed since the last deploy rebuild. Production ships only when a
maintainer runs the `Deploy Production` workflow (`deploy-production.yml`) by hand —
**Actions → Deploy Production → Run workflow** on a commit that has
already been exercised on staging. The manual dispatch is the promotion
gate: GitHub's required-reviewers environment rule needs a paid plan
for private repos, so environment approval isn't used. There is no
`staging` branch; staging Coolify apps track `main` so the deployed
SHA is identical in both environments.

One-time GitHub setup: **Settings → Environments** → create `staging`
and `production` (no protection rules needed — the workflow gate is
the dispatch trigger). If the plan is upgraded later, a required
reviewer on `production` can replace the manual gate.

## Staging environment

Coolify projects have built-in **environments** — create a `staging` environment
in the same project and clone each application service into it (same Dockerfiles;
same server, or a second VPS if the box is tight on memory). Both staging and
production apps track the `main` branch — the environments differ only by
Coolify env vars/build args, and the workflow split decides which fires
(see "Update flow" above).

### Domains

**Deployed reality — hyphenated tree.** The staging apps use single-level
hyphenated hostnames: `api-staging.japa.to`, `admin-staging.japa.to`,
`control-staging.japa.to`, `academy-staging.japa.to`, `docs-staging.japa.to`
(main is `staging.japa.to`). These fit the Cloudflare Universal-SSL
wildcard, so they run proxied with valid edge TLS.

**Why not the dotted tree** (`api.staging.japa.to` etc.): two independent
infrastructure constraints make it impossible today, and they compound.

1. The zone is a Cloudflare **free-plan** zone — Universal SSL covers
   single-level subdomains only, so deep names like `api.staging.japa.to`
   can never be served through the proxy (the edge has no certificate for
   them; TLS handshake fails). Fixing that requires the paid Advanced
   Certificate add-on.
2. More fundamentally, the host's network edge only accepts inbound web
   traffic **from Cloudflare IP ranges** — direct internet connections to
   80/443 time out entirely (verified 2026-12-11: 0/61 external probes on
   both ports). Grey-clouding any web hostname is therefore fatal:
   nothing but the proxy can reach the origin. This also means
   `*.dev.japa.to`-style grey records only work for non-web traffic or
   host-local access, never for browser-facing sites.

Because the dotted tree is impossible, there is no shared staging parent
domain, so cross-surface session cookies are scoped
`JC_COOKIE_DOMAIN=.japa.to`. Staging and production therefore share one
cookie domain — and would clobber each other's identically-named session
cookies in any browser signed into both. The implemented fix is
**environment-scoped cookie names** (§02 amendment, 2026-12-11): the
backend mints auth cookies as `<prefix>_token` / `<prefix>_refresh` /
`<prefix>_oauth_*`, where the prefix is `JC_COOKIE_PREFIX` (default `jc`
— production behavior is byte-identical with zero configuration). Staging
runs `JC_COOKIE_PREFIX=jcstg`, so its cookies are `jcstg_token` etc. and
cross-environment cookies pass harmlessly unread in both directions. The
SSR frontends derive the same names from the build-time
`PUBLIC_JC_COOKIE_PREFIX` (set as a staging-scoped GitHub environment
variable so production builds never see it). Non-auth cookies —
`csrf_token`, journey/visitor tracking — are intentionally unprefixed:
the CSRF pair self-heals on overwrite, and anonymous tracking state has
no security meaning across environments.

### Infra in staging

| Service | Staging? |
|---|---|
| postgres | **Yes** — own instance, own password |
| valkey | **Yes** — queues/cache must not mix with prod |
| meilisearch | **Yes** — separate instance, **or** share prod's instance via `JC_MEILI_INDEX_PREFIX=staging_` on the staging api |
| seaweedfs / imgproxy | Optional — share or skip |
| glitchtip / umami | Optional — separate site IDs if you want staging telemetry |
| postgres-replica | Skip — read scaling isn't what staging validates |
| mailpit | Add — captures all transactional email so staging can't mail real users |

### Env overrides

Keep `JC_ENV=production` on the staging API — any other value makes
`internal/config` skip production validation and read `.env`, so staging would
exercise different code paths than prod.

```
JC_ENV=production
JC_SITE_URL=https://staging.japa.to
JC_COOKIE_DOMAIN=.japa.to   # hyphenated tree leaves no narrower shared parent — see "Why not the dotted tree" above
JC_COOKIE_PREFIX=jcstg      # environment-scoped cookie names — isolates staging sessions from production's jc_*
JC_CORS_ORIGINS=https://staging.japa.to,https://admin-staging.japa.to,…
JC_MCP_PUBLIC_URL=https://api-staging.japa.to
JC_DATABASE_URL=postgres://japa:<pw>@postgres:5432/japa
JC_VALKEY_ADDR=valkey:6379                  # the staging instance
JC_SMTP_HOST=mailpit                        # captures, never sends
```

Also: Stripe/Paystack/NOWPayments in test mode, and **fresh** secrets —
`JC_JWT_SECRET`, `JC_TOTP_ENCRYPTION_KEY`, `JC_INTERNAL_TOKEN`, Meilisearch
master key, DB password. Never reuse prod secrets.

`PUBLIC_*` values are **build-time** args for the frontends — set them as
Coolify build variables on each staging app:

```
PUBLIC_JC_API_URL=https://api-staging.japa.to/api/v1
PUBLIC_JC_WS_URL=wss://api-staging.japa.to/api/v1/ws
PUBLIC_*_ORIGIN=https://<app>-staging.japa.to   # cross-app links
PUBLIC_JC_COOKIE_PREFIX=jcstg                   # matches the api's JC_COOKIE_PREFIX — staging-scoped GitHub environment variable, threaded to builds as a docker build arg by deploy.yml
PRIVATE_API_BASE_URL=http://<staging-api-service>:8080  # runtime env, internal name
PORT=3000                                        # runtime env, EVERY frontend app
```

**`PORT=3000` is required on every SvelteKit frontend** (main/admin/control/
academy/docs). Coolify generates Traefik loadbalancer labels pointing at
port 3000 regardless of `ports_exposes` or the Dockerfile `EXPOSE`/`ENV PORT`
— adapter-node honors the runtime `PORT` env, so the container must listen
where Traefik routes. Verified on Coolify v4.4.6; `domain_port_overrides`,
FQDN `host:port` suffixes, and `port`/`internal_port` API fields do not
propagate to the generated labels.

**`PRIVATE_API_BASE_URL` must resolve inside the `coolify` docker network** —
containers cannot hairpin back through the VPS's public IP, so
`https://api.<domain>` times out from SSR. Give the api application a stable
alias via its **Custom Network Aliases** field (e.g. `japa-api-staging`,
`japa-api-production`) and point each env's frontends at
`http://japa-api-<env>:8080`.

**Infra services (postgres/valkey/meilisearch) must share the `coolify`
network** with the apps — `docker network connect` is lost on redeploy, so
each service's `docker_compose_raw` carries `networks: [coolify]` (external)
and staging-mailpit additionally declares the `mailpit` network alias
(`JC_SMTP_HOST=mailpit` resolves to it). Never use bare service names
(`postgres`, `valkey`) in app envs — Coolify's own `coolify-db` owns the
`postgres` alias on that network; use the environment-specific container name.

**Registry push timeouts** are pinned in the proxy compose
(`/data/coolify/proxy/docker-compose.yml`): `respondingTimeouts` 900s on the
http+https entrypoints. They also survive Coolify regeneration/self-upgrades
— the flagged compose is stored as the server's
`last_saved_proxy_configuration` in coolify-db, and Coolify's
`extractCustomProxyCommands` carries non-default `command:` flags into
regenerated configs. Without the 900s timeouts, pushes of large image
layers fail with HTTP 499/transport errors around the 60s mark.

Host detection (runtime env on the SvelteKit apps):

```
# apps/main — one var moves every canonical surface host:
# academy.<domain>, roadmap.<domain>, and per-tool
# {sub}.<domain> subdomains all resolve under the staging domain.
# (apps/tools removed — ADR-086 superseded; tool hosts 301 to main.)
JC_BASE_DOMAIN=staging.japa.to
# api — only needed if sharing one Meilisearch instance with prod:
JC_MEILI_INDEX_PREFIX=staging_
```

External consoles (not in the repo): OAuth providers need staging redirect
URIs registered, Stripe/Paystack need staging webhook endpoints, Umami needs
staging site IDs (or leave `PUBLIC_JC_UMAMI_*` empty to disable).

### Migrations & seeding

`cmd/migrate` is a separate binary — it ships in the api image as
`/app/japa-migrate` alongside `/app/japa-seed`, `/app/japa-seed-geo-cities`,
and `/app/japa-requeue-universities` (migrations/ and db/seed/ are copied
in too). `japa-seed` requires `JC_SEED_ADMIN_PASSWORD` when
`JC_ENV=production` (no dev default). Never point staging at the prod
database.

**Automatic migrations:** the api runs `migrate.ApplyPending` at boot,
after the pool connects and before the HTTP listener or worker starts —
every deploy self-migrates, no Coolify setting required. The runner is
idempotent (`schema_migrations` tracker) and holds a
`pg_advisory_lock`, so concurrent boots during a rolling deploy
serialize safely. If a migration fails the process exits non-zero and
the deploy fails loudly instead of serving new code against a stale
schema.

Env knobs: worker-only nodes (`JC_HTTP_ENABLED=0`) skip boot-migrate by
default — run `JC_SCHEDULER_ENABLED=0`-style splits on the api replicas
and let the api node own migrations. `JC_MIGRATE_ON_BOOT=1` forces it on
anywhere, `=0` disables it anywhere.

Manual equivalent any time: `docker exec <api-container> /app/japa-migrate`.

### Staging deploys

Automatic — `deploy-staging` in `deploy.yml` POSTs the staging apps' deploy
webhooks after every green CI on `main`. Production is separate:
`deploy-production.yml` only runs on manual `workflow_dispatch`.
Staging repo secrets are the prod names with a `_STAGING` suffix: `COOLIFY_WEBHOOK_API_STAGING`, `COOLIFY_WEBHOOK_MAIN_STAGING`,
`COOLIFY_WEBHOOK_ADMIN_STAGING`, `COOLIFY_WEBHOOK_CONTROL_STAGING`,
`COOLIFY_WEBHOOK_ACADEMY_STAGING`, `COOLIFY_WEBHOOK_DOCS_STAGING`,
`COOLIFY_WEBHOOK_TOOLS_STAGING`.

## Migrating a dev database to production

You can seed prod from a `pg_dump` of the dev database instead of starting
from the baseline — but decide what to do about media first, because the
files and the DB rows are separate problems.

### Media files live in SeaweedFS, not the app container

Dev stores uploads under `data/media/<storage_bucket>/<storage_path>`
(`JC_MEDIA_ROOT`, ~8 GB for a mature dev DB — almost all images). Prod uses
the `JC_S3_*` backend against the SeaweedFS service, so there is nothing to
copy into the image or a volume — if you want the dev files in prod, sync
them into the SeaweedFS buckets directly:

```bash
aws s3 sync data/media/japaconnect s3://japaconnect \
  --endpoint-url http://<seaweedfs-host>:8333 --exclude "temp/*"
aws s3 sync data/media/media s3://media \
  --endpoint-url http://<seaweedfs-host>:8333 --exclude "temp/*"
```

`temp/` subtrees are scratch — always exclude them. This is a one-time
transfer of the full media set over your connection; `aws s3 sync` / `rsync`
are resumable if the link drops.

### Space imagery re-downloads server-side — you can skip the sync

Country flags, state/city/university logos, space headers, and attraction
images are all fetched from remote sources (flagcdn, Wikidata, Wikipedia)
by the `space:auto_populate` Asynq task — they are **not** user uploads and
do not need to be transferred. To go live with a dev dump but no media files:

```sql
-- detach spaces from media rows whose files you didn't ship
update spaces set logo_media_id = null, header_image_id = null;
```

```bash
# then re-enqueue enrichment — workers download the images on the server
go run ./cmd/requeue-universities -types=country,state,city,university,attraction
```

Note the ordering: `requeue-universities` selects spaces **missing** a logo
or header, so `logo_media_id`/`header_image_id` must be NULLed first —
a media row pointing at a nonexistent object counts as "has a logo" and
would be skipped while serving broken images.

(Country-flag chips in the frontend need nothing at all — they're emoji
rendered client-side via `countryCodeToEmoji`.)

### User-uploaded media is not recoverable

Post attachments, avatars, blog/content images, etc. have no recorded
source URL (~all `media` rows lack `source_platform`). If you restore the
dev dump without syncing the files, those rows serve broken images
permanently — either sync the `media`/`japaconnect` buckets as above, or
delete/mark the dangling rows (`deleted_at`) so they don't render.

### Fresh prod (no dev dump) — chosen launch path

Nothing uploads from your connection. The baseline seed migration
(`migrations/000735_baseline_seed.up.sql`) ships all platform-owned
reference/config data — space types, ~15.7k geo/university spaces with
their `wiki_content`, wiki type configs/categories (`000739`), i18n, RBAC,
system settings — while `media` and all user-generated tables are excluded
by `scripts/baseline_seed_exclusions.txt`. Everything else regenerates
on the server:

```bash
# All four ops binaries ship inside the api image — run each as a
# one-off exec on the api container (env is already wired there):
#   docker exec -e JC_SEED_ADMIN_PASSWORD=<pw> <api-container> /app/japa-seed

# 1. schema + baseline seed + all later migrations
/app/japa-migrate

# 2. admin user + default community spaces
#    (JC_SEED_ADMIN_PASSWORD required — no dev default in production)
/app/japa-seed

# 3. ~69k city/state geo spaces from local TSVs (db/seed/ ships in-image)
/app/japa-seed-geo-cities

# 4. re-enqueue enrichment — workers pull Wikidata/Wikipedia content,
#    flagcdn flags, logos/headers, and seed stub wiki pages server-side
/app/japa-requeue-universities -types=country,state,city,university,attraction
```

Step 4 runs as Asynq tasks on the worker — images land in SeaweedFS and
`wiki_content`/stub `wiki_pages` fill in progressively. Re-run it any time;
it's idempotent (selects spaces still missing a logo/header).

What this deliberately does **not** carry over: dev user accounts, posts,
and user-uploaded media. If the baseline ever feels stale relative to dev
(it's a snapshot — regenerated via `python3 scripts/gen_baseline.py`),
regenerate it rather than dumping the dev DB.

## CI/CD runners and registry (ADR-133)

- **Registry:** private `registry:2` container on the Coolify host
  (`registry.japa.to`, htpasswd `ci` user). Builds push over loopback —
  no external registry, no egress cost.
- **Runners:** `coolify-vps` self-hosted runner on the Coolify host
  (label `vps`, `/opt/actions-runner`). `ubuntu-latest` is preferred but
  billing-blocked today; a `probe`/`decide` job pair in `ci.yml`,
  `deploy.yml`, and `deploy-production.yml` auto-routes to hosted when
  it comes online. Dispatch input `runner: auto|github|vps`.
- **Every downstream job must declare `if:` on its direct needs** —
  implicit `success()` checks the transitive closure and skips the whole
  graph when `probe` fails. (see ADR-133 §3)
- **CI is opt-in on push:** add `[ci]` to the head commit message; PRs
  and `workflow_dispatch` always run. `paths-ignore` skips docs-only
  pushes.
- **Deploy flow:** `gh workflow run deploy.yml` → filter diffs
  `LAST_DEPLOYED_SHA` → builds only changed apps → push → Coolify
  webhooks → staging. `gh workflow run deploy-production.yml` promotes
  (api retags the staging digest; frontends rebuild with prod env).
- **Retention:** `registry-retention.yml` keeps 5 sha tags/app every
  3 days; host cron 04:17 daily runs registry `garbage-collect` +
  `docker system prune -f` + `docker image prune -af`.
- **YAML trap:** `run:` lines containing `": "` inside quotes (e.g.
  `-H "Authorization: Bearer …"`) must be single-quoted or GitHub
  rejects the workflow file entirely. `actionlint` validates locally
  (`.github/actionlint.yaml` declares the `vps` label).
- **`PUBLIC_*` env blocks must sit on the build step** in
  deploy-production.yml — they were once on the discarded cache-export
  step and prod images built with empty args.
- **Image builds use `--cache-to type=registry ... mode=max` inline** —
  required for `bun install`/`go mod download` stage caching;
  `docker/setup-buildx-action` needed on hosted runners.
