-- 001315_content_visibility_agent_exposure.up.sql
-- content.create / content.update visibility exposure (§103 "Content
-- Visibility Agent Exposure") — REST parity for an author-controlled
-- editorial field.

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,visibility}',
    '{"type":"string","description":"Content visibility — defaults to public when omitted","enum":["public","members","private"]}'::jsonb, true),
    updated_at = now()
WHERE name IN ('content.create', 'content.update');

COMMIT;
