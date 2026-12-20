-- Enrichment backfill queries (spec 2026-12-20-intel-enrichment-backfill).
-- Candidates are strictly lineage-less rows: rows WITH intel lineage are
-- the promoter's responsibility, and enriching them here would fill their
-- structured columns without the guide-sync the promoter performs around
-- its own updates — leaving linked guide pages inconsistent.

-- name: ListScholarshipsForEnrichment :many
SELECT * FROM scholarships
WHERE source_url IS NOT NULL AND source_url <> ''
  AND intel_record_id IS NULL
ORDER BY created_at ASC;

-- name: ListVisaRoutesForEnrichment :many
SELECT * FROM visa_routes
WHERE gov_source_url IS NOT NULL AND gov_source_url <> ''
  AND intel_record_id IS NULL
ORDER BY created_at ASC;
