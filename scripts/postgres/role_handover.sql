-- ONE-TIME ROLE HANDOVER for a PodLab database with migrations 0001-0010 applied.
-- Review docs/POSTGRES_ROLE_DESIGN.md and take a verified backup first.
-- Run interactively as the current PostgreSQL superuser while connected to
-- database podlab. Do not run this file twice.
--
-- All role, schema, table, and ACL changes below are transactional. Database
-- ownership is finalized separately because ALTER DATABASE OWNER cannot run
-- inside a transaction block (see finalize_database_owner.sql).
\set ON_ERROR_STOP on

BEGIN;

-- Refuse an accidental run against another database, partial schema, or a
-- database whose role handover has already started.
DO $$
DECLARE
    current_role_oid oid;
    database_owner oid;
    schema_owner oid;
    table_count integer;
    migration_count integer;
    min_version bigint;
    max_version bigint;
BEGIN
    SELECT oid INTO current_role_oid
    FROM pg_roles
    WHERE rolname = current_user
      AND rolsuper;

    IF current_database() <> 'podlab' OR current_role_oid IS NULL THEN
        RAISE EXCEPTION 'Run role handover connected to podlab as its current superuser';
    END IF;

    SELECT datdba INTO database_owner
    FROM pg_database
    WHERE datname = 'podlab';

    SELECT nspowner INTO schema_owner
    FROM pg_namespace
    WHERE nspname = 'public';

    IF database_owner <> current_role_oid OR schema_owner NOT IN (
        current_role_oid,
        (SELECT oid FROM pg_roles WHERE rolname = 'pg_database_owner')
    ) THEN
        RAISE EXCEPTION 'Expected current superuser to own database podlab; public schema must be owned by this role or pg_database_owner';
    END IF;

    SELECT COUNT(*) INTO table_count
    FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public'
      AND c.relkind IN ('r', 'p')
      AND c.relowner = current_role_oid;

    IF table_count <> 14 THEN
        RAISE EXCEPTION 'Expected 14 application tables owned by current superuser; found %', table_count;
    END IF;

    SELECT COUNT(*), MIN(version), MAX(version)
    INTO migration_count, min_version, max_version
    FROM public.schema_migrations;

    IF migration_count <> 10 OR min_version <> 1 OR max_version <> 10 THEN
        RAISE EXCEPTION 'Expected schema migrations 1 through 10; found count %, min %, max %',
            migration_count, min_version, max_version;
    END IF;

    IF EXISTS (
        SELECT 1 FROM pg_roles
        WHERE rolname IN ('podlab_owner', 'podlab_migrator', 'podlab_runtime')
    ) THEN
        RAISE EXCEPTION 'One or more target roles already exist; inspect manually instead of rerunning';
    END IF;
END $$;

CREATE ROLE podlab_owner
    NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;

CREATE ROLE podlab_migrator
    LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;

CREATE ROLE podlab_runtime
    LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS
    CONNECTION LIMIT 10;

GRANT podlab_owner TO podlab_migrator
    WITH INHERIT FALSE, SET TRUE, ADMIN FALSE;

-- Move schema/table ownership away from the application login. Database
-- ownership is finalized after this transaction in a separate script.
ALTER SCHEMA public OWNER TO podlab_owner;

ALTER TABLE public.schema_migrations OWNER TO podlab_owner;
ALTER TABLE public.users OWNER TO podlab_owner;
ALTER TABLE public.refresh_tokens OWNER TO podlab_owner;
ALTER TABLE public.wallets OWNER TO podlab_owner;
ALTER TABLE public.wallet_ledger_entries OWNER TO podlab_owner;
ALTER TABLE public.wallet_reservations OWNER TO podlab_owner;
ALTER TABLE public.payments OWNER TO podlab_owner;
ALTER TABLE public.payment_events OWNER TO podlab_owner;
ALTER TABLE public.containers OWNER TO podlab_owner;
ALTER TABLE public.container_jobs OWNER TO podlab_owner;
ALTER TABLE public.ai_usage_records OWNER TO podlab_owner;
ALTER TABLE public.wallet_transfers OWNER TO podlab_owner;
ALTER TABLE public.wallet_transfer_intents OWNER TO podlab_owner;
ALTER TABLE public.rate_limit_buckets OWNER TO podlab_owner;
ALTER FUNCTION public.cleanup_expired_wallet_transfer_intents(INTEGER) OWNER TO podlab_owner;
ALTER FUNCTION public.cleanup_expired_rate_limit_buckets(INTEGER) OWNER TO podlab_owner;

