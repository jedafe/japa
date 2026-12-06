-- 001301_escrow_execution_states.down.sql

BEGIN;

-- Rows still awaiting execution cannot downgrade cleanly to the old enum;
-- park them in their terminal-authorized shape only for rollback purposes.
UPDATE public.service_escrows SET state = 'funded' WHERE state IN ('release_pending', 'refund_pending');

ALTER TABLE public.service_escrows DROP CONSTRAINT service_escrows_state_check;
ALTER TABLE public.service_escrows ADD CONSTRAINT service_escrows_state_check
    CHECK ((state = ANY (ARRAY['funding'::text, 'funded'::text, 'released'::text, 'refunded'::text, 'disputed'::text])));

COMMIT;
