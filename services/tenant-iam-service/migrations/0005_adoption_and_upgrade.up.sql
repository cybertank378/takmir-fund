-- =============================================================================
-- tenant_iam_db - Migration 0005: Adoption Stats + Subscription Upgrade Requests
-- =============================================================================

CREATE TABLE IF NOT EXISTS subscription_upgrade_requests (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL REFERENCES tenant_configs(tenant_id) ON DELETE CASCADE,
    current_plan VARCHAR(20) NOT NULL DEFAULT 'FREE' CHECK (current_plan IN ('FREE', 'PRO', 'ENTERPRISE')),
    target_plan VARCHAR(20) NOT NULL CHECK (target_plan IN ('PRO', 'ENTERPRISE')),
    contact_name VARCHAR(150) NOT NULL DEFAULT '',
    contact_phone VARCHAR(32) NOT NULL DEFAULT '',
    notes TEXT NOT NULL DEFAULT '',
    status VARCHAR(20) NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'APPROVED', 'REJECTED')),
    requested_by UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_sub_upgrade_requests_tenant_created
    ON subscription_upgrade_requests (tenant_id, created_at DESC);

ALTER TABLE subscription_upgrade_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE subscription_upgrade_requests FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON subscription_upgrade_requests;
CREATE POLICY tenant_isolation_policy ON subscription_upgrade_requests
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

-- RLS-safe SECURITY DEFINER function for SUPER_ADMIN & ADMIN_LTMNU adoption analytics.
-- Deliberately returns ONLY non-financial adoption & transparency metadata (NEVER private cash balances).
CREATE OR REPLACE FUNCTION admin_adoption_stats()
RETURNS TABLE (
    region VARCHAR,
    total_tenants BIGINT,
    masjid_count BIGINT,
    musholla_count BIGINT,
    active_count BIGINT,
    pending_count BIGINT,
    suspended_count BIGINT,
    public_transparency_count BIGINT
)
LANGUAGE sql
SECURITY DEFINER
SET search_path = public
AS $$
    SELECT
        COALESCE(NULLIF(TRIM(tc.region), ''), 'Belum Ditentukan')::VARCHAR AS region,
        COUNT(*)::BIGINT AS total_tenants,
        COUNT(*) FILTER (WHERE UPPER(COALESCE(tc.mosque_type, 'MASJID')) = 'MASJID')::BIGINT AS masjid_count,
        COUNT(*) FILTER (WHERE UPPER(COALESCE(tc.mosque_type, '')) IN ('MUSHOLLA', 'MUSHOLA'))::BIGINT AS musholla_count,
        COUNT(*) FILTER (WHERE tc.status = 'ACTIVE')::BIGINT AS active_count,
        COUNT(*) FILTER (WHERE tc.status = 'PENDING')::BIGINT AS pending_count,
        COUNT(*) FILTER (WHERE tc.status = 'SUSPENDED')::BIGINT AS suspended_count,
        COUNT(*) FILTER (WHERE tc.public_transparency_enabled = TRUE)::BIGINT AS public_transparency_count
    FROM tenant_configs tc
    GROUP BY COALESCE(NULLIF(TRIM(tc.region), ''), 'Belum Ditentukan')
    ORDER BY total_tenants DESC, region ASC;
$$;

REVOKE ALL ON FUNCTION admin_adoption_stats() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION admin_adoption_stats() TO app_user;
