CREATE TABLE wallet_recovery_cases (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id),
    kind text NOT NULL CHECK (kind IN ('credit_purchase_refund','tip_clawback')),
    source_id uuid NOT NULL,
    amount bigint NOT NULL CHECK (amount > 0),
    status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','resolved','written_off')),
    reason text NOT NULL,
    metadata jsonb NOT NULL DEFAULT '{}',
    resolved_by uuid REFERENCES users(id),
    resolved_at timestamptz,
    resolution_note text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (kind, source_id)
);
CREATE INDEX idx_wallet_recovery_cases_status ON wallet_recovery_cases(status, created_at DESC);
CREATE INDEX idx_wallet_recovery_cases_user ON wallet_recovery_cases(user_id, created_at DESC);
