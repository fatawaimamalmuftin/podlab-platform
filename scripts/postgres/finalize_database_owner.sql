-- Finalize database ownership after role_handover.sql committed.
-- ALTER DATABASE ... OWNER cannot run inside a transaction block.
-- Run as the existing local PostgreSQL superuser while connected to podlab.
\set ON_ERROR_STOP on

DO $$
DECLARE
    current_role_oid oid;
    owner_role_oid oid;
    database_owner oid;
    schema_owner oid;
    owned_table_count integer;
BEGIN
    SELECT oid INTO current_role_oid
    FROM pg_roles
    WHERE rolname = current_user
      AND rolsuper;

    IF current_database() <> 'podlab' OR current_role_oid IS NULL THEN
        RAISE EXCEPTION 'Run this finalization connected to podlab as its current superuser';
    END IF;

    SELECT oid INTO owner_role_oid
    FROM pg_roles
    WHERE rolname = 'podlab_owner'
      AND NOT rolcanlogin
      AND NOT rolsuper
      AND NOT rolcreatedb
      AND NOT rolcreaterole
      AND NOT rolreplication
      AND NOT rolbypassrls;

    IF owner_role_oid IS NULL THEN
        RAISE EXCEPTION 'Least-privilege podlab_owner role is missing or has unsafe flags';
    END IF;

    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'podlab_migrator' AND rolcanlogin)
       OR NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'podlab_runtime' AND rolcanlogin) THEN
        RAISE EXCEPTION 'podlab_migrator or podlab_runtime is missing';
    END IF;

    SELECT datdba INTO database_owner
    FROM pg_database
    WHERE datname = 'podlab';

    IF database_owner NOT IN (current_role_oid, owner_role_oid) THEN
        RAISE EXCEPTION 'Database owner is neither the expected old nor new owner';
    END IF;

    SELECT nspowner INTO schema_owner
    FROM pg_namespace
    WHERE nspname = 'public';

    IF schema_owner <> owner_role_oid THEN
        RAISE EXCEPTION 'public schema ownership transfer has not completed';
    END IF;

    SELECT COUNT(*) INTO owned_table_count
    FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public'
      AND c.relkind IN ('r', 'p')
      AND c.relowner = owner_role_oid;

    IF owned_table_count <> 14 THEN
        RAISE EXCEPTION 'podlab_owner owns % application tables; expected 14', owned_table_count;
    END IF;
END $$;

-- This statement must remain outside BEGIN/COMMIT.
ALTER DATABASE podlab OWNER TO podlab_owner;

SELECT datname, pg_get_userbyid(datdba) AS database_owner
FROM pg_database
WHERE datname = 'podlab';
