-- §79: repair story projection drift. contents.target_country/source_country
-- are the canonical journey columns; field_values and story_meta are
-- projections of the same logical values. Prefer the columns when they
-- resolve, then field_values, then the existing meta row.
WITH repaired AS (
  SELECT
    c.id,
    c.field_values,
    COALESCE(dst_col.id, dst_field.id, sm.destination_space_id) AS destination_space_id,
    COALESCE(src_col.id, src_field.id, sm.origin_space_id) AS origin_space_id
  FROM contents c
  LEFT JOIN story_meta sm ON sm.content_id = c.id
  LEFT JOIN LATERAL (
    SELECT s.id, s.geo_code
    FROM spaces s
    WHERE s.level = 'country'
      AND s.status = 'active'
      AND s.deleted_at IS NULL
      AND c.target_country IS NOT NULL
      AND (upper(s.geo_code) = upper(c.target_country) OR lower(s.name) = lower(c.target_country))
    LIMIT 1
  ) dst_col ON true
  LEFT JOIN LATERAL (
    SELECT s.id, s.geo_code
    FROM spaces s
    WHERE s.level = 'country'
      AND s.status = 'active'
      AND s.deleted_at IS NULL
      AND NULLIF(c.field_values ->> 'destination_country', '') IS NOT NULL
      AND (
        upper(s.geo_code) = upper(c.field_values ->> 'destination_country')
        OR lower(s.name) = lower(c.field_values ->> 'destination_country')
      )
    LIMIT 1
  ) dst_field ON true
  LEFT JOIN LATERAL (
    SELECT s.id, s.geo_code
    FROM spaces s
    WHERE s.level = 'country'
      AND s.status = 'active'
      AND s.deleted_at IS NULL
      AND c.source_country IS NOT NULL
      AND (upper(s.geo_code) = upper(c.source_country) OR lower(s.name) = lower(c.source_country))
    LIMIT 1
  ) src_col ON true
  LEFT JOIN LATERAL (
    SELECT s.id, s.geo_code
    FROM spaces s
    WHERE s.level = 'country'
      AND s.status = 'active'
      AND s.deleted_at IS NULL
      AND NULLIF(c.field_values ->> 'origin_country', '') IS NOT NULL
      AND (
        upper(s.geo_code) = upper(c.field_values ->> 'origin_country')
        OR lower(s.name) = lower(c.field_values ->> 'origin_country')
      )
    LIMIT 1
  ) src_field ON true
  WHERE c.content_type = 'story'
    AND c.deleted_at IS NULL
)
UPDATE contents c
SET field_values = CASE
  WHEN os.geo_code IS NULL THEN with_dest.destination - 'origin_country'
  ELSE jsonb_set(with_dest.destination, '{origin_country}', to_jsonb(os.geo_code), true)
END,
  target_country = ds.geo_code,
  source_country = os.geo_code
FROM repaired r
JOIN spaces ds ON ds.id = r.destination_space_id
LEFT JOIN spaces os ON os.id = r.origin_space_id
CROSS JOIN LATERAL (
  SELECT jsonb_set(COALESCE(r.field_values, '{}'::jsonb), '{destination_country}', to_jsonb(ds.geo_code), true) AS destination
) with_dest
WHERE c.id = r.id;

