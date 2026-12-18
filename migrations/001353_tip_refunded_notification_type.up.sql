-- §125 donations/tips: tip.refunded notification type.
-- Clawback/refund notices must not reuse tip.received — the ADR-055
-- notification-specific template mapping renders tip.received in the
-- celebratory support-received shell, which is the wrong message for a
-- reversal. tip.refunded is unmapped and renders through the generic
-- branded `notification` email template.
BEGIN;

INSERT INTO public.notification_types (key, label, description, enabled, default_in_app, default_email, default_push, category)
VALUES ('tip.refunded', 'Tip Refunded', 'A tip you received was refunded', true, true, true, false, 'billing')
ON CONFLICT (key) DO NOTHING;

COMMIT;
