-- Reverse 001287_wiki_settings_seeds: remove the three seeded keys. Any admin
-- customization of these keys is intentionally discarded on rollback (same
-- convention as 000751/000760 settings seed downs).

BEGIN;

DELETE FROM system_settings
WHERE key IN (
    'wiki.directory_default_limit',
    'wiki.suggest.max_ops_per_revision',
    'wiki.entity_index_cache_ttl_seconds'
);

COMMIT;
