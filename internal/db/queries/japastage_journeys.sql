-- user_journeys queries (§87, ADR-136 Concurrent Journeys).
-- The patch arms resolve submitted-value-wins over Clear* flags inside
-- static SQL; typed-empty inputs are converted Go-side with the same
-- uuidOrNil/dateOrNil degradation the create path already used.

-- name: ListUserJourneys :many
SELECT j.id, j.user_id, j.intent, j.stage, j.destination_space_id,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       j.label, j.travel_start, j.travel_end, j.status, j.is_public,
       j.history, j.created_at, j.updated_at
FROM user_journeys j
LEFT JOIN spaces ds ON ds.id = j.destination_space_id
WHERE j.user_id = @user_id AND j.deleted_at IS NULL
ORDER BY j.updated_at DESC, j.id;

-- name: GetUserJourney :one
SELECT j.id, j.user_id, j.intent, j.stage, j.destination_space_id,
       ds.name AS dest_space_name, ds.geo_code AS dest_space_code,
       j.label, j.travel_start, j.travel_end, j.status, j.is_public,
       j.history, j.created_at, j.updated_at
FROM user_journeys j
LEFT JOIN spaces ds ON ds.id = j.destination_space_id
WHERE j.id = @journey_id AND j.user_id = @user_id AND j.deleted_at IS NULL
LIMIT 1;

-- name: CountLiveUserJourneys :one
SELECT COUNT(*) FROM user_journeys WHERE user_id = @user_id AND deleted_at IS NULL AND status IN ('planned','active');

-- name: CreateUserJourney :one
INSERT INTO user_journeys (user_id, intent, stage, destination_space_id, label, travel_start, travel_end, status, is_public, history)
VALUES (
    @user_id, @intent, @stage, @destination_space_id, NULLIF(BTRIM(@label::text), ''), @travel_start, @travel_end, @status, COALESCE(sqlc.narg(is_public)::bool, false),
    jsonb_build_array(
        jsonb_build_object(
            'intent', to_jsonb(@intent::text),
            'stage', to_jsonb(@stage::text),
            'source', to_jsonb('journey_ui'::text),
            'set_at', to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
        )
    )
)
RETURNING id, user_id, intent, stage, destination_space_id, label,
          travel_start, travel_end, status, is_public, history,
          created_at, updated_at;

-- name: UpdateUserJourney :one
UPDATE user_journeys SET
    intent = @intent,
    stage = @stage,
    destination_space_id = CASE
        WHEN @patch_dest_space_id::uuid IS NOT NULL THEN @patch_dest_space_id
        WHEN @clear_dest::bool THEN NULL
        ELSE destination_space_id
    END,
    label = CASE
        WHEN NULLIF(BTRIM(@patch_label::text), '') IS NOT NULL THEN BTRIM(@patch_label::text)
        WHEN @clear_label::bool THEN NULL
        ELSE label
    END,
    travel_start = CASE
        WHEN @patch_travel_start::date IS NOT NULL THEN @patch_travel_start
        WHEN @clear_window::bool THEN NULL
        ELSE travel_start
    END,
    travel_end = CASE
        WHEN @patch_travel_end::date IS NOT NULL THEN @patch_travel_end
        WHEN @clear_window::bool THEN NULL
        ELSE travel_end
    END,
    status = COALESCE(NULLIF(@patch_status::text, ''), status),
    is_public = COALESCE(sqlc.narg(patch_is_public)::bool, is_public),
    updated_at = now(),
    history = CASE
        WHEN @record_history::bool THEN history || jsonb_build_array(
            jsonb_build_object(
                'intent', to_jsonb(@intent::text),
                'stage', to_jsonb(@stage::text),
                'status', to_jsonb(COALESCE(NULLIF(@patch_status::text, ''), status)),
                'dest_space_id', to_jsonb(@effective_dest_space_id::uuid),
                'source', to_jsonb('journey_ui'::text),
                'set_at', to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
            )
        )
        ELSE history
    END
WHERE id = @journey_id AND user_id = @user_id AND deleted_at IS NULL
RETURNING id, user_id, intent, stage, destination_space_id, label,
          travel_start, travel_end, status, is_public, history,
          created_at, updated_at;

-- name: DeleteUserJourney :execrows
UPDATE user_journeys SET deleted_at = now(), updated_at = now() WHERE id = @journey_id AND user_id = @user_id AND deleted_at IS NULL;
