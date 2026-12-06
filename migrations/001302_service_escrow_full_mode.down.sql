-- 001302_service_escrow_full_mode.down.sql

BEGIN;

UPDATE public.service_listing_meta SET purchase_mode = 'paid' WHERE purchase_mode = 'full';

ALTER TABLE public.service_listing_meta DROP CONSTRAINT IF EXISTS service_listing_meta_purchase_mode_check;
ALTER TABLE public.service_listing_meta ADD CONSTRAINT service_listing_meta_purchase_mode_check
    CHECK ((purchase_mode = ANY (ARRAY['inquiry'::text, 'external'::text, 'paid'::text])));

COMMIT;
