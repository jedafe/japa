BEGIN;

ALTER TABLE public.agent_operation_idempotency
	DROP CONSTRAINT IF EXISTS agent_operation_idempotency_opid_length;

ALTER TABLE public.agent_operation_idempotency
	ALTER COLUMN response_content TYPE jsonb
	USING response_content::jsonb;

COMMIT;
