-- rag.sql — JapaBot RAG Knowledge Layer queries (Section 69, ADR-069).
-- Covers chunked embedding storage, HNSW cosine retrieval, entity-scoped
-- deletes, and index stats. The content_embeddings table is append-only per
-- ( entity_type, entity_id, chunk_index) — UPSERT replaces chunks
-- on re-index, never duplicates them.
-- Ref: japaconnect-engineering/sections/69-rag-knowledge-layer.md
-- japaconnect-engineering/adr/ADR-069-japabot-rag-knowledge-layer.md

-- =====================================================================
-- Upsert (insert-or-replace) a single chunk embedding.
-- The ON CONFLICT clause replaces the chunk_text + embedding for an
-- existing ( entity_type, entity_id, chunk_index) tuple,
-- implementing the ADR-069 "UPSERTS, never raw INSERT" rule.
-- =====================================================================

-- name: UpsertContentEmbedding :one
-- Scoped retrieval (§69 amendment): every chunk row carries the entity's
-- visibility/space_id/author_id so SearchContentEmbeddings can filter by
-- the caller's view without joins. Re-index refreshes scope metadata too.
INSERT INTO content_embeddings (entity_type, entity_id, chunk_index, chunk_text, embedding, language, visibility, space_id, author_id) VALUES (@entity_type, @entity_id, @chunk_index, @chunk_text, @embedding, @language, @visibility, @space_id, @author_id)

ON CONFLICT (entity_type, entity_id, chunk_index)
DO UPDATE SET
 chunk_text = EXCLUDED.chunk_text,
 embedding = EXCLUDED.embedding,
 language = EXCLUDED.language,
 visibility = EXCLUDED.visibility,
 space_id = EXCLUDED.space_id,
 author_id = EXCLUDED.author_id,
 created_at = now()
RETURNING *;

-- =====================================================================
-- Delete all chunks for a specific entity (used on unpublish/delete and
-- by the admin DELETE /admin/rag/entity/:type/:id route).
-- =====================================================================

-- name: DeleteContentEmbeddingsByEntity :exec
DELETE FROM content_embeddings
WHERE entity_type = @entity_type AND entity_id = @entity_id;

-- =====================================================================
-- Delete all chunks for every entity of a given type within a platform.
-- Used by the admin by-type aggregate purge (DELETE /admin/rag/entity/:type/all).
-- =====================================================================

-- name: DeleteContentEmbeddingsByType :exec
DELETE FROM content_embeddings
WHERE entity_type = @entity_type;

-- =====================================================================
-- Delete chunks for an entity that exceed the current chunk count.
-- Used after re-indexing with fewer chunks: stale tail chunks must be
-- removed so the table never holds orphaned chunks from a shorter re-index.
-- =====================================================================

-- name: DeleteContentEmbeddingsAboveIndex :exec
DELETE FROM content_embeddings
WHERE entity_type = @entity_type AND entity_id = @entity_id
 AND chunk_index >= @max_index;

-- =====================================================================
-- HNSW cosine similarity retrieval (the core RAG query).
-- Returns the top-k most similar chunks for a query embedding, optionally
-- filtered by language. The <=> operator is cosine distance; we ORDER BY
-- ascending distance and LIMIT to top_k.
-- =====================================================================

