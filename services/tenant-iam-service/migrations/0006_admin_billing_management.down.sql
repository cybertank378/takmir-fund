DROP FUNCTION IF EXISTS admin_upsert_tenant_subscription(UUID, VARCHAR, VARCHAR, TIMESTAMPTZ);
DROP FUNCTION IF EXISTS admin_review_subscription_upgrade(UUID, VARCHAR, UUID, TEXT);
DROP FUNCTION IF EXISTS admin_count_subscription_upgrades(VARCHAR);
DROP FUNCTION IF EXISTS admin_list_subscription_upgrades(VARCHAR, INT, INT);

ALTER TABLE subscription_upgrade_requests
    DROP COLUMN IF EXISTS review_notes,
    DROP COLUMN IF EXISTS reviewed_at,
    DROP COLUMN IF EXISTS reviewed_by;
