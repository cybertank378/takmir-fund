-- =============================================================================
-- tenant_iam_db - Migration 0001: Initial Schema + PostgreSQL RLS (ADR-006)
-- =============================================================================
-- User & Mosque master identity lives in `db_takmir` (TakmirDigital).
-- This database stores SaaS financial configuration, finance RBAC roles,
-- subscriptions, and transactional outbox events per tenant (tenant_id = mosques.id).
-- =============================================================================

CREATE TABLE IF NOT EXISTS tenant_configs (
    tenant_id UUID PRIMARY KEY,
    slug VARCHAR(100) NOT NULL UNIQUE,
    custom_domain VARCHAR(255) UNIQUE,
    timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Jakarta',
    approval_threshold BIGINT NOT NULL DEFAULT 1000000 CHECK (approval_threshold >= 0),
    public_transparency_enabled BOOLEAN NOT NULL DEFAULT TRUE,
    payment_gateway_config JSONB NOT NULL DEFAULT '{}'::jsonb,
    status VARCHAR(20) NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'SUSPENDED')),
    activated_by UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS tenant_finance_roles (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL REFERENCES tenant_configs(tenant_id) ON DELETE CASCADE,
    user_id UUID NOT NULL,
    finance_role VARCHAR(20) NOT NULL CHECK (finance_role IN ('OWNER', 'TREASURER', 'AUDITOR', 'STAFF')),
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    assigned_by UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_tenant_finance_roles_tenant_user
    ON tenant_finance_roles (tenant_id, user_id) WHERE is_active = TRUE;

CREATE TABLE IF NOT EXISTS subscriptions (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL REFERENCES tenant_configs(tenant_id) ON DELETE CASCADE,
    plan_code VARCHAR(20) NOT NULL DEFAULT 'FREE' CHECK (plan_code IN ('FREE', 'PRO', 'ENTERPRISE')),
    status VARCHAR(20) NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'PAST_DUE', 'CANCELED')),
    current_period_end TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id)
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
    ON outbox_events (created_at ASC) WHERE published_at IS NULL;

-- =============================================================================
-- Row-Level Security (FORCE ROW LEVEL SECURITY on every tenant table)
-- =============================================================================

ALTER TABLE tenant_configs ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenant_configs FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON tenant_configs;
CREATE POLICY tenant_isolation_policy ON tenant_configs
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

ALTER TABLE tenant_finance_roles ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenant_finance_roles FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON tenant_finance_roles;
CREATE POLICY tenant_isolation_policy ON tenant_finance_roles
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

ALTER TABLE subscriptions ENABLE ROW LEVEL SECURITY;
ALTER TABLE subscriptions FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON subscriptions;
CREATE POLICY tenant_isolation_policy ON subscriptions
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);

ALTER TABLE outbox_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE outbox_events FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation_policy ON outbox_events;
CREATE POLICY tenant_isolation_policy ON outbox_events
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);