-- Remove broad schema/table/sequence access. The runtime role receives only
-- the explicit table grants below. No app-owned sequence exists in migrations.
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
REVOKE ALL PRIVILEGES ON SCHEMA public FROM podlab_runtime;
GRANT USAGE ON SCHEMA public TO podlab_runtime;

REVOKE ALL PRIVILEGES ON ALL TABLES IN SCHEMA public FROM PUBLIC, podlab_runtime;
REVOKE ALL PRIVILEGES ON ALL SEQUENCES IN SCHEMA public FROM PUBLIC, podlab_runtime;

GRANT SELECT, INSERT ON TABLE public.users TO podlab_runtime;
GRANT SELECT, INSERT, UPDATE ON TABLE public.refresh_tokens TO podlab_runtime;
GRANT SELECT, INSERT, UPDATE ON TABLE public.wallets TO podlab_runtime;
GRANT SELECT, INSERT ON TABLE public.wallet_ledger_entries TO podlab_runtime;
GRANT SELECT, INSERT, UPDATE ON TABLE public.wallet_reservations TO podlab_runtime;
GRANT SELECT, INSERT, UPDATE ON TABLE public.payments TO podlab_runtime;
GRANT SELECT, INSERT ON TABLE public.payment_events TO podlab_runtime;
GRANT SELECT, INSERT, UPDATE ON TABLE public.containers TO podlab_runtime;
GRANT SELECT, INSERT, UPDATE ON TABLE public.container_jobs TO podlab_runtime;
GRANT SELECT, INSERT ON TABLE public.ai_usage_records TO podlab_runtime;
GRANT SELECT, INSERT ON TABLE public.wallet_transfers TO podlab_runtime;
GRANT SELECT, INSERT ON TABLE public.wallet_transfer_intents TO podlab_runtime;
GRANT UPDATE (status, transfer_id, confirmed_at) ON TABLE public.wallet_transfer_intents TO podlab_runtime;
GRANT EXECUTE ON FUNCTION public.cleanup_expired_wallet_transfer_intents(INTEGER) TO podlab_runtime;
GRANT SELECT, INSERT, UPDATE ON TABLE public.rate_limit_buckets TO podlab_runtime;
GRANT EXECUTE ON FUNCTION public.cleanup_expired_rate_limit_buckets(INTEGER) TO podlab_runtime;

-- Do not grant anything on schema_migrations to the runtime role.
-- Do not add blanket default table grants: every future migration must add
-- explicit per-table runtime GRANT statements after creating its table.
ALTER DEFAULT PRIVILEGES FOR ROLE podlab_owner IN SCHEMA public
    REVOKE ALL PRIVILEGES ON TABLES FROM PUBLIC;
ALTER DEFAULT PRIVILEGES FOR ROLE podlab_owner IN SCHEMA public
    REVOKE ALL PRIVILEGES ON SEQUENCES FROM PUBLIC;

-- TEMP is unnecessary for API/worker and is currently inherited from PUBLIC.
REVOKE TEMPORARY ON DATABASE podlab FROM PUBLIC;

GRANT CONNECT ON DATABASE podlab TO podlab_migrator, podlab_runtime;

COMMIT;

\echo 'Transactional role, schema, table ownership, and grant changes committed.'
\echo 'Next: run scripts/postgres/finalize_database_owner.sql outside a transaction.'
\echo 'Then set passwords with psql \password and run verify_runtime_role.sql.'
