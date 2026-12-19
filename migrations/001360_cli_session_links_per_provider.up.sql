-- CLI session links become per-provider: a conversation can hold parallel
-- chains for different provider rows (kind switches no longer destroy each
-- other's continuity — switching back resumes the original chain).
-- Feature unreleased; the single-slot era has no production rows to preserve.

ALTER TABLE ai_cli_session_links DROP CONSTRAINT ai_cli_session_links_pkey;
ALTER TABLE ai_cli_session_links ADD PRIMARY KEY (conversation_id, provider_name);
