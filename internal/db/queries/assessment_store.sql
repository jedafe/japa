-- Readiness assessment store helpers (§71, ADR-071)

-- name: AdminListAssessmentResults :many
SELECT
    ar.id, ar.user_id, ar.submission_id, ar.total_score,
    ar.threshold_label, ar.created_at,
    u.username AS username
FROM assessment_results ar
LEFT JOIN users u ON u.id = ar.user_id
WHERE (@min_score::int = 0 OR ar.total_score >= @min_score)
  AND (@max_score::int = 0 OR ar.total_score <= @max_score)
ORDER BY
    CASE WHEN CAST(@sort_key AS text) = 'total_score'     AND CAST(@sort_dir AS text) = 'asc'  THEN ar.total_score END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'total_score'     AND CAST(@sort_dir AS text) <> 'asc' THEN ar.total_score END DESC,
    CASE WHEN CAST(@sort_key AS text) = 'threshold_label' AND CAST(@sort_dir AS text) = 'asc'  THEN ar.threshold_label END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'threshold_label' AND CAST(@sort_dir AS text) <> 'asc' THEN ar.threshold_label END DESC,
    CASE WHEN CAST(@sort_key AS text) = 'username'        AND CAST(@sort_dir AS text) = 'asc'  THEN u.username END ASC,
    CASE WHEN CAST(@sort_key AS text) = 'username'        AND CAST(@sort_dir AS text) <> 'asc' THEN u.username END DESC,
    CASE WHEN (CAST(@sort_key AS text) = 'created_at' OR CAST(@sort_key AS text) = '' OR @sort_key IS NULL) AND CAST(@sort_dir AS text) = 'asc' THEN ar.created_at END ASC,
    CASE WHEN (CAST(@sort_key AS text) = 'created_at' OR CAST(@sort_key AS text) = '' OR @sort_key IS NULL) AND CAST(@sort_dir AS text) <> 'asc' THEN ar.created_at END DESC,
    ar.id DESC
LIMIT @limit_rows OFFSET @offset_rows;

-- name: AdminCountAssessmentResults :one
SELECT COUNT(*) FROM assessment_results
WHERE (@min_score::int = 0 OR total_score >= @min_score)
  AND (@max_score::int = 0 OR total_score <= @max_score);

-- name: SetAssessmentFormMetadata :exec
UPDATE forms
SET form_type = 'assessment', scoring_config = @scoring_config
WHERE id = @id;

-- name: DemoteOtherActiveAssessmentForms :exec
UPDATE forms
SET status = 'draft'
WHERE form_type = 'assessment' AND status = 'active' AND id <> @id;

-- name: UpdateAssessmentFormSlug :exec
UPDATE forms
SET slug = @slug
WHERE id = @id AND is_system = false;

-- name: UpdateAssessmentFormScoringConfig :exec
UPDATE forms
SET scoring_config = @scoring_config
WHERE id = @id;

-- name: UpdateAssessmentFormSpace :exec
UPDATE forms
SET space_id = @space_id
WHERE id = @id;

-- name: GetAssessmentFormRowByID :one
SELECT id, name, slug, description, is_multi_step, submit_label,
       success_message, status, is_system, created_at, space_id, form_type,
       scoring_config, submission_fee_credits
FROM forms
WHERE id = @id;

-- name: MarkAssessmentSubmissionScored :exec
UPDATE form_submissions SET status = 'scored' WHERE id = @id AND status = 'new';

-- name: ListStaleUnscoredAssessmentSubmissions :many
SELECT fs.id
FROM form_submissions fs
JOIN forms f ON f.id = fs.form_id
WHERE f.form_type = 'assessment'
  AND fs.status = 'new'
  AND fs.created_at < now() - make_interval(mins => @stale_minutes)
  AND NOT EXISTS (SELECT 1 FROM assessment_results ar WHERE ar.submission_id = fs.id)
ORDER BY fs.created_at ASC
LIMIT @limit_rows;

-- name: GetAssessmentSystemAuthorID :one
SELECT id FROM users
WHERE email IN ('jedafeglobal@gmail.com', 'admin@japa.to') OR is_bot
ORDER BY CASE
    WHEN email = 'jedafeglobal@gmail.com' THEN 0
    WHEN email = 'admin@japa.to' THEN 1
    ELSE 2
END, created_at
LIMIT 1;

-- name: IsAssessmentSubmission :one
SELECT EXISTS(
    SELECT 1 FROM form_submissions fs
    JOIN forms f ON f.id = fs.form_id
    WHERE fs.id = @submission_id AND f.form_type = 'assessment'
);

-- name: GetStubContentSlugs :many
SELECT slug FROM contents
WHERE slug = ANY(@slugs::text[]) AND status = 'published' AND deleted_at IS NULL
  AND field_values->>'is_stub' = 'true'
  -- A stub edited after creation is treated as real content: admins don't
  -- need to clear the flag manually.
  AND updated_at <= created_at + interval '1 minute';

-- name: GetPublishedContentSlugs :many
SELECT slug FROM contents
WHERE slug = ANY(@slugs::text[]) AND status = 'published' AND deleted_at IS NULL;
