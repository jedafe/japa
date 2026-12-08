-- 001307_wiki_generate_draft_agent_tool.up.sql
-- Seed the wiki.generate_draft agent tool: exposes the ADR-088 Content
-- Agent wiki pipeline (wiki.Service.GenerateDraft) through the agent
-- executor so MCP callers can draft wiki pages end-to-end — missing pages
-- are provisioned with their template binding, existing (stub) pages
-- receive the generated prose as a pending ai_generated revision. Either
-- way publication still requires moderator approval, so the tool itself
-- is not HITL-gated (requires_hitl=false) while writes_user_data=true.
-- Required permission wiki.manage mirrors POST /admin/wiki/generate.
--
-- Ref: .jeos/sections/103-ai-agent-executor.md (Wiki tools)
--      .jeos/sections/80-destination-wiki.md (AI Content Generation)

BEGIN;

INSERT INTO ai_tools (name, description, category, config, is_enabled, required_permission) VALUES ('wiki.generate_draft', 'Generate an AI-drafted wiki page body through the ADR-088 Content Agent pipeline. When the (space, slug) page exists the generated prose is submitted as a pending ai_generated revision on that page (the stub-filling workflow); when it does not exist the page is created with its template binding and the draft as its initial pending revision. Publication always requires moderator approval via wiki_page.review_revision. Requires wiki.manage.', 'agent_community', '{"function_name":"wiki.generate_draft","description":"Generate an AI-drafted wiki page body through the ADR-088 Content Agent pipeline. When the (space, slug) page exists the generated prose is submitted as a pending ai_generated revision on that page (the stub-filling workflow); when it does not exist the page is created with its template binding and the draft as its initial pending revision. Publication always requires moderator approval via wiki_page.review_revision. Requires wiki.manage.","handler":"wiki.generate_draft","parameters":{"type":"object","properties":{"space_slug":{"type":"string","description":"Destination space slug (e.g. canada, toronto)"},"page_slug":{"type":"string","description":"Wiki page slug — defaults to a slugified title when omitted"},"title":{"type":"string","description":"Page title — required when the page does not exist yet; optional editorial override for existing pages"},"category":{"type":"string","description":"Page category (e.g. prices, visa, housing) — used for template binding when creating, and to shape the generation prompt"},"prompt":{"type":"string","description":"Optional editorial direction appended to the generation prompt — angle, emphasis, source URLs the draft must ground on"}},"required":["space_slug"],"additionalProperties":true},"writes_user_data":true,"reads_user_data":false,"requires_hitl":false,"is_blocked":false}'::jsonb, true, 'wiki.manage') ON CONFLICT (name) DO UPDATE SET description = EXCLUDED.description, category = EXCLUDED.category, config = EXCLUDED.config, is_enabled = EXCLUDED.is_enabled, required_permission = EXCLUDED.required_permission;

COMMIT;
