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

## Behavioral semantics (post-review, authoritative)

- **Validation errors are warnings, not failure.** The extractor's cleaned
  output already nulls hallucinated/malformed fields — one imperfect field
  never discards the good ones. Warnings surface per row in the run log.
- **Multi-record pages are identity-matched.** If extraction yields several
  records (a listing-style page), the row fills only from the record whose
  title/name uniquely matches the row's own label. Anything else is
  `ambiguous` and skipped — filling from the wrong record would write
  another entity's data into a live row.
- **`gov_source_url` is never written** on visa routes — it is the source,
  not a fill target.
- **Candidates are strictly lineage-less** (`intel_record_id IS NULL`).
  Pipeline-owned rows belong to the promoter, which additionally syncs
  linked guide pages around its updates — the backfill deliberately does
  not race it.
- **Extraction usage is observable**: every LLM call logs provider +
  token counts (`extractor: llm call`), so subscription-window cost per
  row is measurable directly from the run output.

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
