DROP FUNCTION IF EXISTS admin_count_tenants(VARCHAR, VARCHAR);
DROP FUNCTION IF EXISTS admin_list_tenants(VARCHAR, VARCHAR, INT, INT);

DROP INDEX IF EXISTS idx_tenant_configs_mosque_code;
DROP INDEX IF EXISTS idx_tenant_configs_status;

ALTER TABLE tenant_configs
    DROP COLUMN IF EXISTS synced_at,
    DROP COLUMN IF EXISTS longitude,
    DROP COLUMN IF EXISTS latitude,
    DROP COLUMN IF EXISTS region,
    DROP COLUMN IF EXISTS address,
    DROP COLUMN IF EXISTS mosque_type,
    DROP COLUMN IF EXISTS mosque_code,
    DROP COLUMN IF EXISTS mosque_name;
