-- CLI session links key by the provider ROW ID instead of its display name:
-- names are operator-editable, and a rename silently re-keyed every link,
-- breaking continuity platform-wide. Row ids are stable for the row's life.
-- Feature unreleased; dev-era rows are disposable — links whose name fails
-- to resolve are dropped rather than preserved wrongly.

ALTER TABLE ai_cli_session_links ADD COLUMN provider_id uuid;

UPDATE ai_cli_session_links l
SET provider_id = p.id
FROM ai_providers p
WHERE p.name = l.provider_name;

DELETE FROM ai_cli_session_links WHERE provider_id IS NULL;

ALTER TABLE ai_cli_session_links ALTER COLUMN provider_id SET NOT NULL;
ALTER TABLE ai_cli_session_links DROP CONSTRAINT ai_cli_session_links_pkey;
ALTER TABLE ai_cli_session_links DROP COLUMN provider_name;
ALTER TABLE ai_cli_session_links ADD PRIMARY KEY (conversation_id, provider_id);
