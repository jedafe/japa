-- CRS calculator — rulesets, factor points, draws, score history (§107, ADR-118)

-- name: GetActiveCRSRuleset :one
SELECT id, version_label, effective_date, status, source_url
FROM crs_rulesets
WHERE status = 'active'
ORDER BY effective_date DESC
LIMIT 1;

-- name: GetCRSRulesetByVersion :one
SELECT id, version_label, effective_date, status, source_url
FROM crs_rulesets
WHERE version_label = @version_label AND status IN ('active','superseded');

-- name: ListCRSRulesets :many
SELECT id, version_label, effective_date, status, source_url
FROM crs_rulesets
ORDER BY effective_date DESC, created_at DESC;

-- name: ListCRSFactorPoints :many
SELECT id, ruleset_id, factor_group, factor_key, input_descriptor,
       label, points_single, points_with_spouse, sort_order
FROM crs_factor_points
WHERE ruleset_id = @ruleset_id
ORDER BY factor_group, factor_key, sort_order;

-- name: ListPublishedCRSDraws :many
SELECT id, draw_number, draw_date, category, crs_cutoff,
       invitations_issued, tie_break_rule, source_url, status
FROM crs_draws
WHERE status = 'published'
  AND (@category::text = '' OR category = @category)
ORDER BY draw_date DESC LIMIT @limit_rows;

-- name: AdminListCRSDraws :many
SELECT id, draw_number, draw_date, category, crs_cutoff,
       invitations_issued, tie_break_rule, source_url, status
FROM crs_draws
ORDER BY draw_date DESC LIMIT @limit_rows;

-- name: LatestCRSDrawsPerCategory :many
SELECT DISTINCT ON (category)
       id, draw_number, draw_date, category, crs_cutoff,
       invitations_issued, tie_break_rule, source_url, status
FROM crs_draws
WHERE status = 'published'
ORDER BY category, draw_date DESC;

-- name: InsertCRSScoreHistory :one
INSERT INTO crs_score_history (user_id, ruleset_id, inputs, score, breakdown)
VALUES (@user_id, @ruleset_id, @inputs, @score, @breakdown)
RETURNING id;

-- name: CountCRSScoreHistory :one
SELECT count(*) FROM crs_score_history
WHERE user_id = @user_id AND deleted_at IS NULL;

-- name: ListCRSScoreHistory :many
SELECT id, user_id, ruleset_id, inputs, score, breakdown, created_at
FROM crs_score_history
WHERE user_id = @user_id AND deleted_at IS NULL
ORDER BY created_at DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: InsertCRSRuleset :one
INSERT INTO crs_rulesets (version_label, effective_date, status, source_url, ai_generated)
VALUES (@version_label, @effective_date, @status, NULLIF(CAST(@source_url AS text), ''), @ai_generated)
RETURNING id;

-- name: InsertCRSFactorPoint :exec
INSERT INTO crs_factor_points
  (ruleset_id, factor_group, factor_key, input_descriptor, label,
   points_single, points_with_spouse, sort_order)
VALUES (@ruleset_id, @factor_group, @factor_key, @input_descriptor, @label,
   @points_single, @points_with_spouse, @sort_order);

-- name: SupersedeActiveCRSRulesets :exec
UPDATE crs_rulesets SET status = 'superseded', updated_at = now()
WHERE status = 'active';

-- name: ActivateCRSRuleset :execrows
UPDATE crs_rulesets
SET status = 'active', hitl_reviewed_by = @hitl_reviewed_by, hitl_reviewed_at = now(), updated_at = now()
WHERE id = @id;

-- name: InsertCRSDraw :one
INSERT INTO crs_draws
  (draw_number, draw_date, category, crs_cutoff, invitations_issued,
   tie_break_rule, source_url)
VALUES (@draw_number, @draw_date, @category, @crs_cutoff, @invitations_issued,
   @tie_break_rule, @source_url)
RETURNING id;

-- name: UpdateCRSDraw :execrows
UPDATE crs_draws
SET draw_number = COALESCE(@draw_number, draw_number),
    draw_date = COALESCE(@draw_date, draw_date),
    category = COALESCE(@category, category),
    crs_cutoff = COALESCE(@crs_cutoff, crs_cutoff),
    invitations_issued = COALESCE(@invitations_issued, invitations_issued),
    tie_break_rule = COALESCE(@tie_break_rule, tie_break_rule),
    source_url = COALESCE(@source_url, source_url),
    updated_at = now()
WHERE id = @id;

-- name: RejectCRSRuleset :execrows
UPDATE crs_rulesets
SET status = 'rejected', hitl_reviewed_by = @hitl_reviewed_by, hitl_reviewed_at = now(),
    hitl_review_notes = NULLIF(CAST(@hitl_review_notes AS text),''), updated_at = now()
WHERE id = @id;

-- name: GetCRSRulesetByID :one
SELECT id, version_label, effective_date, status, source_url
FROM crs_rulesets WHERE id = @id;

-- name: UpdateCRSRulesetMetadata :execrows
UPDATE crs_rulesets
SET version_label = COALESCE(NULLIF(CAST(@version_label AS text),''), version_label),
    effective_date = COALESCE(@effective_date, effective_date),
    source_url = COALESCE(NULLIF(CAST(@source_url AS text),''), source_url),
    updated_at = now()
WHERE id = @id AND status NOT IN ('active','superseded');

-- name: DeleteCRSFactorPointsForRuleset :exec
DELETE FROM crs_factor_points WHERE ruleset_id = @ruleset_id;

-- name: DeleteCRSRuleset :execrows
DELETE FROM crs_rulesets
WHERE id = @id AND status IN ('draft','ai_draft','rejected');

-- name: DeleteCRSDraw :execrows
DELETE FROM crs_draws WHERE id = @id;
