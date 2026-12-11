-- PodLab schema migration baseline (Phase 1).
-- Only the migrations bookkeeping table exists here. Feature tables
-- (users, wallets, containers, jobs, ...) are added in later phases.

CREATE TABLE IF NOT EXISTS schema_migrations (
	version     BIGINT PRIMARY KEY,
	name        TEXT NOT NULL,
	applied_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO schema_migrations (version, name)
VALUES (1, 'baseline')
ON CONFLICT (version) DO NOTHING;