-- Apply the same canonical resolution back to existing wall projections.
-- Without this statement a stale story_meta row could win future reads even
-- after field_values was repaired.
WITH repaired AS (
  SELECT
    c.id,
    COALESCE(dst_col.id, dst_field.id, sm.destination_space_id) AS destination_space_id,
    COALESCE(src_col.id, src_field.id, sm.origin_space_id) AS origin_space_id
  FROM contents c
  JOIN story_meta sm ON sm.content_id = c.id
  LEFT JOIN LATERAL (
    SELECT s.id FROM spaces s
    WHERE s.level = 'country' AND s.status = 'active' AND s.deleted_at IS NULL
      AND c.target_country IS NOT NULL
      AND (upper(s.geo_code) = upper(c.target_country) OR lower(s.name) = lower(c.target_country))
    LIMIT 1
  ) dst_col ON true
  LEFT JOIN LATERAL (
    SELECT s.id FROM spaces s
    WHERE s.level = 'country' AND s.status = 'active' AND s.deleted_at IS NULL
      AND NULLIF(c.field_values ->> 'destination_country', '') IS NOT NULL
      AND (upper(s.geo_code) = upper(c.field_values ->> 'destination_country')
        OR lower(s.name) = lower(c.field_values ->> 'destination_country'))
    LIMIT 1
  ) dst_field ON true
  LEFT JOIN LATERAL (
    SELECT s.id FROM spaces s
    WHERE s.level = 'country' AND s.status = 'active' AND s.deleted_at IS NULL
      AND c.source_country IS NOT NULL
      AND (upper(s.geo_code) = upper(c.source_country) OR lower(s.name) = lower(c.source_country))
    LIMIT 1
  ) src_col ON true
  LEFT JOIN LATERAL (
    SELECT s.id FROM spaces s
    WHERE s.level = 'country' AND s.status = 'active' AND s.deleted_at IS NULL
      AND NULLIF(c.field_values ->> 'origin_country', '') IS NOT NULL
      AND (upper(s.geo_code) = upper(c.field_values ->> 'origin_country')
        OR lower(s.name) = lower(c.field_values ->> 'origin_country'))
    LIMIT 1
  ) src_field ON true
  WHERE c.content_type = 'story'
    AND c.deleted_at IS NULL
)
UPDATE story_meta sm
SET destination_space_id = r.destination_space_id,
    origin_space_id = r.origin_space_id,
    updated_at = now()
FROM repaired r
WHERE sm.content_id = r.id
  AND r.destination_space_id IS NOT NULL
  AND (
    sm.destination_space_id IS DISTINCT FROM r.destination_space_id
    OR sm.origin_space_id IS DISTINCT FROM r.origin_space_id
  );

-- Rebuild legacy most_useful_resource repeaters from canonical story_meta text.
-- 001241 produced a simplified one-item shape; this preserves semicolon-separated
-- entries and the Name — Link / bare-URL / bare-text semantics used by the Go sync.
WITH resource_parts AS (
  SELECT
    sm.content_id,
    ordinality,
    btrim(part) AS part
  FROM story_meta sm
  JOIN contents c ON c.id = sm.content_id AND c.content_type = 'story' AND c.deleted_at IS NULL
  CROSS JOIN LATERAL regexp_split_to_table(sm.most_useful_resource, ';\s*') WITH ORDINALITY AS part
  WHERE NULLIF(btrim(sm.most_useful_resource), '') IS NOT NULL
), resources AS (
  SELECT
    content_id,
    jsonb_agg(
      CASE
        WHEN position(' — ' in part) > 0 THEN jsonb_build_object(
          'name', btrim(split_part(part, ' — ', 1)),
          'link', btrim(substring(part from position(' — ' in part) + 3))
        )
        WHEN part ~* '^https?://' THEN jsonb_build_object('link', part)
        ELSE jsonb_build_object('name', part)
      END
      ORDER BY ordinality
    ) AS items
  FROM resource_parts
  WHERE part <> ''
  GROUP BY content_id
)
UPDATE contents c
SET field_values = jsonb_set(COALESCE(c.field_values, '{}'::jsonb), '{most_useful_resource}', r.items, true)
FROM resources r
WHERE c.id = r.content_id
  AND COALESCE(c.field_values -> 'most_useful_resource', 'null'::jsonb) IS DISTINCT FROM r.items;

