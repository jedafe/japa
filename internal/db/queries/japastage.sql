-- Japa Stage profile + journey queries (§87, ADR-122/128/136).
-- The ADR-122 intent×stage class rule is resolved atomically inside
-- the upserts — the formerly sprintf-instantiated validity CASE is
-- expanded verbatim here (the substitution inputs were constant
-- expressions, so the runtime SQL was already fully static).

-- name: GetJapaStageUserProfile :one
SELECT up.user_id, u.username, up.display_name, up.avatar_url,
       up.japa_stage, up.japa_intent, up.japa_stage_dest_space_id,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       up.japa_stage_is_public, up.japa_stage_history, up.japa_stage_updated_at,
       u.verified, u.verification_type
FROM user_profiles up
JOIN users u ON u.id = up.user_id
LEFT JOIN spaces ds ON ds.id = up.japa_stage_dest_space_id
WHERE up.user_id = @user_id
LIMIT 1;

-- name: GetJapaStageProfileByUsername :one
SELECT up.user_id, u.username, up.display_name, up.avatar_url,
       up.japa_stage, up.japa_intent, up.japa_stage_dest_space_id,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       up.japa_stage_is_public, up.japa_stage_history, up.japa_stage_updated_at,
       u.verified, u.verification_type
FROM user_profiles up
JOIN users u ON u.id = up.user_id
LEFT JOIN spaces ds ON ds.id = up.japa_stage_dest_space_id
WHERE u.username = @username
LIMIT 1;

-- name: UpsertJapaStage :execrows
INSERT INTO user_profiles (user_id, japa_stage, japa_intent, japa_stage_dest_space_id, japa_stage_updated_at, japa_stage_is_public, japa_stage_history)
VALUES (
    @user_id, NULLIF(sqlc.narg(stage)::text, ''), sqlc.narg(intent)::text, @dest_space_id, now(),
    COALESCE(sqlc.narg(is_public)::bool, true),
    jsonb_build_array(
        jsonb_build_object(
            'intent', to_jsonb(sqlc.narg(intent)::text),
            'stage', to_jsonb(NULLIF(sqlc.narg(stage)::text, '')),
            'dest_space_id', to_jsonb(@dest_space_id::uuid),
            'set_at', to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
        )
    )
)
ON CONFLICT (user_id) DO UPDATE SET
    japa_stage = CASE WHEN sqlc.narg(stage)::text IS NULL THEN user_profiles.japa_stage ELSE NULLIF(sqlc.narg(stage)::text, '') END,
    japa_intent = CASE WHEN sqlc.narg(intent)::text IS NULL THEN user_profiles.japa_intent ELSE sqlc.narg(intent)::text END,
    japa_stage_dest_space_id = EXCLUDED.japa_stage_dest_space_id,
    japa_stage_updated_at = now(),
    japa_stage_is_public = CASE WHEN sqlc.narg(is_public)::bool IS NULL THEN user_profiles.japa_stage_is_public ELSE sqlc.narg(is_public)::bool END,
    japa_stage_history = user_profiles.japa_stage_history || jsonb_build_array(
        jsonb_build_object(
            'intent', to_jsonb(COALESCE(sqlc.narg(intent)::text, user_profiles.japa_intent)),
            'stage', to_jsonb(CASE WHEN sqlc.narg(stage)::text IS NULL THEN user_profiles.japa_stage ELSE NULLIF(sqlc.narg(stage)::text, '') END),
            'dest_space_id', to_jsonb(@dest_space_id::uuid),
            'set_at', to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
        )
    );

