-- Restricted cleanup entry point for old, expired transfer intents.
-- The runtime role can execute this function but cannot DELETE from the table.

CREATE OR REPLACE FUNCTION public.cleanup_expired_wallet_transfer_intents(p_limit INTEGER DEFAULT 500)
RETURNS BIGINT
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
DECLARE
    deleted_count BIGINT;
BEGIN
    IF p_limit IS NULL OR p_limit < 1 OR p_limit > 1000 THEN
        RAISE EXCEPTION 'cleanup batch limit must be between 1 and 1000';
    END IF;

    WITH expired_intents AS (
        SELECT intent.id
        FROM public.wallet_transfer_intents AS intent
        WHERE intent.status IN ('pending', 'expired')
          AND intent.expires_at <= pg_catalog.now() - INTERVAL '30 days'
        ORDER BY intent.expires_at, intent.id
        FOR UPDATE SKIP LOCKED
        LIMIT p_limit
    )
    DELETE FROM public.wallet_transfer_intents AS intent
    USING expired_intents
    WHERE intent.id = expired_intents.id;

    GET DIAGNOSTICS deleted_count = ROW_COUNT;
    RETURN deleted_count;
END;
$$;

REVOKE ALL PRIVILEGES ON FUNCTION public.cleanup_expired_wallet_transfer_intents(INTEGER) FROM PUBLIC;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'podlab_runtime') THEN
        EXECUTE 'GRANT EXECUTE ON FUNCTION public.cleanup_expired_wallet_transfer_intents(INTEGER) TO podlab_runtime';
    END IF;
END $$;

INSERT INTO schema_migrations (version, name)
VALUES (9, 'wallet_transfer_intent_cleanup')
ON CONFLICT (version) DO NOTHING;
