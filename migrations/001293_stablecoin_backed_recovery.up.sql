-- 001293_stablecoin_backed_recovery.up.sql
-- §128.12: exact evidence for treasury-backed fiat tip settlement plus
-- durable recovery obligations when the upstream reversible payment refunds
-- after value reached a member wallet. Recovery is platform-controlled
-- netting only; it never freezes or debits self-custody funds.

BEGIN;

CREATE TABLE stablecoin_tip_settlements (
    tip_id uuid PRIMARY KEY REFERENCES tips(id),
    recipient_user_id uuid NOT NULL REFERENCES users(id),
    wallet_id uuid NOT NULL REFERENCES stablecoin_wallets(id),
    chain text NOT NULL,
    asset text NOT NULL,
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    transfer_minor bigint NOT NULL CHECK (transfer_minor >= 0),
    recovery_minor bigint NOT NULL DEFAULT 0 CHECK (recovery_minor >= 0),
    status text NOT NULL DEFAULT 'pending_send' CHECK (status IN ('pending_send','submitted','cancelled')),
    tx_signature text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (transfer_minor + recovery_minor = amount_minor)
);

CREATE INDEX idx_stablecoin_tip_settlements_recipient
    ON stablecoin_tip_settlements(recipient_user_id, created_at DESC);

CREATE TABLE stablecoin_recovery_cases (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id),
    source_type text NOT NULL CHECK (source_type IN ('fiat_tip')),
    source_id uuid NOT NULL,
    payment_id uuid REFERENCES payments(id),
    chain text NOT NULL,
    asset text NOT NULL,
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    recovered_minor bigint NOT NULL DEFAULT 0 CHECK (recovered_minor >= 0),
    status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','resolved','written_off')),
    reason text NOT NULL,
    metadata jsonb NOT NULL DEFAULT '{}',
    resolved_by uuid REFERENCES users(id),
    resolved_at timestamptz,
    resolution_note text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (source_type, source_id),
    CHECK (recovered_minor <= amount_minor)
);

CREATE INDEX idx_stablecoin_recovery_cases_status
    ON stablecoin_recovery_cases(status, created_at DESC);
CREATE INDEX idx_stablecoin_recovery_cases_user
    ON stablecoin_recovery_cases(user_id, status, created_at DESC);

CREATE TABLE stablecoin_recovery_applications (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    case_id uuid NOT NULL REFERENCES stablecoin_recovery_cases(id),
    source_type text NOT NULL CHECK (source_type IN ('tip_settlement')),
    source_id uuid NOT NULL,
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    status text NOT NULL DEFAULT 'reserved' CHECK (status IN ('reserved','applied','void')),
    created_at timestamptz NOT NULL DEFAULT now(),
    applied_at timestamptz,
    UNIQUE (case_id, source_type, source_id)
);

CREATE INDEX idx_stablecoin_recovery_applications_source
    ON stablecoin_recovery_applications(source_type, source_id);

INSERT INTO permissions (key, description) VALUES
    ('treasury.recovery_manage', 'Write off backed-value recovery obligations after operator review')
ON CONFLICT (key) DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT ur.id, p.id FROM user_roles ur, permissions p
WHERE ur.slug IN ('super_admin', 'super_admin_role')
  AND p.key = 'treasury.recovery_manage'
ON CONFLICT DO NOTHING;

COMMIT;
