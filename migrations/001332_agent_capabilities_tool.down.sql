-- 001332_agent_capabilities_tool.down.sql
-- Remove the agent.capabilities tool row.

BEGIN;

DELETE FROM public.ai_tools WHERE name = 'agent.capabilities';

COMMIT;
