-- Back to one link per conversation: collapse duplicates (keep the most
-- recently updated row per conversation) before restoring the single-slot PK.

DELETE FROM ai_cli_session_links a
USING ai_cli_session_links b
WHERE a.conversation_id = b.conversation_id
  AND a.provider_name <> b.provider_name
  AND a.updated_at < b.updated_at;

ALTER TABLE ai_cli_session_links DROP CONSTRAINT ai_cli_session_links_pkey;
ALTER TABLE ai_cli_session_links ADD PRIMARY KEY (conversation_id);
