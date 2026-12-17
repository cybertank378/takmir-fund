-- =============================================================================
-- MasjidFin SaaS - PostgreSQL 16 Initialization Script (saas-postgres + PgBouncer)
-- =============================================================================
-- Executed as: saas_admin (against container `saas-postgres`)
-- Creates:
--   1. Non-superuser application role `app_user` (enforces PostgreSQL RLS)
--   2. 5 isolated service databases:
--        - tenant_iam_db
--        - ledger_db
--        - donation_db
--        - reporting_db
--        - audit_db
--   3. Schema `public` & default table/sequence privileges for `app_user`
--   4. Schema `pgbouncer` & `pgbouncer.user_lookup(text)` on all 5 DBs
--      so PgBouncer (127.0.0.1:6432) can authenticate `app_user` & `saas_admin`
-- =============================================================================

-- 1. Create non-superuser role `app_user` (MUST NOT have SUPERUSER or BYPASSRLS)
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'app_user') THEN
        CREATE ROLE app_user
            LOGIN
            PASSWORD 'app_password'
            NOSUPERUSER
            NOCREATEDB
            NOCREATEROLE
            NOINHERIT
            NOBYPASSRLS;
    END IF;
END
$$;

-- 2. Create 5 separate databases (idempotent via psql \gexec)
SELECT 'CREATE DATABASE tenant_iam_db' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'tenant_iam_db')\gexec
SELECT 'CREATE DATABASE ledger_db'     WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'ledger_db')\gexec
SELECT 'CREATE DATABASE donation_db'   WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'donation_db')\gexec
SELECT 'CREATE DATABASE reporting_db'  WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'reporting_db')\gexec
SELECT 'CREATE DATABASE audit_db'      WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'audit_db')\gexec

-- 3. Grant CONNECT privilege on all 5 databases to `app_user` (and `pgbouncer_auth` if present)
GRANT CONNECT ON DATABASE tenant_iam_db TO app_user;
GRANT CONNECT ON DATABASE ledger_db     TO app_user;
GRANT CONNECT ON DATABASE donation_db   TO app_user;
GRANT CONNECT ON DATABASE reporting_db  TO app_user;
GRANT CONNECT ON DATABASE audit_db      TO app_user;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'pgbouncer_auth') THEN
        GRANT CONNECT ON DATABASE tenant_iam_db TO pgbouncer_auth;
        GRANT CONNECT ON DATABASE ledger_db     TO pgbouncer_auth;
        GRANT CONNECT ON DATABASE donation_db   TO pgbouncer_auth;
        GRANT CONNECT ON DATABASE reporting_db  TO pgbouncer_auth;
        GRANT CONNECT ON DATABASE audit_db      TO pgbouncer_auth;
    END IF;
END
$$;

-- 4. Configure schema `public`, default privileges, and `pgbouncer.user_lookup` on each DB

-- ---- tenant_iam_db ----
\connect tenant_iam_db
GRANT USAGE ON SCHEMA public TO app_user;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO app_user;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO app_user;
ALTER DEFAULT PRIVILEGES FOR ROLE saas_admin IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO app_user;
ALTER DEFAULT PRIVILEGES FOR ROLE saas_admin IN SCHEMA public
    GRANT USAGE, SELECT ON SEQUENCES TO app_user;

CREATE SCHEMA IF NOT EXISTS pgbouncer;
CREATE OR REPLACE FUNCTION pgbouncer.user_lookup(i_username text, OUT uname text, OUT phash text)
RETURNS record LANGUAGE plpgsql SECURITY DEFINER AS $$
BEGIN
    SELECT usename, passwd FROM pg_catalog.pg_shadow WHERE usename = i_username INTO uname, phash;
    RETURN;
END;
$$;
REVOKE ALL ON SCHEMA pgbouncer FROM PUBLIC;
REVOKE ALL ON FUNCTION pgbouncer.user_lookup(text) FROM PUBLIC;
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'pgbouncer_auth') THEN
        GRANT USAGE ON SCHEMA pgbouncer TO pgbouncer_auth;
        GRANT EXECUTE ON FUNCTION pgbouncer.user_lookup(text) TO pgbouncer_auth;
    END IF;
END
$$;

-- ---- ledger_db ----
\connect ledger_db
GRANT USAGE ON SCHEMA public TO app_user;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO app_user;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO app_user;
ALTER DEFAULT PRIVILEGES FOR ROLE saas_admin IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO app_user;
ALTER DEFAULT PRIVILEGES FOR ROLE saas_admin IN SCHEMA public
    GRANT USAGE, SELECT ON SEQUENCES TO app_user;

