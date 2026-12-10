-- 001324_media_tag_agent_tools.up.sql
-- Media library agent tools + content tagging agent tools
-- (§103 "Media Library Agent Tools" / "Content Tagging Agent Tools",
-- 2026-12-10 amendments; ADR-144).

BEGIN;

INSERT INTO public.ai_tools (id, name, description, category, config, is_enabled, required_permission, created_at, updated_at)
VALUES
    ('a3240001-0000-4000-8000-000000000001', 'media.ingest_url',
     'Ingest a remote media URL into the caller''s library through the SSRF-guarded fetch path: MIME sniffed from content, size-capped, non-media rejected, virus-scan enqueued, auto-confirmed. Optional source attribution persists into the provenance columns; alt_text/caption apply post-insert.',
     'agent_media',
     '{"handler":"MediaIngestURL","is_blocked":false,"parameters":{"type":"object","required":["url"],"properties":{"url":{"type":"string","description":"Remote media URL (http/https only, SSRF-guarded)"},"filename":{"type":"string","description":"Filename override \u2014 extension hints the container format when MIME sniffing is inconclusive; derived from the URL path when omitted"},"alt_text":{"type":"string","description":"Accessibility alt text applied after ingest"},"caption":{"type":"string","description":"Caption applied after ingest"},"source_platform":{"type":"string","description":"Source provider name (unsplash, pexels, wikidata, ...)"},"source_photographer":{"type":"string","description":"Photographer/creator display name for attribution"},"source_photographer_url":{"type":"string","description":"Link to the photographer/creator profile"},"source_license":{"type":"string","description":"License identifier (cc0, cc-by, cc-by-sa, pixabay, ...)"},"source_license_url":{"type":"string","description":"Link to the license deed"},"source_photo_id":{"type":"string","description":"Provider-specific asset ID for dedup"}}},"description":"Fetch a remote media URL into the caller''s media library.","function_name":"media.ingest_url","requires_hitl":false,"reads_user_data":false,"writes_user_data":true}'::jsonb,
     true, 'media.upload', now(), now()),
    ('a3240001-0000-4000-8000-000000000002', 'media.update',
     'Update alt text and/or caption on caller-owned media (mirrors PATCH /media/{id}; owner-scoped).',
     'agent_media',
     '{"handler":"MediaUpdate","is_blocked":false,"parameters":{"type":"object","required":["media_id"],"properties":{"media_id":{"type":"string","description":"Media UUID"},"alt_text":{"type":"string","description":"New accessibility alt text"},"caption":{"type":"string","description":"New caption"}}},"description":"Update alt text/caption on caller-owned media.","function_name":"media.update","requires_hitl":false,"reads_user_data":true,"writes_user_data":true}'::jsonb,
     true, 'media.edit_own', now(), now()),
    ('a3240001-0000-4000-8000-000000000003', 'media.delete',
     'Soft-delete caller-owned media (mirrors DELETE /media/{id}; owner-scoped).',
     'agent_media',
     '{"handler":"MediaDelete","is_blocked":false,"parameters":{"type":"object","required":["media_id"],"properties":{"media_id":{"type":"string","description":"Media UUID"}}},"description":"Soft-delete caller-owned media.","function_name":"media.delete","requires_hitl":false,"reads_user_data":false,"writes_user_data":true}'::jsonb,
     true, 'media.delete_own', now(), now()),
    ('a3240001-0000-4000-8000-000000000004', 'media.list',
     'List the caller''s own media uploads, newest first, with optional filename/alt-text/caption search and MIME prefix filtering. Soft-deleted rows stay invisible.',
     'agent_media',
     '{"handler":"MediaList","is_blocked":false,"parameters":{"type":"object","properties":{"query":{"type":"string","description":"Search filename, alt text, and caption"},"mime_type":{"type":"string","description":"MIME prefix filter (e.g. image/, video/)"},"limit":{"type":"integer","description":"Page size \u2014 default 25, max 100"},"offset":{"type":"integer","description":"Row offset for pagination"}}},"description":"List the caller''s own media library.","function_name":"media.list","requires_hitl":false,"reads_user_data":true,"writes_user_data":false}'::jsonb,
     true, 'media.library.view_own', now(), now()),
    ('a3240001-0000-4000-8000-000000000005', 'media.get',
     'Read a single media row inside the caller''s ownership envelope — cross-account reads are indistinguishable from absence.',
     'agent_media',
     '{"handler":"MediaGet","is_blocked":false,"parameters":{"type":"object","required":["media_id"],"properties":{"media_id":{"type":"string","description":"Media UUID"}}},"description":"Read a caller-owned media row.","function_name":"media.get","requires_hitl":false,"reads_user_data":true,"writes_user_data":false}'::jsonb,
     true, 'media.library.view_own', now(), now()),
    ('a3240001-0000-4000-8000-000000000006', 'content.add_tags',
     'Attach tags to content by slug with composer semantics: unknown slugs are created as platform-scoped tags, re-attaching is a no-op, content.max_tags caps the total. Caller must be the content author or hold content.edit_any.',
     'agent_content',
     '{"handler":"ContentAddTags","is_blocked":false,"parameters":{"type":"object","required":["content_id","tags"],"properties":{"content_id":{"type":"string","description":"Content UUID"},"tags":{"type":"array","items":{"type":"string"},"description":"Tag slugs to attach \u2014 unknown slugs are created as platform-scoped tags"}}},"description":"Attach tags to content by slug.","function_name":"content.add_tags","requires_hitl":false,"reads_user_data":true,"writes_user_data":true}'::jsonb,
     true, 'content.edit_own', now(), now()),
    ('a3240001-0000-4000-8000-000000000007', 'content.remove_tags',
     'Detach tags from content by slug. Unknown or unattached slugs are no-ops. Caller must be the content author or hold content.edit_any.',
     'agent_content',
     '{"handler":"ContentRemoveTags","is_blocked":false,"parameters":{"type":"object","required":["content_id","tags"],"properties":{"content_id":{"type":"string","description":"Content UUID"},"tags":{"type":"array","items":{"type":"string"},"description":"Tag slugs to detach"}}},"description":"Detach tags from content by slug.","function_name":"content.remove_tags","requires_hitl":false,"reads_user_data":true,"writes_user_data":true}'::jsonb,
     true, 'content.edit_own', now(), now()),
    ('a3240001-0000-4000-8000-000000000008', 'tags.list',
     'Search the platform tag catalog so agents can match existing slugs before attaching instead of inventing near-duplicate tags.',
     'agent_content',
     '{"handler":"TagsList","is_blocked":false,"parameters":{"type":"object","properties":{"query":{"type":"string","description":"Search tag names and slugs"},"limit":{"type":"integer","description":"Page size \u2014 default 25, max 100"},"offset":{"type":"integer","description":"Row offset for pagination"}}},"description":"Discover platform tags by query.","function_name":"tags.list","requires_hitl":false,"reads_user_data":false,"writes_user_data":false}'::jsonb,
     true, NULL, now(), now())
ON CONFLICT (name) DO UPDATE SET description = EXCLUDED.description, category = EXCLUDED.category, config = EXCLUDED.config, is_enabled = EXCLUDED.is_enabled, required_permission = EXCLUDED.required_permission;

COMMIT;
