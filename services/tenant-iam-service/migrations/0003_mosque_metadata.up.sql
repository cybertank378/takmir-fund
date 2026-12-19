-- =============================================================================
-- tenant_iam_db - Migration 0003: Master Mosque Metadata + Super Admin Listing
-- =============================================================================
-- Adds master mosque/musholla metadata columns synced from TakmirDigital
-- (`/api/public/directory` & `/api/public/mosques/{code}`), supports PENDING
-- status for synced-but-unactivated mosques, and adds RLS-safe SECURITY DEFINER
-- admin listing functions for SUPER_ADMIN management endpoints.
-- =============================================================================

ALTER TABLE tenant_configs
    ADD COLUMN IF NOT EXISTS mosque_name VARCHAR(255) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS mosque_code VARCHAR(100),
    ADD COLUMN IF NOT EXISTS mosque_type VARCHAR(30) NOT NULL DEFAULT 'MASJID',
    ADD COLUMN IF NOT EXISTS address TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS region VARCHAR(150) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS latitude DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS longitude DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS synced_at TIMESTAMPTZ;

ALTER TABLE tenant_configs
    DROP CONSTRAINT IF EXISTS tenant_configs_status_check;

ALTER TABLE tenant_configs
    ADD CONSTRAINT tenant_configs_status_check
    CHECK (status IN ('ACTIVE', 'PENDING', 'SUSPENDED'));

CREATE INDEX IF NOT EXISTS idx_tenant_configs_status
    ON tenant_configs (status);

CREATE INDEX IF NOT EXISTS idx_tenant_configs_mosque_code
    ON tenant_configs (mosque_code) WHERE mosque_code IS NOT NULL;

-- RLS-safe SECURITY DEFINER function for SUPER_ADMIN cross-tenant listing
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

CREATE OR REPLACE FUNCTION admin_count_tenants(
    p_search VARCHAR DEFAULT '',
    p_status VARCHAR DEFAULT ''
)
RETURNS BIGINT
LANGUAGE sql
SECURITY DEFINER
SET search_path = public
AS $$
    SELECT COUNT(*)
    FROM tenant_configs tc
    WHERE (p_status = '' OR tc.status = upper(trim(p_status)))
      AND (
          p_search = ''
          OR tc.slug ILIKE '%' || trim(p_search) || '%'
          OR tc.mosque_name ILIKE '%' || trim(p_search) || '%'
          OR COALESCE(tc.mosque_code, '') ILIKE '%' || trim(p_search) || '%'
          OR tc.region ILIKE '%' || trim(p_search) || '%'
      );
$$;

REVOKE ALL ON FUNCTION admin_list_tenants(VARCHAR, VARCHAR, INT, INT) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION admin_list_tenants(VARCHAR, VARCHAR, INT, INT) TO app_user;

REVOKE ALL ON FUNCTION admin_count_tenants(VARCHAR, VARCHAR) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION admin_count_tenants(VARCHAR, VARCHAR) TO app_user;