CREATE SCHEMA IF NOT EXISTS pgbouncer;
CREATE OR REPLACE FUNCTION pgbouncer.user_lookup(i_username text, OUT uname text, OUT phash text)
RETURNS record LANGUAGE plpgsql SECURITY DEFINER AS $$
BEGIN
    SELECT usename, passwd FROM pg_catalog.pg_shadow WHERE usename = i_username INTO uname, phash;
    RETURN;
END;
$$;
REVOKE ALL ON SCHEMA pgbouncer FROM PUBLIC;
REVOKE ALL ON FUNCTION pgbouncer.user_lookup(text) FROM PUBLIC;
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'pgbouncer_auth') THEN
        GRANT USAGE ON SCHEMA pgbouncer TO pgbouncer_auth;
        GRANT EXECUTE ON FUNCTION pgbouncer.user_lookup(text) TO pgbouncer_auth;
    END IF;
END
$$;

-- ---- donation_db ----
\connect donation_db
GRANT USAGE ON SCHEMA public TO app_user;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO app_user;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO app_user;
ALTER DEFAULT PRIVILEGES FOR ROLE saas_admin IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO app_user;
ALTER DEFAULT PRIVILEGES FOR ROLE saas_admin IN SCHEMA public
    GRANT USAGE, SELECT ON SEQUENCES TO app_user;

CREATE SCHEMA IF NOT EXISTS pgbouncer;
CREATE OR REPLACE FUNCTION pgbouncer.user_lookup(i_username text, OUT uname text, OUT phash text)
RETURNS record LANGUAGE plpgsql SECURITY DEFINER AS $$
BEGIN
    SELECT usename, passwd FROM pg_catalog.pg_shadow WHERE usename = i_username INTO uname, phash;
    RETURN;
END;
$$;
REVOKE ALL ON SCHEMA pgbouncer FROM PUBLIC;
REVOKE ALL ON FUNCTION pgbouncer.user_lookup(text) FROM PUBLIC;
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'pgbouncer_auth') THEN
        GRANT USAGE ON SCHEMA pgbouncer TO pgbouncer_auth;
        GRANT EXECUTE ON FUNCTION pgbouncer.user_lookup(text) TO pgbouncer_auth;
    END IF;
END
$$;

-- ---- reporting_db ----
\connect reporting_db
GRANT USAGE ON SCHEMA public TO app_user;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO app_user;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO app_user;
ALTER DEFAULT PRIVILEGES FOR ROLE saas_admin IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO app_user;
ALTER DEFAULT PRIVILEGES FOR ROLE saas_admin IN SCHEMA public
    GRANT USAGE, SELECT ON SEQUENCES TO app_user;

CREATE SCHEMA IF NOT EXISTS pgbouncer;
CREATE OR REPLACE FUNCTION pgbouncer.user_lookup(i_username text, OUT uname text, OUT phash text)
RETURNS record LANGUAGE plpgsql SECURITY DEFINER AS $$
BEGIN
    SELECT usename, passwd FROM pg_catalog.pg_shadow WHERE usename = i_username INTO uname, phash;
    RETURN;
END;
$$;
REVOKE ALL ON SCHEMA pgbouncer FROM PUBLIC;
REVOKE ALL ON FUNCTION pgbouncer.user_lookup(text) FROM PUBLIC;
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'pgbouncer_auth') THEN
        GRANT USAGE ON SCHEMA pgbouncer TO pgbouncer_auth;
        GRANT EXECUTE ON FUNCTION pgbouncer.user_lookup(text) TO pgbouncer_auth;
    END IF;
END
$$;

-- ---- audit_db ----
\connect audit_db
GRANT USAGE ON SCHEMA public TO app_user;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO app_user;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO app_user;
ALTER DEFAULT PRIVILEGES FOR ROLE saas_admin IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO app_user;
ALTER DEFAULT PRIVILEGES FOR ROLE saas_admin IN SCHEMA public
    GRANT USAGE, SELECT ON SEQUENCES TO app_user;

CREATE SCHEMA IF NOT EXISTS pgbouncer;
CREATE OR REPLACE FUNCTION pgbouncer.user_lookup(i_username text, OUT uname text, OUT phash text)
RETURNS record LANGUAGE plpgsql SECURITY DEFINER AS $$
BEGIN
    SELECT usename, passwd FROM pg_catalog.pg_shadow WHERE usename = i_username INTO uname, phash;
    RETURN;
END;
$$;
REVOKE ALL ON SCHEMA pgbouncer FROM PUBLIC;
REVOKE ALL ON FUNCTION pgbouncer.user_lookup(text) FROM PUBLIC;
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'pgbouncer_auth') THEN
        GRANT USAGE ON SCHEMA pgbouncer TO pgbouncer_auth;
        GRANT EXECUTE ON FUNCTION pgbouncer.user_lookup(text) TO pgbouncer_auth;
    END IF;
END
$$;
