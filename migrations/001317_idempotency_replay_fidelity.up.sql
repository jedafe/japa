-- 001317_idempotency_replay_fidelity.up.sql
-- 1. response_content becomes text so idempotent replays are
--    byte-identical to the original response. jsonb normalizes
--    whitespace and key order, and rejects non-JSON handler output —
--    both wrong for a verbatim-replay cache. Existing rows convert to
--    their normalized text form, which is semantically identical.
-- 2. client_operation_id bounded at 128 chars, matching the executor's
--    validation ceiling.

BEGIN;

ALTER TABLE public.agent_operation_idempotency
	ALTER COLUMN response_content TYPE text
	USING response_content::text;

ALTER TABLE public.agent_operation_idempotency
	ADD CONSTRAINT agent_operation_idempotency_opid_length
	CHECK (char_length(client_operation_id) BETWEEN 1 AND 128) NOT VALID;

ALTER TABLE public.agent_operation_idempotency
	VALIDATE CONSTRAINT agent_operation_idempotency_opid_length;

COMMIT;