-- name: SearchContentEmbeddings :many
-- BUG-001 fix: filter out chunks whose source content is soft-deleted or not
-- published. An EXISTS subquery (only for entity_type = 'content' chunks)
-- ensures that deleted/unpublished/archived/draft content passages are never
-- returned in RAG retrieval. Non-content entity types (forum_thread, space,
-- academy_track) pass through the entity_type != 'content' branch.
-- Ref: ADR-069 §2 — "Content is unpublished or deleted — deletes its
-- content_embeddings rows" implies only published content is retrievable.
--
-- BUG-001 (rag-audit): return the content_type for content entities so the
-- store layer can classify the source tier correctly (editorial vs community).
-- The entity_type column is "content" (generic) for all content entities, not
-- the specific content_type (guide, blog_post, comparison, discussion).
-- ADR-069 §4 requires tier classification by content_type, not entity_type.
--
-- BUG-004 (rag-audit): add status/deleted filters for non-content entity types
-- as defense-in-depth. The forum/spaces/academy handlers purge embeddings on
-- delete, but those are fire-and-forget — a failed purge leaves orphaned
-- embeddings. The CASE expression checks each entity type's status condition.
-- §69 Citation Source Contract: entity_title/entity_slug let the API emit a
-- resolvable {title, slug, url} per source so citations link to the entity.
-- Scalar subqueries only evaluate for emitted rows (post-LIMIT), so the
-- polymorphic CASE costs nothing on filtered-out candidates.
SELECT
 ce.id,
 ce.entity_type,
 ce.entity_id,
 ce.chunk_index,
 ce.chunk_text,
 ce.language,
 ce.created_at,
 (1.0 - (ce.embedding <=> @query_embedding))::float8 AS similarity,
 CASE WHEN ce.entity_type = 'content' THEN
 (SELECT c.content_type FROM contents c
 WHERE c.id = ce.entity_id)
 ELSE NULL END AS content_type,
 CASE ce.entity_type
 WHEN 'content' THEN (SELECT c.title FROM contents c WHERE c.id = ce.entity_id)
 WHEN 'forum_thread' THEN (SELECT ft.title FROM forum_threads ft WHERE ft.id = ce.entity_id)
 WHEN 'space' THEN (SELECT s.name FROM spaces s WHERE s.id = ce.entity_id)
 WHEN 'academy_track' THEN (SELECT lt.title FROM academy_tracks lt WHERE lt.id = ce.entity_id)
 WHEN 'wiki_page' THEN (SELECT wp.title FROM wiki_pages wp WHERE wp.id = ce.entity_id)
 -- §121 spec corpus: title/slug resolve via the rag_spec_sources registry
 -- (slug carries the corpus-relative path; SourceURL emits no URL).
 WHEN 'spec_doc' THEN (SELECT ss.title FROM rag_spec_sources ss WHERE ss.id = ce.entity_id)
 ELSE NULL END AS entity_title,
 CASE ce.entity_type
 WHEN 'content' THEN (SELECT c.slug FROM contents c WHERE c.id = ce.entity_id)
 WHEN 'forum_thread' THEN (SELECT ft.slug FROM forum_threads ft WHERE ft.id = ce.entity_id)
 WHEN 'space' THEN (SELECT s.slug FROM spaces s WHERE s.id = ce.entity_id)
 WHEN 'academy_track' THEN (SELECT lt.slug FROM academy_tracks lt WHERE lt.id = ce.entity_id)
 -- Wiki pages cite as "space_slug/page_slug" — SourceURL maps that pair
 -- to /wiki/{space_slug}/{page_slug} (§69 Citation Source Contract).
 WHEN 'wiki_page' THEN (SELECT s.slug || '/' || wp.slug
   FROM wiki_pages wp JOIN spaces s ON s.id = wp.space_id
   WHERE wp.id = ce.entity_id)
 WHEN 'spec_doc' THEN (SELECT ss.path FROM rag_spec_sources ss WHERE ss.id = ce.entity_id)
 ELSE NULL END AS entity_slug
