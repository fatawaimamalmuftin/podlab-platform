-- Shared fixed-window rate-limit counters for API instances.
-- Client IPs are SHA-256 hashed by the application; raw addresses are never stored.

CREATE TABLE IF NOT EXISTS public.rate_limit_buckets (
    scope TEXT NOT NULL CHECK (length(scope) BETWEEN 1 AND 32),
    client_hash BYTEA NOT NULL CHECK (octet_length(client_hash) = 32),
    window_start TIMESTAMPTZ NOT NULL,
    request_count BIGINT NOT NULL CHECK (request_count > 0),
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (scope, client_hash, window_start)
);

CREATE INDEX IF NOT EXISTS idx_rate_limit_buckets_expires_at
    ON public.rate_limit_buckets (expires_at);

CREATE OR REPLACE FUNCTION public.cleanup_expired_rate_limit_buckets(p_limit INTEGER DEFAULT 500)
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

    WITH expired AS (
        SELECT scope, client_hash, window_start
        FROM public.rate_limit_buckets
        WHERE expires_at <= pg_catalog.now()
        ORDER BY expires_at
        FOR UPDATE SKIP LOCKED
        LIMIT p_limit
    )
    DELETE FROM public.rate_limit_buckets AS bucket
    USING expired
    WHERE bucket.scope = expired.scope
      AND bucket.client_hash = expired.client_hash
      AND bucket.window_start = expired.window_start;

    GET DIAGNOSTICS deleted_count = ROW_COUNT;
    RETURN deleted_count;
END;
$$;

REVOKE ALL PRIVILEGES ON FUNCTION public.cleanup_expired_rate_limit_buckets(INTEGER) FROM PUBLIC;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'podlab_runtime') THEN
        EXECUTE 'GRANT SELECT, INSERT, UPDATE ON TABLE public.rate_limit_buckets TO podlab_runtime';
        EXECUTE 'GRANT EXECUTE ON FUNCTION public.cleanup_expired_rate_limit_buckets(INTEGER) TO podlab_runtime';
    END IF;
END $$;


INSERT INTO schema_migrations (version, name)
VALUES (10, 'postgres_rate_limits')
ON CONFLICT (version) DO NOTHING;