-- Heal rows missing their wall projection when a destination can be resolved.
-- Optional structured values are copied from field_values where present.
WITH resolved AS (
  SELECT
    c.id,
    c.field_values AS fv,
    COALESCE(dst_col.id, dst_field.id) AS destination_space_id,
    COALESCE(src_col.id, src_field.id) AS origin_space_id
  FROM contents c
  LEFT JOIN story_meta sm ON sm.content_id = c.id
  LEFT JOIN LATERAL (
    SELECT s.id FROM spaces s
    WHERE s.level = 'country' AND s.status = 'active' AND s.deleted_at IS NULL
      AND c.target_country IS NOT NULL
      AND (upper(s.geo_code) = upper(c.target_country) OR lower(s.name) = lower(c.target_country))
    LIMIT 1
  ) dst_col ON true
  LEFT JOIN LATERAL (
    SELECT s.id FROM spaces s
    WHERE s.level = 'country' AND s.status = 'active' AND s.deleted_at IS NULL
      AND NULLIF(c.field_values ->> 'destination_country', '') IS NOT NULL
      AND (upper(s.geo_code) = upper(c.field_values ->> 'destination_country')
        OR lower(s.name) = lower(c.field_values ->> 'destination_country'))
    LIMIT 1
  ) dst_field ON true
  LEFT JOIN LATERAL (
    SELECT s.id FROM spaces s
    WHERE s.level = 'country' AND s.status = 'active' AND s.deleted_at IS NULL
      AND c.source_country IS NOT NULL
      AND (upper(s.geo_code) = upper(c.source_country) OR lower(s.name) = lower(c.source_country))
    LIMIT 1
  ) src_col ON true
  LEFT JOIN LATERAL (
    SELECT s.id FROM spaces s
    WHERE s.level = 'country' AND s.status = 'active' AND s.deleted_at IS NULL
      AND NULLIF(c.field_values ->> 'origin_country', '') IS NOT NULL
      AND (upper(s.geo_code) = upper(c.field_values ->> 'origin_country')
        OR lower(s.name) = lower(c.field_values ->> 'origin_country'))
    LIMIT 1
  ) src_field ON true
  WHERE c.content_type = 'story'
    AND c.deleted_at IS NULL
    AND sm.content_id IS NULL
)
INSERT INTO story_meta (
  content_id, origin_space_id, destination_space_id, relocation_year,
  visa_category, profession, biggest_challenge, most_useful_resource, best_advice
)
SELECT
  r.id,
  r.origin_space_id,
  r.destination_space_id,
  CASE
    WHEN jsonb_typeof(r.fv -> 'relocation_year') = 'number'
      AND floor((r.fv ->> 'relocation_year')::numeric) = (r.fv ->> 'relocation_year')::numeric
      AND (r.fv ->> 'relocation_year')::int BETWEEN 1900 AND EXTRACT(YEAR FROM now())::int
      THEN (r.fv ->> 'relocation_year')::smallint
    WHEN jsonb_typeof(r.fv -> 'relocation_year') = 'string'
      AND r.fv ->> 'relocation_year' ~ '^[0-9]{4}$'
      AND (r.fv ->> 'relocation_year')::int BETWEEN 1900 AND EXTRACT(YEAR FROM now())::int
      THEN (r.fv ->> 'relocation_year')::smallint
  END,
  CASE WHEN jsonb_typeof(r.fv -> 'visa_category') = 'string' THEN NULLIF(r.fv ->> 'visa_category', '') END,
  CASE WHEN jsonb_typeof(r.fv -> 'profession') = 'string' THEN NULLIF(r.fv ->> 'profession', '') END,
  CASE WHEN jsonb_typeof(r.fv -> 'biggest_challenge') = 'string' THEN NULLIF(r.fv ->> 'biggest_challenge', '') END,
  CASE
    WHEN jsonb_typeof(r.fv -> 'most_useful_resource') = 'string' THEN NULLIF(r.fv ->> 'most_useful_resource', '')
    WHEN jsonb_typeof(r.fv -> 'most_useful_resource') = 'array' THEN NULLIF((
      SELECT string_agg(
        CASE
          WHEN jsonb_typeof(item.value) = 'object' THEN concat_ws(' — ', NULLIF(item.value ->> 'name', ''), NULLIF(item.value ->> 'link', ''))
          WHEN jsonb_typeof(item.value) = 'string' THEN item.value #>> '{}'
        END,
        '; '
      )
      FROM jsonb_array_elements(r.fv -> 'most_useful_resource') AS item(value)
    ), '')
  END,
  CASE WHEN jsonb_typeof(r.fv -> 'best_advice') = 'string' THEN NULLIF(r.fv ->> 'best_advice', '') END
FROM resolved r
WHERE r.destination_space_id IS NOT NULL
ON CONFLICT (content_id) DO NOTHING;

-- §79 documents story moderation as an admin capability. The archived seed
-- comment already intended this, but only super_admin was actually granted.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM user_roles r, permissions p
WHERE r.slug = 'admin-group-role'
  AND p.key IN ('story.edit_any', 'story.delete_any', 'story.verify')
ON CONFLICT DO NOTHING;
