-- §79 Community Story Wall: destination_country is structural. Stories
-- without it cannot create story_meta.destination_space_id (NOT NULL) and
-- silently never appear on the wall, so the composer field is required.
UPDATE custom_fields
SET is_required = true
WHERE key = 'destination_country'
  AND group_id IN (SELECT id FROM custom_field_groups WHERE slug = 'story_fields');

-- Converge existing standalone-API stories onto the composer's field_values
-- projection. Defaults are placed on the left of || so any already-authored
-- field_values keys win; jsonb_strip_nulls omits optional empty metadata.
UPDATE contents c
SET field_values = jsonb_strip_nulls(jsonb_build_object(
    'origin_country', os.geo_code,
    'destination_country', ds.geo_code,
    'relocation_year', sm.relocation_year,
    'visa_category', NULLIF(sm.visa_category, ''),
    'profession', NULLIF(sm.profession, ''),
    'biggest_challenge', NULLIF(sm.biggest_challenge, ''),
    'most_useful_resource', CASE
      WHEN NULLIF(sm.most_useful_resource, '') IS NULL THEN NULL
      WHEN position(' — ' in sm.most_useful_resource) > 0 THEN jsonb_build_array(jsonb_build_object(
        'name', split_part(sm.most_useful_resource, ' — ', 1),
        'link', split_part(sm.most_useful_resource, ' — ', 2)
      ))
      ELSE jsonb_build_array(jsonb_build_object('name', sm.most_useful_resource))
    END,
    'best_advice', NULLIF(sm.best_advice, '')
  )) || COALESCE(c.field_values, '{}'::jsonb)
FROM story_meta sm
JOIN spaces ds ON ds.id = sm.destination_space_id
LEFT JOIN spaces os ON os.id = sm.origin_space_id
WHERE c.id = sm.content_id
  AND c.content_type = 'story';
