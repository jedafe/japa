-- personas.sql — AI Persona System queries (Section 68, ADR-068, ADR-114).
-- Covers transactional mass provisioning (users + user_profiles +
-- ai_personas + persona_voices in one tx), CRUD, activity log retrieval,
-- and shared voice management.
-- Ref: japaconnect-engineering/sections/68-ai-personas.md
--      japaconnect-engineering/adr/ADR-068-ai-persona-system.md
--      japaconnect-engineering/adr/ADR-114-shared-persona-voices-and-content-type-model-defaults.md

-- =====================================================================
-- Create a persona backing account (is_bot = true). Used inside the
-- transactional provisioning flow — the caller wraps this with profile
-- and config creation in a single tx.
-- =====================================================================

-- name: CreatePersonaUser :one
INSERT INTO users (email, username, profile_type, status, is_bot) VALUES (@email, @username, 'regular', 'active', true)

RETURNING *;

-- =====================================================================
-- Create the ai_personas config row linking the backing user to its
-- user profile byline. profile_id is retained but nullable for backward
-- compatibility after the professional profile removal (§33).
-- =====================================================================

-- name: CreateAIPersona :one
INSERT INTO ai_personas (user_id, profile_id, disclosure_mode, autonomy_mode, voice_id, voice_prompt, activity_policy, status, created_by) VALUES (@user_id, sqlc.narg(profile_id), @disclosure_mode, @autonomy_mode, sqlc.narg(voice_id), sqlc.narg(voice_prompt), sqlc.narg(activity_policy), @status, @created_by)

RETURNING *;

-- =====================================================================
-- Retrieve a single persona by ID (with joined user + profile + voice).
-- Returns the resolved voice prompt (override wins) plus voice metadata.
-- =====================================================================

-- name: GetAIPersonaByID :one
-- Returns the persona with its bot user byline (from users + user_profiles).
SELECT
 ap.id,
 ap.user_id,
 ap.profile_id,
 ap.disclosure_mode,
 ap.autonomy_mode,
 ap.voice_id,
 ap.voice_prompt AS voice_prompt_override,
 COALESCE(ap.voice_prompt, pv.voice_prompt, '') AS voice_prompt,
 ap.activity_policy,
 ap.status,
 ap.created_by,
 ap.created_at,
 ap.updated_at,
 u.username AS backing_username,
 u.email AS backing_email,
 COALESCE(up.display_name, u.username) AS profile_name,
 u.username AS profile_slug,
 up.bio AS profile_tagline,
 up.avatar_url,
 up.cover_url,
 up.avatar_media_id,
 up.header_media_id,
 up.profession,
 up.location,
 up.website_url,
 up.education,
 up.interests,
 COALESCE(ts.tips_enabled, false) AS tips_enabled,
 COALESCE((SELECT SUM(wl.amount) FROM wallet_ledger wl
  WHERE wl.user_id = u.id AND wl.ledger_type = 'points'), 0)::bigint AS points_balance,
 pv.name AS voice_name,
 pv.slug AS voice_slug,
 gs.id AS geo_space_id,
 gs.name AS geo_space_name,
 gs.slug AS geo_space_slug,
 gs.level AS geo_space_level
FROM ai_personas ap
JOIN users u ON u.id = ap.user_id
LEFT JOIN user_profiles up ON up.user_id = u.id
LEFT JOIN tip_settings ts ON ts.owner_type = 'user' AND ts.owner_id = u.id
LEFT JOIN persona_voices pv ON pv.id = ap.voice_id
LEFT JOIN spaces gs ON gs.id = u.current_geo_space_id AND gs.deleted_at IS NULL
WHERE ap.id = @id;

-- =====================================================================
-- List personas for a platform with pagination.
-- =====================================================================

