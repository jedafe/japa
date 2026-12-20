-- Best-effort reversal: removes only channels matching the exact backfill
-- shape (origin 'admin', label 'Default', empty entity_types — the shape no
-- other flow produces: probe-materialized channels carry origin 'probe' and
-- admin-UI channels carry explicit entity types). A channel that has since
-- been edited by an operator is indistinguishable intent-wise; in practice
-- the runbook never downs data repairs.
DELETE FROM public.intel_source_channels
WHERE origin = 'admin'
  AND label = 'Default'
  AND entity_types = '{}'::text[]
  AND relevance_topics = '{}'::text[]
  AND relevance_url_patterns = '{}'::text[];
