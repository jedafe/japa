-- 001309_agent_operation_idempotency.up.sql
-- Executor-level write idempotency for agent tool calls (§103
-- "Executor-Level Write Idempotency"). Keyed per (user, tool, client
-- operation id) so MCP clients and publishing skills can retry timed-out
-- writes without duplicating side effects.

BEGIN;

CREATE TABLE IF NOT EXISTS public.agent_operation_idempotency (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id             uuid NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    tool_name           text NOT NULL,
    client_operation_id text NOT NULL,
    request_hash        text NOT NULL,
    status              text NOT NULL DEFAULT 'in_progress',
    response_content    jsonb,
    response_metadata   jsonb,
    created_at          timestamptz NOT NULL DEFAULT now(),
    completed_at        timestamptz,
    CONSTRAINT agent_operation_idempotency_unique
        UNIQUE (user_id, tool_name, client_operation_id)
);

CREATE INDEX IF NOT EXISTS idx_agent_op_idem_user
    ON public.agent_operation_idempotency (user_id, created_at DESC);

COMMIT;
