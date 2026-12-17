-- =============================================================================
-- reporting_db - Migration 0002: Async Report Jobs + PostgreSQL RLS
-- =============================================================================

CREATE TABLE IF NOT EXISTS report_jobs (
    id            UUID PRIMARY KEY,
    tenant_id     UUID NOT NULL,
    job_type      VARCHAR(32) NOT NULL
                      CHECK (job_type IN ('DONATION_SUMMARY', 'FINANCIAL_STATEMENT', 'WEEKLY_FRIDAY')),
    output_format VARCHAR(10) NOT NULL DEFAULT 'PDF'
                      CHECK (output_format IN ('PDF', 'XLSX')),
    status        VARCHAR(20) NOT NULL DEFAULT 'PENDING'
                      CHECK (status IN ('PENDING', 'PROCESSING', 'COMPLETED', 'FAILED')),
    requested_by  UUID NOT NULL,
    parameters    JSONB NOT NULL DEFAULT '{}'::jsonb,
    file_url      TEXT,
    error_message TEXT,
    started_at    TIMESTAMPTZ,
    completed_at  TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_report_jobs_pending
    ON report_jobs (created_at ASC)
    WHERE status = 'PENDING';

CREATE INDEX IF NOT EXISTS idx_report_jobs_tenant_created
    ON report_jobs (tenant_id, created_at DESC);

ALTER TABLE report_jobs ENABLE ROW LEVEL SECURITY;
ALTER TABLE report_jobs FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON report_jobs;
CREATE POLICY tenant_isolation_policy ON report_jobs
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);
