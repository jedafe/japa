-- Arrival checklist tool (§92) — guides, items, user progress

-- name: ArrivalSpaceName :one
SELECT name FROM spaces
WHERE id = @id AND deleted_at IS NULL
LIMIT 1;

-- name: ListArrivalGuides :many
SELECT g.id, g.destination_space_id, sp.name AS dest_space_name,
       sp.geo_code AS dest_space_code, g.visa_category, g.applicant_type,
       g.version, g.status, g.is_active, g.ai_generated, g.ai_model,
       g.ai_prompt_hash, g.hitl_reviewed_by, ru.username AS hitl_reviewed_name,
       g.hitl_reviewed_at, g.hitl_review_notes, g.is_japabot_indexed,
       g.created_at, g.updated_at
FROM arrival_checklist_guides g
LEFT JOIN spaces sp ON sp.id = g.destination_space_id
LEFT JOIN users ru ON ru.id = g.hitl_reviewed_by
WHERE (@status::text <> '' AND g.status = @status
       OR @status::text = '' AND (NOT CAST(@public_only AS bool) OR g.status = 'published'))
  AND (@dest_space::uuid IS NULL OR g.destination_space_id = @dest_space)
  AND (@visa_category::text = '' OR g.visa_category = @visa_category)
  AND (@applicant_type::text = '' OR g.applicant_type = @applicant_type)
  AND (NOT CAST(@active_set AS bool) OR g.is_active = @active_value)
  AND (NOT CAST(@ai_set AS bool) OR g.ai_generated = @ai_value)
  AND (@q::text = '' OR sp.name ILIKE @q)
ORDER BY
  CASE WHEN @sort_key::text = 'created_at' AND @sort_dir::text = 'asc' THEN g.created_at END ASC,
  CASE WHEN @sort_key::text = 'created_at' AND @sort_dir::text <> 'asc' THEN g.created_at END DESC,
  CASE WHEN @sort_key::text = 'status' AND @sort_dir::text = 'asc' THEN g.status END ASC,
  CASE WHEN @sort_key::text = 'status' AND @sort_dir::text <> 'asc' THEN g.status END DESC,
  CASE WHEN @sort_key::text = 'destination' AND @sort_dir::text = 'asc' THEN sp.name END ASC,
  CASE WHEN @sort_key::text = 'destination' AND @sort_dir::text <> 'asc' THEN sp.name END DESC,
  CASE WHEN @sort_key::text = 'version' AND @sort_dir::text = 'asc' THEN g.version END ASC,
  CASE WHEN @sort_key::text = 'version' AND @sort_dir::text <> 'asc' THEN g.version END DESC,
  CASE WHEN (@sort_key::text = 'updated_at' OR @sort_key::text = '') AND @sort_dir::text = 'asc' THEN g.updated_at END ASC,
  CASE WHEN (@sort_key::text = 'updated_at' OR @sort_key::text = '') AND @sort_dir::text <> 'asc' THEN g.updated_at END DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountArrivalGuides :one
SELECT COUNT(*) FROM arrival_checklist_guides g
LEFT JOIN spaces sp ON sp.id = g.destination_space_id
WHERE (@status::text <> '' AND g.status = @status
       OR @status::text = '' AND (NOT CAST(@public_only AS bool) OR g.status = 'published'))
  AND (@dest_space::uuid IS NULL OR g.destination_space_id = @dest_space)
  AND (@visa_category::text = '' OR g.visa_category = @visa_category)
  AND (@applicant_type::text = '' OR g.applicant_type = @applicant_type)
  AND (NOT CAST(@active_set AS bool) OR g.is_active = @active_value)
  AND (NOT CAST(@ai_set AS bool) OR g.ai_generated = @ai_value)
  AND (@q::text = '' OR sp.name ILIKE @q);

