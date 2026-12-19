-- =============================================================================
-- tenant_iam_db - Migration 0006: SaaS Plan Entitlements & SUPER_ADMIN Billing
-- =============================================================================

ALTER TABLE subscriptions
    DROP CONSTRAINT IF EXISTS subscriptions_status_check;

ALTER TABLE subscriptions
    ADD CONSTRAINT subscriptions_status_check
    CHECK (status IN ('ACTIVE', 'TRIAL', 'PAST_DUE', 'CANCELED'));

ALTER TABLE subscription_upgrade_requests
    ADD COLUMN IF NOT EXISTS reviewed_by UUID,
    ADD COLUMN IF NOT EXISTS reviewed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS review_notes TEXT NOT NULL DEFAULT '';

-- RLS-safe SECURITY DEFINER functions for SUPER_ADMIN cross-tenant billing management.

CREATE OR REPLACE FUNCTION admin_list_subscription_upgrades(
    p_status VARCHAR DEFAULT '',
    p_limit INT DEFAULT 20,
    p_offset INT DEFAULT 0
)
RETURNS TABLE (
    id UUID,
    tenant_id UUID,
    mosque_name VARCHAR,
    slug VARCHAR,
    current_plan VARCHAR,
    target_plan VARCHAR,
    contact_name VARCHAR,
    contact_phone VARCHAR,
    notes TEXT,
    status VARCHAR,
    requested_by UUID,
    reviewed_by UUID,
    reviewed_at TIMESTAMPTZ,
    review_notes TEXT,
    created_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ
)
LANGUAGE sql
SECURITY DEFINER
SET search_path = public
AS $$
    SELECT
        r.id,
        r.tenant_id,
        COALESCE(tc.mosque_name, '')::VARCHAR AS mosque_name,
        COALESCE(tc.slug, '')::VARCHAR AS slug,
        r.current_plan,
        r.target_plan,
        r.contact_name,
        r.contact_phone,
        r.notes,
        r.status,
        r.requested_by,
        r.reviewed_by,
        r.reviewed_at,
        r.review_notes,
        r.created_at,
        r.updated_at
    FROM subscription_upgrade_requests r
    LEFT JOIN tenant_configs tc ON tc.tenant_id = r.tenant_id
    WHERE (p_status = '' OR r.status = upper(trim(p_status)))
    ORDER BY r.created_at DESC
    LIMIT GREATEST(p_limit, 1)
    OFFSET GREATEST(p_offset, 0);
$$;

CREATE OR REPLACE FUNCTION admin_count_subscription_upgrades(
    p_status VARCHAR DEFAULT ''
)
RETURNS BIGINT
LANGUAGE sql
SECURITY DEFINER
SET search_path = public
AS $$
    SELECT COUNT(*)
    FROM subscription_upgrade_requests r
    WHERE (p_status = '' OR r.status = upper(trim(p_status)));
$$;

CREATE OR REPLACE FUNCTION admin_review_subscription_upgrade(
    p_request_id UUID,
    p_action VARCHAR,
    p_reviewer_id UUID,
    p_notes TEXT DEFAULT ''
)
RETURNS TABLE (
    id UUID,
    tenant_id UUID,
    mosque_name VARCHAR,
    slug VARCHAR,
    current_plan VARCHAR,
    target_plan VARCHAR,
    contact_name VARCHAR,
    contact_phone VARCHAR,
    notes TEXT,
    status VARCHAR,
    requested_by UUID,
    reviewed_by UUID,
    reviewed_at TIMESTAMPTZ,
    review_notes TEXT,
    created_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ
)
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = public
AS $$
DECLARE
    v_req subscription_upgrade_requests%ROWTYPE;
    v_new_status VARCHAR(20);
