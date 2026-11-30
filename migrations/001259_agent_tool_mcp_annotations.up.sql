-- 001259_agent_tool_mcp_annotations.up.sql
-- Populate exact MCP connector annotations for the existing agent-tool catalog
-- (§119). writes_user_data remains the executor/privacy classification; these
-- annotations are client safety metadata and use MCP semantics:
--   destructive: operations may overwrite or remove existing data
--   idempotent: repeating the same update/set/delete-style call has no extra effect
--   open_world: the tool contacts the open web or external entities
-- The expressions intentionally cover every row so future MCP output does not
-- depend on the legacy writes_user_data approximation for this catalog.

UPDATE ai_tools
SET config = jsonb_set(
        config,
        '{mcp_annotations}',
        COALESCE(config->'mcp_annotations', '{}'::jsonb) || jsonb_build_object(
            'read_only_hint', NOT COALESCE((config->>'writes_user_data')::boolean, false),
            'destructive_hint', CASE
                WHEN NOT COALESCE((config->>'writes_user_data')::boolean, false) THEN false
                -- Create/ingest-style tools are additive. Update, set,
                -- publish, reorder, vote, refresh, and delete-style tools can
                -- overwrite or remove existing state and are destructive in
                -- MCP annotation terms even when they are also idempotent.
                WHEN name LIKE '%create%'
                  OR name IN (
                      'comparison.add_dimension',
                      'crs.calculate',
                      'roadmap.entries.ingest',
                      'roadmap.release.attach_items',
                      'source.discover',
                      'wiki_page.submit_revision'
                  )
                THEN false
                ELSE true
            END,
            'idempotent_hint', CASE
                WHEN NOT COALESCE((config->>'writes_user_data')::boolean, false) THEN true
                WHEN name LIKE '%.update'
                  OR name LIKE '%.delete'
                  OR name LIKE '%.assign_geo'
                  OR name LIKE '%.reorder'
                  OR name LIKE '%.approve'
                  OR name LIKE '%.publish'
                  OR name LIKE '%.set'
                  OR name LIKE '%.bulk_set'
                  OR name LIKE '%.set_status'
                  OR name IN (
                      'comparison.fill_values',
                      'content.bulk_publish',
                      'docs.organize',
                      'forum.threads.solve',
                      'roadmap.release.attach_items',
                      'user.update_profile',
                      'wiki_page.review_revision'
                  )
                THEN true
                ELSE false
            END,
            'open_world_hint', name IN (
                'comparison.refresh',
                'content.regenerate_from_source',
                'external.fetch',
                'external.search',
                'record.update_now',
                'source.crawl_now',
                'source.discover'
            )
        ),
        true
    ),
    updated_at = now();