-- name: GetArrivalGuideByID :one
SELECT g.id, g.destination_space_id, sp.name AS dest_space_name,
       sp.geo_code AS dest_space_code, g.visa_category, g.applicant_type,
       g.version, g.status, g.is_active, g.ai_generated, g.ai_model,
       g.ai_prompt_hash, g.hitl_reviewed_by, ru.username AS hitl_reviewed_name,
       g.hitl_reviewed_at, g.hitl_review_notes, g.is_japabot_indexed,
       g.created_at, g.updated_at
FROM arrival_checklist_guides g
LEFT JOIN spaces sp ON sp.id = g.destination_space_id
LEFT JOIN users ru ON ru.id = g.hitl_reviewed_by
WHERE g.id = @id
LIMIT 1;

-- name: GetPublishedArrivalGuideByID :one
SELECT g.id, g.destination_space_id, sp.name AS dest_space_name,
       sp.geo_code AS dest_space_code, g.visa_category, g.applicant_type,
       g.version, g.status, g.is_active, g.ai_generated, g.ai_model,
       g.ai_prompt_hash, g.hitl_reviewed_by, ru.username AS hitl_reviewed_name,
       g.hitl_reviewed_at, g.hitl_review_notes, g.is_japabot_indexed,
       g.created_at, g.updated_at
FROM arrival_checklist_guides g
LEFT JOIN spaces sp ON sp.id = g.destination_space_id
LEFT JOIN users ru ON ru.id = g.hitl_reviewed_by
WHERE g.id = @id
  AND g.status = 'published'
  AND g.is_active = true
LIMIT 1;

-- name: GetArrivalGuideItems :many
SELECT i.id, i.guide_id, i.phase, i.title, i.description, i.official_link,
       i.origin_country_modifier, i.sort_order, i.is_flagged, i.created_at
FROM arrival_checklist_items i
JOIN arrival_checklist_guides g ON g.id = i.guide_id
WHERE i.guide_id = @guide_id
  AND g.status = 'published'
  AND g.is_active = true
ORDER BY i.sort_order ASC, i.created_at ASC;

-- name: CreateArrivalGuide :one
INSERT INTO arrival_checklist_guides (
    destination_space_id, visa_category, applicant_type, version,
    status, is_active, ai_generated, ai_model, ai_prompt_hash, is_japabot_indexed
) VALUES (@destination_space_id, @visa_category, @applicant_type, @version,
    @status, @is_active, @ai_generated, @ai_model, @ai_prompt_hash, @is_japabot_indexed)
RETURNING id, destination_space_id, visa_category, applicant_type,
          version, status, is_active, ai_generated, ai_model, ai_prompt_hash,
          hitl_reviewed_by, hitl_reviewed_at, hitl_review_notes,
          is_japabot_indexed, created_at, updated_at;

-- name: CreateArrivalGuideItem :exec
INSERT INTO arrival_checklist_items
    (guide_id, phase, title, description, official_link, origin_country_modifier, sort_order, is_flagged)
VALUES (@guide_id, @phase, @title, @description, @official_link, @origin_country_modifier, @sort_order, @is_flagged);

-- name: UpdateArrivalGuide :execrows
UPDATE arrival_checklist_guides
SET destination_space_id = COALESCE(sqlc.narg(destination_space_id), destination_space_id),
    visa_category = COALESCE(sqlc.narg(visa_category), visa_category),
    applicant_type = COALESCE(sqlc.narg(applicant_type), applicant_type),
    version = COALESCE(sqlc.narg(version), version),
    status = COALESCE(sqlc.narg(status), status),
    is_active = COALESCE(sqlc.narg(is_active), is_active),
    is_japabot_indexed = COALESCE(sqlc.narg(is_japabot_indexed), is_japabot_indexed),
    hitl_review_notes = COALESCE(sqlc.narg(hitl_review_notes), hitl_review_notes),
    updated_at = now()
WHERE id = @id;

-- name: DeleteArrivalGuide :execrows
DELETE FROM arrival_checklist_guides
WHERE id = @id;