BEGIN
    SELECT * INTO v_req
    FROM subscription_upgrade_requests
    WHERE subscription_upgrade_requests.id = p_request_id
    FOR UPDATE;

    IF NOT FOUND THEN
        RAISE EXCEPTION 'UPGRADE_REQUEST_NOT_FOUND';
    END IF;

    IF v_req.status <> 'PENDING' THEN
        RAISE EXCEPTION 'UPGRADE_ALREADY_REVIEWED';
    END IF;

    IF upper(trim(p_action)) = 'APPROVE' THEN
        v_new_status := 'APPROVED';
    ELSIF upper(trim(p_action)) = 'REJECT' THEN
        v_new_status := 'REJECTED';
    ELSE
        RAISE EXCEPTION 'INVALID_REVIEW_ACTION';
    END IF;

    UPDATE subscription_upgrade_requests
    SET status = v_new_status,
        reviewed_by = p_reviewer_id,
        reviewed_at = NOW(),
        review_notes = COALESCE(p_notes, ''),
        updated_at = NOW()
    WHERE subscription_upgrade_requests.id = p_request_id;

    IF v_new_status = 'APPROVED' THEN
        INSERT INTO subscriptions (id, tenant_id, plan_code, status, created_at, updated_at)
        VALUES (gen_random_uuid(), v_req.tenant_id, v_req.target_plan, 'ACTIVE', NOW(), NOW())
        ON CONFLICT (tenant_id) DO UPDATE SET
            plan_code = EXCLUDED.plan_code,
            status = 'ACTIVE',
            updated_at = NOW();

        INSERT INTO outbox_events (id, tenant_id, aggregate_type, aggregate_id, event_type, payload)
        VALUES (
            gen_random_uuid(),
            v_req.tenant_id,
            'subscription',
            v_req.tenant_id,
            'masjidfin.tenant.subscription_updated',
            jsonb_build_object(
                'tenant_id', v_req.tenant_id::text,
                'request_id', v_req.id::text,
                'previous_plan', v_req.current_plan,
                'plan_code', v_req.target_plan,
                'status', 'ACTIVE',
                'reviewed_by', p_reviewer_id::text,
                'reviewed_at', NOW()
            )
        );
    END IF;

    RETURN QUERY
    SELECT
        r.id,
        r.tenant_id,
        COALESCE(tc.mosque_name, '')::VARCHAR AS mosque_name,
        COALESCE(tc.slug, '')::VARCHAR AS slug,
        r.current_plan,
        r.target_plan,
        r.contact_name,
        r.contact_phone,
        r.notes,
        r.status,
        r.requested_by,
        r.reviewed_by,
        r.reviewed_at,
        r.review_notes,
        r.created_at,
        r.updated_at
    FROM subscription_upgrade_requests r
    LEFT JOIN tenant_configs tc ON tc.tenant_id = r.tenant_id
    WHERE r.id = p_request_id;
END;
$$;

CREATE OR REPLACE FUNCTION admin_upsert_tenant_subscription(
    p_tenant_id UUID,
    p_plan_code VARCHAR,
    p_status VARCHAR,
    p_current_period_end TIMESTAMPTZ DEFAULT NULL
)
RETURNS TABLE (
    id UUID,
    tenant_id UUID,
    plan_code VARCHAR,
    status VARCHAR,
    current_period_end TIMESTAMPTZ,
    created_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ
)
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = public
AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM tenant_configs tc WHERE tc.tenant_id = p_tenant_id) THEN
        RAISE EXCEPTION 'TENANT_NOT_FOUND';
    END IF;

    INSERT INTO subscriptions (id, tenant_id, plan_code, status, current_period_end, created_at, updated_at)
    VALUES (gen_random_uuid(), p_tenant_id, upper(trim(p_plan_code)), upper(trim(p_status)), p_current_period_end, NOW(), NOW())
    ON CONFLICT (tenant_id) DO UPDATE SET
        plan_code = EXCLUDED.plan_code,
        status = EXCLUDED.status,
        current_period_end = EXCLUDED.current_period_end,
        updated_at = NOW();

    INSERT INTO outbox_events (id, tenant_id, aggregate_type, aggregate_id, event_type, payload)
    VALUES (
        gen_random_uuid(),
        p_tenant_id,
        'subscription',
        p_tenant_id,
        'masjidfin.tenant.subscription_updated',
        jsonb_build_object(
            'tenant_id', p_tenant_id::text,
            'plan_code', upper(trim(p_plan_code)),
            'status', upper(trim(p_status)),
            'current_period_end', p_current_period_end,
            'updated_at', NOW()
        )
    );

    RETURN QUERY
    SELECT s.id, s.tenant_id, s.plan_code, s.status, s.current_period_end, s.created_at, s.updated_at
    FROM subscriptions s
    WHERE s.tenant_id = p_tenant_id;
END;
$$;

REVOKE ALL ON FUNCTION admin_list_subscription_upgrades(VARCHAR, INT, INT) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION admin_list_subscription_upgrades(VARCHAR, INT, INT) TO app_user;

REVOKE ALL ON FUNCTION admin_count_subscription_upgrades(VARCHAR) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION admin_count_subscription_upgrades(VARCHAR) TO app_user;

REVOKE ALL ON FUNCTION admin_review_subscription_upgrade(UUID, VARCHAR, UUID, TEXT) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION admin_review_subscription_upgrade(UUID, VARCHAR, UUID, TEXT) TO app_user;

REVOKE ALL ON FUNCTION admin_upsert_tenant_subscription(UUID, VARCHAR, VARCHAR, TIMESTAMPTZ) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION admin_upsert_tenant_subscription(UUID, VARCHAR, VARCHAR, TIMESTAMPTZ) TO app_user;
