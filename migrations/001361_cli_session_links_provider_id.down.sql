-- Back to name-keyed links: restore the column, backfill names from the
-- provider rows (dangling ids keep a stable placeholder rather than
-- blocking the rollback), and rebuild the name-keyed PK.

ALTER TABLE ai_cli_session_links ADD COLUMN provider_name text;

UPDATE ai_cli_session_links l
SET provider_name = COALESCE((SELECT name FROM ai_providers p WHERE p.id = l.provider_id), 'unknown')
WHERE l.provider_name IS NULL;

ALTER TABLE ai_cli_session_links ALTER COLUMN provider_name SET NOT NULL;
ALTER TABLE ai_cli_session_links DROP CONSTRAINT ai_cli_session_links_pkey;
ALTER TABLE ai_cli_session_links DROP COLUMN provider_id;
ALTER TABLE ai_cli_session_links ADD PRIMARY KEY (conversation_id, provider_name);