FROM content_embeddings ce
WHERE (@language::text = '' OR ce.language = @language)
 AND CASE ce.entity_type
 WHEN 'content' THEN EXISTS (
 SELECT 1 FROM contents c
 WHERE c.id = ce.entity_id
 AND c.status = 'published' AND c.deleted_at IS NULL
 )
 WHEN 'forum_thread' THEN EXISTS (
 SELECT 1 FROM forum_threads ft
 WHERE ft.id = ce.entity_id
 AND ft.deleted_at IS NULL
 )
 WHEN 'space' THEN EXISTS (
 SELECT 1 FROM spaces s
 WHERE s.id = ce.entity_id
 AND s.status = 'active'
 )
 WHEN 'academy_track' THEN EXISTS (
 SELECT 1 FROM academy_tracks lt
 WHERE lt.id = ce.entity_id
 AND lt.is_published = true
 )
 -- wiki_page chunks gate on the generated is_japabot_indexed flag
 -- (is_active AND NOT is_locked) — soft-delete flips is_active=false,
 -- so this one flag covers delete, deactivate, and lock. Defense-in-
 -- depth alongside the fire-and-forget PurgeEntity calls in the wiki
 -- admin handlers: a failed purge can never leave a non-indexable page
 -- retrievable.
 WHEN 'wiki_page' THEN EXISTS (
 SELECT 1 FROM wiki_pages wp
 WHERE wp.id = ce.entity_id
 AND wp.is_japabot_indexed = true
 )
 -- §121: spec chunks stay honest — a registry row swept on file
 -- deletion immediately orphans its chunks.
 WHEN 'spec_doc' THEN EXISTS (
 SELECT 1 FROM rag_spec_sources ss
 WHERE ss.id = ce.entity_id
 )
 ELSE true
 END
 -- Scoped retrieval (§69 amendment): the caller sees public rows, their own
 -- rows, members rows when authenticated, private rows when privileged, and
 -- private space/forum_thread rows for approved member spaces. Mirrors the
 -- content.visibility contract used by ListContents.
 -- F-009: space-scoped entities ('space','forum_thread') inherit SPACE
 -- visibility, where 'members' means space-members-only — NOT the
 -- platform-member semantics of content.visibility. Their 'members' chunks
 -- therefore also require an approved membership, or members-space thread
 -- bodies would leak through retrieval to any authenticated user.
 AND (
 ce.visibility = 'public'
 OR ce.author_id = @viewer_id
 OR (ce.visibility = 'members' AND @viewer_id::uuid IS NOT NULL
 AND (
 ce.entity_type NOT IN ('space','forum_thread')
 OR ce.space_id = ANY(@member_space_ids::uuid[])
 ))
 OR (ce.visibility = 'private' AND @can_see_private::boolean)
 OR (ce.entity_type IN ('space','forum_thread')
 AND ce.visibility = 'private'
 AND ce.space_id = ANY(@member_space_ids::uuid[]))
 )
ORDER BY ce.embedding <=> @query_embedding
LIMIT @top_k;

-- =====================================================================
-- Geo-filtered HNSW cosine retrieval (§103 Geo-Filtered RAG amendment to §69).
-- Same shape as SearchContentEmbeddings but geo-scopes each entity type:
-- 'content' chunks filter on contents.geo_space_id, 'wiki_page' chunks on
-- wiki_pages.space_id — both matching the given space or its direct
-- children. When geo_space_id is NULL the geo filter is a no-op
-- (backward-compatible with §69 unfiltered retrieval). Other entity types
-- have no geo scope and are excluded when a geo scope is set.
-- Used by the AI agent's rag.search tool and the agent pre-search step.
-- =====================================================================

-- name: SearchContentEmbeddingsGeoFiltered :many
-- BUG-001 fix: also filter by c.status = 'published' AND c.deleted_at IS NULL
-- so that soft-deleted or unpublished content is never returned in geo-filtered
-- RAG retrieval. The JOIN to contents already exists for the geo filter, so
-- the status/deleted_at conditions are added to the WHERE clause.
--
-- BUG-001 (rag-audit): return c.content_type so the store layer can classify
-- the source tier correctly (editorial vs community). The geo-filtered query
-- already JOINs to contents, so c.content_type is always available.
--
-- §80 wiki amendment: wiki pages UNIONed in — the wiki is the canonical
-- geo knowledge corpus, so geo-scoped agent search would otherwise miss
-- exactly the content it was built to surface. Gated on the generated
-- is_japabot_indexed flag like the unfiltered query above.
SELECT
 ce.id,
 ce.entity_type,
 ce.entity_id,
 ce.chunk_index,
 ce.chunk_text,
 ce.language,
 ce.created_at,
 (1.0 - (ce.embedding <=> @query_embedding))::float8 AS similarity,
 c.content_type,
 -- §69 Citation Source Contract: content-only query — title/slug come
 -- straight from the joined contents row.
 c.title AS entity_title,
 c.slug AS entity_slug
FROM content_embeddings ce
JOIN contents c ON c.id = ce.entity_id AND ce.entity_type = 'content'
WHERE (@language::text = '' OR ce.language = @language)
 AND c.status = 'published'
 AND c.deleted_at IS NULL
 AND (
 sqlc.narg(geo_space_id)::uuid IS NULL
 OR c.geo_space_id = sqlc.narg(geo_space_id)
 OR c.geo_space_id IN (SELECT id FROM spaces WHERE parent_id = sqlc.narg(geo_space_id))
 )
 -- Scoped retrieval (§69 amendment): content-only clause — content
 -- visibility is self-contained (no space_membership join for content).
 AND (
 ce.visibility = 'public'
 OR ce.author_id = @viewer_id
 OR (ce.visibility = 'members' AND @viewer_id::uuid IS NOT NULL)
 OR (ce.visibility = 'private' AND @can_see_private::boolean)
 )
