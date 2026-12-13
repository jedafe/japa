-- name: GetDocPageBySlug :one
-- Phase 08.03: rows carry lang_code; the requested language wins, the 'en'
-- source row is the fallback so callers can flag content_lang='en' and show
-- a "not yet translated" notice.
SELECT p.id, p.title, p.slug, p.audience, p.content, p.ai_generated, p.review_status,
 p.last_reviewed_by, p.last_reviewed_at, p.parent_id, p.position, p.category, p.subcategory,
 p.helpful_yes, p.helpful_no, p.feature_image_id, p.lang_code,
 m.storage_bucket AS feature_image_bucket, m.storage_path AS feature_image_path,
 p.created_at, p.updated_at
FROM doc_pages p
LEFT JOIN media m ON m.id = p.feature_image_id
WHERE p.audience = @audience AND LOWER(p.slug) = LOWER(@slug) AND p.review_status = 'published'
  AND p.deleted_at IS NULL
  AND (p.lang_code = @lang OR p.lang_code = 'en')
ORDER BY (p.lang_code = @lang) DESC
LIMIT 1;

-- name: GetDocPageBySlugAnyStatus :one
-- Editor draft preview (§44 amendment 2): like GetDocPageBySlug but status-
-- agnostic. Callers MUST gate on docs.admin — never expose to public readers.
SELECT p.id, p.title, p.slug, p.audience, p.content, p.ai_generated, p.ai_model,
 p.ai_generated_at, p.hitl_reviewed_by, p.hitl_reviewed_at, p.review_status,
 p.last_reviewed_by, p.last_reviewed_at, p.parent_id, p.position, p.category, p.subcategory,
 p.helpful_yes, p.helpful_no, p.feature_image_id, p.lang_code,
 m.storage_bucket AS feature_image_bucket, m.storage_path AS feature_image_path,
 p.created_at, p.updated_at
FROM doc_pages p
LEFT JOIN media m ON m.id = p.feature_image_id
WHERE p.audience = @audience AND LOWER(p.slug) = LOWER(@slug) AND p.deleted_at IS NULL
  AND (p.lang_code = @lang OR p.lang_code = 'en')
ORDER BY (p.lang_code = @lang) DESC
LIMIT 1;

-- name: ListDocPagesByAudience :many
-- content is selected so the service can derive a plain-text excerpt for
-- summary consumers (changelog, portal listings) — it is never returned raw.
SELECT p.id, p.title, p.slug, p.audience, p.review_status, p.parent_id, p.position, p.category, p.subcategory,
 p.feature_image_id,
 m.storage_bucket AS feature_image_bucket, m.storage_path AS feature_image_path,
 p.created_at, p.content
FROM doc_pages p
LEFT JOIN media m ON m.id = p.feature_image_id
WHERE p.audience = @audience AND p.review_status = 'published'
  AND p.deleted_at IS NULL AND p.lang_code = 'en'
ORDER BY p.position ASC, p.title ASC;

-- name: ListDocPagesTree :many
SELECT id, title, slug, audience, parent_id, position, review_status, category, subcategory, created_at
FROM doc_pages
WHERE audience = @audience AND review_status = 'published'
  AND deleted_at IS NULL AND lang_code = 'en'
ORDER BY position ASC;

-- name: ListDocSummaries :many
-- Single aggregate for the docs landing changelog — replaces the
-- per-accessible-audience /docs/{audience} fan-out (N+1). content is selected
-- so the service can derive the summary excerpt; it is never returned raw.
SELECT p.id, p.title, p.slug, p.audience, p.parent_id, p.position, p.category, p.subcategory,
 p.feature_image_id,
 m.storage_bucket AS feature_image_bucket, m.storage_path AS feature_image_path,
 p.created_at, p.content
FROM doc_pages p
LEFT JOIN media m ON m.id = p.feature_image_id
WHERE p.review_status = 'published'
  AND p.deleted_at IS NULL AND p.lang_code = 'en'
  AND p.audience = ANY(@audiences::text[])