-- name: ListAIPersonas :many
SELECT
 ap.id,
 ap.user_id,
 ap.profile_id,
 ap.disclosure_mode,
 ap.autonomy_mode,
 ap.voice_id,
 ap.voice_prompt AS voice_prompt_override,
 COALESCE(ap.voice_prompt, pv.voice_prompt, '') AS voice_prompt,
 ap.activity_policy,
 ap.status,
 ap.created_by,
 ap.created_at,
 ap.updated_at,
 u.username AS backing_username,
 COALESCE(up.display_name, u.username) AS profile_name,
 up.bio AS profile_tagline,
 pv.name AS voice_name,
 stats.total_actions AS total_actions,
 stats.last_action_at AS last_action_at,
 up.avatar_url,
 up.cover_url,
 up.avatar_media_id,
 up.header_media_id,
 up.profession,
 up.location,
 up.website_url,
 up.education,
 up.interests,
 COALESCE(ts.tips_enabled, false) AS tips_enabled,
 COALESCE((SELECT SUM(wl.amount) FROM wallet_ledger wl
  WHERE wl.user_id = u.id AND wl.ledger_type = 'points'), 0)::bigint AS points_balance,
 gs.id AS geo_space_id,
 gs.name AS geo_space_name,
 gs.slug AS geo_space_slug,
 gs.level AS geo_space_level
FROM ai_personas ap
JOIN users u ON u.id = ap.user_id
LEFT JOIN user_profiles up ON up.user_id = u.id
LEFT JOIN tip_settings ts ON ts.owner_type = 'user' AND ts.owner_id = u.id
LEFT JOIN persona_voices pv ON pv.id = ap.voice_id
LEFT JOIN spaces gs ON gs.id = u.current_geo_space_id AND gs.deleted_at IS NULL
LEFT JOIN LATERAL (
 SELECT COUNT(*) AS total_actions, MAX(pe.created_at) AS last_action_at
 FROM platform_events pe
 WHERE pe.user_id = ap.user_id
 AND pe.is_synthetic = true
) stats ON true
WHERE (@status::text = '' OR ap.status = @status)
 AND (@q::text = '' OR COALESCE(up.display_name, u.username) ILIKE '%' || @q || '%' OR u.username ILIKE '%' || @q || '%')
ORDER BY
 CASE WHEN @sort::text = 'name' AND @dir::text = 'asc' THEN COALESCE(up.display_name, u.username) END ASC,
 CASE WHEN @sort::text = 'name' AND @dir::text = 'desc' THEN COALESCE(up.display_name, u.username) END DESC,
 CASE WHEN @sort::text = 'created_at' AND @dir::text = 'asc' THEN ap.created_at END ASC,
 CASE WHEN @sort::text = 'created_at' AND @dir::text = 'desc' THEN ap.created_at END DESC,
 CASE WHEN @sort::text = 'total_actions' AND @dir::text = 'asc' THEN stats.total_actions END ASC,
 CASE WHEN @sort::text = 'total_actions' AND @dir::text = 'desc' THEN stats.total_actions END DESC,
 ap.created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountAIPersonas :one
SELECT COUNT(*) AS count
FROM ai_personas ap
JOIN users u ON u.id = ap.user_id
LEFT JOIN user_profiles up ON up.user_id = u.id
LEFT JOIN persona_voices pv ON pv.id = ap.voice_id
WHERE (@status::text = '' OR ap.status = @status)
 AND (@q::text = '' OR COALESCE(up.display_name, u.username) ILIKE '%' || @q || '%' OR u.username ILIKE '%' || @q || '%');

-- =====================================================================
-- Update a persona's config (activity_policy, modes, status, voice).
-- =====================================================================

-- name: UpdateAIPersona :one
UPDATE ai_personas
SET
 disclosure_mode = COALESCE(sqlc.narg(disclosure_mode), disclosure_mode),
 autonomy_mode = COALESCE(sqlc.narg(autonomy_mode), autonomy_mode),
 voice_id = CASE
 WHEN sqlc.narg(voice_id)::uuid IS NULL THEN voice_id
 WHEN sqlc.narg(voice_id)::uuid = '00000000-0000-0000-0000-000000000000'::uuid THEN NULL
 ELSE sqlc.narg(voice_id)::uuid
 END,
 voice_prompt = CASE
 WHEN sqlc.narg(voice_prompt) IS NULL THEN voice_prompt
 WHEN btrim(sqlc.narg(voice_prompt)) = '' THEN NULL
 ELSE sqlc.narg(voice_prompt)
 END,
 activity_policy = COALESCE(sqlc.narg(activity_policy), activity_policy),
 status = COALESCE(sqlc.narg(status), status),
 updated_at = now()
WHERE id = @id
RETURNING *;

