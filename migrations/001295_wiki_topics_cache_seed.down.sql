-- +migrate Down
DELETE FROM system_settings WHERE key = 'wiki.topics_cache_ttl_seconds';
