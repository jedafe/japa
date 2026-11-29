-- ai_agent.sql — AI Agent Executor queries (Section 103, ADR-111).
-- Covers agent session lifecycle, per-tool-call audit logging, and the
-- per-entity AI privacy-exemption lookups used by the PrivacyChecker.
--
-- Ref: japaconnect-engineering/sections/103-ai-agent-executor.md
-- japaconnect-engineering/adr/ADR-111-ai-agent-executor.md

-- =====================================================================
-- Agent sessions — lifecycle.
-- One row per agent request. Created at start, updated on
-- completion/failure/cancellation. geo_space_id is nullable (agent may
-- run without a resolved geo context).
-- =====================================================================

-- name: CreateAgentSession :one
-- conversation_id is the ADR-130 link to the unified transcript thread;
-- NULL for legacy /ai/agent calls that predate or bypass the merge.
INSERT INTO ai_agent_sessions (user_id, prompt, geo_space_id, presearch_level, status, started_at, conversation_id, project_id) VALUES (@user_id, @prompt, sqlc.narg(geo_space_id), @presearch_level, @status, now(), sqlc.narg(conversation_id), sqlc.narg(project_id))
RETURNING *;

-- name: GetAgentSession :one
SELECT * FROM ai_agent_sessions
WHERE id = @id;

-- Get a session scoped to the owning user (user-facing detail route
-- enforces ownership at the DB layer rather than only in handler logic).
-- name: GetAgentSessionForUser :one
SELECT * FROM ai_agent_sessions
WHERE id = @id AND user_id = @user_id;

-- Mark a session completed. tool_call_count, total_tokens, and
-- estimated_cost are written here (the agent accumulates them in memory
-- during the loop and flushes once at the end).
-- name: CompleteAgentSession :one
UPDATE ai_agent_sessions SET
 status = 'completed',
 result_summary = sqlc.narg(result_summary),
 tool_call_count = @tool_call_count,
 total_tokens = @total_tokens,
 estimated_cost = @estimated_cost,
 completed_at = now()
WHERE id = @id
RETURNING *;

-- name: FailAgentSession :one
UPDATE ai_agent_sessions SET
 status = 'failed',
 error_message = sqlc.narg(error_message),
 tool_call_count = @tool_call_count,
 total_tokens = @total_tokens,
 estimated_cost = @estimated_cost,
 completed_at = now()
WHERE id = @id
RETURNING *;

-- name: CancelAgentSession :one
UPDATE ai_agent_sessions SET
 status = 'cancelled',
 completed_at = now()
WHERE id = @id
 AND status = 'running'
RETURNING *;

-- ADR-130: sweep "running" rows older than the agent timeout for one
-- conversation. A crashed/killed turn leaves a permanent 'running' row
-- that the one-running-per-conversation unique index keeps enforcing even
-- though the busy pre-check treats it as stale — every subsequent send to
-- that thread would fail with a spurious conversation_busy. Failing rows
-- past the timeout frees the index slot; a genuinely live turn started
-- within the window is untouched.
-- name: FailStaleRunningAgentSessionsForConversation :execrows
UPDATE ai_agent_sessions SET
 status = 'failed',
 error_message = 'agent: session timed out',
 completed_at = now()
WHERE conversation_id = @conversation_id
  AND status = 'running'
  AND started_at < @stale_before;

-- User-facing history (newest first), offset-paginated.
-- name: ListAgentSessionsByUser :many
SELECT * FROM ai_agent_sessions
WHERE user_id = @user_id
ORDER BY created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountAgentSessionsByUser :one
SELECT COUNT(*) FROM ai_agent_sessions
WHERE user_id = @user_id;

-- Admin list (newest first), offset-paginated, optional status filter.
-- The optional-filter pattern mirrors SearchContentEmbeddings in rag.sql.
-- name: ListAgentSessionsForAdmin :many
SELECT * FROM ai_agent_sessions
WHERE (@status_filter::text = '' OR status = @status_filter)
ORDER BY created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountAgentSessionsForAdmin :one
SELECT COUNT(*) FROM ai_agent_sessions
WHERE (@status_filter::text = '' OR status = @status_filter);

