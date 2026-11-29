-- 001248_step_identity_for_pathway_steps.down.sql
-- Drops the locator columns. The step_id metadata inside the JSONB arrays
-- is additive and harmless — stripping it is impossible without knowing
-- which elements had ids before the backfill, so the arrays keep their ids.
ALTER TABLE public.attestation_community_updates
    DROP COLUMN IF EXISTS step_id;

ALTER TABLE public.eca_community_updates
    DROP COLUMN IF EXISTS step_id;
