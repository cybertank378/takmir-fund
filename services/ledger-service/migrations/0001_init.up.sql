-- =============================================================================
-- ledger_db - Migration 0001: ISAK 35 Double-Entry Schema + RLS + Triggers
-- =============================================================================

CREATE TABLE IF NOT EXISTS funds (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    code VARCHAR(20) NOT NULL,
    name VARCHAR(120) NOT NULL,
    restriction_type VARCHAR(20) NOT NULL CHECK (restriction_type IN ('UNRESTRICTED', 'RESTRICTED')),
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, code)
);

CREATE TABLE IF NOT EXISTS accounts (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    fund_id UUID REFERENCES funds(id),
    parent_id UUID REFERENCES accounts(id),
    code VARCHAR(20) NOT NULL,
    name VARCHAR(150) NOT NULL,
    account_type VARCHAR(20) NOT NULL CHECK (account_type IN ('ASSET', 'LIABILITY', 'NET_ASSET', 'REVENUE', 'EXPENSE')),
    normal_balance VARCHAR(10) NOT NULL CHECK (normal_balance IN ('DEBIT', 'CREDIT')),
    is_system BOOLEAN NOT NULL DEFAULT FALSE,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, code)
);

CREATE TABLE IF NOT EXISTS journal_entries (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    entry_number VARCHAR(50) NOT NULL,
    idempotency_key VARCHAR(128) NOT NULL,
    transaction_date DATE NOT NULL,
    description TEXT NOT NULL,
    source_type VARCHAR(20) NOT NULL CHECK (source_type IN ('MANUAL', 'DONATION', 'REVERSAL', 'CLOSING')),
    source_id UUID,
    status VARCHAR(20) NOT NULL CHECK (status IN ('DRAFT', 'PENDING_APPROVAL', 'POSTED', 'REJECTED')),
    receipt_url TEXT,
    reversed_entry_id UUID REFERENCES journal_entries(id),
    created_by UUID NOT NULL,
    approved_by UUID,
    posted_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, entry_number),
    UNIQUE (tenant_id, idempotency_key)
);

-- Prevent double-reversal of the same journal entry within a tenant.
CREATE UNIQUE INDEX IF NOT EXISTS uq_journal_entries_reversed_entry
    ON journal_entries (tenant_id, reversed_entry_id)
    WHERE reversed_entry_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_journal_entries_tenant_date
    ON journal_entries (tenant_id, transaction_date DESC)
    WHERE status = 'POSTED';

CREATE TABLE IF NOT EXISTS journal_lines (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    journal_entry_id UUID NOT NULL REFERENCES journal_entries(id),
    account_id UUID NOT NULL REFERENCES accounts(id),
    fund_id UUID NOT NULL REFERENCES funds(id),
    debit BIGINT NOT NULL DEFAULT 0 CHECK (debit >= 0),
    credit BIGINT NOT NULL DEFAULT 0 CHECK (credit >= 0),
    memo TEXT,
    CHECK ((debit > 0 AND credit = 0) OR (credit > 0 AND debit = 0))
);

CREATE INDEX IF NOT EXISTS idx_journal_lines_tenant_account
    ON journal_lines (tenant_id, account_id, fund_id);

CREATE INDEX IF NOT EXISTS idx_journal_lines_entry
    ON journal_lines (tenant_id, journal_entry_id);

CREATE TABLE IF NOT EXISTS fiscal_periods (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    year INT NOT NULL CHECK (year >= 2000 AND year <= 2100),
    month INT NOT NULL CHECK (month >= 1 AND month <= 12),
    status VARCHAR(20) NOT NULL DEFAULT 'OPEN' CHECK (status IN ('OPEN', 'CLOSED')),
    closed_by UUID,
    closed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, year, month)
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
-- Immutability Triggers (journal_entries AND journal_lines)
-- =============================================================================

CREATE OR REPLACE FUNCTION prevent_posted_journal_mutation()
RETURNS TRIGGER AS $$
BEGIN
    IF OLD.status = 'POSTED' THEN
        RAISE EXCEPTION 'Immutable ledger violation: POSTED journal entry cannot be modified or deleted';
    END IF;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_prevent_posted_journal_mutation ON journal_entries;
