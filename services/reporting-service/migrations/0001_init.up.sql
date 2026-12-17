-- =============================================================================
-- reporting_db - Migration 0001: CQRS Read Models + Idempotency + RLS
-- =============================================================================

CREATE TABLE IF NOT EXISTS processed_journal_events (
    tenant_id UUID NOT NULL,
    journal_entry_id UUID NOT NULL,
    processed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, journal_entry_id)
);

CREATE TABLE IF NOT EXISTS fund_balances (
    tenant_id UUID NOT NULL,
    fund_id UUID NOT NULL,
    fund_code VARCHAR(20) NOT NULL,
    fund_name VARCHAR(120) NOT NULL,
    restriction_type VARCHAR(20) NOT NULL CHECK (restriction_type IN ('UNRESTRICTED', 'RESTRICTED')),
    total_inflow BIGINT NOT NULL DEFAULT 0,
    total_outflow BIGINT NOT NULL DEFAULT 0,
    balance BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, fund_id)
);

CREATE TABLE IF NOT EXISTS account_balances (
    tenant_id UUID NOT NULL,
    account_id UUID NOT NULL,
    fund_id UUID NOT NULL,
    account_code VARCHAR(20) NOT NULL,
    account_name VARCHAR(150) NOT NULL,
    account_type VARCHAR(20) NOT NULL CHECK (account_type IN ('ASSET', 'LIABILITY', 'NET_ASSET', 'REVENUE', 'EXPENSE')),
    restriction_type VARCHAR(20) NOT NULL CHECK (restriction_type IN ('UNRESTRICTED', 'RESTRICTED')),
    total_debit BIGINT NOT NULL DEFAULT 0,
    total_credit BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, account_id, fund_id)
);

CREATE TABLE IF NOT EXISTS journal_read_ledger (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    journal_entry_id UUID NOT NULL,
    entry_number VARCHAR(50) NOT NULL,
    transaction_date DATE NOT NULL,
    description TEXT NOT NULL,
    fund_id UUID NOT NULL,
    fund_code VARCHAR(20) NOT NULL,
    fund_name VARCHAR(120) NOT NULL,
    restriction_type VARCHAR(20) NOT NULL,
    account_id UUID NOT NULL,
    account_code VARCHAR(20) NOT NULL,
    account_name VARCHAR(150) NOT NULL,
    account_type VARCHAR(20) NOT NULL,
    debit BIGINT NOT NULL DEFAULT 0,
    credit BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_journal_read_ledger_tenant_date
    ON journal_read_ledger (tenant_id, transaction_date DESC);

-- =============================================================================
-- Row-Level Security (FORCE ROW LEVEL SECURITY on all 4 tables)
-- =============================================================================

ALTER TABLE processed_journal_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE processed_journal_events FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON processed_journal_events;
CREATE POLICY tenant_isolation_policy ON processed_journal_events
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

ALTER TABLE fund_balances ENABLE ROW LEVEL SECURITY;
ALTER TABLE fund_balances FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON fund_balances;
CREATE POLICY tenant_isolation_policy ON fund_balances
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

ALTER TABLE account_balances ENABLE ROW LEVEL SECURITY;
ALTER TABLE account_balances FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON account_balances;
CREATE POLICY tenant_isolation_policy ON account_balances
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

ALTER TABLE journal_read_ledger ENABLE ROW LEVEL SECURITY;
ALTER TABLE journal_read_ledger FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON journal_read_ledger;
CREATE POLICY tenant_isolation_policy ON journal_read_ledger
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);
