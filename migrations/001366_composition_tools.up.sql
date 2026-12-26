BEGIN;

-- content.compose + content.recompose — the interactive composition tools
-- (spec 2026-12-23 unified composition architecture, §103 catalog).
-- content.compose is the publication-grade creation path: a Studio
-- generation job inheriting the composition engine, concurrency window,
-- and downstream HITL/auto-publish machinery — so the tool call itself
-- carries requires_hitl=false exactly like content.campaign.create.
-- content.recompose is the update path: queued worker rewrite through
-- freeform research-grounded composition; excluded from every lane in
-- mcp.go (full agent.write only, mirroring regenerate_from_source).
INSERT INTO ai_tools (id, name, description, category, config, is_enabled, required_permission, created_at, updated_at)
VALUES
    ('a3660001-0000-4000-8000-000000000001', 'content.compose',
     'Queue high-quality composition of ONE article as a Studio generation job: grounded external research, article-specific outline, validated internal/external links, FAQ accordion, licensed imagery, SEO metadata, and the substance floor — all deterministically enforced. USE THIS instead of writing article prose yourself for any substantive publication-grade content (guides, blog posts, lists, news). Returns immediately with a job handle: composition runs in the background for minutes, then the draft lands in the review queue or publishes per platform posture. NEVER claim the article is already written after calling this — report it as composing. For bulk creation of many articles use content.campaign.create instead.',
     'agent_content',
     '{"handler":"ContentCompose","is_blocked":false,"parameters":{"type":"object","required":["topic_prompt","content_type"],"properties":{"topic_prompt":{"type":"string","description":"The article subject plus editorial angle — doubles as the research query, so include the destination/context explicitly (e.g. \"Cost of living in Toronto for international students — focus on 2026 rent ranges and part-time work rules\")"},"content_type":{"type":"string","description":"The content type to compose (e.g. guide, blog_post, list, news). Discover valid types with content.types.list; tool-table types (arrival_checklist, visa_route_comparison, ...) route through their dedicated research-grounded generators rather than freeform composition"},"guide_category":{"type":"string","description":"Guide category slug when content_type is guide (discover with content.guide_categories.list)"},"persona_id":{"type":"string","description":"Optional persona UUID — omit to use the platform default persona (studio.default_persona_id)"},"target_space_id":{"type":"string","description":"Optional destination/community space UUID the content belongs to"},"target_tags":{"type":"array","items":{"type":"string"},"description":"Optional tag names"},"client_operation_id":{"type":"string","maxLength":128,"description":"Optional idempotency key — retries of the same logical compose must reuse the exact key"}},"additionalProperties":false},"description":"Queue high-quality composition of one article through the Studio pipeline.","function_name":"content.compose","requires_hitl":false,"reads_user_data":false,"writes_user_data":true,"mcp_annotations":{"read_only_hint":false,"destructive_hint":false,"idempotent_hint":false,"open_world_hint":true}}'::jsonb,
     true, 'content.create', now(), now()),
    ('a3660001-0000-4000-8000-000000000002', 'content.recompose',
     'Queue a research-grounded rewrite of an EXISTING article (spec 2026-12-23): fresh external research, a new article-specific outline, and the full quality contract applied to the existing topic, with optional editorial direction. USE THIS whenever asked to update, improve, expand, refresh, or rewrite existing publication-grade content — never write replacement prose yourself. Returns immediately: the rewrite runs in the background for minutes. If the content is published and review is required (or a human edited it since the last AI generation), the rewrite lands as a NEW DRAFT for review rather than overwriting the live article — say so honestly. The live article is only updated in place when review is not required or the caller holds agent.skip_hitl.',
     'agent_content',
     '{"handler":"ContentRecompose","is_blocked":false,"parameters":{"type":"object","required":["content_id"],"properties":{"content_id":{"type":"string","description":"UUID of the existing contents row to rewrite"},"direction":{"type":"string","description":"Optional editorial direction steering the rewrite — angle, emphasis, gaps to close, sections to add or remove"},"client_operation_id":{"type":"string","maxLength":128,"description":"Optional idempotency key — retries of the same logical recompose must reuse the exact key"}},"additionalProperties":false},"description":"Queue a research-grounded rewrite of an existing article.","function_name":"content.recompose","requires_hitl":false,"reads_user_data":false,"writes_user_data":true,"mcp_annotations":{"read_only_hint":false,"destructive_hint":false,"idempotent_hint":false,"open_world_hint":true}}'::jsonb,
     true, 'content.regenerate', now(), now())
ON CONFLICT (name) DO UPDATE SET description = EXCLUDED.description, category = EXCLUDED.category, config = EXCLUDED.config, is_enabled = EXCLUDED.is_enabled, required_permission = EXCLUDED.required_permission;

-- wiki.generate_draft now routes through the unified composition engine
-- (spec 2026-12-23): the description must carry the research-grounded
-- quality contract and the minutes-scale latency honestly so the agent
-- sets user expectations correctly.
UPDATE ai_tools
SET description = 'Generate a high-quality AI-drafted wiki page through the unified composition engine: grounded external research, article-specific outline, validated links, FAQ accordion, and licensed imagery. MINUTES-SCALE — this call composes synchronously and can take several minutes; warn the user it takes time rather than promising instant output. When the (space, slug) page exists the composed revision is submitted as a pending ai_generated revision for moderator review; otherwise a new draft page is created. Never present the result as instant and never fabricate the outcome.',
    updated_at = now()
WHERE name = 'wiki.generate_draft';

COMMIT;
