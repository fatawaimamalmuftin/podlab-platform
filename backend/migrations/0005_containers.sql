-- PodLab container and durable job tables (Phase 5, FakeRuntime only).
-- Additive migration: no existing rows or resources are deleted.

CREATE TABLE IF NOT EXISTS containers (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id             UUID NOT NULL REFERENCES users(id),
    template_code       TEXT NOT NULL CHECK (template_code IN ('python-basic', 'node-basic', 'go-basic')),
    template_version    INTEGER NOT NULL DEFAULT 1 CHECK (template_version > 0),
    state               TEXT NOT NULL CHECK (state IN ('provisioning','stopped','starting','running','stopping','deleting','deleted','failed')),
    runtime_id          TEXT UNIQUE,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (id, user_id)
);

CREATE TABLE IF NOT EXISTS container_jobs (
    id                          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    container_id                UUID NOT NULL,
    user_id                     UUID NOT NULL,
    action                      TEXT NOT NULL CHECK (action IN ('create','start','stop','remove')),
    state                       TEXT NOT NULL CHECK (state IN ('queued','running','retryable','succeeded','failed')),
    attempt_count               INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    max_attempts                INTEGER NOT NULL DEFAULT 3 CHECK (max_attempts BETWEEN 1 AND 5),
    idempotency_key             TEXT NOT NULL,
    request_hash                CHAR(64) NOT NULL,
    previous_container_state    TEXT CHECK (previous_container_state IS NULL OR previous_container_state IN ('provisioning','stopped','starting','running','stopping','deleting','deleted','failed')),
    lease_owner                 TEXT,
    lease_until                 TIMESTAMPTZ,
    error_code                  TEXT CHECK (error_code IS NULL OR error_code IN ('runtime_operation_failed')),
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at                  TIMESTAMPTZ,
    finished_at                 TIMESTAMPTZ,
    UNIQUE (user_id, idempotency_key),
    FOREIGN KEY (container_id, user_id) REFERENCES containers(id, user_id),
    CHECK (length(btrim(idempotency_key)) BETWEEN 1 AND 128),
    CHECK (
        (state = 'running' AND lease_owner IS NOT NULL AND lease_until IS NOT NULL)
        OR
        (state <> 'running' AND lease_owner IS NULL AND lease_until IS NULL)
    )
);

CREATE INDEX IF NOT EXISTS idx_containers_user_created
    ON containers(user_id, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_container_jobs_claim
    ON container_jobs(state, lease_until, created_at, id);

CREATE INDEX IF NOT EXISTS idx_container_jobs_container
    ON container_jobs(container_id, user_id, created_at DESC, id DESC);

CREATE UNIQUE INDEX IF NOT EXISTS idx_container_jobs_one_active_per_container
    ON container_jobs(container_id)
    WHERE state IN ('queued', 'running', 'retryable');

INSERT INTO schema_migrations (version, name)
VALUES (5, 'containers')
ON CONFLICT (version) DO NOTHING;
