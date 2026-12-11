-- READ-ONLY preflight for the one-time existing-database role handover.
-- Run connected to database podlab as the current superuser (normally podlab).
\set ON_ERROR_STOP on

SELECT current_database() AS database_name, current_user AS session_user,
       current_setting('server_version') AS postgres_version;

SELECT version, name, applied_at
FROM public.schema_migrations
ORDER BY version;

SELECT nspname, pg_get_userbyid(nspowner) AS schema_owner
FROM pg_namespace
WHERE nspname = 'public';

SELECT c.relname AS table_name, pg_get_userbyid(c.relowner) AS table_owner
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'public'
  AND c.relkind IN ('r', 'p')
ORDER BY c.relname;

SELECT pid, usename, application_name, state
FROM pg_stat_activity
WHERE datname = current_database()
ORDER BY pid;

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
        RAISE EXCEPTION 'Run this preflight connected to database podlab as the current superuser';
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
        RAISE EXCEPTION 'Expected 14 application tables owned by podlab; found %', table_count;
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
        RAISE EXCEPTION 'One or more target roles already exist; do not run the one-time handover script';
    END IF;
END $$;

SELECT 'read-only role handover preflight passed; no changes were made' AS result;
