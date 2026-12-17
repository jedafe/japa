-- 001350_intel_pipeline_lifecycle_outbox.up.sql
-- Intelligence pipeline lifecycle hardening (specs/2026-12-17):
-- durable pipeline edge intents plus an explicit projection marker. The
-- outbox closes PostgreSQL-commit → Asynq-enqueue crash windows; projection
-- links disambiguate ADR-076's deliberate reuse of status='extracted'.

BEGIN;

CREATE TABLE intel_pipeline_outbox (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    dedup_key    text NOT NULL UNIQUE,
    task_type    text NOT NULL,
    payload      jsonb NOT NULL,
    attempts     integer NOT NULL DEFAULT 0,
    last_error   text,
    available_at timestamptz NOT NULL DEFAULT now(),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT intel_pipeline_outbox_task_type_nonempty CHECK (length(task_type) > 0),
    CONSTRAINT intel_pipeline_outbox_dedup_key_nonempty CHECK (length(dedup_key) > 0),
    CONSTRAINT intel_pipeline_outbox_attempts_nonnegative CHECK (attempts >= 0)
);

CREATE INDEX idx_intel_pipeline_outbox_due
    ON intel_pipeline_outbox (available_at, created_at);

CREATE TABLE intel_projection_links (
    intel_record_id uuid PRIMARY KEY REFERENCES intel_records(id) ON DELETE CASCADE,
    entity_type     text NOT NULL,
    domain_id       uuid NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT intel_projection_links_entity_type_nonempty CHECK (length(entity_type) > 0)
);

CREATE INDEX idx_intel_projection_links_domain
    ON intel_projection_links (entity_type, domain_id);

-- Pipeline generation identifies the current ingestion generation of the
-- extraction payload. Re-crawls and human/external extraction edits increment
-- it when the payload materially changes; downstream edge payloads carry the
-- generation so stale queue deliveries become safe no-ops instead of
-- overtaking the regenerated first edge.
ALTER TABLE intel_records
    ADD COLUMN pipeline_generation BIGINT NOT NULL DEFAULT 1;

COMMENT ON COLUMN intel_records.pipeline_generation IS 'Monotonic ingestion generation for stale pipeline-edge invalidation; increments when extracted payload material changes.';

-- Backfill the projection marker from tables that already link their rows to
-- intel_records. The polymorphic domain_id deliberately has no FK; each
-- source table remains responsible for referential integrity. DISTINCT ON
-- protects the primary key if historical data ever linked the same record
-- twice in one table.
INSERT INTO intel_projection_links (intel_record_id, entity_type, domain_id)
SELECT DISTINCT ON (s.intel_record_id) s.intel_record_id, ir.entity_type, s.id
FROM scholarships s
JOIN intel_records ir ON ir.id = s.intel_record_id
WHERE s.intel_record_id IS NOT NULL
ORDER BY s.intel_record_id, s.created_at DESC
ON CONFLICT (intel_record_id) DO NOTHING;

INSERT INTO intel_projection_links (intel_record_id, entity_type, domain_id)
SELECT DISTINCT ON (j.intel_record_id) j.intel_record_id, ir.entity_type, j.id
FROM intel_jobs j
JOIN intel_records ir ON ir.id = j.intel_record_id
ORDER BY j.intel_record_id, j.created_at DESC
ON CONFLICT (intel_record_id) DO NOTHING;

INSERT INTO intel_projection_links (intel_record_id, entity_type, domain_id)
SELECT DISTINCT ON (v.intel_record_id) v.intel_record_id, ir.entity_type, v.id
FROM visa_routes v
JOIN intel_records ir ON ir.id = v.intel_record_id
WHERE v.intel_record_id IS NOT NULL
ORDER BY v.intel_record_id, v.created_at DESC
ON CONFLICT (intel_record_id) DO NOTHING;

INSERT INTO intel_projection_links (intel_record_id, entity_type, domain_id)
SELECT DISTINCT ON (h.intel_record_id) h.intel_record_id, ir.entity_type, h.id
FROM housing_guides h
JOIN intel_records ir ON ir.id = h.intel_record_id
WHERE h.intel_record_id IS NOT NULL
ORDER BY h.intel_record_id, h.created_at DESC
ON CONFLICT (intel_record_id) DO NOTHING;

INSERT INTO intel_projection_links (intel_record_id, entity_type, domain_id)
SELECT DISTINCT ON (r.intel_record_id) r.intel_record_id, ir.entity_type, r.id
FROM remittance_rates r
JOIN intel_records ir ON ir.id = r.intel_record_id
WHERE r.intel_record_id IS NOT NULL
ORDER BY r.intel_record_id, r.fetched_at DESC
ON CONFLICT (intel_record_id) DO NOTHING;