ORDER BY p.created_at DESC, p.title ASC;

-- name: ListAllDocPagesByAudience :many
SELECT p.id, p.title, p.slug, p.audience, p.ai_generated, p.ai_model, p.ai_generated_at, p.hitl_reviewed_by, p.hitl_reviewed_at, p.review_status, p.last_reviewed_by,
 p.last_reviewed_at, p.parent_id, p.position, p.category, p.subcategory,
 p.feature_image_id,
 m.storage_bucket AS feature_image_bucket, m.storage_path AS feature_image_path,
 p.created_at, p.updated_at, p.deleted_at
FROM doc_pages p
LEFT JOIN media m ON m.id = p.feature_image_id
WHERE p.audience = @audience
  AND p.lang_code = 'en'
  AND (@status_filter::text = '' OR p.review_status = @status_filter)
  AND (@show_deleted::boolean = (p.deleted_at IS NOT NULL))
ORDER BY p.position ASC, p.title ASC
LIMIT NULLIF(@result_limit::int, 0) OFFSET COALESCE(@result_offset::int, 0);

-- name: ListAllDocPages :many
SELECT p.id, p.title, p.slug, p.audience, p.ai_generated, p.ai_model, p.ai_generated_at, p.hitl_reviewed_by, p.hitl_reviewed_at, p.review_status, p.last_reviewed_by,
 p.last_reviewed_at, p.parent_id, p.position, p.category, p.subcategory,
 p.feature_image_id,
 m.storage_bucket AS feature_image_bucket, m.storage_path AS feature_image_path,
 p.created_at, p.updated_at, p.deleted_at
FROM doc_pages p
LEFT JOIN media m ON m.id = p.feature_image_id
WHERE p.lang_code = 'en'
  AND (@status_filter::text = '' OR p.review_status = @status_filter)
  AND (@show_deleted::boolean = (p.deleted_at IS NOT NULL))
ORDER BY p.audience ASC, p.position ASC, p.title ASC
LIMIT NULLIF(@result_limit::int, 0) OFFSET COALESCE(@result_offset::int, 0);

-- name: GetDocPageByID :one
SELECT p.id, p.title, p.slug, p.audience, p.content, p.ai_generated, p.ai_model,
 p.ai_generated_at, p.hitl_reviewed_by, p.hitl_reviewed_at, p.review_status,
 p.last_reviewed_by, p.last_reviewed_at, p.parent_id, p.position, p.category, p.subcategory,
 p.helpful_yes, p.helpful_no, p.feature_image_id, p.lang_code,
 m.storage_bucket AS feature_image_bucket, m.storage_path AS feature_image_path,
 p.created_at, p.updated_at, p.deleted_at
FROM doc_pages p
LEFT JOIN media m ON m.id = p.feature_image_id
WHERE p.id = @id;

-- name: CreateDocPage :one
-- ai_generated_at stamps when the draft was generated (ADR-088); ai_model
-- records the producing model for provenance. Both NULL on human-authored rows.
INSERT INTO doc_pages (title, slug, audience, content, ai_generated, ai_model, ai_generated_at, review_status, parent_id, position, category, subcategory, created_by, feature_image_id, lang_code) VALUES (@title, @slug, @audience, @content, @ai_generated, sqlc.narg(ai_model)::text, CASE WHEN @ai_generated THEN COALESCE(sqlc.narg(ai_generated_at)::timestamptz, now()) ELSE NULL END, @review_status, @parent_id, @position, @category, @subcategory, sqlc.narg(created_by)::uuid, sqlc.narg(feature_image_id)::uuid, COALESCE(sqlc.narg(lang_code)::text, 'en'))

RETURNING id;

