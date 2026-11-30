-- 001259_agent_tool_mcp_annotations.down.sql
-- Remove the annotation metadata introduced by the up migration and restore
-- the legacy §119 fallback behavior.

UPDATE ai_tools
SET config = config - 'mcp_annotations',
    updated_at = now()
WHERE config ? 'mcp_annotations';
