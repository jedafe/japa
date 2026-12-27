-- 001368_wiki_refresh_space_tool.up.sql
-- Seed the wiki.refresh_space agent tool: batch-refreshes the existing wiki
-- pages of one space through grounded composition (spec 2026-12-23
-- amendment 2). Enumerates active pages (category-filterable, capped) and
-- enqueues one wiki:refresh_page task per page — asynchronous and
-- minutes-scale per page, each landing as a pending revision under the
-- standard wiki review gate. Creation of new pages is deliberately out of
-- scope (the campaign path). The batch fan-out spends one composition per
-- page, so the permission gate mirrors wiki.generate_draft: wiki.manage.
--
-- Ref: .jeos/specs/2026-12-23-unified-composition-architecture.md (amendment 2)
--      .jeos/sections/103-ai-agent-executor.md (Wiki tools)

BEGIN;

INSERT INTO ai_tools (name, description, category, config, is_enabled, required_permission) VALUES ('wiki.refresh_space', 'Batch-refresh the existing wiki pages of a destination space through grounded AI composition. Enumerates active pages (optionally filtered by category), then enqueues one background refresh task per page — each composes a fresh research-grounded revision that lands in the wiki pending-revision review queue. Asynchronous: the call returns immediately with enqueue counts; composition is minutes-scale per page and nothing is live until moderators approve the revisions. Locked pages are skipped. This tool NEVER creates pages — for bulk creation of new wiki pages use content.campaign.create with content_type wiki_page. Requires wiki.manage.', 'agent_community', '{"function_name":"wiki.refresh_space","description":"Batch-refresh existing wiki pages in a space through grounded composition — one background task per page, each landing as a pending revision. Never creates pages.","handler":"wiki.refresh_space","parameters":{"type":"object","properties":{"space_slug":{"type":"string","description":"Destination space slug (e.g. nigeria, new-york)"},"category":{"type":"string","description":"Optional category filter — only refresh pages in this category"},"direction":{"type":"string","description":"Optional editorial direction applied to every page composition — angle, emphasis, required updates"},"limit":{"type":"integer","description":"Maximum pages to enqueue (default 100, hard cap 200) — truncation is reported honestly"},"client_operation_id":{"type":"string","maxLength":128,"description":"Idempotency key for the batch — retries must reuse the same value so a retried call replays rather than double-enqueueing"}},"required":["space_slug"],"additionalProperties":false},"writes_user_data":true,"reads_user_data":false,"requires_hitl":false,"is_blocked":false}'::jsonb, true, 'wiki.manage') ON CONFLICT (name) DO UPDATE SET description = EXCLUDED.description, category = EXCLUDED.category, config = EXCLUDED.config, is_enabled = EXCLUDED.is_enabled, required_permission = EXCLUDED.required_permission;

COMMIT;
