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
- **Identity proof is mandatory (`title-mismatch`).** Evidence-valid
  extraction can still be semantically wrong: a ministry homepage mentions
  dozens of programs, so verbatim evidence about one of them is not
  evidence about THIS row (observed in production 2026-12-20 — a Georgian
  ministry homepage "enriched" a row with a passing HKU mention; reverted).
  Every value-bearing extraction must therefore produce a title compatible
  with the row's own label (normalized containment either way, absorbing
  ornamental page-title cruft and year-cycle suffixes). Incompatible or
  absent titles skip the row as `title-mismatch`. Valueless extractions
  bypass the check — nothing to write means nothing to protect, they land
  as plain `noop`.

## Measured production economics (2026-12-20)

One scholarship row, real government source page, devin-cli extraction:

- **~83s per row** wall clock (fetch + cold-session agent turn + merge)
- **~24k tokens per extraction** (~20k prompt incl. cold-session
  orientation, ~4k completion — evidence strings are verbatim quotes)
- JSON conformance on attempt 1 — the agent honors the extraction
  contract, no retries needed
- **dry-run → live-run within the 24h cache window costs zero extraction**
  — the live verification ran in 958ms with no LLM turn at all

Scale arithmetic for the full scholarship batch at these numbers: ~94
minutes and ~1.6M tokens for 68 rows — but see the data-quality caveat.

## Production data-quality reality (2026-12-20)

- **65 of 68 scholarship rows have homepage-only source URLs** — domain
  roots, not canonical entity pages. The identity guard skips most of
  them as `title-mismatch` (correctly): extraction cannot fix a
  wrong-granularity source. Enriching those rows requires sourcing
  canonical URLs first — a research task, not an extraction task.
- **All 30 visa route rows use placeholder domains** (`example.gov` /
  `example.com`). Extraction on them is meaningless until real government
  URLs replace the placeholders.
- Net effect: the tool is production-proven and safe, but the batch that
  benefits today is the small set of rows with canonical deep-path URLs.
- **Fetch-layer reality is harsher still** (measured 2026-12-20, first
  batch rows): government sources present broken TLS configurations
  (x509 misconfigured certs), bot-protection walls (403s), and dead
  domains outright (NXDOMAIN on seed URLs). Fetches fail closed and
  per-row — zero extraction cost, but zero enrichment either. The honest
  summary: enrichment of this corpus is bounded by source data quality at
  every layer — wrong granularity (homepages), wrong existence (dead
  domains), wrong reachability (TLS/bot walls) — before extraction
  quality even enters the picture. Sourcing canonical, reachable URLs is
  the real upstream work.
- Batch ordering note: candidate ordering is `created_at ASC` without a
  tiebreaker — same-timestamp rows order nondeterministically across
  runs. Harmless (reruns converge) but batch composition varies between
  small `-limit` runs.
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
