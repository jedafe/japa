UPDATE custom_fields
SET is_required = false
WHERE key = 'destination_country'
  AND group_id IN (SELECT id FROM custom_field_groups WHERE slug = 'story_fields');