-- name: UpdateDocPage :execrows
-- §44 amendment 2: full update contract — slug, parent_id, position, audience
-- are settable; last_reviewed_* are NOT touched (approve/publish endpoints own
-- them). expected_updated_at is an optimistic-lock precondition: a stale
-- caller writes 0 rows → mapped to 409 stale_write upstream.
UPDATE doc_pages
SET title = @title, content = @content, review_status = @review_status,
 slug = @slug, parent_id = @parent_id, position = @position, audience = @audience,
 category = @category, subcategory = @subcategory,
 feature_image_id = @feature_image_id,
 -- clear_review: content edits to an approved page demote it back to
 -- in_review and void the prior review stamp (§44 amendment 3).
 last_reviewed_by = CASE WHEN sqlc.narg(clear_review)::boolean THEN NULL ELSE last_reviewed_by END,
 last_reviewed_at = CASE WHEN sqlc.narg(clear_review)::boolean THEN NULL ELSE last_reviewed_at END,
 updated_at = now()
WHERE id = @id
  AND deleted_at IS NULL
  AND (sqlc.narg(expected_updated_at)::timestamptz IS NULL
       OR updated_at = sqlc.narg(expected_updated_at)::timestamptz);

-- name: UpdateDocPageStatus :exec
-- Approve/publish transitions only (§44). The reviewer stamp is written on
-- the transition INTO 'approved' and preserved everywhere else — publish
-- must keep naming the approver, not the publisher, and a redundant
-- re-approve of an already-approved page keeps the first reviewer. Trashed
-- pages can't transition (Rule 11: restore first).
UPDATE doc_pages
SET review_status = @review_status,
 last_reviewed_by = CASE
  WHEN @review_status = 'approved' AND review_status <> 'approved' THEN @last_reviewed_by
  ELSE last_reviewed_by
 END,
 last_reviewed_at = CASE
  WHEN @review_status = 'approved' AND review_status <> 'approved' THEN now()
  ELSE last_reviewed_at
 END,
 -- ADR-088: the HITL stamp records the first human review of an
 -- AI-generated page — written on the first transition into 'approved'
 -- and preserved afterwards.
 hitl_reviewed_by = CASE
  WHEN @review_status = 'approved' AND review_status <> 'approved' AND ai_generated THEN @last_reviewed_by
  ELSE hitl_reviewed_by
 END,
 hitl_reviewed_at = CASE
  WHEN @review_status = 'approved' AND review_status <> 'approved' AND ai_generated THEN now()
  ELSE hitl_reviewed_at
 END,
 updated_at = now()
WHERE id = @id AND deleted_at IS NULL;

-- name: SwapDocPagePositions :exec
-- Atomic position swap for adjacent-page reorder — replaces the two-PATCH
-- move flow which could leave positions half-swapped on a mid-failure. The
-- FROM self-join reads each row's current position inside the statement, so
-- concurrent reorders can't lose updates through stale caller-supplied values.
UPDATE doc_pages p
SET position = other.position, updated_at = now()
FROM doc_pages other
WHERE ((p.id = @id_a::uuid AND other.id = @id_b::uuid)
    OR (p.id = @id_b::uuid AND other.id = @id_a::uuid))
  AND p.deleted_at IS NULL
  AND other.deleted_at IS NULL;

-- name: GetDocPageStatus :one
SELECT review_status, created_by, ai_generated, deleted_at FROM doc_pages WHERE id = @id;

-- name: SoftDeleteDocPage :execrows
-- Rule 11: DELETE /admin/docs/pages/{id} soft-deletes — the row keeps its
-- (audience, slug) claim and stays restorable until a force delete.
UPDATE doc_pages SET deleted_at = now() WHERE id = @id AND deleted_at IS NULL;

-- name: RestoreDocPage :execrows
-- Undo a soft delete; 0 rows means the page wasn't in the trash.
UPDATE doc_pages SET deleted_at = NULL WHERE id = @id AND deleted_at IS NOT NULL;

-- name: HardDeleteDocPage :one
-- Hard delete — Rule 11 restricts permanent removal to already-soft-deleted
-- rows via ?force=true admin calls (admin.hard_delete-gated). 0 rows on a
-- live page is by design: soft-delete first. The row count also closes the
-- race where a page is restored between the caller's check and this delete.
-- parent_id IS a real FK, so children are unlinked in the same statement —
-- the FK check runs at statement end and sees the post-update state.
WITH deleted AS (
 DELETE FROM doc_pages WHERE doc_pages.id = @id AND deleted_at IS NOT NULL
 RETURNING doc_pages.id
), unlinked AS (
 UPDATE doc_pages
 SET parent_id = NULL, updated_at = now()
 WHERE parent_id IN (SELECT deleted.id FROM deleted)
)
SELECT count(*)::int AS deleted_rows FROM deleted;

