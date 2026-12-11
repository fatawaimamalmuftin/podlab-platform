-- Prepared wallet transfers require an explicit second-step confirmation.
-- Drafts expire after five minutes and do not reserve or move wallet balances.

CREATE TABLE IF NOT EXISTS wallet_transfer_intents (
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
    status              TEXT NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending', 'completed', 'expired')),
    expires_at          TIMESTAMPTZ NOT NULL DEFAULT (NOW() + INTERVAL '5 minutes'),
    transfer_id         UUID UNIQUE REFERENCES wallet_transfers(id) ON DELETE SET NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    confirmed_at        TIMESTAMPTZ,
    FOREIGN KEY (sender_wallet_id, sender_user_id)
        REFERENCES wallets(id, user_id) ON DELETE CASCADE,
    FOREIGN KEY (recipient_wallet_id, recipient_user_id)
        REFERENCES wallets(id, user_id) ON DELETE CASCADE,
    UNIQUE (sender_wallet_id, idempotency_key),
    CHECK (sender_wallet_id <> recipient_wallet_id),
    CHECK (length(btrim(idempotency_key)) BETWEEN 1 AND 128),
    CHECK (note IS NULL OR char_length(note) <= 140),
    CHECK (
        (status = 'completed' AND transfer_id IS NOT NULL AND confirmed_at IS NOT NULL)
        OR (status IN ('pending', 'expired') AND transfer_id IS NULL AND confirmed_at IS NULL)
    )
);

CREATE INDEX IF NOT EXISTS idx_wallet_transfer_intents_sender_created
    ON wallet_transfer_intents(sender_wallet_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_wallet_transfer_intents_expiry
    ON wallet_transfer_intents(expires_at)
    WHERE status = 'pending';

-- The runtime may create/read drafts and complete only the state columns.
-- It cannot rewrite the sender, recipient, amount, note, or idempotency key.
DO $$
BEGIN
    IF current_database() = 'podlab' AND EXISTS (
        SELECT 1 FROM pg_roles WHERE rolname = 'podlab_runtime'
    ) THEN
        EXECUTE 'GRANT SELECT, INSERT ON TABLE public.wallet_transfer_intents TO podlab_runtime';
        EXECUTE 'GRANT UPDATE (status, transfer_id, confirmed_at) ON TABLE public.wallet_transfer_intents TO podlab_runtime';
    END IF;
END $$;

INSERT INTO schema_migrations (version, name)
VALUES (8, 'wallet_transfer_intents')
ON CONFLICT (version) DO NOTHING;
