-- Enrichment backfill queries (spec 2026-12-20-intel-enrichment-backfill).
-- Row-scan shapes for the reverse-enrichment of lineage-less domain rows:
-- lineage-less first (the backfill's raison d'être), then everything with a
-- resolvable source URL so reruns converge naturally.

-- name: ListScholarshipsForEnrichment :many
SELECT * FROM scholarships
WHERE source_url IS NOT NULL AND source_url <> ''
ORDER BY (intel_record_id IS NULL) DESC, created_at ASC;

-- name: ListVisaRoutesForEnrichment :many
SELECT * FROM visa_routes
WHERE gov_source_url IS NOT NULL AND gov_source_url <> ''
ORDER BY (intel_record_id IS NULL) DESC, created_at ASC;