-- name: IncrementDocPageHelpful :exec
UPDATE doc_pages
SET helpful_yes = helpful_yes + CASE WHEN @vote = 'up' THEN 1 ELSE 0 END,
 helpful_no = helpful_no + CASE WHEN @vote = 'down' THEN 1 ELSE 0 END
WHERE audience = @audience AND LOWER(slug) = LOWER(@slug) AND lang_code = 'en' AND deleted_at IS NULL;

-- name: GetDocPageFeedback :one
-- Aggregate counts + the requesting user's recorded vote (§44 amendment 2).
SELECT p.id AS page_id, p.helpful_yes, p.helpful_no, v.vote AS my_vote
FROM doc_pages p
LEFT JOIN doc_page_votes v ON v.page_id = p.id AND v.user_id = @user_id::uuid
WHERE p.audience = @audience AND LOWER(p.slug) = LOWER(@slug) AND p.review_status = 'published'
  AND p.lang_code = 'en' AND p.deleted_at IS NULL;

-- name: SetDocPageVote :execrows
-- Atomic vote upsert + counter adjustment (§44 amendment 2). The CTEs see the
-- pre-statement snapshot: prev captures any existing vote, ups applies the
-- change only when the vote is new or different, and the UPDATE moves the
-- aggregate counters to match. Repeat votes and missing pages are no-ops.
WITH prev AS (
    SELECT vote FROM doc_page_votes
    WHERE doc_page_votes.page_id = @page_id AND doc_page_votes.user_id = @user_id
), ups AS (
    INSERT INTO doc_page_votes (page_id, user_id, vote)
    VALUES (@page_id, @user_id, @vote)
    ON CONFLICT (page_id, user_id) DO UPDATE
        SET vote = EXCLUDED.vote, updated_at = now()
        WHERE doc_page_votes.vote <> @vote
)
UPDATE doc_pages SET
    helpful_yes = helpful_yes + CASE
        WHEN @vote = 'up' AND NOT EXISTS (SELECT 1 FROM prev WHERE prev.vote = 'up') THEN 1
        WHEN @vote = 'down' AND EXISTS (SELECT 1 FROM prev WHERE prev.vote = 'up') THEN -1
        ELSE 0 END,
    helpful_no = helpful_no + CASE
        WHEN @vote = 'down' AND NOT EXISTS (SELECT 1 FROM prev WHERE prev.vote = 'down') THEN 1
        WHEN @vote = 'up' AND EXISTS (SELECT 1 FROM prev WHERE prev.vote = 'down') THEN -1
        ELSE 0 END
WHERE doc_pages.id = @page_id;

-- name: DeleteDocPageVote :exec
-- Atomic vote retraction + counter decrement — deleting the vote row and
-- moving the aggregate counters in one statement (§44 amendment 2: the
-- widget retracts on re-click, matching wiki page feedback).
WITH del AS (
    DELETE FROM doc_page_votes
    WHERE doc_page_votes.page_id = @page_id AND doc_page_votes.user_id = @user_id
    RETURNING vote
)
UPDATE doc_pages SET
    helpful_yes = helpful_yes - (SELECT COUNT(*)::int FROM del WHERE del.vote = 'up'),
    helpful_no  = helpful_no  - (SELECT COUNT(*)::int FROM del WHERE del.vote = 'down')
WHERE doc_pages.id = @page_id;

-- name: ListPublishedDocPages :many
SELECT p.id, p.title, p.slug, p.audience, p.parent_id, p.position, p.category, p.subcategory,
 p.feature_image_id,
 m.storage_bucket AS feature_image_bucket, m.storage_path AS feature_image_path,
 p.created_at
