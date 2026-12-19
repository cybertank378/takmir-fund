-- Rollback Migration 0007: Custom Domain Verification
DROP FUNCTION IF EXISTS resolve_tenant_by_custom_domain(VARCHAR);
DROP INDEX IF EXISTS idx_tenant_configs_verified_domain;

DROP FUNCTION IF EXISTS admin_list_tenants(VARCHAR, VARCHAR, INT, INT);

ALTER TABLE tenant_configs
    DROP CONSTRAINT IF EXISTS tenant_configs_custom_domain_status_check,
    DROP COLUMN IF EXISTS custom_domain_verified_at,
    DROP COLUMN IF EXISTS custom_domain_verify_token,
    DROP COLUMN IF EXISTS custom_domain_status;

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
