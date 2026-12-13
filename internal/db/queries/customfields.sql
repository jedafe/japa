
-- name: CountContentsByGuideCategory :one
SELECT COUNT(*) FROM contents WHERE guide_category = @guide_category AND deleted_at IS NULL;

-- name: UpsertGuidepropMirror :exec
-- The cfv provenance mirror upsert — text scalars land in value_text,
-- arrays in value_json, clears null every slot.
INSERT INTO custom_field_values (
    field_id, entity_type, entity_id, value_text, value_bool, value_json, source, created_at, updated_at
) VALUES (@field_id, @entity_type, @entity_id, @value_text, @value_bool, @value_json, @source, now(), now())
ON CONFLICT (field_id, entity_type, entity_id) DO UPDATE
SET value_text = EXCLUDED.value_text,
    value_number = NULL,
    value_bool = EXCLUDED.value_bool,
    value_date = NULL,
    value_json = EXCLUDED.value_json,
    source = EXCLUDED.source,
    updated_at = now();

-- name: UpsertGuidepropMirrorProtected :execrows
-- Protection enforced atomically: the conflict update only lands when the
-- existing row's provenance is overwritable. The vocabulary complement
-- arrives as a slice — IN-list and ANY-array are value-identical for text.
INSERT INTO custom_field_values (
    field_id, entity_type, entity_id, value_text, value_bool, value_json, source, created_at, updated_at
) VALUES (@field_id, @entity_type, @entity_id, @value_text, @value_bool, @value_json, @source, now(), now())
ON CONFLICT (field_id, entity_type, entity_id) DO UPDATE
SET value_text = EXCLUDED.value_text,
    value_number = NULL,
    value_bool = EXCLUDED.value_bool,
    value_date = NULL,
    value_json = EXCLUDED.value_json,
    source = EXCLUDED.source,
    updated_at = now()
WHERE custom_field_values.source IS NULL
   OR custom_field_values.source = ANY(@overwritable_sources::text[]);

-- name: GetGuidepropMirrorValues :one
SELECT value_text, value_bool, value_json FROM custom_field_values WHERE field_id = @field_id AND entity_type = @entity_type AND entity_id = @entity_id;

-- name: GetCustomFieldIDForKey :one
SELECT f.id FROM custom_fields f JOIN custom_field_groups g ON g.id = f.group_id WHERE g.slug = @group_slug AND f.key = @field_key;
