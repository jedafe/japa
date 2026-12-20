-- intel_source_channels: legacy-source backfill (the missing intel-channels
-- Phase 1 data migration).
--
-- The channels refactor moved crawl scheduling from sources to channels but
-- never backfilled channels for pre-existing sources: the baseline seed only
-- embeds constant rows, and edited-after-applied seeds never reach databases
-- bootstrapped earlier. The result in production was total pipeline silence
-- from the refactor date — the scheduler enqueues per due CHANNEL, and with
-- zero channel rows nothing was ever due. The design anticipated this repair
-- (worker comments reference "the backfilled 'admin' row"; extraction
-- resolution notes backfilled channels carry entity_types='{}' and fall back
-- to source-level resolution) — this migration is that repair.
--
-- Shape mirrors the September working state visible in the seed snapshot:
-- one 'Default' channel per source, entry_url = source url, crawl_method and
-- enabled mirrored from the source, entity_types empty (source-category
-- fallback resolves extraction types downstream), frequency clamped to the
-- materialize fallback's floor (<=0 means continuous in the due query — the
-- fallback clamp is 1440).
--
-- Scope exclusions:
--   - status='proposed' rows: unapproved proposals belong to the
--     approval→probe_verify→materialize lifecycle, which produces verified
--     channels with real probe data — bypassing that here would defeat it.
--   - source_type IN ('system','video_channel'): registry-internal inbound
--     rows and video subscriptions owned by video:sync_channels.
--
-- Idempotent by construction: sources that already carry at least one
-- channel are skipped, so re-running (manual application ahead of the
-- deploy, or the deploy replaying it) converges to zero writes.

INSERT INTO public.intel_source_channels
    (source_id, label, entry_url, crawl_method, crawl_frequency_mins, enabled, origin)
SELECT
    s.id,
    'Default',
    s.source_url,
    s.crawl_method,
    CASE WHEN s.crawl_frequency_mins <= 0 THEN 1440 ELSE s.crawl_frequency_mins END,
    s.enabled,
    'admin'
FROM public.intel_sources s
WHERE s.status <> 'proposed'
  AND s.source_type NOT IN ('system', 'video_channel')
  AND s.source_url IS NOT NULL
  AND s.source_url <> ''
  AND NOT EXISTS (
      SELECT 1 FROM public.intel_source_channels c WHERE c.source_id = s.id
  );
