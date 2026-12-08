BEGIN;
DELETE FROM public.ai_tools WHERE name IN ('publishing.preflight', 'publishing.verify');
COMMIT;
