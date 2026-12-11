-- PodLab wallet and ledger tables (Phase 3, first slice).
-- This script is additive and idempotent: every statement is safe to re-run.
-- No DROP, TRUNCATE, or data deletion.

CREATE TABLE IF NOT EXISTS wallets (
	id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
	user_id                 UUID NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
	currency                CHAR(3) NOT NULL DEFAULT 'IDR',
	available_balance_minor BIGINT NOT NULL DEFAULT 0 CHECK (available_balance_minor >= 0),
	reserved_balance_minor  BIGINT NOT NULL DEFAULT 0 CHECK (reserved_balance_minor >= 0),
	created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS wallet_ledger_entries (
	id                         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
	wallet_id                  UUID NOT NULL REFERENCES wallets(id) ON DELETE CASCADE,
	idempotency_key            TEXT NOT NULL,
	request_hash               CHAR(64) NOT NULL,
	operation                  TEXT NOT NULL CHECK (operation IN ('credit', 'debit', 'reserve', 'capture', 'release', 'refund')),
	amount_minor               BIGINT NOT NULL CHECK (amount_minor > 0),
	currency                   CHAR(3) NOT NULL,
	available_delta_minor      BIGINT NOT NULL,
	reserved_delta_minor       BIGINT NOT NULL,
	available_balance_after_minor BIGINT NOT NULL CHECK (available_balance_after_minor >= 0),
	reserved_balance_after_minor  BIGINT NOT NULL CHECK (reserved_balance_after_minor >= 0),
	reference_type             TEXT,
	reference_id               TEXT,
	created_at                 TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	UNIQUE (wallet_id, idempotency_key),
	CHECK (available_delta_minor <> 0 OR reserved_delta_minor <> 0)
);

CREATE TABLE IF NOT EXISTS wallet_reservations (
	id                        UUID PRIMARY KEY DEFAULT gen_random_uuid(),
	wallet_id                 UUID NOT NULL REFERENCES wallets(id) ON DELETE CASCADE,
	reserve_entry_id          UUID NOT NULL UNIQUE REFERENCES wallet_ledger_entries(id),
	initial_amount_minor      BIGINT NOT NULL CHECK (initial_amount_minor > 0),
	remaining_amount_minor    BIGINT NOT NULL CHECK (remaining_amount_minor >= 0),
	captured_amount_minor     BIGINT NOT NULL DEFAULT 0 CHECK (captured_amount_minor >= 0),
	released_amount_minor     BIGINT NOT NULL DEFAULT 0 CHECK (released_amount_minor >= 0),
	state                     TEXT NOT NULL CHECK (state IN ('active', 'settled')),
	reference_type            TEXT,
	reference_id              TEXT,
	created_at                TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at                TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	CHECK (initial_amount_minor = remaining_amount_minor + captured_amount_minor + released_amount_minor)
);

CREATE INDEX IF NOT EXISTS idx_wallet_ledger_entries_wallet_id ON wallet_ledger_entries(wallet_id);
CREATE INDEX IF NOT EXISTS idx_wallet_ledger_entries_created_at ON wallet_ledger_entries(wallet_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_wallet_reservations_wallet_id ON wallet_reservations(wallet_id);

-- Backfill one empty IDR wallet for every existing user (idempotent).
INSERT INTO wallets (user_id, currency, available_balance_minor, reserved_balance_minor)
SELECT id, 'IDR', 0, 0
FROM users
ON CONFLICT (user_id) DO NOTHING;

INSERT INTO schema_migrations (version, name)
VALUES (3, 'wallet')
ON CONFLICT (version) DO NOTHING;
