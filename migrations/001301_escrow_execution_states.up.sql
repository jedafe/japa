-- 001301_escrow_execution_states.up.sql
-- §128.5: separate escrow outcome authorization from chain execution.
-- release_pending/refund_pending mean a party/arbiter authorization exists
-- but the Squads transaction has not been proven; released/refunded are
-- terminal only once an executed signature is reported or mirrored.

BEGIN;

ALTER TABLE public.service_escrows DROP CONSTRAINT service_escrows_state_check;
ALTER TABLE public.service_escrows ADD CONSTRAINT service_escrows_state_check
    CHECK ((state = ANY (ARRAY['funding'::text, 'funded'::text, 'release_pending'::text, 'refund_pending'::text, 'released'::text, 'refunded'::text, 'disputed'::text])));

COMMIT;
