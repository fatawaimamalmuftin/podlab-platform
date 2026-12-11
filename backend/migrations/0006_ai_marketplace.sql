-- PodLab AI marketplace mock usage accounting (Phase 6).
-- Additive migration: no existing rows or resources are deleted.

CREATE TABLE IF NOT EXISTS ai_usage_records (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id             UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    model_code          TEXT NOT NULL CHECK (model_code = 'podlab-text-basic'),
    provider            TEXT NOT NULL CHECK (provider = 'mock'),
    idempotency_key     TEXT NOT NULL,
    request_hash        CHAR(64) NOT NULL,
    input_tokens        INTEGER NOT NULL CHECK (input_tokens > 0),
    output_tokens       INTEGER NOT NULL CHECK (output_tokens >= 0),
    total_tokens        INTEGER NOT NULL CHECK (total_tokens = input_tokens + output_tokens),
    amount_minor        BIGINT NOT NULL CHECK (amount_minor > 0),
    currency            CHAR(3) NOT NULL CHECK (currency = 'IDR'),
    response_text       TEXT NOT NULL CHECK (length(btrim(response_text)) > 0),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, idempotency_key),
    CHECK (length(btrim(idempotency_key)) BETWEEN 1 AND 128)
);

CREATE INDEX IF NOT EXISTS idx_ai_usage_user_created
    ON ai_usage_records(user_id, created_at DESC, id DESC);

INSERT INTO schema_migrations (version, name)
VALUES (6, 'ai_marketplace')
ON CONFLICT (version) DO NOTHING;
