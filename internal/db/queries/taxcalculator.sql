-- name: ListTaxGuides :many
SELECT g.id, g.origin_space_id, os.name AS origin_space_name,
       g.destination_space_id, ds.name AS destination_space_name,
       g.employment_status, g.residency_trigger, g.worldwide_income_taxed,
       g.first_year_obligations, g.action_checklist,
       g.status, g.is_active, g.ai_generated, g.ai_model, g.ai_prompt_hash,
       g.hitl_reviewed_by, g.hitl_reviewed_at, g.hitl_review_notes,
       g.created_at, g.updated_at
FROM tax_obligation_guides g
LEFT JOIN spaces os ON os.id = g.origin_space_id
LEFT JOIN spaces ds ON ds.id = g.destination_space_id
WHERE (@destination_space_id::uuid IS NULL OR g.destination_space_id = @destination_space_id)
  AND (@origin_space_id::uuid IS NULL OR g.origin_space_id = @origin_space_id)
  AND (@employment_status::text = '' OR g.employment_status = @employment_status)
  AND (NOT @only_active::boolean OR (g.is_active = true AND g.status = 'published'))
ORDER BY g.updated_at DESC, g.id
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountTaxGuides :one
SELECT COUNT(*) FROM tax_obligation_guides g
WHERE (@destination_space_id::uuid IS NULL OR g.destination_space_id = @destination_space_id)
  AND (@origin_space_id::uuid IS NULL OR g.origin_space_id = @origin_space_id)
  AND (@employment_status::text = '' OR g.employment_status = @employment_status)
  AND (NOT @only_active::boolean OR (g.is_active = true AND g.status = 'published'));

-- name: GetTaxGuideByID :one
SELECT g.id, g.origin_space_id, os.name AS origin_space_name,
       g.destination_space_id, ds.name AS destination_space_name,
       g.employment_status, g.residency_trigger, g.worldwide_income_taxed,
       g.first_year_obligations, g.action_checklist,
       g.status, g.is_active, g.ai_generated, g.ai_model, g.ai_prompt_hash,
       g.hitl_reviewed_by, g.hitl_reviewed_at, g.hitl_review_notes,
       g.created_at, g.updated_at
FROM tax_obligation_guides g
LEFT JOIN spaces os ON os.id = g.origin_space_id
LEFT JOIN spaces ds ON ds.id = g.destination_space_id
WHERE g.id = @id
LIMIT 1;

-- name: GetTaxTreatyByPair :one
SELECT t.id, t.origin_space_id, os.name AS origin_space_name,
       t.destination_space_id, ds.name AS destination_space_name,
       t.treaty_exists, t.treaty_summary, t.treaty_source_url,
       t.created_at, t.updated_at
FROM tax_treaty_pairs t
LEFT JOIN spaces os ON os.id = t.origin_space_id
LEFT JOIN spaces ds ON ds.id = t.destination_space_id
WHERE t.origin_space_id = @origin_space_id AND t.destination_space_id = @destination_space_id
LIMIT 1;

-- name: CreateTaxGuide :one
INSERT INTO tax_obligation_guides (
    origin_space_id, destination_space_id, employment_status,
    residency_trigger, worldwide_income_taxed, first_year_obligations,
    action_checklist, status, is_active, ai_generated, ai_model, ai_prompt_hash
) VALUES (@origin_space_id, @destination_space_id, @employment_status,
          @residency_trigger, @worldwide_income_taxed, @first_year_obligations,
          @action_checklist, @status, @is_active, @ai_generated, @ai_model, @ai_prompt_hash)
RETURNING id;

-- name: UpdateTaxGuide :execrows
UPDATE tax_obligation_guides
SET residency_trigger = COALESCE(sqlc.narg(residency_trigger), residency_trigger),
    worldwide_income_taxed = COALESCE(sqlc.narg(worldwide_income_taxed), worldwide_income_taxed),
    first_year_obligations = COALESCE(sqlc.narg(first_year_obligations), first_year_obligations),
    action_checklist = COALESCE(sqlc.narg(action_checklist), action_checklist),
    status = COALESCE(sqlc.narg(status), status),
    is_active = COALESCE(sqlc.narg(is_active), is_active),
    updated_at = now()
WHERE id = @id;

-- name: DeleteTaxGuide :execrows
DELETE FROM tax_obligation_guides WHERE id = @id;