UNION ALL
SELECT
 ce.id,
 ce.entity_type,
 ce.entity_id,
 ce.chunk_index,
 ce.chunk_text,
 ce.language,
 ce.created_at,
 (1.0 - (ce.embedding <=> @query_embedding))::float8 AS similarity,
 ''::text AS content_type,
 wp.title AS entity_title,
 (s.slug || '/' || wp.slug) AS entity_slug
FROM content_embeddings ce
JOIN wiki_pages wp ON wp.id = ce.entity_id AND ce.entity_type = 'wiki_page'
JOIN spaces s ON s.id = wp.space_id
WHERE (@language::text = '' OR ce.language = @language)
 AND wp.is_japabot_indexed = true
 AND (
 sqlc.narg(geo_space_id)::uuid IS NULL
 OR wp.space_id = sqlc.narg(geo_space_id)
 OR wp.space_id IN (SELECT id FROM spaces WHERE parent_id = sqlc.narg(geo_space_id))
 )
 -- Wiki chunks are always indexed 'public' (wiki/handlers.go); the clause
 -- mirrors the content branch for consistency and forward-compat if
 -- scoped wiki visibility is ever introduced.
 AND (
 ce.visibility = 'public'
 OR ce.author_id = @viewer_id
 OR (ce.visibility = 'members' AND @viewer_id::uuid IS NOT NULL)
 OR (ce.visibility = 'private' AND @can_see_private::boolean)
 )
ORDER BY similarity DESC
LIMIT @top_k;

-- =====================================================================
-- Index stats for GET /admin/rag/status.
-- =====================================================================

-- name: GetContentEmbeddingStats :one
SELECT
 COUNT(*) AS total_chunks,
 COUNT(DISTINCT (entity_type, entity_id)) AS total_entities,
 MAX(created_at)::timestamptz AS last_indexed_at
FROM content_embeddings
;

-- name: GetContentEmbeddingStatsByType :many
SELECT
 entity_type,
 COUNT(*) AS chunk_count,
 COUNT(DISTINCT entity_id) AS entity_count
FROM content_embeddings

GROUP BY entity_type
ORDER BY entity_type;

-- =====================================================================
-- Count chunks for an entity (used to determine if stale tail cleanup
-- is needed after a re-index with fewer chunks).
-- =====================================================================

-- name: CountContentEmbeddingsByEntity :one
SELECT COUNT(*) AS count
FROM content_embeddings
WHERE entity_type = @entity_type AND entity_id = @entity_id;

-- =====================================================================
-- List all published content IDs for a platform (for full corpus re-index).
-- Only 'published' content is indexed in the RAG layer (Section 69).
-- =====================================================================

-- name: ListPublishedContentIDsForReindex :many
-- Scoped retrieval (§69 amendment): returns scope metadata so re-index
-- writes correct visibility/space_id/author_id on each chunk row.
SELECT id, visibility, space_id, author_id FROM contents
WHERE status = 'published'
 AND deleted_at IS NULL
ORDER BY created_at DESC, id DESC
LIMIT @page_limit OFFSET @page_offset;

-- =====================================================================
-- List all non-deleted forum thread IDs for a platform (for full corpus
-- re-index). Forum threads are part of the RAG corpus (ADR-069 §2).
-- =====================================================================

-- name: ListForumThreadIDsForReindex :many
-- Scoped retrieval: threads inherit their parent space's visibility.
-- Threads with no space (space deleted, SET NULL) fail closed to private.
SELECT ft.id, COALESCE(sp.visibility, 'private') AS visibility,
 ft.space_id, ft.author_user_id
FROM forum_threads ft
LEFT JOIN spaces sp ON sp.id = ft.space_id
WHERE ft.deleted_at IS NULL
ORDER BY ft.created_at DESC, ft.id DESC
LIMIT @page_limit OFFSET @page_offset;

