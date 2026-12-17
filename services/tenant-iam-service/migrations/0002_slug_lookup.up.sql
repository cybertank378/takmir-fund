-- =============================================================================
-- tenant_iam_db - Migration 0002: Public Slug Resolution Function (RLS-Safe)
-- =============================================================================
-- Allows non-superuser `app_user` to resolve a public mosque slug to its
-- tenant_id, status, and payment_gateway_config without weakening RLS on
-- tenant_configs.
-- =============================================================================

CREATE OR REPLACE FUNCTION resolve_tenant_by_slug(p_slug VARCHAR)
RETURNS TABLE (
    tenant_id UUID,
    slug VARCHAR,
    timezone VARCHAR,
    approval_threshold BIGINT,
    public_transparency_enabled BOOLEAN,
    status VARCHAR,
    payment_gateway_config JSONB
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
        tc.payment_gateway_config
    FROM tenant_configs tc
    WHERE tc.slug = lower(trim(p_slug))
    LIMIT 1;
$$;

REVOKE ALL ON FUNCTION resolve_tenant_by_slug(VARCHAR) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION resolve_tenant_by_slug(VARCHAR) TO app_user;