-- name: UpsertJapaJourneyClass :execrows
INSERT INTO user_profiles (user_id, japa_intent, japa_stage, japa_stage_updated_at, japa_stage_history)
VALUES (
    @user_id, NULLIF(@intent::text, ''),
    CASE WHEN (NULLIF(@intent::text, '') IS NULL OR NULLIF(@intent::text, '') IN ('relocation','study','work','family'))
           AND NULLIF(@stage::text, '') IN ('considering','planning','preparing','applied','approved','relocated','settled')
        OR NULLIF(@intent::text, '') IN ('visit','business')
           AND NULLIF(@stage::text, '') IN ('considering','planning','preparing','applied','approved','traveled','returned') THEN NULLIF(@stage::text, '') ELSE NULL END,
    now(),
    jsonb_build_array(
        jsonb_build_object(
            'intent', to_jsonb(NULLIF(@intent::text, '')),
            'stage', to_jsonb(CASE WHEN (NULLIF(@intent::text, '') IS NULL OR NULLIF(@intent::text, '') IN ('relocation','study','work','family'))
           AND NULLIF(@stage::text, '') IN ('considering','planning','preparing','applied','approved','relocated','settled')
        OR NULLIF(@intent::text, '') IN ('visit','business')
           AND NULLIF(@stage::text, '') IN ('considering','planning','preparing','applied','approved','traveled','returned') THEN NULLIF(@stage::text, '') ELSE NULL END),
            'source', to_jsonb(@source::text),
            'set_at', to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
        )
    )
)
ON CONFLICT (user_id) DO UPDATE SET
    japa_intent = COALESCE(NULLIF(@intent::text, ''), user_profiles.japa_intent),
    japa_stage = CASE
        WHEN (COALESCE(NULLIF(@intent::text, ''), user_profiles.japa_intent) IS NULL OR COALESCE(NULLIF(@intent::text, ''), user_profiles.japa_intent) IN ('relocation','study','work','family'))
           AND NULLIF(@stage::text, '') IN ('considering','planning','preparing','applied','approved','relocated','settled')
        OR COALESCE(NULLIF(@intent::text, ''), user_profiles.japa_intent) IN ('visit','business')
           AND NULLIF(@stage::text, '') IN ('considering','planning','preparing','applied','approved','traveled','returned') THEN NULLIF(@stage::text, '')
        WHEN (COALESCE(NULLIF(@intent::text, ''), user_profiles.japa_intent) IS NULL OR COALESCE(NULLIF(@intent::text, ''), user_profiles.japa_intent) IN ('relocation','study','work','family'))
           AND user_profiles.japa_stage IN ('considering','planning','preparing','applied','approved','relocated','settled')
        OR COALESCE(NULLIF(@intent::text, ''), user_profiles.japa_intent) IN ('visit','business')
           AND user_profiles.japa_stage IN ('considering','planning','preparing','applied','approved','traveled','returned') THEN user_profiles.japa_stage
        ELSE NULL
    END,
    japa_stage_updated_at = now(),
    japa_stage_history = user_profiles.japa_stage_history || jsonb_build_array(
        jsonb_build_object(
            'intent', to_jsonb(COALESCE(NULLIF(@intent::text, ''), user_profiles.japa_intent)),
            'stage', to_jsonb(CASE
                WHEN (COALESCE(NULLIF(@intent::text, ''), user_profiles.japa_intent) IS NULL OR COALESCE(NULLIF(@intent::text, ''), user_profiles.japa_intent) IN ('relocation','study','work','family'))
           AND NULLIF(@stage::text, '') IN ('considering','planning','preparing','applied','approved','relocated','settled')
        OR COALESCE(NULLIF(@intent::text, ''), user_profiles.japa_intent) IN ('visit','business')
           AND NULLIF(@stage::text, '') IN ('considering','planning','preparing','applied','approved','traveled','returned') THEN NULLIF(@stage::text, '')
                WHEN (COALESCE(NULLIF(@intent::text, ''), user_profiles.japa_intent) IS NULL OR COALESCE(NULLIF(@intent::text, ''), user_profiles.japa_intent) IN ('relocation','study','work','family'))
           AND user_profiles.japa_stage IN ('considering','planning','preparing','applied','approved','relocated','settled')
        OR COALESCE(NULLIF(@intent::text, ''), user_profiles.japa_intent) IN ('visit','business')
           AND user_profiles.japa_stage IN ('considering','planning','preparing','applied','approved','traveled','returned') THEN user_profiles.japa_stage
                ELSE NULL
            END),
            'source', to_jsonb(@source::text),
            'set_at', to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
        )
    );

-- name: SetJapaStagePublic :execrows
UPDATE user_profiles
SET japa_stage_is_public = @is_public
WHERE user_id = @user_id;

-- name: ListJapaStageDirectory :many
SELECT up.user_id, u.username, up.display_name, up.avatar_url,
       up.japa_stage, up.japa_intent, up.japa_stage_dest_space_id,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       up.japa_stage_updated_at,
       up.bio, up.profession, up.interests, u.verified, u.verification_type, up.cover_url,
       CAST(CASE WHEN COALESCE(ups.show_online_status, true) THEN u.last_login_at END AS timestamptz) AS last_active_at,
       am.storage_bucket AS avatar_media_bucket, am.storage_path AS avatar_media_path