INSERT INTO intel_projection_links (intel_record_id, entity_type, domain_id)
SELECT DISTINCT ON (c.intel_record_id) c.intel_record_id, ir.entity_type, c.id
FROM comparison_items c
JOIN intel_records ir ON ir.id = c.intel_record_id
WHERE c.intel_record_id IS NOT NULL
ORDER BY c.intel_record_id, c.created_at DESC
ON CONFLICT (intel_record_id) DO NOTHING;

INSERT INTO intel_projection_links (intel_record_id, entity_type, domain_id)
SELECT DISTINCT ON (w.intel_record_id) w.intel_record_id, ir.entity_type, w.id
FROM wiki_pages w
JOIN intel_records ir ON ir.id = w.intel_record_id
WHERE w.intel_record_id IS NOT NULL
ORDER BY w.intel_record_id, w.created_at DESC
ON CONFLICT (intel_record_id) DO NOTHING;

INSERT INTO intel_projection_links (intel_record_id, entity_type, domain_id)
SELECT DISTINCT ON (l.intel_record_id) l.intel_record_id, ir.entity_type, l.id
FROM language_test_requirements l
JOIN intel_records ir ON ir.id = l.intel_record_id
WHERE l.intel_record_id IS NOT NULL
ORDER BY l.intel_record_id, l.created_at DESC
ON CONFLICT (intel_record_id) DO NOTHING;

INSERT INTO intel_projection_links (intel_record_id, entity_type, domain_id)
SELECT DISTINCT ON (t.intel_record_id) t.intel_record_id, ir.entity_type, t.id
FROM tax_obligation_guides t
JOIN intel_records ir ON ir.id = t.intel_record_id
WHERE t.intel_record_id IS NOT NULL
ORDER BY t.intel_record_id, t.created_at DESC
ON CONFLICT (intel_record_id) DO NOTHING;

INSERT INTO intel_projection_links (intel_record_id, entity_type, domain_id)
SELECT DISTINCT ON (o.intel_record_id) o.intel_record_id, ir.entity_type, o.id
FROM community_organisations o
JOIN intel_records ir ON ir.id = o.intel_record_id
WHERE o.intel_record_id IS NOT NULL
ORDER BY o.intel_record_id, o.created_at DESC
ON CONFLICT (intel_record_id) DO NOTHING;

INSERT INTO intel_projection_links (intel_record_id, entity_type, domain_id)
SELECT DISTINCT ON (p.intel_record_id) p.intel_record_id, ir.entity_type, p.id
FROM credential_pathways p
JOIN intel_records ir ON ir.id = p.intel_record_id
WHERE p.intel_record_id IS NOT NULL
ORDER BY p.intel_record_id, p.created_at DESC
ON CONFLICT (intel_record_id) DO NOTHING;

-- University promotion projects into a space; university_intel_links does
-- not carry an independent projection id, so the linked space is the domain.
INSERT INTO intel_projection_links (intel_record_id, entity_type, domain_id)
SELECT DISTINCT ON (u.intel_record_id) u.intel_record_id, ir.entity_type, u.space_id
FROM university_intel_links u
JOIN intel_records ir ON ir.id = u.intel_record_id
ORDER BY u.intel_record_id, u.created_at DESC
ON CONFLICT (intel_record_id) DO NOTHING;

INSERT INTO intel_projection_links (intel_record_id, entity_type, domain_id)
SELECT DISTINCT ON (u.intel_record_id) u.intel_record_id, ir.entity_type, u.id
FROM university_course_offerings u
JOIN intel_records ir ON ir.id = u.intel_record_id
WHERE u.intel_record_id IS NOT NULL
ORDER BY u.intel_record_id, u.created_at DESC
ON CONFLICT (intel_record_id) DO NOTHING;

-- Guide-content entity types treat their contents row as the projection
-- (ADR-076 Amendment 1 exception). Restrict the contents backfill to those
-- types so a Studio editorial row never masquerades as a projection link.
INSERT INTO intel_projection_links (intel_record_id, entity_type, domain_id)
SELECT DISTINCT ON (c.intel_record_id) c.intel_record_id, ir.entity_type, c.id
FROM contents c
JOIN intel_records ir ON ir.id = c.intel_record_id
WHERE c.intel_record_id IS NOT NULL
  AND ir.entity_type IN (
      'travel_routes', 'grants', 'admission', 'banking', 'work_career',
      'health_insurance', 'culture_lifestyle', 'internship', 'import_export',
      'news', 'article', 'event', 'dataset'
  )
ORDER BY c.intel_record_id, c.created_at DESC
ON CONFLICT (intel_record_id) DO NOTHING;

INSERT INTO system_settings (key, value) VALUES
    ('intel.pipeline_outbox_batch', to_jsonb(100))
ON CONFLICT (key) DO NOTHING;

COMMIT;
