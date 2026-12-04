DELETE FROM notifications WHERE notification_type = 'calendar_stale_review';
DELETE FROM notification_types WHERE key = 'calendar_stale_review';