-- name: ApproveArrivalGuide :execrows
UPDATE arrival_checklist_guides
SET hitl_reviewed_by = @reviewer,
    hitl_reviewed_at = now(),
    status = 'published',
    hitl_review_notes = @notes,
    is_japabot_indexed = true,
    updated_at = now()
WHERE id = @id;

-- name: ListArrivalUserChecklists :many
SELECT g.id,
       sp.name AS dest_space_name,
       sp.geo_code AS dest_space_code,
       g.visa_category,
       g.applicant_type,
       (SELECT COUNT(*) FROM arrival_checklist_items ii WHERE ii.guide_id = g.id) AS total_items,
       COUNT(cp.id) FILTER (WHERE cp.completed = true) AS completed_items,
       MIN(cp.created_at)::timestamptz AS first_progress_at,
       MAX(cp.updated_at)::timestamptz AS last_progress_at
FROM arrival_checklist_guides g
JOIN arrival_checklist_items i ON i.guide_id = g.id
LEFT JOIN spaces sp ON sp.id = g.destination_space_id
LEFT JOIN checklist_progress cp
  ON cp.guide_id = g.id
 AND cp.item_key = i.id::text
 AND cp.user_id = @user_id
 AND cp.list_type = 'arrival'
WHERE g.is_active = true
  AND g.status = 'published'
  AND cp.id IS NOT NULL
GROUP BY g.id, sp.name, sp.geo_code, g.visa_category, g.applicant_type
ORDER BY MAX(cp.updated_at) DESC;

-- name: GetArrivalUserChecklistItems :many
SELECT i.id, i.guide_id, i.phase, i.title, i.description, i.official_link,
       i.sort_order, i.is_flagged,
       COALESCE(cp.completed, false) AS completed,
       cp.completed_at, cp.notes
FROM arrival_checklist_items i
JOIN arrival_checklist_guides g ON g.id = i.guide_id
LEFT JOIN checklist_progress cp
  ON cp.guide_id = i.guide_id
 AND cp.item_key = i.id::text
 AND cp.user_id = @user_id
 AND cp.list_type = 'arrival'
WHERE i.guide_id = @guide_id
  AND g.is_active = true
  AND g.status = 'published'
ORDER BY i.sort_order ASC, i.created_at ASC;

-- name: StartArrivalChecklist :exec
INSERT INTO checklist_progress (user_id, guide_id, item_key, completed, list_type)
SELECT @user_id, @guide_id, i.id::text, false, 'arrival'
FROM arrival_checklist_items i
JOIN arrival_checklist_guides g ON g.id = i.guide_id
WHERE i.guide_id = @guide_id
  AND g.is_active = true
  AND g.status = 'published'
ORDER BY i.sort_order ASC
LIMIT 1
ON CONFLICT (user_id, guide_id, item_key, list_type) DO NOTHING;

-- name: TickArrivalItem :exec
INSERT INTO checklist_progress (user_id, guide_id, item_key, completed, completed_at, notes, list_type)
VALUES (@user_id, @guide_id, @item_key, @completed, @completed_at, @notes, 'arrival')
ON CONFLICT (user_id, guide_id, item_key, list_type)
DO UPDATE SET
    completed = EXCLUDED.completed,
    completed_at = EXCLUDED.completed_at,
    notes = COALESCE(EXCLUDED.notes, checklist_progress.notes),
    updated_at = now();

-- name: ListArrivalSelectors :many
SELECT g.destination_space_id, sp.name AS dest_space_name,
       sp.geo_code AS dest_space_code, g.visa_category,
       COUNT(*) AS guide_count,
       (MIN(g.id::text))::uuid AS guide_id
FROM arrival_checklist_guides g
LEFT JOIN spaces sp ON sp.id = g.destination_space_id
WHERE g.is_active = true AND g.status = 'published'
GROUP BY g.destination_space_id, sp.name, sp.geo_code, g.visa_category
ORDER BY sp.name ASC, g.visa_category ASC;
