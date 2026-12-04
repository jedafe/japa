-- ADR-142: first-party click events for product provider CTAs. Kept separate
-- from affiliate_link_events, which belongs to the §56 user affiliate program.
-- Clicker privacy follows the §56/§125 pattern: only SHA-256 ip/UA hashes,
-- never raw PII. content_id/author_user_id are attribution context, not clicker
-- identity; both SET NULL so historical aggregate rows survive content/user removal.
BEGIN;

CREATE TABLE affiliate_provider_clicks (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    product_id      uuid NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    provider_id     uuid NOT NULL REFERENCES affiliate_providers(id) ON DELETE CASCADE,
    content_id      uuid REFERENCES contents(id) ON DELETE SET NULL,
    author_user_id  uuid REFERENCES users(id) ON DELETE SET NULL,
    destination_url text NOT NULL,
    referrer_url    text,
    ip_hash         text,
    user_agent_hash text,
    created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_aff_provider_clicks_product ON affiliate_provider_clicks (product_id, created_at DESC);
CREATE INDEX idx_aff_provider_clicks_provider ON affiliate_provider_clicks (provider_id, created_at DESC);
CREATE INDEX idx_aff_provider_clicks_content ON affiliate_provider_clicks (content_id, created_at DESC) WHERE content_id IS NOT NULL;
CREATE INDEX idx_aff_provider_clicks_author ON affiliate_provider_clicks (author_user_id, created_at DESC) WHERE author_user_id IS NOT NULL;

COMMIT;