-- name: ApproveTaxGuide :execrows
UPDATE tax_obligation_guides
SET hitl_reviewed_by = @reviewer,
    hitl_reviewed_at = now(),
    hitl_review_notes = @notes,
    status = 'published',
    updated_at = now()
WHERE id = @id;

-- name: UpsertTaxTreaty :one
INSERT INTO tax_treaty_pairs (
    origin_space_id, destination_space_id,
    treaty_exists, treaty_summary, treaty_source_url
) VALUES (@origin_space_id, @destination_space_id,
          @treaty_exists, @treaty_summary, @treaty_source_url)
ON CONFLICT (origin_space_id, destination_space_id)
DO UPDATE SET
    treaty_exists     = EXCLUDED.treaty_exists,
    treaty_summary    = EXCLUDED.treaty_summary,
    treaty_source_url = EXCLUDED.treaty_source_url,
    updated_at        = now()
RETURNING id;

-- name: GetTaxTreatyByID :one
SELECT t.id, t.origin_space_id, os.name AS origin_space_name,
       t.destination_space_id, ds.name AS destination_space_name,
       t.treaty_exists, t.treaty_summary, t.treaty_source_url,
       t.created_at, t.updated_at
FROM tax_treaty_pairs t
LEFT JOIN spaces os ON os.id = t.origin_space_id
LEFT JOIN spaces ds ON ds.id = t.destination_space_id
WHERE t.id = @id
LIMIT 1;

-- name: UpdateTaxTreaty :execrows
UPDATE tax_treaty_pairs
SET treaty_exists = COALESCE(sqlc.narg(treaty_exists), treaty_exists),
    treaty_summary = COALESCE(sqlc.narg(treaty_summary), treaty_summary),
    treaty_source_url = COALESCE(sqlc.narg(treaty_source_url), treaty_source_url),
    updated_at = now()
WHERE id = @id;

-- name: DeleteTaxTreaty :execrows
DELETE FROM tax_treaty_pairs WHERE id = @id;

-- name: AdminListTaxGuides :many
SELECT g.id, g.origin_space_id, os.name AS origin_space_name,
       g.destination_space_id, ds.name AS destination_space_name,
       g.employment_status, g.residency_trigger, g.worldwide_income_taxed,
       g.first_year_obligations, g.action_checklist,
       g.status, g.is_active, g.ai_generated, g.ai_model, g.ai_prompt_hash,
       g.hitl_reviewed_by, g.hitl_reviewed_at, g.hitl_review_notes,
       g.created_at, g.updated_at
FROM tax_obligation_guides g
LEFT JOIN spaces os ON os.id = g.origin_space_id
LEFT JOIN spaces ds ON ds.id = g.destination_space_id
WHERE (@status::text = '' OR g.status = @status)
  AND (@employment_status::text = '' OR g.employment_status = @employment_status)
  AND (@destination_space_id::uuid IS NULL OR g.destination_space_id = @destination_space_id)
  AND (@origin_space_id::uuid IS NULL OR g.origin_space_id = @origin_space_id)
  AND (@q::text = '' OR g.residency_trigger ILIKE '%' || @q || '%' OR g.first_year_obligations ILIKE '%' || @q || '%')
ORDER BY g.created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: AdminCountTaxGuides :one
SELECT COUNT(*) FROM tax_obligation_guides g
WHERE (@status::text = '' OR g.status = @status)
  AND (@employment_status::text = '' OR g.employment_status = @employment_status)
  AND (@destination_space_id::uuid IS NULL OR g.destination_space_id = @destination_space_id)
  AND (@origin_space_id::uuid IS NULL OR g.origin_space_id = @origin_space_id)
  AND (@q::text = '' OR g.residency_trigger ILIKE '%' || @q || '%' OR g.first_year_obligations ILIKE '%' || @q || '%');

-- name: ListAllTaxTreaties :many
SELECT t.id, t.origin_space_id, os.name AS origin_space_name,
       t.destination_space_id, ds.name AS destination_space_name,
       t.treaty_exists, t.treaty_summary, t.treaty_source_url,
       t.created_at, t.updated_at
FROM tax_treaty_pairs t
LEFT JOIN spaces os ON os.id = t.origin_space_id
LEFT JOIN spaces ds ON ds.id = t.destination_space_id
ORDER BY t.updated_at DESC;