-- =====================================================================
-- List all active space IDs for a platform (for full corpus re-index).
-- Spaces are part of the RAG corpus (ADR-069 §2).
-- =====================================================================

-- name: ListSpaceIDsForReindex :many
-- Scoped retrieval: returns each space's visibility for scope metadata.
SELECT id, visibility FROM spaces
WHERE status = 'active'
 AND deleted_at IS NULL
ORDER BY created_at DESC, id DESC
LIMIT @page_limit OFFSET @page_offset;

-- =====================================================================
-- List all published academy track IDs for a platform (for full corpus
-- re-index). Academy tracks are part of the RAG corpus (ADR-069 §2).
-- Only published tracks are indexed; academy_tracks has no deleted_at
-- column (tracks are hard-deleted).
-- =====================================================================

-- name: ListAcademyTrackIDsForReindex :many
SELECT id FROM academy_tracks
WHERE is_published = true
ORDER BY created_at DESC, id DESC
LIMIT @page_limit OFFSET @page_offset;

-- =====================================================================
-- Scoped retrieval (§69 amendment) — viewer scope + scope maintenance.
-- =====================================================================

-- name: ListMemberSpaceIDs :many
-- Approved memberships only — mirrors CheckSpaceMembership
-- (spaces.sql.go: status = 'approved'). Pending members gain no scope.
SELECT space_id FROM space_members
WHERE user_id = @user_id AND status = 'approved';

-- name: UpdateEmbeddingScope :exec
-- Refresh scope metadata for one entity's chunks (visibility/status
-- transitions, thread space reassignment).
UPDATE content_embeddings
SET visibility = @visibility, space_id = @space_id, author_id = @author_id
WHERE entity_type = @entity_type AND entity_id = @entity_id;

-- name: UpdateThreadEmbeddingsBySpace :exec
-- Bulk scope refresh for all forum_thread rows in a space — used when the
-- space's visibility flips (threads inherit space visibility).
UPDATE content_embeddings
SET visibility = @visibility
WHERE entity_type = 'forum_thread' AND space_id = @space_id;

-- name: GetContentEmbeddingMeta :one
-- Scope metadata + source text for the content embed worker task.
SELECT title, body, status, visibility, space_id, author_id
FROM contents
WHERE id = @id AND deleted_at IS NULL;

-- name: OrphanThreadEmbeddingsBySpace :exec
-- Space deletion: threads survive via ON DELETE SET NULL, but their
-- embedding rows must be orphaned BEFORE the delete commits (the FK makes
-- them unmatchable afterward). Fail closed to private + clear space_id.
UPDATE content_embeddings
SET visibility = 'private', space_id = NULL
WHERE entity_type = 'forum_thread' AND space_id = @space_id;

-- name: ReconcileOrphanThreadEmbeddings :exec
-- Self-healing sweep (§69 amendment): any forum_thread chunk whose source
-- thread lost its space (ON DELETE SET NULL) must fail closed. Runs at the
-- start of reindex so a missed pre-delete reconcile cannot leak.
UPDATE content_embeddings ce
SET visibility = 'private', space_id = NULL
FROM forum_threads ft
WHERE ce.entity_type = 'forum_thread' AND ce.entity_id = ft.id
  AND ft.space_id IS NULL
  AND (ce.visibility <> 'private' OR ce.space_id IS NOT NULL);

-- =====================================================================
-- Index failure records (Task 2: RAG indexing retry + failure visibility).
-- Fire-and-forget index/purge calls retry in the background; when all
-- attempts are exhausted the call site upserts a row here so the admin
-- status route can surface it and the retry route can re-enqueue it.
-- =====================================================================

-- name: UpsertRAGIndexFailure :exec
INSERT INTO rag_index_failures (entity_type, entity_id, operation, error, attempted_at)
VALUES (@entity_type, @entity_id, @operation, @error, now())
ON CONFLICT (entity_type, entity_id, operation)
DO UPDATE SET error = EXCLUDED.error, attempted_at = now();

-- name: ListRAGIndexFailures :many
SELECT entity_type, entity_id, operation, error, attempted_at
FROM rag_index_failures
ORDER BY attempted_at DESC
LIMIT @page_limit;

