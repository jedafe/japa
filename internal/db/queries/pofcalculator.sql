-- Proof of funds calculator — requirement schedules (§108, ADR-119)

-- name: ListPublishedPofRequirements :many
SELECT p.id, p.destination_space_id, s.name, s.geo_code,
       p.visa_type, p.program_label, p.amount_schedule, p.currency,
       p.funds_must_be_liquid, p.accepted_proof, p.notes,
       p.effective_date, p.source_url, p.source_url_last_checked,
       p.status, p.is_active, p.ai_generated, p.hitl_reviewed_at,
       p.is_japabot_indexed, p.created_at, p.updated_at
FROM pof_requirements p
LEFT JOIN spaces s ON s.id = p.destination_space_id
WHERE p.status = 'published' AND p.is_active
  AND (@destination_space_id::uuid IS NULL OR p.destination_space_id = @destination_space_id)
  AND (@visa_type::text = '' OR p.visa_type = @visa_type)
ORDER BY s.name, p.visa_type, p.program_label;

-- name: DistinctPofVisaTypes :many
SELECT DISTINCT visa_type FROM pof_requirements
WHERE status = 'published' AND is_active AND destination_space_id = @destination_space_id
ORDER BY visa_type;

-- name: AdminCountPofRequirements :one
SELECT count(*) FROM pof_requirements p
WHERE true
  AND (@destination_space_id::uuid IS NULL OR p.destination_space_id = @destination_space_id)
  AND (@visa_type::text = '' OR p.visa_type = @visa_type)
  AND (@status::text = '' OR p.status = @status)
  AND (@q::text = '' OR (p.program_label ILIKE '%' || @q || '%' OR p.visa_type ILIKE '%' || @q || '%'));

-- name: AdminListPofRequirements :many
SELECT p.id, p.destination_space_id, s.name, s.geo_code,
       p.visa_type, p.program_label, p.amount_schedule, p.currency,
       p.funds_must_be_liquid, p.accepted_proof, p.notes,
       p.effective_date, p.source_url, p.source_url_last_checked,
       p.status, p.is_active, p.ai_generated, p.hitl_reviewed_at,
       p.is_japabot_indexed, p.created_at, p.updated_at
FROM pof_requirements p
LEFT JOIN spaces s ON s.id = p.destination_space_id
WHERE true
  AND (@destination_space_id::uuid IS NULL OR p.destination_space_id = @destination_space_id)
  AND (@visa_type::text = '' OR p.visa_type = @visa_type)
  AND (@status::text = '' OR p.status = @status)
  AND (@q::text = '' OR (p.program_label ILIKE '%' || @q || '%' OR p.visa_type ILIKE '%' || @q || '%'))
ORDER BY
    CASE WHEN CAST(@sort_key AS text) = 'destination'   AND CAST(@sort_dir AS text) = 'asc' THEN s.name END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'destination'   AND CAST(@sort_dir AS text) <> 'asc' THEN s.name END DESC,
    CASE WHEN CAST(@sort_key AS text) = 'visa_type'     AND CAST(@sort_dir AS text) = 'asc' THEN p.visa_type END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'visa_type'     AND CAST(@sort_dir AS text) <> 'asc' THEN p.visa_type END DESC,
    CASE WHEN CAST(@sort_key AS text) = 'program_label' AND CAST(@sort_dir AS text) = 'asc' THEN p.program_label END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'program_label' AND CAST(@sort_dir AS text) <> 'asc' THEN p.program_label END DESC,
    CASE WHEN CAST(@sort_key AS text) = 'currency'      AND CAST(@sort_dir AS text) = 'asc' THEN p.currency END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'currency'      AND CAST(@sort_dir AS text) <> 'asc' THEN p.currency END DESC,
    CASE WHEN CAST(@sort_key AS text) = 'effective_date' AND CAST(@sort_dir AS text) = 'asc' THEN p.effective_date END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'effective_date' AND CAST(@sort_dir AS text) <> 'asc' THEN p.effective_date END DESC,
    CASE WHEN CAST(@sort_key AS text) = 'status'        AND CAST(@sort_dir AS text) = 'asc' THEN p.status END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'status'        AND CAST(@sort_dir AS text) <> 'asc' THEN p.status END DESC,
    CASE WHEN CAST(@sort_key AS text) = 'created_at'    AND CAST(@sort_dir AS text) = 'asc' THEN p.created_at END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'created_at'    AND CAST(@sort_dir AS text) <> 'asc' THEN p.created_at END DESC,
    CASE WHEN (CAST(@sort_key AS text) = 'updated_at' OR CAST(@sort_key AS text) = '' OR @sort_key IS NULL) AND CAST(@sort_dir AS text) = 'asc' THEN p.updated_at END ASC,
    CASE WHEN (CAST(@sort_key AS text) = 'updated_at' OR CAST(@sort_key AS text) = '' OR @sort_key IS NULL) AND CAST(@sort_dir AS text) <> 'asc' THEN p.updated_at END DESC,
    p.updated_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: InsertPofRequirement :one
