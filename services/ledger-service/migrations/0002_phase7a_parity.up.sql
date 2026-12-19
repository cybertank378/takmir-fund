-- =============================================================================
-- ledger_db - Migration 0002: Phase 7A Parity (Fund metadata, Journal rejection, Bank Reconciliation)
-- =============================================================================

ALTER TABLE funds
    ADD COLUMN IF NOT EXISTS description TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS is_system BOOLEAN NOT NULL DEFAULT FALSE;

UPDATE funds
SET is_system = TRUE
WHERE code IN ('OPR', 'ZKT', 'WKF', 'PMB', 'YTM');

ALTER TABLE journal_entries
    ADD COLUMN IF NOT EXISTS rejected_by UUID,
    ADD COLUMN IF NOT EXISTS rejected_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS rejection_reason TEXT;

CREATE TABLE IF NOT EXISTS bank_reconciliations (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    batch_id UUID NOT NULL,
    idempotency_key VARCHAR(128),
    account_id UUID REFERENCES accounts(id),
    transaction_date DATE NOT NULL,
    description TEXT NOT NULL,
    amount BIGINT NOT NULL CHECK (amount > 0),
    direction VARCHAR(10) NOT NULL CHECK (direction IN ('INFLOW', 'OUTFLOW')),
    reference_no VARCHAR(120) NOT NULL DEFAULT '',
    status VARCHAR(20) NOT NULL DEFAULT 'UNMATCHED' CHECK (status IN ('UNMATCHED', 'MATCHED')),
    matched_journal_id UUID REFERENCES journal_entries(id),
    matched_by UUID,
    matched_at TIMESTAMPTZ,
    created_by UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_bank_reconciliations_tenant_status
    ON bank_reconciliations (tenant_id, status, transaction_date DESC);

CREATE INDEX IF NOT EXISTS idx_bank_reconciliations_tenant_idem
    ON bank_reconciliations (tenant_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_bank_reconciliations_matched_journal
    ON bank_reconciliations (tenant_id, matched_journal_id)
    WHERE matched_journal_id IS NOT NULL;

ALTER TABLE bank_reconciliations ENABLE ROW LEVEL SECURITY;
ALTER TABLE bank_reconciliations FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON bank_reconciliations;
CREATE POLICY tenant_isolation_policy ON bank_reconciliations
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);