FROM doc_pages p
LEFT JOIN media m ON m.id = p.feature_image_id
WHERE p.review_status = 'published'
  AND p.deleted_at IS NULL AND p.lang_code = 'en'
ORDER BY p.audience ASC, p.position ASC, p.title ASC
LIMIT NULLIF(@result_limit::int, 0) OFFSET COALESCE(@result_offset::int, 0);

-- name: SearchDocPages :many
SELECT id, title, slug, audience, content, parent_id, position, category, subcategory, created_at
FROM doc_pages
WHERE review_status = 'published'
 AND deleted_at IS NULL AND lang_code = 'en'
 AND (sqlc.narg(audience)::text IS NULL OR audience = sqlc.narg(audience))
 AND (title ILIKE '%' || @query::text || '%'
   OR regexp_replace(content::text, '"[^"]*"[[:space:]]*:', ' ', 'g') ILIKE '%' || @query::text || '%')
ORDER BY position ASC, title ASC
LIMIT @result_limit;

-- name: SearchDocPagesInAudiences :many
-- §44 amendment 2: single query over the caller's accessible audiences.
-- The content match strips JSON keys first ("key": → space) so structural
-- keys like "doc"/"paragraph"/"text" cannot match every page.
SELECT id, title, slug, audience, content, parent_id, position, category, subcategory, created_at
FROM doc_pages
WHERE review_status = 'published'
 AND deleted_at IS NULL AND lang_code = 'en'
 AND audience = ANY(@audiences::text[])
 AND (title ILIKE '%' || @query::text || '%'
   OR regexp_replace(content::text, '"[^"]*"[[:space:]]*:', ' ', 'g') ILIKE '%' || @query::text || '%')
ORDER BY array_position(@audiences::text[], audience), position ASC, title ASC
LIMIT @result_limit;

-- name: InsertDocPageRevision :one
-- §44 amendment 5: snapshot of title/content/feature_image after a
-- content-changing write; version is the per-page sequence (MAX+1) computed
-- in the same statement so concurrent writers can't pick the same number.
INSERT INTO doc_page_revisions (doc_page_id, version, title, content, feature_image_id, summary, created_by)
SELECT @doc_page_id,
       COALESCE(MAX(version), 0) + 1,
       @title, @content, sqlc.narg(feature_image_id)::uuid, sqlc.narg(summary)::text, sqlc.narg(created_by)::uuid
FROM doc_page_revisions
WHERE doc_page_id = @doc_page_id
RETURNING id, version;

-- name: ListDocPageRevisions :many
-- content is selected so the service derives the plain-text excerpt — same
-- convention as ListDocPagesByAudience.
SELECT id, doc_page_id, version, title, content, feature_image_id, summary, created_by, created_at
FROM doc_page_revisions
WHERE doc_page_id = @doc_page_id
ORDER BY version DESC
LIMIT NULLIF(@result_limit::int, 0) OFFSET COALESCE(@result_offset::int, 0);

-- name: CountDocPageRevisions :one
SELECT COUNT(*) FROM doc_page_revisions WHERE doc_page_id = @doc_page_id;

-- name: GetDocPageRevision :one
SELECT id, doc_page_id, version, title, content, feature_image_id, summary, created_by, created_at
FROM doc_page_revisions
WHERE id = @id;

-- name: GetDocPageMaxRevisionVersion :one
SELECT COALESCE(MAX(version), 0)::int FROM doc_page_revisions WHERE doc_page_id = @doc_page_id;

-- name: DeleteDocPageRevision :execrows
DELETE FROM doc_page_revisions WHERE id = @id;

-- name: DeleteDocPageRevisions :exec
DELETE FROM doc_page_revisions WHERE doc_page_id = @doc_page_id;

