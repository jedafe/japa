-- CLI-agent provider conversation→session links (specs/2026-12-21-cli-agent-provider.md)

-- Links are per (conversation, provider row id): kind switches write parallel
-- rows rather than destroying each other's chains — switching back resumes
-- the original vendor session (migration 001360). Keyed by the row ID, not
-- the display name — names are operator-editable and a rename must not
-- re-key continuity (migration 001361).

-- name: GetCliSessionLink :one
SELECT conversation_id, cli_session_id, provider_id, created_at, updated_at
FROM ai_cli_session_links
WHERE conversation_id = @conversation_id AND provider_id = @provider_id;

-- name: UpsertCliSessionLink :one
INSERT INTO ai_cli_session_links (conversation_id, cli_session_id, provider_id)
VALUES (@conversation_id, @cli_session_id, @provider_id)
ON CONFLICT (conversation_id, provider_id) DO UPDATE
SET cli_session_id = EXCLUDED.cli_session_id,
    updated_at = now()
RETURNING conversation_id, cli_session_id, provider_id, created_at, updated_at;

-- name: DeleteCliSessionLink :exec
DELETE FROM ai_cli_session_links WHERE conversation_id = @conversation_id;

-- name: ListCliSessionLinksByConversation :many
SELECT conversation_id, cli_session_id, provider_id, created_at, updated_at
FROM ai_cli_session_links WHERE conversation_id = @conversation_id;