-- =====================================================================
-- Get a persona by its backing user_id (used by the orchestration engine
-- to resolve the persona config from the actor identity).
-- Returns the resolved voice prompt.
-- =====================================================================

-- name: GetAIPersonaByUserID :one
SELECT
 ap.id,
 ap.user_id,
 ap.profile_id,
 ap.disclosure_mode,
 ap.autonomy_mode,
 ap.voice_id,
 ap.voice_prompt AS voice_prompt_override,
 COALESCE(ap.voice_prompt, pv.voice_prompt, '') AS voice_prompt,
 ap.activity_policy,
 ap.status,
 ap.created_by,
 ap.created_at,
 ap.updated_at
FROM ai_personas ap
LEFT JOIN persona_voices pv ON pv.id = ap.voice_id
WHERE ap.user_id = @user_id;

-- =====================================================================
-- Activity log — recent platform_events for a persona's backing user.
-- =====================================================================

-- name: ListPersonaActivity :many
SELECT
 id,
 event_type,
 entity_type,
 entity_id,
 meta,
 is_synthetic,
 created_at
FROM platform_events
WHERE user_id = @user_id
 AND is_synthetic = true
ORDER BY created_at DESC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountPersonaActivity :one
SELECT COUNT(*) AS count
FROM platform_events
WHERE user_id = @user_id
 AND is_synthetic = true;

-- =====================================================================
-- Shared persona voices (ADR-114).
-- =====================================================================

-- name: CreatePersonaVoice :one
INSERT INTO persona_voices (name, slug, description, voice_prompt, is_system, created_by) VALUES (@name, @slug, sqlc.narg(description), @voice_prompt, @is_system, @created_by)

RETURNING *;

-- name: GetPersonaVoiceByID :one
SELECT * FROM persona_voices
WHERE id = @id;

-- name: GetPersonaVoiceBySlug :one
SELECT * FROM persona_voices
WHERE slug = @slug;

-- name: ListPersonaVoices :many
SELECT * FROM persona_voices

ORDER BY name ASC
LIMIT @page_limit OFFSET @page_offset;

-- Admin list with search + whitelisted sort keys (GET /admin/persona-voices).
-- Sort keys are whitelisted by CASE so no user input reaches the ORDER BY.
-- name: SearchPersonaVoices :many
SELECT * FROM persona_voices
WHERE (@q::text = '' OR name ILIKE '%' || @q || '%' OR slug ILIKE '%' || @q || '%' OR COALESCE(description, '') ILIKE '%' || @q || '%')
ORDER BY
 CASE WHEN @sort::text = 'name' AND @dir::text = 'asc' THEN name END ASC,
 CASE WHEN @sort::text = 'name' AND @dir::text = 'desc' THEN name END DESC,
 CASE WHEN @sort::text = 'slug' AND @dir::text = 'asc' THEN slug END ASC,
 CASE WHEN @sort::text = 'slug' AND @dir::text = 'desc' THEN slug END DESC,
 CASE WHEN @sort::text = 'created_at' AND @dir::text = 'asc' THEN created_at END ASC,
 CASE WHEN @sort::text = 'created_at' AND @dir::text = 'desc' THEN created_at END DESC,
 CASE WHEN @sort::text = 'updated_at' AND @dir::text = 'asc' THEN updated_at END ASC,
 CASE WHEN @sort::text = 'updated_at' AND @dir::text = 'desc' THEN updated_at END DESC,
 name ASC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountPersonaVoicesMatching :one
SELECT COUNT(*) AS count
FROM persona_voices
WHERE (@q::text = '' OR name ILIKE '%' || @q || '%' OR slug ILIKE '%' || @q || '%' OR COALESCE(description, '') ILIKE '%' || @q || '%');

-- Slim {id, name} projection for picker options — skips the multi-KB
-- voice_prompt payload picker consumers never read (GET /ai/voices?slim=1).
-- name: ListPersonaVoiceOptions :many
SELECT id, name FROM persona_voices

ORDER BY name ASC
LIMIT @page_limit OFFSET @page_offset;

-- name: CountPersonaVoices :one
SELECT COUNT(*) AS count
FROM persona_voices
;