-- name: PruneDocPageRevisions :exec
-- §44 amendment 5 retention: keep the 5 newest snapshots per page — the
-- current edition plus the last 4 in history. Runs in the same tx as each
-- revision insert so the window never grows.
DELETE FROM doc_page_revisions dpr
WHERE dpr.doc_page_id = @doc_page_id
  AND dpr.id NOT IN (
    SELECT r.id FROM doc_page_revisions r
    WHERE r.doc_page_id = @doc_page_id
    ORDER BY r.version DESC
    LIMIT 5
  );

-- name: ListAdminDocPages :many
-- The admin doc-page list assembled WHERE conditions and a whitelisted sort
-- fragment by concatenation. The optional filters encode as disarmable
-- predicates; the sort key carries the exact whitelisted fragment
-- ("<col> ASC|DESC") with per-position CASE arms reproducing its key
-- sequence — non-matching arms are constant NULL and never participate in
-- ordering. The empty key falls through to the audience/position/title
-- default exactly like the unconfigured fragment did. Search arrives
-- pre-escaped and %-wrapped from Go, byte-identical to the concatenated
-- parameter.
SELECT p.id, p.title, p.slug, p.audience, p.ai_generated, p.ai_model,
  p.ai_generated_at, p.hitl_reviewed_by, p.hitl_reviewed_at, p.review_status,
  p.last_reviewed_by, p.last_reviewed_at, p.parent_id, p.position, p.category, p.subcategory,
  p.feature_image_id,
  m.storage_bucket AS feature_image_bucket, m.storage_path AS feature_image_path,
  p.created_at, p.updated_at, p.deleted_at, count(*) OVER() AS total
FROM doc_pages p
LEFT JOIN media m ON m.id = p.feature_image_id
WHERE (@show_deleted::boolean = (p.deleted_at IS NOT NULL))
  AND p.audience = ANY(@audiences::text[])
  AND (@status_filter::text = '' OR p.review_status = @status_filter)
  AND (@search::text = '' OR p.title ILIKE @search OR p.slug ILIKE @search)
ORDER BY
  CASE WHEN @sort_key::text = 'title ASC' THEN p.title END ASC,
  CASE WHEN @sort_key::text = 'title DESC' THEN p.title END DESC,
  CASE WHEN @sort_key::text = 'slug ASC' THEN p.slug END ASC,
  CASE WHEN @sort_key::text = 'slug DESC' THEN p.slug END DESC,
  CASE WHEN @sort_key::text = 'audience ASC' THEN p.audience END ASC,
  CASE WHEN @sort_key::text = 'audience DESC' THEN p.audience END DESC,
  CASE WHEN @sort_key::text = 'position ASC' THEN p.position END ASC,
  CASE WHEN @sort_key::text = 'position DESC' THEN p.position END DESC,
  CASE WHEN @sort_key::text = 'status ASC' THEN p.review_status END ASC,
  CASE WHEN @sort_key::text = 'status DESC' THEN p.review_status END DESC,
  CASE WHEN @sort_key::text = 'created_at ASC' THEN p.created_at END ASC,
  CASE WHEN @sort_key::text = 'created_at DESC' THEN p.created_at END DESC,
  CASE WHEN @sort_key::text = 'updated_at ASC' THEN p.updated_at END ASC,
  CASE WHEN @sort_key::text = 'updated_at DESC' THEN p.updated_at END DESC,
  CASE WHEN @sort_key::text NOT IN (
    'title ASC', 'title DESC', 'slug ASC', 'slug DESC',
    'audience ASC', 'audience DESC', 'position ASC', 'position DESC',
    'status ASC', 'status DESC', 'created_at ASC', 'created_at DESC',
    'updated_at ASC', 'updated_at DESC'
  ) THEN p.audience END ASC,
  CASE WHEN @sort_key::text NOT IN (
    'title ASC', 'title DESC', 'slug ASC', 'slug DESC',
    'audience ASC', 'audience DESC', 'position ASC', 'position DESC',
    'status ASC', 'status DESC', 'created_at ASC', 'created_at DESC',
    'updated_at ASC', 'updated_at DESC'
  ) THEN p.position END ASC,
  p.title ASC
LIMIT NULLIF(@result_limit::int, 0) OFFSET COALESCE(@result_offset::int, 0);
