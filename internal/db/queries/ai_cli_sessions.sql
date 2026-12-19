-- CLI-agent provider conversation→session links (specs/2026-12-21-cli-agent-provider.md)

-- Links are per (conversation, provider row): kind switches write parallel
-- rows rather than destroying each other's chains — switching back resumes
-- the original vendor session (migration 001360).

-- name: GetCliSessionLink :one
SELECT conversation_id, cli_session_id, provider_name, created_at, updated_at
FROM ai_cli_session_links
WHERE conversation_id = @conversation_id AND provider_name = @provider_name;

-- name: UpsertCliSessionLink :one
INSERT INTO ai_cli_session_links (conversation_id, cli_session_id, provider_name)
VALUES (@conversation_id, @cli_session_id, @provider_name)
ON CONFLICT (conversation_id, provider_name) DO UPDATE
SET cli_session_id = EXCLUDED.cli_session_id,
    updated_at = now()
RETURNING conversation_id, cli_session_id, provider_name, created_at, updated_at;

-- name: DeleteCliSessionLink :exec
DELETE FROM ai_cli_session_links WHERE conversation_id = @conversation_id;

-- name: ListCliSessionLinksByConversation :many
SELECT conversation_id, cli_session_id, provider_name, created_at, updated_at
FROM ai_cli_session_links WHERE conversation_id = @conversation_id;
