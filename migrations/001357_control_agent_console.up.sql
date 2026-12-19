-- 001357_control_agent_console.up.sql
-- Control-panel agent console (specs/2026-12-19-control-agent-console.md).
-- console_jobs is the dispatch record for the operator console: it honestly
-- tracks the dispatch itself (pending → dispatched | delivery_failed |
-- cancelled), never the agent's work — work product is tracked by the
-- platform surfaces the CLI agent writes to through MCP. Seeds the four
-- control.console.* permission nodes with inheritance grants from
-- control.panel.access holders.
--
-- Ref: .jeos/specs/2026-12-19-control-agent-console.md

BEGIN;

CREATE TABLE console_jobs (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workflow            text NOT NULL,
    goal                text NOT NULL,
    params              jsonb NOT NULL DEFAULT '{}'::jsonb,
    kickoff             text NOT NULL,
    client_operation_id uuid NOT NULL UNIQUE,
    status              text NOT NULL DEFAULT 'pending',
    session_ref         text,
    error               text,
    created_by          uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    dispatched_at       timestamptz,
    CONSTRAINT console_jobs_status_check
        CHECK (status IN ('pending', 'dispatched', 'delivery_failed', 'cancelled')),
    CONSTRAINT console_jobs_workflow_nonempty CHECK (length(workflow) > 0),
    CONSTRAINT console_jobs_kickoff_single_line
        CHECK (kickoff = replace(replace(kickoff, chr(10), ''), chr(13), ''))
);

-- The single-line check constraint is load-bearing, not cosmetic: the
-- Terminu insert path accepts no control bytes, so a multi-line kickoff
-- could never be delivered as written. Rejecting it at the row keeps the
-- stored record deliverable by construction.

CREATE INDEX idx_console_jobs_created
    ON console_jobs (created_at DESC);

CREATE INDEX idx_console_jobs_status
    ON console_jobs (status, created_at DESC);

CREATE INDEX idx_console_jobs_creator
    ON console_jobs (created_by, created_at DESC);

INSERT INTO permissions (key, description) VALUES
    ('control.console.view',   'Control Panel — view agent console workflows, config, and dispatch jobs'),
    ('control.console.create', 'Control Panel — create agent console dispatch jobs'),
    ('control.console.edit',   'Control Panel — edit dispatch kickoffs and record dispatch outcomes'),
    ('control.console.delete', 'Control Panel — delete agent console dispatch jobs')
ON CONFLICT (key) DO NOTHING;

-- Inherit the control.panel.access grant set: every role that can reach the
-- control panel at all receives the console nodes, mirroring the 001343
-- inheritance pattern so custom super-admin delegations are preserved
-- without hardcoding role slugs.
INSERT INTO role_permissions (role_id, permission_id)
SELECT DISTINCT rp.role_id, p.id
FROM role_permissions rp
JOIN permissions src ON src.id = rp.permission_id AND src.key = 'control.panel.access'
JOIN permissions p ON p.key IN (
    'control.console.view', 'control.console.create',
    'control.console.edit', 'control.console.delete'
)
ON CONFLICT DO NOTHING;

COMMIT;