-- name: UpdatePersonaVoice :one
UPDATE persona_voices
SET
 name = COALESCE(sqlc.narg(name), name),
 slug = COALESCE(sqlc.narg(slug), slug),
 description = COALESCE(sqlc.narg(description), description),
 voice_prompt = COALESCE(sqlc.narg(voice_prompt), voice_prompt),
 is_system = COALESCE(sqlc.narg(is_system), is_system),
 updated_at = now()
WHERE id = @id
RETURNING *;

-- name: DeletePersonaVoice :exec
DELETE FROM persona_voices
WHERE id = @id;

-- =====================================================================
-- Persona byline upsert — display_name + bio only. Unlike the full
-- UpsertUserProfile (whose unconditional EXCLUDED writes would NULL every
-- unmanaged column), this touches just the two byline fields so persona
-- edits never clobber profile data written elsewhere. The caller merges
-- request fields against the row-locked profile first (same
-- read-merge-write pattern as UpdateProfile), then writes the resolved
-- values unconditionally.
-- =====================================================================
-- name: UpsertPersonaByline :exec
INSERT INTO user_profiles (user_id, display_name, bio)
VALUES (@user_id, @display_name, @bio)
ON CONFLICT (user_id) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    bio = EXCLUDED.bio,
    updated_at = now();

-- =====================================================================
-- Full persona profile upsert (PATCH /admin/personas/{id}) — same
-- read-merge-write contract as UpsertUserProfile: the caller merges request
-- fields against the row-locked profile first; the written values are then
-- unconditional (""-cleared fields arrive as NULL). interests NULL
-- preserves the stored array — the caller sends [] to clear.
-- =====================================================================
-- name: UpsertPersonaProfile :exec
INSERT INTO user_profiles (user_id, display_name, bio, avatar_url, avatar_media_id, header_media_id, cover_url, location, website_url, education, profession, interests)
VALUES (@user_id, sqlc.narg(display_name), sqlc.narg(bio), sqlc.narg(avatar_url), sqlc.narg(avatar_media_id), sqlc.narg(header_media_id), sqlc.narg(cover_url), sqlc.narg(location), sqlc.narg(website_url), sqlc.narg(education), sqlc.narg(profession), sqlc.narg(interests))
ON CONFLICT (user_id) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    bio = EXCLUDED.bio,
    avatar_url = EXCLUDED.avatar_url,
    avatar_media_id = EXCLUDED.avatar_media_id,
    header_media_id = EXCLUDED.header_media_id,
    cover_url = EXCLUDED.cover_url,
    location = EXCLUDED.location,
    website_url = EXCLUDED.website_url,
    education = EXCLUDED.education,
    profession = EXCLUDED.profession,
    interests = COALESCE(EXCLUDED.interests, user_profiles.interests),
    updated_at = now();

-- =====================================================================
-- Persona geo replace (§68 Geo Space Assignment): drops the user's
-- memberships in geo-level spaces (country/state/city) that are not in the
-- keep list. An empty keep list clears all geo memberships (PATCH
-- geo_space:"" clear path). space_members.member_count self-corrects via
-- the trigger from migration 000967.
-- =====================================================================
-- name: RemoveUserGeoMembershipsExcept :exec
DELETE FROM space_members sm
USING spaces s
WHERE sm.space_id = s.id
  AND sm.user_id = @user_id
  AND s.level IN ('country','state','city')
  AND s.id <> ALL(@keep_ids::uuid[]);

-- =====================================================================
-- GET /me/personas (delegated-authorship spec §1.8): slim list of active
-- personas an operator may drive via author_id/actor_id overrides. No
-- stats join — feeds the frontend "Interact as" picker.
-- =====================================================================
-- name: ListActivePersonas :many
SELECT
 ap.id,
 ap.user_id,
 COALESCE(up.display_name, u.username) AS name,
 u.username,
 up.avatar_url,
 gs.id AS geo_space_id,
 gs.name AS geo_space_name
FROM ai_personas ap
JOIN users u ON u.id = ap.user_id
LEFT JOIN user_profiles up ON up.user_id = u.id
LEFT JOIN spaces gs ON gs.id = u.current_geo_space_id AND gs.deleted_at IS NULL
WHERE ap.status = 'active'
ORDER BY COALESCE(up.display_name, u.username) ASC;

-- name: ListTakenUsernames :many
SELECT username FROM users WHERE username = ANY(@slugs::text[]);