CREATE TRIGGER trg_prevent_posted_journal_mutation
BEFORE UPDATE OR DELETE ON journal_entries
FOR EACH ROW EXECUTE FUNCTION prevent_posted_journal_mutation();

CREATE OR REPLACE FUNCTION prevent_posted_journal_line_mutation()
RETURNS TRIGGER AS $$
DECLARE
    parent_status VARCHAR(20);
BEGIN
    SELECT status INTO parent_status
    FROM journal_entries
    WHERE id = OLD.journal_entry_id;

    IF parent_status = 'POSTED' THEN
        RAISE EXCEPTION 'Immutable ledger violation: journal lines of a POSTED entry cannot be modified or deleted';
    END IF;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_prevent_posted_journal_line_mutation ON journal_lines;
CREATE TRIGGER trg_prevent_posted_journal_line_mutation
BEFORE UPDATE OR DELETE ON journal_lines
FOR EACH ROW EXECUTE FUNCTION prevent_posted_journal_line_mutation();

-- =============================================================================
-- Double-Entry Balance Enforcement Trigger (DEFERRABLE INITIALLY DEFERRED)
-- Verifies SUM(debit) == SUM(credit) and at least 2 lines before COMMIT.
-- =============================================================================

CREATE OR REPLACE FUNCTION enforce_balanced_journal()
RETURNS TRIGGER AS $$
DECLARE
    target_entry_id UUID;
    total_debit BIGINT;
    total_credit BIGINT;
    line_count INT;
BEGIN
    IF TG_OP = 'DELETE' THEN
        target_entry_id := OLD.journal_entry_id;
    ELSE
        target_entry_id := NEW.journal_entry_id;
    END IF;

    -- Skip check if the parent entry itself was deleted (e.g. draft cleanup).
    IF NOT EXISTS (SELECT 1 FROM journal_entries WHERE id = target_entry_id) THEN
        RETURN NULL;
    END IF;

    SELECT COALESCE(SUM(debit), 0), COALESCE(SUM(credit), 0), COUNT(*)
    INTO total_debit, total_credit, line_count
    FROM journal_lines
    WHERE journal_entry_id = target_entry_id;

    IF line_count < 2 THEN
        RAISE EXCEPTION 'Double-entry violation: journal % must have at least 2 lines (got %)', target_entry_id, line_count;
    END IF;

    IF total_debit <> total_credit OR total_debit <= 0 THEN
        RAISE EXCEPTION 'Double-entry violation: journal % is unbalanced (debit=%, credit=%)', target_entry_id, total_debit, total_credit;
    END IF;

    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_enforce_balanced_journal ON journal_lines;
CREATE CONSTRAINT TRIGGER trg_enforce_balanced_journal
AFTER INSERT OR UPDATE OR DELETE ON journal_lines
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION enforce_balanced_journal();

-- =============================================================================
-- Row-Level Security (FORCE ROW LEVEL SECURITY on all 6 tables)
-- =============================================================================

ALTER TABLE funds ENABLE ROW LEVEL SECURITY;
ALTER TABLE funds FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON funds;
CREATE POLICY tenant_isolation_policy ON funds
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

ALTER TABLE accounts ENABLE ROW LEVEL SECURITY;
ALTER TABLE accounts FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON accounts;
CREATE POLICY tenant_isolation_policy ON accounts
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

ALTER TABLE journal_entries ENABLE ROW LEVEL SECURITY;
ALTER TABLE journal_entries FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON journal_entries;
CREATE POLICY tenant_isolation_policy ON journal_entries
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

ALTER TABLE journal_lines ENABLE ROW LEVEL SECURITY;
ALTER TABLE journal_lines FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON journal_lines;
CREATE POLICY tenant_isolation_policy ON journal_lines
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

ALTER TABLE fiscal_periods ENABLE ROW LEVEL SECURITY;
ALTER TABLE fiscal_periods FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON fiscal_periods;
CREATE POLICY tenant_isolation_policy ON fiscal_periods
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

ALTER TABLE outbox_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE outbox_events FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON outbox_events;
CREATE POLICY tenant_isolation_policy ON outbox_events
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);
