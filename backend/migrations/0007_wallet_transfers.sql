-- PodLab internal wallet transfers.
-- Additive and idempotent; no existing wallet or ledger data is removed.

CREATE TABLE IF NOT EXISTS wallet_transfers (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    sender_wallet_id    UUID NOT NULL,
    recipient_wallet_id UUID NOT NULL,
    sender_user_id      UUID NOT NULL,
    recipient_user_id   UUID NOT NULL,
    idempotency_key     TEXT NOT NULL,
    request_hash        CHAR(64) NOT NULL,
    amount_minor        BIGINT NOT NULL CHECK (amount_minor > 0),
    currency            CHAR(3) NOT NULL CHECK (currency = 'IDR'),
    note                TEXT,
    status              TEXT NOT NULL DEFAULT 'completed' CHECK (status IN ('completed')),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    FOREIGN KEY (sender_wallet_id, sender_user_id)
        REFERENCES wallets(id, user_id) ON DELETE CASCADE,
    FOREIGN KEY (recipient_wallet_id, recipient_user_id)
        REFERENCES wallets(id, user_id) ON DELETE CASCADE,
    UNIQUE (sender_wallet_id, idempotency_key),
    CHECK (sender_wallet_id <> recipient_wallet_id),
    CHECK (length(btrim(idempotency_key)) BETWEEN 1 AND 128),
    CHECK (note IS NULL OR char_length(note) <= 140)
);

CREATE INDEX IF NOT EXISTS idx_wallet_transfers_sender_created
    ON wallet_transfers(sender_wallet_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_wallet_transfers_recipient_created
    ON wallet_transfers(recipient_wallet_id, created_at DESC);

-- Give the application role only what the transfer service needs. Fresh
-- databases create this role after migrations; role setup scripts grant it there.
DO $$
BEGIN
    IF current_database() = 'podlab' AND EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'podlab_runtime') THEN
        EXECUTE 'GRANT SELECT, INSERT ON TABLE public.wallet_transfers TO podlab_runtime';
    END IF;
END $$;

INSERT INTO schema_migrations (version, name)
VALUES (7, 'wallet_transfers')
ON CONFLICT (version) DO NOTHING;
