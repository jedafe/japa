-- 001302_service_escrow_full_mode.up.sql
-- §128/ADR-140 lifts the §111 `full` purchase-mode deferral when the
-- service-escrow feature is enabled. Admit the mode at the schema layer;
-- application logic keeps it gated by feature.escrow_services.

BEGIN;

ALTER TABLE public.service_listing_meta DROP CONSTRAINT IF EXISTS service_listing_meta_purchase_mode_check;
ALTER TABLE public.service_listing_meta ADD CONSTRAINT service_listing_meta_purchase_mode_check
    CHECK ((purchase_mode = ANY (ARRAY['inquiry'::text, 'external'::text, 'paid'::text, 'full'::text])));

COMMIT;