-- =====================================================================
-- Agent tool calls — audit log.
-- One row per tool call. Created when a call is dispatched; updated with
-- result/status/latency once the handler returns. hitl_review_id is set
-- when a call is queued for human review (links to ai_hitl_reviews).
-- =====================================================================

-- name: CreateAgentToolCall :one
INSERT INTO ai_agent_tool_calls (session_id, tool_name, arguments, status, rbac_checked, privacy_checked) VALUES (@session_id, @tool_name, @arguments, @status, @rbac_checked, @privacy_checked)
RETURNING *;

-- name: GetAgentToolCall :one
SELECT * FROM ai_agent_tool_calls
WHERE id = @id;

-- All tool calls for a session, oldest first (audit trail order).
-- name: ListAgentToolCallsBySession :many
SELECT * FROM ai_agent_tool_calls
WHERE session_id = @session_id
ORDER BY created_at ASC;

-- Record the outcome of a tool call. result is nullable jsonb (an error
-- call may have no result payload). hitl_review_id is set only when the
-- call was queued for HITL (status = 'hitl_queued').
-- name: UpdateAgentToolCallResult :one
UPDATE ai_agent_tool_calls SET
 result = sqlc.narg(result),
 status = @status,
 error_message = sqlc.narg(error_message),
 latency_ms = sqlc.narg(latency_ms),
 hitl_review_id = sqlc.narg(hitl_review_id)
WHERE id = @id
RETURNING *;

-- =====================================================================
-- Privacy exemption lookups (§103 Privacy Exemption Columns).
-- The PrivacyChecker calls these to decide whether the AI may read/write
-- a given entity. All three are platform-scoped at the SQL layer for
-- defense-in-depth (BUG-014 pattern): contents and users filter directly
-- on the id; custom_field_values has no the id column, so the lookup
-- JOINs custom_fields to enforce platform scoping transitively (same pattern as
-- GetCustomFieldValue above).
-- =====================================================================

-- name: GetContentAIExempt :one
SELECT ai_exempt FROM contents
WHERE id = @id;

-- name: GetCustomFieldValueAIExempt :one
SELECT cfv.ai_exempt
FROM custom_field_values cfv
JOIN custom_fields cf ON cfv.field_id = cf.id
WHERE cfv.id = @id;

-- name: GetCustomFieldValueEntity :one
-- Returns the entity_type/entity_id for a custom_field_values row plus the
-- resolved owner user id. user_profile values attach to user_profiles.id,
-- not users.id, so ownership must be resolved through the profile/content
-- rows rather than comparing entity_id directly. Content attached to a
-- soft-deleted row is not manageable through the privacy inventory.
-- Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Privacy Exemption)
SELECT cfv.entity_type, cfv.entity_id,
CASE
    WHEN cfv.entity_type = 'user' THEN cfv.entity_id
    WHEN cfv.entity_type = 'user_profile' THEN up.user_id
    WHEN cfv.entity_type = 'content' AND c.deleted_at IS NULL THEN c.author_id
    ELSE NULL::uuid
END::uuid AS owner_user_id
FROM custom_field_values cfv
JOIN custom_fields cf ON cfv.field_id = cf.id
LEFT JOIN user_profiles up ON cfv.entity_type = 'user_profile' AND up.id = cfv.entity_id
LEFT JOIN contents c ON cfv.entity_type = 'content' AND c.id = cfv.entity_id
WHERE cfv.id = @id;

-- name: GetUserAIExempt :one
SELECT ai_exempt FROM users
WHERE id = @id;

-- =====================================================================
-- Privacy exemption writes (§103 Privacy Exemption Columns).
-- Used by the user-facing PUT /me/ai-privacy route (Phase 6). A user may
-- only set the flag on their OWN data; the handler enforces ownership
-- (entity ID == authenticated user ID for "profile", or entity author ==
-- user for "content"/"custom_field_value") before calling these. All three
-- are platform-scoped at the SQL layer for defense-in-depth (BUG-014).
-- =====================================================================

