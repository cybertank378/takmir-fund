-- =============================================================================
-- tenant_iam_db - Migration 0007: Custom Domain Verification (CNAME + TXT DNS)
-- =============================================================================
-- Adds custom_domain_status, custom_domain_verify_token, and
-- custom_domain_verified_at to tenant_configs, creates a partial index for
-- verified custom domains, adds RLS-safe SECURITY DEFINER lookup
-- resolve_tenant_by_custom_domain(VARCHAR), and updates admin_list_tenants.
-- =============================================================================

ALTER TABLE tenant_configs
    ADD COLUMN IF NOT EXISTS custom_domain_status VARCHAR(20) NOT NULL DEFAULT 'UNCONFIGURED',
    ADD COLUMN IF NOT EXISTS custom_domain_verify_token VARCHAR(128),
    ADD COLUMN IF NOT EXISTS custom_domain_verified_at TIMESTAMPTZ;

ALTER TABLE tenant_configs
    DROP CONSTRAINT IF EXISTS tenant_configs_custom_domain_status_check;

ALTER TABLE tenant_configs
    ADD CONSTRAINT tenant_configs_custom_domain_status_check
    CHECK (custom_domain_status IN ('UNCONFIGURED', 'PENDING_DNS', 'VERIFIED', 'FAILED'));

CREATE INDEX IF NOT EXISTS idx_tenant_configs_verified_domain
    ON tenant_configs (lower(custom_domain))
    WHERE custom_domain IS NOT NULL AND custom_domain_status = 'VERIFIED';

-- RLS-safe SECURITY DEFINER function for On-Demand TLS check & API Gateway custom domain lookup.
-- Strictly returns rows ONLY when custom_domain_status = 'VERIFIED'.
CREATE OR REPLACE FUNCTION resolve_tenant_by_custom_domain(p_domain VARCHAR)
RETURNS TABLE (
    tenant_id UUID,
    slug VARCHAR,
    timezone VARCHAR,
    approval_threshold BIGINT,
    public_transparency_enabled BOOLEAN,
    status VARCHAR,
    payment_gateway_config JSONB,
    mosque_name VARCHAR,
    mosque_code VARCHAR,
    mosque_type VARCHAR,
    region VARCHAR,
    plan_code VARCHAR,
    subscription_status VARCHAR
)
LANGUAGE sql
SECURITY DEFINER
SET search_path = public
AS $$
    SELECT
        tc.tenant_id,
        tc.slug,
        tc.timezone,
        tc.approval_threshold,
        tc.public_transparency_enabled,
        tc.status,
        tc.payment_gateway_config,
        tc.mosque_name,
        tc.mosque_code,
        tc.mosque_type,
        tc.region,
        COALESCE(s.plan_code, 'FREE')::VARCHAR AS plan_code,
        COALESCE(s.status, 'ACTIVE')::VARCHAR AS subscription_status
    FROM tenant_configs tc
    LEFT JOIN subscriptions s ON s.tenant_id = tc.tenant_id
    WHERE tc.custom_domain IS NOT NULL
      AND lower(tc.custom_domain) = lower(trim(p_domain))
      AND tc.custom_domain_status = 'VERIFIED'
    LIMIT 1;
$$;

REVOKE ALL ON FUNCTION resolve_tenant_by_custom_domain(VARCHAR) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION resolve_tenant_by_custom_domain(VARCHAR) TO app_user;

-- Refresh admin_list_tenants to include custom domain verification metadata
DROP FUNCTION IF EXISTS admin_list_tenants(VARCHAR, VARCHAR, INT, INT);

CREATE OR REPLACE FUNCTION admin_list_tenants(
    p_search VARCHAR DEFAULT '',
    p_status VARCHAR DEFAULT '',
    p_limit INT DEFAULT 20,
    p_offset INT DEFAULT 0
)
RETURNS TABLE (
    tenant_id UUID,
    slug VARCHAR,
    custom_domain VARCHAR,
    custom_domain_status VARCHAR,
    custom_domain_verify_token VARCHAR,
    custom_domain_verified_at TIMESTAMPTZ,
    timezone VARCHAR,
    approval_threshold BIGINT,
    public_transparency_enabled BOOLEAN,
    payment_gateway_config JSONB,
    status VARCHAR,
    activated_by UUID,
    mosque_name VARCHAR,
    mosque_code VARCHAR,
    mosque_type VARCHAR,
    address TEXT,
    region VARCHAR,
    latitude DOUBLE PRECISION,
    longitude DOUBLE PRECISION,
    synced_at TIMESTAMPTZ,
    plan_code VARCHAR,
    subscription_status VARCHAR,
    created_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ
)
LANGUAGE sql
SECURITY DEFINER
SET search_path = public
AS $$
    SELECT
        tc.tenant_id,
        tc.slug,
        tc.custom_domain,
        tc.custom_domain_status,
        tc.custom_domain_verify_token,
        tc.custom_domain_verified_at,
        tc.timezone,
        tc.approval_threshold,
        tc.public_transparency_enabled,
        tc.payment_gateway_config,
        tc.status,
        tc.activated_by,
        tc.mosque_name,
        tc.mosque_code,
        tc.mosque_type,
        tc.address,
        tc.region,
        tc.latitude,
        tc.longitude,
        tc.synced_at,
        COALESCE(s.plan_code, 'FREE')::VARCHAR AS plan_code,
        COALESCE(s.status, 'INACTIVE')::VARCHAR AS subscription_status,
        tc.created_at,
        tc.updated_at
    FROM tenant_configs tc
    LEFT JOIN subscriptions s ON s.tenant_id = tc.tenant_id
    WHERE (p_status = '' OR tc.status = upper(trim(p_status)))
      AND (
          p_search = ''
          OR tc.slug ILIKE '%' || trim(p_search) || '%'
          OR tc.mosque_name ILIKE '%' || trim(p_search) || '%'
          OR COALESCE(tc.mosque_code, '') ILIKE '%' || trim(p_search) || '%'
          OR tc.region ILIKE '%' || trim(p_search) || '%'
      )
    ORDER BY tc.updated_at DESC
    LIMIT GREATEST(p_limit, 1)
    OFFSET GREATEST(p_offset, 0);
$$;

REVOKE ALL ON FUNCTION admin_list_tenants(VARCHAR, VARCHAR, INT, INT) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION admin_list_tenants(VARCHAR, VARCHAR, INT, INT) TO app_user;
