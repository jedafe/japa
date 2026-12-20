# Intel enrichment backfill

Reverse-enrichment for intel-shaped domain rows that were born outside the
pipeline — hand-created or seeded rows with `intel_record_id` NULL and
mostly-empty structured fields. Spec:
`.jeos/specs/2026-12-20-intel-enrichment-backfill.md`.

## What it does

Per row: resolve the row's own official source URL → fetch it through the
SSRF-guarded client → run the real extractor + schema validation → fill
**empty columns only**, in place. Existing content is never overwritten;
`editorial_overrides` pins are absolute (a pinned field is never written,
even when empty). Rows that fail fetch/extraction are skipped without
stopping the batch.

v1 covers `scholarships` (`source_url`) and `visa_routes`
(`gov_source_url`). `housing_guides`/`credential_pathways` are
synthesis-shaped content without a per-row canonical source — out of scope
by design.

## Running it

The binary ships in the production image:

```bash
# rehearse first — writes nothing, reports what would fill per row
docker exec <api-container> /app/japa-intel-enrich-backfill \
  -type scholarship -dry-run -limit 5

# live runs
docker exec <api-container> /app/japa-intel-enrich-backfill -type scholarship
docker exec <api-container> /app/japa-intel-enrich-backfill -type visa_route
docker exec <api-container> /app/japa-intel-enrich-backfill -type all
```

Every row logs one structured outcome line (`enrich: row` with status,
filled/would-fill fields, ms); the run ends with a tally. Exit code is
non-zero if any write failed, so scripted runs can alarm.

## Prerequisites and caveats

- **Extraction must have a dispatch target.** Either metered providers in
  the `extraction` category, or a cli provider explicitly targeted via
  `intel.extraction_model` (e.g. `devin-cli`) — cli providers are
  fallback-isolated, category membership alone never routes generic
  extraction traffic to them.
- **Raise `intel.extraction_timeout_seconds` for cli extraction** — the
  60s default kills minute-scale agent turns before they finish. 600+ is
  the working range; the setting is shared with pipeline extraction.
- **Dry-run first, always.** It populates the extraction cache (24h TTL),
  so the following live run only pays extraction cost once.
- **Reruns converge** — filled columns make rows naturally noop, so the
  batch is resumable after interruption without any state tracking.
- Cost pacing: rows process strictly sequentially. cli-backed extraction
  is minute-scale per row; 68 scholarships is a multi-hour run on
  subscription windows, not a quick task.
