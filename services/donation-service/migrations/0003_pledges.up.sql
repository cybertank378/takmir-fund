-- =============================================================================
-- donation_db - Migration 0003: Recurring Donation Pledges + RLS
-- =============================================================================

CREATE TABLE IF NOT EXISTS donation_pledges (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    fund_id UUID NOT NULL,
    campaign_id UUID REFERENCES campaigns(id),
    idempotency_key VARCHAR(128),
    donor_name VARCHAR(150) NOT NULL,
    donor_phone VARCHAR(32),
    donor_email VARCHAR(150),
    amount BIGINT NOT NULL CHECK (amount > 0),
    frequency VARCHAR(20) NOT NULL CHECK (frequency IN ('WEEKLY', 'MONTHLY', 'YEARLY')),
    next_due_date DATE NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'PAUSED', 'COMPLETED', 'CANCELED')),
    notes TEXT NOT NULL DEFAULT '',
    created_by UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_donation_pledges_tenant_status
    ON donation_pledges (tenant_id, status, next_due_date ASC);

CREATE UNIQUE INDEX IF NOT EXISTS uq_donation_pledges_tenant_idem
    ON donation_pledges (tenant_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

ALTER TABLE donation_pledges ENABLE ROW LEVEL SECURITY;
ALTER TABLE donation_pledges FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON donation_pledges;
CREATE POLICY tenant_isolation_policy ON donation_pledges
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);
