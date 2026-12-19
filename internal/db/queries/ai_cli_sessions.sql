-- CLI-agent provider conversation→session links (specs/2026-12-21-cli-agent-provider.md)

-- name: GetCliSessionLink :one
SELECT conversation_id, cli_session_id, provider_name, created_at, updated_at
FROM ai_cli_session_links WHERE conversation_id = @conversation_id;

-- name: UpsertCliSessionLink :one
INSERT INTO ai_cli_session_links (conversation_id, cli_session_id, provider_name)
VALUES (@conversation_id, @cli_session_id, @provider_name)
ON CONFLICT (conversation_id) DO UPDATE
SET cli_session_id = EXCLUDED.cli_session_id,
    provider_name = EXCLUDED.provider_name,
    updated_at = now()
RETURNING conversation_id, cli_session_id, provider_name, created_at, updated_at;

-- name: DeleteCliSessionLink :exec
DELETE FROM ai_cli_session_links WHERE conversation_id = @conversation_id;