FROM user_profiles up
JOIN users u ON u.id = up.user_id
LEFT JOIN spaces ds ON ds.id = up.japa_stage_dest_space_id
LEFT JOIN user_privacy_settings ups ON ups.user_id = up.user_id
LEFT JOIN media am ON am.id = up.avatar_media_id AND am.deleted_at IS NULL
WHERE up.japa_stage_is_public = true
  AND NOT EXISTS (SELECT 1 FROM user_privacy_settings pv WHERE pv.user_id = u.id AND pv.profile_visibility <> 'public')
  AND (@stage::text = '' OR up.japa_stage = @stage)
  AND (@intent::text = '' OR up.japa_intent = @intent)
  AND (up.japa_stage IS NOT NULL OR @stage::text <> '' OR @intent::text <> '')
  AND (@dest_space_id::uuid IS NULL OR up.japa_stage_dest_space_id = @dest_space_id)
  AND (@gender::text = '' OR LOWER(up.gender) = @gender)
  AND (@needle::text = '' OR
       (u.username ILIKE @needle ESCAPE '\' OR up.display_name ILIKE @needle ESCAPE '\' OR up.profession ILIKE @needle ESCAPE '\' OR EXISTS (SELECT 1 FROM unnest(up.interests) i WHERE i ILIKE @needle ESCAPE '\')))
ORDER BY CASE WHEN @sort_key::text = 'name' THEN up.display_name END ASC NULLS LAST,
         CASE WHEN @sort_key::text = 'name' THEN u.username END ASC,
         CASE WHEN @sort_key::text = 'stage_updated' THEN up.japa_stage_updated_at END DESC NULLS LAST,
         CASE WHEN @sort_key::text NOT IN ('name', 'stage_updated') AND COALESCE(ups.show_online_status, true) THEN u.last_login_at END DESC NULLS LAST,
         up.user_id
LIMIT @limit_rows OFFSET @offset_rows;

-- name: CountJapaStageDirectory :one
SELECT COUNT(*)
FROM user_profiles up
JOIN users u ON u.id = up.user_id
WHERE up.japa_stage_is_public = true
  AND NOT EXISTS (SELECT 1 FROM user_privacy_settings pv WHERE pv.user_id = u.id AND pv.profile_visibility <> 'public')
  AND (@stage::text = '' OR up.japa_stage = @stage)
  AND (@intent::text = '' OR up.japa_intent = @intent)
  AND (up.japa_stage IS NOT NULL OR @stage::text <> '' OR @intent::text <> '')
  AND (@dest_space_id::uuid IS NULL OR up.japa_stage_dest_space_id = @dest_space_id)
  AND (@gender::text = '' OR LOWER(up.gender) = @gender)
  AND (@needle::text = '' OR
       (u.username ILIKE @needle ESCAPE '\' OR up.display_name ILIKE @needle ESCAPE '\' OR up.profession ILIKE @needle ESCAPE '\' OR EXISTS (SELECT 1 FROM unnest(up.interests) i WHERE i ILIKE @needle ESCAPE '\')));

-- name: JapaStageCounts :many
SELECT up.japa_stage, COUNT(*)
FROM user_profiles up
WHERE up.japa_stage_is_public = true
  AND up.japa_stage IS NOT NULL
  AND (@intent::text = '' OR up.japa_intent = @intent)
GROUP BY up.japa_stage;

-- name: JapaStageTopDestinations :many
SELECT ds.id, ds.name, ds.geo_code, COUNT(*) AS members
FROM user_profiles up
JOIN spaces ds ON ds.id = up.japa_stage_dest_space_id
WHERE up.japa_stage_is_public = true
  AND up.japa_stage IS NOT NULL
GROUP BY ds.id, ds.name, ds.geo_code
ORDER BY members DESC, ds.name
LIMIT @limit_rows;

-- name: IsUserBlockedEitherWay :one
SELECT EXISTS(SELECT 1 FROM user_blocks
 WHERE (blocker_id = @a AND blocked_id = @b) OR (blocker_id = @b AND blocked_id = @a));
