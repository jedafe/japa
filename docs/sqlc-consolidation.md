# sqlc Consolidation — Structural Exceptions

Every application SQL statement in this repository is generated from
`internal/db/queries/*.sql` through `make sqlc-gen` (JEOS Rule 2). The only
hand-written SQL left anywhere in `internal/` is a small set of deliberate
**structural exceptions** — shapes that are either not relational queries at
all, or engines that are generic over registration metadata by design. The
set is enforced by `scripts/check_raw_sql.py` (run as `make check-raw-sql`):
any inline SQL appearing in an unregistered file, or growth inside a
registered one, fails the check.

## The exception classes

### Registry-driven engines (`registry`)

These packages assemble SQL from per-entity registration metadata and
execute it generically. Converting them would mean hand-writing one
generated query per registered projection and dispatching on names — that
forks the engine design for no behavior gain, and every new registration
would need generator-level surgery instead of a catalog entry.

| File | Sites | What it is |
|---|---|---|
| `internal/server/agent_tools_registry.go` | 74 | `countSQL`/`readSQL` entries in the static tool catalog, executed generically by the agent-tools engine. Drift is pinned by `agent_tools_registry_contract_test.go` — every entry's table and projection columns are verified against the generated schema models at test time (it caught the `calendar_entry` read still projecting pre-000378 `start_at`/`end_at` columns on its first run) |
| `internal/wiki/entity_directory.go` | 4 | entity directory queries assembled from registration metadata |
| `internal/comparison/resolver/db.go` | 3 | `SELECT … FROM` over resolver-registered comparison sources |
| `internal/guideprop/guideprop.go` | 2 | typed writes interpolating each tool's registered `Spec` table/column binding (`guide-tool-binding.md`) — non-injectable compile-time constants per tool |

### PostgreSQL system catalogs (`pg-catalog`)

Operational metadata, not relational data. These probe `pg_stat_*`,
`pg_constraint`, `pg_index` and friends — outside the application schema.
The boundary was verified empirically with an sqlc probe during the
control-panel sweep: sqlc's catalog is built from migrations only, so no
spelling of `pg_stat_activity`, `pg_stat_user_indexes`, `pg_indexes`,
`pg_tables`/`pg_class` or `pg_stat_replication` resolves — these cannot be
converted at all. `information_schema` tables and bare system functions
(`pg_is_in_recovery()`) do generate, but never appear in these queries
without an unresolvable sibling
contract that sqlc models.

| File | Sites | What it is |
|---|---|---|
| `internal/control/handlers.go` | 8 | pg-stats/system-catalog introspection for the control panel's infrastructure dashboards — verified unanalyzable by direct probe (the other 13 sites in this file were ordinary relational SQL misclassified with them in the first pass; those are generated queries now) |
| `internal/db/forcedelete.go` | 7 | recursive inbound-FK enumeration for admin/GDPR hard delete — the FK set moves with every migration, which is exactly why it is enumerated rather than hand-maintained |

### Migration tooling (`tooling`)

| File | Sites | What it is |
|---|---|---|
| `internal/migrate/migrate.go` | 8 | golang-migrate orchestration — `schema_migrations` bookkeeping and maintenance-database probes |

### sqlc analyzer limitations (`analyzer`)

Verified exhaustively during conversion — no spelling of these shapes
survives the sqlc analyzer.

| File | Sites | What it is |
|---|---|---|
| `internal/gdpr/service.go` | 1 | the two digest-edition jsonb scrubs — `jsonb_array_elements(...)` element references in `UPDATE ... FROM`; executed inside the erasure transaction on the fatal path |
| `internal/features/features.go` | 1 | `pg_control_system()` returns a named composite sqlc's catalog cannot resolve; operational metadata whose caller tolerates failure (self-documenting at the call site) |

### Not SQL (`not-sql`)

| File | Sites | What it is |
|---|---|---|
| `internal/spaces/attraction_seeder.go` | 1 | SPARQL for the Wikidata seeder — the detector matches its `SELECT` keyword |

## Operational tooling (`cmd/`)

The `cmd/` operational binaries (seeds, backfills, queue redrivers, training-data
exports) were converted in the final campaign pass — every one of their ~45 inline
sites was ordinary static SQL and now generates from `internal/db/queries/cmdtools.sql`.
They carry **no registry entries**: the ratchet scans `cmd/` with zero tolerance, so
any hand-written SQL appearing there fails `make check-raw-sql` outright.

Conversion notes specific to the tooling:

- The export-traindata scans reproduced pgx decode behavior exactly: uuid text-decode
  via `pgtype.UUID.String()` (canonical lowercase either way), and jsonb columns scanned
  without `::text` casts — verified against the pgx source that NULL into `*[]byte`
  nil-sets without erroring in both text and binary scan plans, matching
  `json.RawMessage`'s nil-on-NULL behavior.
- The staff-exclusion filter on agent-session queries unrolled into
  `…NoStaff`/`…IncludeStaff` query pairs selected at the same branch the fragment
  was concatenated.
- `seed-geo-cities`' batch insert was converted to uniform per-row `:exec` calls —
  maximal fidelity with the original `batch.Queue` flush behavior.

Test files (`*_test.go`) are deliberately excluded from the ratchet: integration
fixtures build schema scaffolding and assertions against ephemeral test databases —
not application queries. The rationale is documented in the detector header.

## Conversion patterns established by the campaign

For future work, the conversions that retired the other ~400 sites
introduced reusable idioms:

- **Dynamic optional filters** → disarmable predicates:
  `(@param::text = '' OR col = @param)` / `(@param::uuid IS NULL OR col = @param)`.
  NULL/empty input makes the arm inert, row-identical to the omitted clause.
- **Whitelisted dynamic ORDER BY** → per-position CASE arms:
  `CASE WHEN @sort_key = 'popular' THEN c.view_count END DESC` — non-matching
  arms are constant NULL and never participate in ordering, so each active
  key reproduces the fragment's exact key sequence.
- **Partial updates (dynamic SET clause)** → nullable `sqlc.narg` parameters
  with `COALESCE(sqlc.narg('x')::type, x)` per column — a NULL parameter
  leaves the column untouched exactly like the omitted assignment
  (`scholarships.UpdateScholarshipFields`, `publicapi.UpdateAPIKeyFields`).
- **Compile-time-constant dynamic branches** (e.g. create-vs-upsert
  conflict shapes) → unrolled into two generated queries selected at the
  same branch the fragment was chosen.
- **JSON-shape fidelity** — when scanned values are marshaled straight into
  JSON payloads (widgets, exports), pgx generic decode types must be
  reproduced exactly: `interface{}` timestamptz scans decode to `time.Time`
  (convert with `.Time`, not the `pgtype` wrapper), numerics to the target
  width, jsonb `[]byte` passes through unchanged, and NULL-into-non-pointer
  scan errors are reproduced rather than silently widened.
- **NULL-scan semantics** — scanning SQL NULL into a Go `string` errors;
  conversions preserve that failure mode with explicit guards where the
  original scan target was non-nullable.
