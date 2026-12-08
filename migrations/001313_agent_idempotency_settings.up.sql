-- 001313_agent_idempotency_settings.up.sql
-- Settings keys backing the §103 idempotency reclamation design:
-- agent.idempotency_stale_minutes gates inline stale-row reclamation in
-- TryStartOperation; agent.idempotency_retention_days gates the weekly
-- maintenance:prune_agent_idempotency retention sweep.

BEGIN;

INSERT INTO public.system_settings (key, value, is_public, created_at, updated_at)
VALUES
    ('agent.idempotency_stale_minutes', '15'::jsonb, false, now(), now()),
    ('agent.idempotency_retention_days', '30'::jsonb, false, now(), now())
ON CONFLICT (key) DO NOTHING;

COMMIT;
