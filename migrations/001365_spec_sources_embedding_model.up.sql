-- 001365_spec_sources_embedding_model.up.sql
-- Tracks which embedding model produced each spec-corpus source's vectors.
-- The content-hash skip means unchanged files never re-embed — correct for
-- content drift, but it also made embedding-model drift permanent: after a
-- rag.embedding_model change, rows kept stale-model vectors forever while
-- queries embedded in the new (incompatible) space, and even a deliberate
-- reindex skipped every unchanged file. The freshness key becomes
-- (file_sha256, embedding_model): rows whose model no longer matches the
-- configured one re-embed on the next reindex. Existing rows backfill to
-- '' — which matches no configured model by construction, so the first
-- post-deploy reindex re-embeds them exactly once.
-- Metadata-only column addition (default constant): no table rewrite.
--
-- Ref: japaconnect-engineering/sections/121-engineering-spec-corpus.md

BEGIN;

ALTER TABLE rag_spec_sources
    ADD COLUMN embedding_model text NOT NULL DEFAULT '';

COMMIT;