-- name: SetContentAIExempt :one
UPDATE contents SET ai_exempt = @ai_exempt, updated_at = now()
WHERE id = @id AND deleted_at IS NULL
RETURNING id, author_id, ai_exempt;

-- name: SetCustomFieldValueAIExempt :one
-- JOIN custom_fields to enforce platform scoping transitively (same pattern
-- as GetCustomFieldValueAIExempt). updated_at records the exemption mutation
-- for settings audit display.
UPDATE custom_field_values cfv
SET ai_exempt = @ai_exempt, updated_at = now()
FROM custom_fields cf
WHERE cfv.field_id = cf.id
 AND cfv.id = @id
RETURNING cfv.id, cfv.field_id, cfv.ai_exempt;

-- name: SetUserAIExempt :one
UPDATE users SET ai_exempt = @ai_exempt, updated_at = now()
WHERE id = @id
RETURNING id, ai_exempt;

-- =====================================================================
-- Privacy exemption inventory (GET /me/ai-privacy and management lists).
-- Content rows are directly owned through author_id. Custom field values
-- are owned transitively when attached to the caller's profile or content.
-- =====================================================================

-- name: ListAIPrivacyContentForUser :many
-- Stable created_at ordering: ai_exempt mutations update updated_at, so a
-- mutable updated_at sort key would shift rows between offset pages.
-- Keyset cursor on (created_at, id): new rows insert at the front of the
-- ordering, so offset pagination can still skip rows under concurrent inserts.
SELECT id, title, content_type, status, ai_exempt, updated_at, created_at
FROM contents
WHERE author_id = @user_id
  AND deleted_at IS NULL
  AND (sqlc.narg(exempt)::bool IS NULL OR ai_exempt = sqlc.narg(exempt)::bool)
  AND (sqlc.narg(q)::text IS NULL OR title ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR content_type ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92))
  AND (sqlc.narg(cursor_created_at)::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg(cursor_created_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountAIPrivacyContentForUser :one
SELECT count(*)
FROM contents
WHERE author_id = @user_id
  AND deleted_at IS NULL
  AND (sqlc.narg(exempt)::bool IS NULL OR ai_exempt = sqlc.narg(exempt)::bool)
  AND (sqlc.narg(q)::text IS NULL OR title ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR content_type ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92));

-- name: ListAIPrivacyCustomFieldValuesForUser :many
-- Ownership-first shape: resolve the caller's small owned entity set first,
-- then use idx_cfv_entity(entity_type, entity_id) for each CFV lookup. This
-- avoids scanning unrelated wiki/JCE/visa-route custom field values. Rows
-- remain visible for privacy management when field-level can_view is false,
-- but value_preview is redacted in that case (§103 confidentiality amendment).
WITH owned_entities AS (
    SELECT 'content'::text AS entity_type, c.id AS entity_id, c.title AS parent_title
    FROM contents c
    WHERE c.author_id = @user_id
      AND c.deleted_at IS NULL
    UNION ALL
    SELECT 'user'::text, @user_id::uuid, 'Profile'::text
    UNION ALL
    SELECT 'user_profile'::text, up.id, 'Profile'::text
    FROM user_profiles up
    WHERE up.user_id = @user_id
), visible_values AS (
    SELECT cfv.id, cfv.entity_type AS parent_entity_type, cfv.entity_id AS parent_entity_id,
           cf.label AS field_label, cf.key AS field_key,
           oe.parent_title,
           left(COALESCE(cfv.value_text, cfv.value_number::text, cfv.value_bool::text,
                         cfv.value_date::text, cfv.value_json::text, ''), 160) AS raw_value_preview,
           (@can_view_all::bool OR EXISTS (
               SELECT 1
               FROM custom_field_permissions cfp
               JOIN user_group_memberships ugm ON ugm.group_id = cfp.user_group_id
               WHERE cfp.field_id = cfv.field_id
                 AND ugm.user_id = @user_id
                 AND cfp.can_view = true
           )) AS can_view,
           cfv.ai_exempt, cfv.created_at, cfv.updated_at
    FROM owned_entities oe
    JOIN custom_field_values cfv ON cfv.entity_type = oe.entity_type AND cfv.entity_id = oe.entity_id
    JOIN custom_fields cf ON cf.id = cfv.field_id
)
SELECT id, parent_entity_type, parent_entity_id, field_label, field_key, parent_title,
       CASE WHEN can_view THEN raw_value_preview ELSE '' END AS value_preview,
       can_view, ai_exempt, updated_at, created_at
FROM visible_values
WHERE (sqlc.narg(exempt)::bool IS NULL OR ai_exempt = sqlc.narg(exempt)::bool)
  AND (sqlc.narg(q)::text IS NULL OR field_label ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR field_key ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR parent_title ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92))
  AND (sqlc.narg(cursor_created_at)::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg(cursor_created_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountAIPrivacyCustomFieldValuesForUser :one
WITH owned_entities AS (
    SELECT 'content'::text AS entity_type, c.id AS entity_id, c.title AS parent_title
    FROM contents c
    WHERE c.author_id = @user_id
      AND c.deleted_at IS NULL
    UNION ALL
    SELECT 'user'::text, @user_id::uuid, 'Profile'::text
    UNION ALL
    SELECT 'user_profile'::text, up.id, 'Profile'::text
    FROM user_profiles up
    WHERE up.user_id = @user_id
)
SELECT count(*)
FROM owned_entities oe
JOIN custom_field_values cfv ON cfv.entity_type = oe.entity_type AND cfv.entity_id = oe.entity_id
JOIN custom_fields cf ON cf.id = cfv.field_id
WHERE (sqlc.narg(exempt)::bool IS NULL OR cfv.ai_exempt = sqlc.narg(exempt)::bool)
  AND (sqlc.narg(q)::text IS NULL OR cf.label ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR cf.key ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR oe.parent_title ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92));

-- =====================================================================
-- Admin privacy inventory (GET /admin/ai-privacy/*, §103 admin override).
-- Platform-wide, no ownership scoping — gated by agent.privacy.manage at
-- the router. Same keyset cursor pagination as the user-facing inventory.
-- =====================================================================

-- name: AdminListAIPrivacyContent :many
SELECT c.id, c.title, c.content_type, c.status, c.ai_exempt, c.updated_at, c.created_at,
       c.author_id AS owner_user_id, u.username AS owner_username,
       COALESCE(up.display_name, '') AS owner_display_name
FROM contents c
JOIN users u ON u.id = c.author_id
LEFT JOIN user_profiles up ON up.user_id = c.author_id
WHERE c.deleted_at IS NULL
  AND (sqlc.narg(exempt)::bool IS NULL OR c.ai_exempt = sqlc.narg(exempt)::bool)
  AND (sqlc.narg(q)::text IS NULL OR c.title ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR c.content_type ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR u.username ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92))
  AND (sqlc.narg(cursor_created_at)::timestamptz IS NULL
       OR (c.created_at, c.id) < (sqlc.narg(cursor_created_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY c.created_at DESC, c.id DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: AdminCountAIPrivacyContent :one
SELECT count(*)
FROM contents c
JOIN users u ON u.id = c.author_id
WHERE c.deleted_at IS NULL
  AND (sqlc.narg(exempt)::bool IS NULL OR c.ai_exempt = sqlc.narg(exempt)::bool)
  AND (sqlc.narg(q)::text IS NULL OR c.title ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR c.content_type ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR u.username ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92));

-- name: AdminListAIPrivacyCustomFieldValues :many
-- Owner resolution mirrors GetCustomFieldValueEntity: content → author,
-- user → the user row itself, user_profile → the profile's user. The manage
-- node implies super-admin-equivalent visibility, so value_preview is not
-- redacted here; can_view is computed for the OWNER (not the admin caller)
-- so the UI can show when a value is hidden from its own owner.
WITH resolved AS (
    SELECT cfv.id, cfv.entity_type AS parent_entity_type, cfv.entity_id AS parent_entity_id,
           cf.label AS field_label, cf.key AS field_key,
           CASE
               WHEN cfv.entity_type = 'content' THEN COALESCE(pc.title, '')
               WHEN cfv.entity_type IN ('user', 'user_profile') THEN 'Profile'::text
               ELSE ''::text
           END AS parent_title,
           left(COALESCE(cfv.value_text, cfv.value_number::text, cfv.value_bool::text,
                         cfv.value_date::text, cfv.value_json::text, ''), 160) AS value_preview,
           CASE
               WHEN cfv.entity_type = 'user' THEN cfv.entity_id
               WHEN cfv.entity_type = 'user_profile' THEN eup.user_id
               WHEN cfv.entity_type = 'content' AND pc.deleted_at IS NULL THEN pc.author_id
               ELSE NULL::uuid
           END::uuid AS owner_user_id,
           cfv.ai_exempt, cfv.created_at, cfv.updated_at, cfv.field_id
    FROM custom_field_values cfv
    JOIN custom_fields cf ON cf.id = cfv.field_id
    LEFT JOIN contents pc ON cfv.entity_type = 'content' AND pc.id = cfv.entity_id
    LEFT JOIN user_profiles eup ON cfv.entity_type = 'user_profile' AND eup.id = cfv.entity_id
)
SELECT r.id, r.parent_entity_type, r.parent_entity_id, r.field_label, r.field_key, r.parent_title,
       r.value_preview,
       EXISTS (
           SELECT 1
           FROM custom_field_permissions cfp
           JOIN user_group_memberships ugm ON ugm.group_id = cfp.user_group_id
           WHERE cfp.field_id = r.field_id
             AND ugm.user_id = r.owner_user_id
             AND cfp.can_view = true
       ) AS can_view,
       r.ai_exempt, r.updated_at, r.created_at,
       r.owner_user_id, COALESCE(ou.username, '') AS owner_username,
       COALESCE(oup.display_name, '') AS owner_display_name
FROM resolved r
LEFT JOIN users ou ON ou.id = r.owner_user_id
LEFT JOIN user_profiles oup ON oup.user_id = r.owner_user_id
WHERE (sqlc.narg(exempt)::bool IS NULL OR r.ai_exempt = sqlc.narg(exempt)::bool)
  AND (sqlc.narg(q)::text IS NULL OR r.field_label ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR r.field_key ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR r.parent_title ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR ou.username ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92))
  AND (sqlc.narg(cursor_created_at)::timestamptz IS NULL
       OR (r.created_at, r.id) < (sqlc.narg(cursor_created_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY r.created_at DESC, r.id DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: AdminCountAIPrivacyCustomFieldValues :one
-- Mirrors AdminListAIPrivacyCustomFieldValues exactly — same resolved-CTE
-- ownership shape (including the soft-deleted-content guard) and the same
-- four search predicates — so list rows and total can never drift apart.
WITH resolved AS (
    SELECT cfv.id, cfv.entity_type AS parent_entity_type, cfv.entity_id AS parent_entity_id,
           cf.label AS field_label, cf.key AS field_key,
           CASE
               WHEN cfv.entity_type = 'content' THEN COALESCE(pc.title, '')
               WHEN cfv.entity_type IN ('user', 'user_profile') THEN 'Profile'::text
               ELSE ''::text
           END AS parent_title,
           CASE
               WHEN cfv.entity_type = 'user' THEN cfv.entity_id
               WHEN cfv.entity_type = 'user_profile' THEN eup.user_id
               WHEN cfv.entity_type = 'content' AND pc.deleted_at IS NULL THEN pc.author_id
               ELSE NULL::uuid
           END::uuid AS owner_user_id,
           cfv.ai_exempt
    FROM custom_field_values cfv
    JOIN custom_fields cf ON cf.id = cfv.field_id
    LEFT JOIN contents pc ON cfv.entity_type = 'content' AND pc.id = cfv.entity_id
    LEFT JOIN user_profiles eup ON cfv.entity_type = 'user_profile' AND eup.id = cfv.entity_id
)
SELECT count(*)
FROM resolved r
LEFT JOIN users ou ON ou.id = r.owner_user_id
WHERE (sqlc.narg(exempt)::bool IS NULL OR r.ai_exempt = sqlc.narg(exempt)::bool)
  AND (sqlc.narg(q)::text IS NULL OR r.field_label ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR r.field_key ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR r.parent_title ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR ou.username ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92));

-- name: AdminListAIPrivacyUsers :many
SELECT u.id, u.username, COALESCE(up.display_name, '') AS display_name,
       u.ai_exempt, u.created_at, u.updated_at
FROM users u
LEFT JOIN user_profiles up ON up.user_id = u.id
WHERE (sqlc.narg(exempt)::bool IS NULL OR u.ai_exempt = sqlc.narg(exempt)::bool)
  AND (sqlc.narg(q)::text IS NULL OR u.username ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR up.display_name ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92))
  AND (sqlc.narg(cursor_created_at)::timestamptz IS NULL
       OR (u.created_at, u.id) < (sqlc.narg(cursor_created_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY u.created_at DESC, u.id DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: AdminCountAIPrivacyUsers :one
SELECT count(*)
FROM users u
LEFT JOIN user_profiles up ON up.user_id = u.id
WHERE (sqlc.narg(exempt)::bool IS NULL OR u.ai_exempt = sqlc.narg(exempt)::bool)
  AND (sqlc.narg(q)::text IS NULL OR u.username ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92)
       OR up.display_name ILIKE '%' || replace(replace(replace(sqlc.narg(q)::text, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_') || '%' ESCAPE chr(92));

-- =====================================================================
-- Admin aggregates (Phase 6 — GET /admin/agent/tool-stats, cost-report).
-- =====================================================================

-- Per-tool usage statistics: call count, success rate, average latency.
-- Filters by platform and an optional date range (from_date / to_date, both
-- nullable). Success rate is the fraction of calls with status = 'success'.
-- name: GetAgentToolStats :many
SELECT tool_name,
 COUNT(*) AS total_calls,
 COUNT(*) FILTER (WHERE status = 'success') AS success_count,
 COUNT(*) FILTER (WHERE status = 'error') AS error_count,
 COUNT(*) FILTER (WHERE status = 'unauthorized') AS unauthorized_count,
 COUNT(*) FILTER (WHERE status = 'privacy_blocked') AS privacy_blocked_count,
 COUNT(*) FILTER (WHERE status = 'hitl_queued') AS hitl_queued_count,
 COALESCE(AVG(latency_ms), 0) AS avg_latency_ms,
 COALESCE(MAX(latency_ms), 0) AS max_latency_ms
FROM ai_agent_tool_calls
WHERE (@from_date::timestamptz IS NULL OR created_at >= @from_date)
 AND (@to_date::timestamptz IS NULL OR created_at < @to_date)
GROUP BY tool_name
ORDER BY total_calls DESC;

-- Cost breakdown by user for the admin cost report. Joins
-- ai_agent_sessions to users to surface the username. Filters by platform
-- and an optional date range. estimated_cost is numeric(10,4); we cast to
-- double precision for JSON-friendly aggregation.
-- name: GetAgentCostReport :many
SELECT s.user_id,
 u.username,
 COUNT(*) AS session_count,
 COALESCE(SUM(s.total_tokens), 0) AS total_tokens,
 COALESCE(SUM(s.tool_call_count), 0) AS total_tool_calls,
 COALESCE(SUM(CAST(s.estimated_cost AS double precision)), 0) AS total_cost_usd
FROM ai_agent_sessions s
LEFT JOIN users u ON u.id = s.user_id
WHERE (@from_date::timestamptz IS NULL OR s.created_at >= @from_date)
 AND (@to_date::timestamptz IS NULL OR s.created_at < @to_date)
GROUP BY s.user_id, u.username
ORDER BY total_cost_usd DESC;
