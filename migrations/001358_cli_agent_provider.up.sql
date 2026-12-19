-- 001358_cli_agent_provider.up.sql
-- Ref: .jeos/specs/2026-12-21-cli-agent-provider.md
--
-- CLI-agent provider support: platform conversation → claude session mapping
-- for --resume-chained headless turns, plus the operator-class permission
-- node gating the capability.

BEGIN;

CREATE TABLE ai_cli_session_links (
    conversation_id uuid        PRIMARY KEY REFERENCES ai_conversations(id) ON DELETE CASCADE,
    cli_session_id  text        NOT NULL,
    provider_name   text        NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

INSERT INTO permissions (key, description) VALUES
    ('agent.cli.use', 'Route agent chat turns through the subscription-backed CLI agent provider')
ON CONFLICT (key) DO NOTHING;

-- Operator-class node: inherit the grant set of agent.skip_hitl so every
-- identity trusted to bypass review is trusted to route turns onto the
-- operator's subscription — the two postures are the same trust class.
-- The super-admin wildcard covers the node either way; this seed preserves
-- custom delegations without hardcoding role slugs.
INSERT INTO role_permissions (role_id, permission_id)
SELECT DISTINCT rp.role_id, p.id
FROM role_permissions rp
JOIN permissions src ON src.id = rp.permission_id AND src.key = 'agent.skip_hitl'
JOIN permissions p ON p.key = 'agent.cli.use'
ON CONFLICT DO NOTHING;

COMMIT;
