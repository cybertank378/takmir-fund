-- =============================================================================
-- tenant_iam_db - Migration 0004: Enrich resolve_tenant_by_slug with Mosque Identity
-- =============================================================================
-- Extends resolve_tenant_by_slug(VARCHAR) so GET /api/v1/public/{slug}/identity
-- returns mosque_name, mosque_type, and region without weakening RLS.
-- =============================================================================

DROP FUNCTION IF EXISTS resolve_tenant_by_slug(VARCHAR);

CREATE OR REPLACE FUNCTION resolve_tenant_by_slug(p_slug VARCHAR)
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
    region VARCHAR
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
        tc.region
    FROM tenant_configs tc
    WHERE tc.slug = lower(trim(p_slug))
    LIMIT 1;
$$;

REVOKE ALL ON FUNCTION resolve_tenant_by_slug(VARCHAR) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION resolve_tenant_by_slug(VARCHAR) TO app_user;
