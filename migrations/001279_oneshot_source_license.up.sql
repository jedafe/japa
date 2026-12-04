-- Mark the lazily created shared oneshot aggregate as user-submitted rather
-- than license-unknown. The row is not the content owner; this marker lets
-- the tier-5 license preflight admit explicit user-submitted URLs for
-- metadata/structured extraction instead of disabling every oneshot channel.
UPDATE intel_sources
SET source_license = 'user-submitted',
    updated_at = now()
WHERE slug = 'user-oneshot-submissions'
  AND source_license IS NULL;
