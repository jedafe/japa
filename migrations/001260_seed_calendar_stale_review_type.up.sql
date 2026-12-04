-- Section 86 Staleness Management: when the nightly calendar:staleness_check
-- task flips recurring entries to 'unverified', admins holding calendar.review
-- must be notified to re-verify them ("entry status → unverified, admin
-- notified to re-verify"). The notifications table has a FK to
-- notification_types(key), so the type must be seeded before the fan-out
-- can insert rows.
-- Ref: japaconnect-engineering/sections/86-community-calendar.md (Staleness Management)

INSERT INTO notification_types (key, label, description, default_in_app, default_email, default_push) VALUES
    ('calendar_stale_review', 'Calendar Entry Needs Re-verification',
     'A recurring calendar entry has passed its staleness check date and needs re-verification',
     true, false, false)
ON CONFLICT (key) DO NOTHING;
