#!/usr/bin/env python3
"""Raw-SQL ratchet: hand-written SQL outside internal/db/queries/*.sql must
not exist outside the registered structural exceptions.

After the sqlc consolidation campaign, every remaining inline-SQL site in
the codebase is one of a small set of deliberate structural exceptions —
system-catalog introspection, registry-driven generic machinery, and two
sqlc analyzer limitations — each registered below with its rationale and
site count. The ratchet fails when:

  * a file NOT in the registry gains inline SQL, or
  * a registered file's count grows beyond its registered count.

Counts may only move downward. To convert a remaining site, write the query
into db/queries/*.sql, run `make sqlc-gen`, and lower the count here.

Detector: strips struct tags, then scans backtick string literals for SQL
keywords and double-quoted strings opening with a SQL keyword. Counts are
string-literal sites, not exact executable-statement counts.

Coverage: internal/ and cmd/. The cmd/ operational tools were converted in
the final campaign pass — they carry no registry entries, so any inline SQL
there fails the ratchet outright.

Test files (*_test.go) are deliberately excluded: integration fixtures build
schema scaffolding, truncation harnesses, and throwaway assertions against
ephemeral test databases — they are not application queries, never execute
against production data, and forcing them through sqlc would mean generating
dead queries for DDL the migrations already own. Their SQL is test
scaffolding, in the same class as the migrate-tooling exception.
"""
import re
import subprocess
import sys
from pathlib import Path

REPO = Path(__file__).resolve().parent.parent

# Structural exception registry — file: (max sites, class, rationale).
# Classes:
#   registry    — SQL assembled from per-entity registration metadata and
#                 executed generically; unrolling would fork the engine
#   pg-catalog  — system-catalog/system-function introspection, not
#                 relational data; several shapes sqlc cannot model
#   tooling     — migration/operational machinery, not application queries
#   analyzer    — sqlc cannot analyze the shape (documented per-site)
#   not-sql     — detector false positive (not SQL at all)
REGISTRY = {
    # countSQL/readSQL entries in the static tool catalog, executed
    # generically by the agent-tools engine. Each entry is constant per
    # tool, but the engine is deliberately generic over the registry —
    # converting would mean hand-writing one generated query per tool
    # projection and dispatching on tool name, forking the engine design.
    "internal/server/agent_tools_registry.go": (74, "registry",
        "static catalog SQL executed generically by the agent-tools engine"),

    # PostgreSQL statistics and system-catalog probes for the control
    # panel's infrastructure dashboards (pg_stat_*, pg_indexes, vacuum/
    # replication state). Operational metadata, not relational data.
    "internal/control/handlers.go": (8, "pg-catalog",
        "pg_stats/system-catalog introspection — empirically unanalyzable: "
        "sqlc's catalog is migrations-only, pg_stat_*/pg_indexes/pg_tables do not resolve"),

    # golang-migrate orchestration: schema_migrations bookkeeping and
    # database creation probes run against the maintenance database.
    "internal/migrate/migrate.go": (8, "tooling",
        "migration tooling — operates outside the application schema contract"),

    # GDPR/admin hard-delete machinery: recursive inbound-FK enumeration
    # over pg_constraint/pg_index for arbitrary tables. The table set moves
    # with every migration by design — hand-enumeration is the bug it avoids.
    "internal/db/forcedelete.go": (7, "pg-catalog",
        "dynamic FK-graph traversal over system catalogs for hard delete"),

    # Registry-driven entity directory — table/column metadata arrives from
    # per-entity registration, same engine-forking argument as agent-tools.
    "internal/wiki/entity_directory.go": (4, "registry",
        "entity directory assembles queries from registration metadata"),

    # Comparison resolver — SELECT %s FROM %s over resolver-registered
    # comparison sources; the engine is generic by construction.
    "internal/comparison/resolver/db.go": (3, "registry",
        "resolver framework executes per-source registered projections"),

    # Guideprop typed writes — UPDATE %s SET %s over each tool's registered
    # Spec table/column binding (guide-tool-binding.md). Generic over specs.
    "internal/guideprop/guideprop.go": (2, "registry",
        "typed writes interpolate registered Spec table/column bindings"),

    # pg_control_system() returns a named composite sqlc's catalog cannot
    # resolve. Operational metadata; caller tolerates failure. The site is
    # self-documenting in features.go.
    "internal/features/features.go": (1, "analyzer",
        "pg_control_system composite output unresolvable by sqlc"),

    # jsonb_array_elements(...) element references in UPDATE ... FROM —
    # the sqlc analyzer cannot model SRF column references in any spelling
    # (verified exhaustively during the gdpr conversion). Two digest-edition
    # scrubs; fatal-path erasure statements executed inside the erasure tx.
    "internal/gdpr/service.go": (1, "analyzer",
        "jsonb_array_elements column references unanalyzable by sqlc"),

    # SPARQL query text for the Wikidata attraction seeder — not SQL at
    # all; the detector matches its SELECT keyword.
    "internal/spaces/attraction_seeder.go": (1, "not-sql",
        "SPARQL (Wikidata), not PostgreSQL"),
}

TAG = re.compile(r'`[a-zA-Z_]+:"[^"`]*"`')
SQLBT = re.compile(r'\b(SELECT|INSERT\s+INTO|UPDATE\s|DELETE\s+FROM|ALTER\s+TABLE|CREATE\s+TABLE|DROP\s+TABLE)\b')
SQLQ = re.compile(r'"(SELECT|INSERT INTO|UPDATE|DELETE FROM)\s')
EXCLUDE_PREFIXES = ("internal/db/gen", "internal/db/migrations")


def count_file(path):
    src = path.read_text(errors="replace")
    src2 = TAG.sub("``", src)
    hits = 0
    for m in re.finditer(r"`([^`]*)`", src2, re.S):
        if SQLBT.search(m.group(1)) and len(m.group(1)) > 25:
            hits += 1
    hits += len(SQLQ.findall(src2))
    return hits


def main():
    out = subprocess.run(
        ["git", "ls-files", "internal/", "cmd/"], capture_output=True, text=True, cwd=REPO
    )
    failures = []
    total = 0
    registered_total = 0
    for rel in out.stdout.splitlines():
        if not rel.endswith(".go") or rel.endswith("_test.go"):
            continue
        if rel.startswith(EXCLUDE_PREFIXES):
            continue
        n = count_file(REPO / rel)
        if n == 0:
            continue
        total += n
        if rel not in REGISTRY:
            failures.append(f"  {rel}: {n} inline-SQL site(s) in an unregistered file")
            continue
        allowed, cls, _ = REGISTRY[rel]
        registered_total += n
        if n > allowed:
            failures.append(f"  {rel}: {n} site(s) exceeds registered {allowed} ({cls}) — new queries belong in db/queries/*.sql")

    print(f"raw-SQL sites: {total} total, {registered_total} registered structural exceptions")

    missing = [rel for rel in REGISTRY if count_file(REPO / rel) == 0 and (REPO / rel).exists()]
    for rel in missing:
        print(f"  note: {rel} is now clean — remove it from the ratchet registry")

    if failures:
        print("\nnew inline SQL detected — add the query to db/queries/*.sql and run `make sqlc-gen` instead:")
        print("\n".join(failures))
        sys.exit(1)

    print("OK")


if __name__ == "__main__":
    main()
