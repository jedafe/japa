BEGIN;
DELETE FROM public.system_settings WHERE key IN ('agent.idempotency_stale_minutes', 'agent.idempotency_retention_days');
COMMIT;
