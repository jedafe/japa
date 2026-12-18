BEGIN;

DELETE FROM public.notification_types WHERE key = 'tip.refunded';

COMMIT;
