-- +migrate Up
-- §80 Topics amendment: TTL for the cached /wiki/topics payload (Valkey key
-- jc:wiki:topics). 0 disables the cache (no read, no write).
INSERT INTO system_settings (key, value)
VALUES ('wiki.topics_cache_ttl_seconds', '300')
ON CONFLICT (key) DO NOTHING;
