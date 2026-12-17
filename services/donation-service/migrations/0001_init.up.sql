-- =============================================================================
-- donation_db - Migration 0001: Campaigns, Donations, Webhook Logs, Outbox + RLS
-- =============================================================================

CREATE TABLE IF NOT EXISTS campaigns (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    fund_id UUID NOT NULL, -- Logical FK to ledger_db.funds
    title VARCHAR(200) NOT NULL,
    slug VARCHAR(120) NOT NULL,
    target_amount BIGINT NOT NULL DEFAULT 0 CHECK (target_amount >= 0),
    collected_amount BIGINT NOT NULL DEFAULT 0 CHECK (collected_amount >= 0),
    start_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    end_at TIMESTAMPTZ,
    status VARCHAR(20) NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'COMPLETED', 'ARCHIVED')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, slug)
);

CREATE TABLE IF NOT EXISTS donations (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    campaign_id UUID REFERENCES campaigns(id),
    fund_id UUID NOT NULL, -- Logical FK to ledger_db.funds
    external_id VARCHAR(128) NOT NULL, -- Format: don:<tenant_uuid>:<donation_uuid>
    idempotency_key VARCHAR(128) NOT NULL,
    donor_name VARCHAR(150) NOT NULL DEFAULT 'Hamba Allah',
    donor_phone VARCHAR(32),
    is_anonymous BOOLEAN NOT NULL DEFAULT FALSE,
    amount BIGINT NOT NULL CHECK (amount > 0),
    admin_fee BIGINT NOT NULL DEFAULT 0 CHECK (admin_fee >= 0),
    payment_method VARCHAR(32) NOT NULL,
    payment_provider VARCHAR(32) NOT NULL CHECK (payment_provider IN ('XENDIT', 'MIDTRANS', 'MOCK')),
    payment_url TEXT,
    status VARCHAR(20) NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'PAID', 'EXPIRED', 'FAILED')),
    paid_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, external_id),
    UNIQUE (tenant_id, idempotency_key)
);

CREATE INDEX IF NOT EXISTS idx_donations_tenant_status
    ON donations (tenant_id, status, created_at DESC);

CREATE TABLE IF NOT EXISTS payment_webhook_logs (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    provider VARCHAR(32) NOT NULL,
    event_id VARCHAR(128) NOT NULL,
    raw_payload JSONB NOT NULL,
    processed BOOLEAN NOT NULL DEFAULT FALSE,
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, provider, event_id)
);

CREATE TABLE IF NOT EXISTS outbox_events (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    aggregate_type VARCHAR(64) NOT NULL,
    aggregate_id UUID NOT NULL,
    event_type VARCHAR(128) NOT NULL,
    payload JSONB NOT NULL,
    published_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_outbox_events_unpublished
    ON outbox_events (created_at ASC)
    WHERE published_at IS NULL;

-- =============================================================================
-- Row-Level Security (FORCE ROW LEVEL SECURITY on all 4 tables)
-- =============================================================================

ALTER TABLE campaigns ENABLE ROW LEVEL SECURITY;
ALTER TABLE campaigns FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON campaigns;
CREATE POLICY tenant_isolation_policy ON campaigns
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

ALTER TABLE donations ENABLE ROW LEVEL SECURITY;
ALTER TABLE donations FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON donations;
CREATE POLICY tenant_isolation_policy ON donations
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

ALTER TABLE payment_webhook_logs ENABLE ROW LEVEL SECURITY;
ALTER TABLE payment_webhook_logs FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON payment_webhook_logs;
CREATE POLICY tenant_isolation_policy ON payment_webhook_logs
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

ALTER TABLE outbox_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE outbox_events FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON outbox_events;
CREATE POLICY tenant_isolation_policy ON outbox_events
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);