INSERT INTO pof_requirements
  (destination_space_id, visa_type, program_label, amount_schedule,
   currency, funds_must_be_liquid, accepted_proof, notes,
   effective_date, source_url, status, ai_generated)
VALUES (@destination_space_id,@visa_type,@program_label,@amount_schedule,
   @currency,@funds_must_be_liquid,@accepted_proof,@notes,
   @effective_date,NULLIF(CAST(@source_url AS text),''),@status,@ai_generated)
RETURNING id;

-- name: UpdatePofRequirement :execrows
UPDATE pof_requirements SET
  destination_space_id = COALESCE(sqlc.narg(destination_space_id), destination_space_id),
  visa_type = COALESCE(NULLIF(CAST(@visa_type AS text),''), visa_type),
  program_label = COALESCE(NULLIF(CAST(@program_label AS text),''), program_label),
  amount_schedule = COALESCE(sqlc.narg(amount_schedule), amount_schedule),
  currency = COALESCE(NULLIF(CAST(@currency AS text),''), currency),
  funds_must_be_liquid = COALESCE(sqlc.narg(funds_must_be_liquid), funds_must_be_liquid),
  accepted_proof = COALESCE(sqlc.narg(accepted_proof), accepted_proof),
  notes = COALESCE(sqlc.narg(notes), notes),
  effective_date = COALESCE(sqlc.narg(effective_date), effective_date),
  source_url = COALESCE(sqlc.narg(source_url), source_url),
  status = COALESCE(NULLIF(CAST(@status AS text),''), status),
  is_active = COALESCE(sqlc.narg(is_active), is_active),
  updated_at = now()
WHERE id = @id;

-- name: ApprovePofRequirement :execrows
UPDATE pof_requirements
SET status = 'published', hitl_reviewed_by = @hitl_reviewed_by, hitl_reviewed_at = now(),
    hitl_review_notes = NULLIF(CAST(@hitl_review_notes AS text),''), updated_at = now()
WHERE id = @id AND status IN ('draft','ai_draft','pending');

-- name: RejectPofRequirement :execrows
UPDATE pof_requirements
SET status = 'rejected', hitl_reviewed_by = @hitl_reviewed_by, hitl_reviewed_at = now(),
    hitl_review_notes = NULLIF(CAST(@hitl_review_notes AS text),''), updated_at = now()
WHERE id = @id AND status IN ('draft','ai_draft','pending');

-- name: GetPofRequirementByID :one
SELECT p.id, p.destination_space_id, s.name, s.geo_code,
       p.visa_type, p.program_label, p.amount_schedule, p.currency,
       p.funds_must_be_liquid, p.accepted_proof, p.notes,
       p.effective_date, p.source_url, p.source_url_last_checked,
       p.status, p.is_active, p.ai_generated, p.hitl_reviewed_at,
       p.is_japabot_indexed, p.created_at, p.updated_at
FROM pof_requirements p
LEFT JOIN spaces s ON s.id = p.destination_space_id
WHERE p.id = @id;

-- name: DeletePofRequirement :execrows
DELETE FROM pof_requirements
WHERE id = @id AND status IN ('draft','ai_draft','pending','rejected');
