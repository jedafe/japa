-- 001287_wiki_settings_seeds.up.sql
-- §80 wiki settings keys that are cataloged and read in code but were never
-- seeded. Code falls back via GetIntOr when absent; the seeds make the keys
-- admin-editable in Control → Settings (system-settings-catalog convention:
-- keys with defaults are seeded — same pattern as 000751/000760).
--
--   wiki.directory_default_limit        — directory-mode child cap (service_hierarchy.go)
--   wiki.suggest.max_ops_per_revision   — structured ops cap per suggest submission (service_fields.go)
--   wiki.entity_index_cache_ttl_seconds — /wiki/e index Valkey TTL (entity_directory.go)
--
-- Ref: japaconnect-engineering/sections/80-destination-wiki.md
--      japaconnect-engineering/conventions/system-settings-catalog.md

BEGIN;

INSERT INTO system_settings (key, value) VALUES
    ('wiki.directory_default_limit',        to_jsonb(200)),
    ('wiki.suggest.max_ops_per_revision',   to_jsonb(50)),
    ('wiki.entity_index_cache_ttl_seconds', to_jsonb(300))
ON CONFLICT (key) DO NOTHING;

COMMIT;
