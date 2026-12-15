-- 001346_space_wiki_content_null_backfill.up.sql
-- Normalize spaces.wiki_content jsonb 'null' literals to SQL NULL.
--
-- The agent spaces.create path historically wrote []byte("null") into the
-- nullable jsonb column instead of leaving it SQL NULL like the REST
-- creation route. The two forms are not equivalent downstream:
-- len(wiki_content) is non-zero for the literal (it pollutes the RAG
-- embedding text in rag.fetchSpaceText), and unmarshalling a JSON null into
-- a Go map zeroes the map — the wiki:populate_facts wikidata_id stamp merge
-- panicked on assignment before its nil-map guard. No information is stored
-- in a jsonb null, so normalizing is lossless.
--
-- Ref: .jeos/specs/2026-12-15-governed-agent-provisioning.md
--      (Addendum — side-effect parity and storage parity)

BEGIN;

UPDATE spaces SET wiki_content = NULL WHERE wiki_content = 'null'::jsonb;

COMMIT;
