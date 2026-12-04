-- 001263 down — remove the seeded appeal resolution email template.
DELETE FROM email_templates WHERE slug = 'appeal_resolved';
