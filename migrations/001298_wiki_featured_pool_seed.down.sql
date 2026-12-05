-- +migrate Down
DELETE FROM system_settings WHERE key = 'wiki.featured_pool_size';
