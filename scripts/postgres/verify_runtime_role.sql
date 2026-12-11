-- Read-only validation. Run connected to database podlab after role handover.
\set ON_ERROR_STOP on

SELECT rolname, rolcanlogin, rolsuper, rolcreatedb, rolcreaterole,
       rolreplication, rolbypassrls, rolinherit
FROM pg_roles
WHERE rolname IN ('podlab_owner', 'podlab_migrator', 'podlab_runtime')
ORDER BY rolname;

SELECT datname, pg_get_userbyid(datdba) AS database_owner
FROM pg_database
WHERE datname = 'podlab';

SELECT nspname, pg_get_userbyid(nspowner) AS schema_owner
FROM pg_namespace
WHERE nspname = 'public';

SELECT c.relname AS table_name, pg_get_userbyid(c.relowner) AS table_owner
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'public'
  AND c.relkind IN ('r', 'p')
ORDER BY c.relname;

DO $$
DECLARE
    table_name text;
    table_names text[] := ARRAY[
        'users', 'refresh_tokens', 'wallets', 'wallet_ledger_entries',
        'wallet_reservations', 'payments', 'payment_events', 'containers',
        'container_jobs', 'ai_usage_records', 'wallet_transfers', 'wallet_transfer_intents', 'rate_limit_buckets'
    ];
    owned_table_count integer;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_roles
        WHERE rolname = 'podlab_owner'
          AND NOT rolcanlogin
          AND NOT rolsuper
          AND NOT rolcreatedb
          AND NOT rolcreaterole
          AND NOT rolreplication
          AND NOT rolbypassrls
    ) THEN
        RAISE EXCEPTION 'podlab_owner role flags are not least-privilege';
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_roles
        WHERE rolname = 'podlab_migrator'
          AND rolcanlogin
          AND NOT rolsuper
          AND NOT rolcreatedb
          AND NOT rolcreaterole
          AND NOT rolreplication
          AND NOT rolbypassrls
          AND NOT rolinherit
    ) THEN
        RAISE EXCEPTION 'podlab_migrator role flags are not least-privilege';
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_roles
        WHERE rolname = 'podlab_runtime'
          AND rolcanlogin
          AND NOT rolsuper
          AND NOT rolcreatedb
          AND NOT rolcreaterole
          AND NOT rolreplication
          AND NOT rolbypassrls
          AND NOT rolinherit
          AND rolconnlimit = 10
    ) THEN
        RAISE EXCEPTION 'podlab_runtime role flags are not least-privilege';
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM pg_auth_members m
        JOIN pg_roles granted ON granted.oid = m.roleid
        JOIN pg_roles member ON member.oid = m.member
        WHERE granted.rolname = 'podlab_owner'
          AND member.rolname = 'podlab_migrator'
          AND m.set_option
          AND NOT m.inherit_option
          AND NOT m.admin_option
    ) THEN
        RAISE EXCEPTION 'podlab_migrator must have SET-only membership in podlab_owner';
    END IF;

    IF pg_has_role('podlab_runtime', 'podlab_owner', 'MEMBER') THEN
        RAISE EXCEPTION 'podlab_runtime must not be a member of podlab_owner';
    END IF;

    IF (SELECT datdba FROM pg_database WHERE datname = 'podlab')
       <> (SELECT oid FROM pg_roles WHERE rolname = 'podlab_owner') THEN
        RAISE EXCEPTION 'podlab_owner does not own database podlab';
    END IF;

    IF (SELECT nspowner FROM pg_namespace WHERE nspname = 'public')
       <> (SELECT oid FROM pg_roles WHERE rolname = 'podlab_owner') THEN
        RAISE EXCEPTION 'podlab_owner does not own public schema';
    END IF;

    SELECT COUNT(*) INTO owned_table_count
    FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public'
      AND c.relkind IN ('r', 'p')
      AND c.relowner = (SELECT oid FROM pg_roles WHERE rolname = 'podlab_owner');

    IF owned_table_count <> 14 THEN
        RAISE EXCEPTION 'podlab_owner owns % application tables; expected 14', owned_table_count;
    END IF;

    IF NOT has_database_privilege('podlab_runtime', 'podlab', 'CONNECT')
       OR has_database_privilege('podlab_runtime', 'podlab', 'CREATE')
       OR has_database_privilege('podlab_runtime', 'podlab', 'TEMPORARY') THEN
        RAISE EXCEPTION 'podlab_runtime database privileges are not correct';
    END IF;

    IF NOT has_schema_privilege('podlab_runtime', 'public', 'USAGE')
       OR has_schema_privilege('podlab_runtime', 'public', 'CREATE') THEN
        RAISE EXCEPTION 'podlab_runtime schema privileges are not correct';
    END IF;

    IF has_table_privilege('podlab_runtime', 'public.schema_migrations', 'SELECT')
       OR has_table_privilege('podlab_runtime', 'public.schema_migrations', 'INSERT')
       OR has_table_privilege('podlab_runtime', 'public.schema_migrations', 'UPDATE')
       OR has_table_privilege('podlab_runtime', 'public.schema_migrations', 'DELETE')
       OR has_table_privilege('podlab_runtime', 'public.schema_migrations', 'TRUNCATE')
       OR has_table_privilege('podlab_runtime', 'public.schema_migrations', 'REFERENCES')
       OR has_table_privilege('podlab_runtime', 'public.schema_migrations', 'TRIGGER') THEN
        RAISE EXCEPTION 'podlab_runtime unexpectedly has access to schema_migrations';
    END IF;

    IF NOT has_table_privilege('podlab_runtime', 'public.users', 'SELECT')
       OR NOT has_table_privilege('podlab_runtime', 'public.users', 'INSERT')
       OR NOT has_table_privilege('podlab_runtime', 'public.refresh_tokens', 'SELECT')
       OR NOT has_table_privilege('podlab_runtime', 'public.refresh_tokens', 'INSERT')
       OR NOT has_table_privilege('podlab_runtime', 'public.refresh_tokens', 'UPDATE')
       OR NOT has_table_privilege('podlab_runtime', 'public.wallets', 'SELECT')
       OR NOT has_table_privilege('podlab_runtime', 'public.wallets', 'INSERT')
       OR NOT has_table_privilege('podlab_runtime', 'public.wallets', 'UPDATE')
       OR NOT has_table_privilege('podlab_runtime', 'public.wallet_ledger_entries', 'SELECT')
       OR NOT has_table_privilege('podlab_runtime', 'public.wallet_ledger_entries', 'INSERT')
       OR NOT has_table_privilege('podlab_runtime', 'public.wallet_reservations', 'SELECT')
       OR NOT has_table_privilege('podlab_runtime', 'public.wallet_reservations', 'INSERT')
       OR NOT has_table_privilege('podlab_runtime', 'public.wallet_reservations', 'UPDATE')
       OR NOT has_table_privilege('podlab_runtime', 'public.payments', 'SELECT')
       OR NOT has_table_privilege('podlab_runtime', 'public.payments', 'INSERT')
       OR NOT has_table_privilege('podlab_runtime', 'public.payments', 'UPDATE')
       OR NOT has_table_privilege('podlab_runtime', 'public.payment_events', 'SELECT')
       OR NOT has_table_privilege('podlab_runtime', 'public.payment_events', 'INSERT')
       OR NOT has_table_privilege('podlab_runtime', 'public.containers', 'SELECT')
       OR NOT has_table_privilege('podlab_runtime', 'public.containers', 'INSERT')
       OR NOT has_table_privilege('podlab_runtime', 'public.containers', 'UPDATE')
       OR NOT has_table_privilege('podlab_runtime', 'public.container_jobs', 'SELECT')
       OR NOT has_table_privilege('podlab_runtime', 'public.container_jobs', 'INSERT')
       OR NOT has_table_privilege('podlab_runtime', 'public.container_jobs', 'UPDATE')
       OR NOT has_table_privilege('podlab_runtime', 'public.ai_usage_records', 'SELECT')
       OR NOT has_table_privilege('podlab_runtime', 'public.wallet_transfers', 'SELECT')
       OR NOT has_table_privilege('podlab_runtime', 'public.wallet_transfers', 'INSERT')
       OR has_table_privilege('podlab_runtime', 'public.wallet_transfers', 'UPDATE')
       OR has_table_privilege('podlab_runtime', 'public.wallet_transfers', 'DELETE')
       OR NOT has_table_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'SELECT')
       OR NOT has_table_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'INSERT')
       OR has_table_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'UPDATE')
       OR NOT has_table_privilege('podlab_runtime', 'public.ai_usage_records', 'INSERT') THEN
        RAISE EXCEPTION 'podlab_runtime is missing a required application privilege';
    END IF;

    IF has_table_privilege('podlab_runtime', 'public.users', 'UPDATE')
       OR has_table_privilege('podlab_runtime', 'public.payment_events', 'UPDATE')
       OR has_table_privilege('podlab_runtime', 'public.ai_usage_records', 'UPDATE') THEN
        RAISE EXCEPTION 'podlab_runtime has UPDATE on an append-only/read-only table';
    END IF;

    IF NOT has_table_privilege('podlab_runtime', 'public.rate_limit_buckets', 'SELECT')
       OR NOT has_table_privilege('podlab_runtime', 'public.rate_limit_buckets', 'INSERT')
       OR NOT has_table_privilege('podlab_runtime', 'public.rate_limit_buckets', 'UPDATE')
       OR has_table_privilege('podlab_runtime', 'public.rate_limit_buckets', 'DELETE')
       OR NOT has_function_privilege('podlab_runtime', 'public.cleanup_expired_rate_limit_buckets(integer)', 'EXECUTE') THEN
        RAISE EXCEPTION 'podlab_runtime rate-limit privileges are not correct';
    END IF;

    IF NOT has_function_privilege('podlab_runtime', 'public.cleanup_expired_wallet_transfer_intents(integer)', 'EXECUTE') THEN
        RAISE EXCEPTION 'podlab_runtime cannot execute the restricted expired-intent cleanup function';
    END IF;

    IF has_table_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'UPDATE')
       OR has_column_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'sender_wallet_id', 'UPDATE')
       OR has_column_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'recipient_wallet_id', 'UPDATE')
       OR has_column_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'sender_user_id', 'UPDATE')
       OR has_column_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'recipient_user_id', 'UPDATE')
       OR has_column_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'idempotency_key', 'UPDATE')
       OR has_column_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'request_hash', 'UPDATE')
       OR has_column_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'amount_minor', 'UPDATE')
       OR has_column_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'currency', 'UPDATE')
       OR has_column_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'note', 'UPDATE')
       OR has_column_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'expires_at', 'UPDATE')
       OR has_column_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'created_at', 'UPDATE')
       OR NOT has_column_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'status', 'UPDATE')
       OR NOT has_column_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'transfer_id', 'UPDATE')
       OR NOT has_column_privilege('podlab_runtime', 'public.wallet_transfer_intents', 'confirmed_at', 'UPDATE') THEN
        RAISE EXCEPTION 'podlab_runtime wallet transfer intent column privileges are not restricted correctly';
    END IF;

    FOREACH table_name IN ARRAY table_names LOOP
        IF has_table_privilege('podlab_runtime', format('public.%I', table_name), 'DELETE')
           OR has_table_privilege('podlab_runtime', format('public.%I', table_name), 'TRUNCATE')
           OR has_table_privilege('podlab_runtime', format('public.%I', table_name), 'REFERENCES')
           OR has_table_privilege('podlab_runtime', format('public.%I', table_name), 'TRIGGER') THEN
            RAISE EXCEPTION 'podlab_runtime has an unexpected privilege on %', table_name;
        END IF;
    END LOOP;

    IF has_table_privilege('podlab_runtime', 'public.wallet_ledger_entries', 'UPDATE')
       OR has_table_privilege('podlab_runtime', 'public.wallet_ledger_entries', 'DELETE')
       OR has_table_privilege('podlab_runtime', 'public.wallet_ledger_entries', 'TRUNCATE') THEN
        RAISE EXCEPTION 'wallet_ledger_entries is not immutable to podlab_runtime';
    END IF;
END $$;

SELECT 'runtime role privilege checks passed' AS result;
