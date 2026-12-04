BEGIN;

UPDATE public.spaces
SET joining_perm = 'open'
WHERE slug = 'community-threads';

COMMIT;
