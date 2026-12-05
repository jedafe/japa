-- +migrate Up
-- §80 featured randomization amendment: pool width the featured-destination
-- fill samples randomly from (top-by-page_count). The floor is the curated
-- count + display limit so curated coverage is never starved.
INSERT INTO system_settings (key, value)
VALUES ('wiki.featured_pool_size', '24')
ON CONFLICT (key) DO NOTHING;