-- name: CountRAGIndexFailures24h :one
SELECT COUNT(*) AS count
FROM rag_index_failures
WHERE attempted_at >= now() - interval '24 hours';

-- name: ListContentRAGIndexFailures :many
SELECT entity_id
FROM rag_index_failures
WHERE entity_type = 'content' AND operation = 'index';

-- name: DeleteRAGIndexFailures :exec
DELETE FROM rag_index_failures
WHERE (@entity_type::text = '' OR entity_type = @entity_type);

-- name: DeleteRAGIndexFailure :exec
DELETE FROM rag_index_failures
WHERE entity_type = @entity_type AND entity_id = @entity_id AND operation = @operation;

-- name: DeleteNonContentRAGIndexFailures :execrows
DELETE FROM rag_index_failures
WHERE entity_type <> 'content';

-- =====================================================================
-- Engineering Spec Corpus (§121, ADR-131) — rag_spec_sources registry.
-- One row per indexed .jeos file; id is the deterministic UUIDv5 of
-- 'jeos:'+path and is shared by the file's content_embeddings rows
-- (entity_type='spec_doc'). file_sha256 enables skip-unchanged reindex.
-- =====================================================================

-- name: GetSpecSourceByPath :one
SELECT * FROM rag_spec_sources
WHERE path = @path;

-- name: UpsertSpecSource :one
INSERT INTO rag_spec_sources (id, path, title, file_sha256, chunk_count, embedding_model, indexed_at)
VALUES (@id, @path, @title, @file_sha256, @chunk_count, @embedding_model, now())
ON CONFLICT (path) DO UPDATE SET
 title = EXCLUDED.title,
 file_sha256 = EXCLUDED.file_sha256,
 chunk_count = EXCLUDED.chunk_count,
 embedding_model = EXCLUDED.embedding_model,
 indexed_at = now()
RETURNING *;

-- name: DeleteOrphanedSpecEmbeddings :execrows
-- Reindex sweep: purges spec_doc chunk rows whose entity has no registry
-- row. Orphans arise when indexing dies mid-file — chunks upsert before
-- the registry write by design (so a partial file re-indexes on retry),
-- and a file deleted before the next successful run leaves them behind
-- permanently; the registry-driven sweep never sees them because they
-- were never registered. The created_at margin keeps in-flight indexing
-- safe: a concurrent run mid-file has young chunks, and one hour is
-- orders of magnitude past any real per-file indexing time.
DELETE FROM content_embeddings ce
WHERE ce.entity_type = 'spec_doc'
  AND ce.created_at < now() - interval '1 hour'
  AND NOT EXISTS (
    SELECT 1 FROM rag_spec_sources ss WHERE ss.id = ce.entity_id
  );

-- name: ListSpecSources :many
-- Reindex sweep: enumerates registered paths so files deleted/renamed on
-- disk can have their registry rows + chunks purged.
SELECT id, path FROM rag_spec_sources
ORDER BY path;

-- name: DeleteSpecSource :exec
DELETE FROM rag_spec_sources
WHERE id = @id;

-- =====================================================================
-- Privileged spec-corpus retrieval (§121). Deliberately a dedicated query
-- rather than a generic privileged search: it only ever touches
-- entity_type='spec_doc' rows AND hard-requires visibility='private', so a
-- caller bug can never widen it into user content. path_prefix post-filters
-- on the registry path (e.g. 'sections/', 'adr/').
-- =====================================================================

-- name: SearchSpecEmbeddings :many
SELECT
 ce.id,
 ce.entity_type,
 ce.entity_id,
 ce.chunk_index,
 ce.chunk_text,
 ce.language,
 ce.created_at,
 (1.0 - (ce.embedding <=> @query_embedding))::float8 AS similarity,
 ss.title AS entity_title,
 ss.path AS entity_slug
FROM content_embeddings ce
JOIN rag_spec_sources ss ON ss.id = ce.entity_id
WHERE ce.entity_type = 'spec_doc'
 AND ce.visibility = 'private'
 AND (@language::text = '' OR ce.language = @language)
 AND (sqlc.narg(path_prefix)::text = '' OR ss.path LIKE sqlc.narg(path_prefix) || '%' ESCAPE '\')
ORDER BY ce.embedding <=> @query_embedding
LIMIT @top_k;
