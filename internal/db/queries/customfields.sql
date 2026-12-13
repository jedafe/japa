
-- name: CountContentsByGuideCategory :one
SELECT COUNT(*) FROM contents WHERE guide_category = @guide_category AND deleted_at IS NULL;
