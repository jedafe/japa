UPDATE intel_sources
SET source_license = NULL,
    updated_at = now()
WHERE slug = 'user-oneshot-submissions'
  AND source_license = 'user-submitted';
