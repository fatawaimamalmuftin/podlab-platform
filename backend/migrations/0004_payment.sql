-- PodLab payment tables (Phase 4, first slice).
-- This script is additive and idempotent: every statement is safe to re-run.
-- No DROP, TRUNCATE, or data deletion.

-- Composite uniqueness lets payments enforce that the selected wallet belongs
-- to the same user recorded on the payment row.
CREATE UNIQUE INDEX IF NOT EXISTS idx_wallets_id_user_id ON wallets(id, user_id);

CREATE TABLE IF NOT EXISTS payments (
	id                          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
	user_id                     UUID NOT NULL,
	wallet_id                   UUID NOT NULL,
	provider                    TEXT NOT NULL CHECK (provider = 'mock'),
	order_id                    TEXT NOT NULL UNIQUE,
	provider_payment_id         TEXT,
	idempotency_key             TEXT NOT NULL,
	request_hash                CHAR(64) NOT NULL,
	amount_minor                BIGINT NOT NULL CHECK (amount_minor > 0),
	currency                    CHAR(3) NOT NULL CHECK (currency = 'IDR'),
	payment_method              TEXT NOT NULL CHECK (payment_method = 'QRIS'),
	status                      TEXT NOT NULL CHECK (status IN ('creating','pending','completed','failed','expired','creation_unknown')),
	checkout_url                TEXT,
	payment_code                TEXT,
	created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	completed_at                TIMESTAMPTZ,
	UNIQUE (user_id, idempotency_key),
	UNIQUE (provider, provider_payment_id) DEFERRABLE INITIALLY DEFERRED,
	FOREIGN KEY (wallet_id, user_id) REFERENCES wallets(id, user_id) ON DELETE CASCADE,
	CHECK (length(btrim(order_id)) > 0),
	CHECK (length(btrim(idempotency_key)) BETWEEN 1 AND 128)
);

CREATE TABLE IF NOT EXISTS payment_events (
	id                          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
	provider                    TEXT NOT NULL CHECK (provider = 'mock'),
	event_key                   TEXT NOT NULL,
	event_type                  TEXT NOT NULL CHECK (event_type IN ('payment.completed','payment.failed','payment.expired')),
	order_id                    TEXT NOT NULL,
	payload_hash                CHAR(64) NOT NULL,
	result                      TEXT NOT NULL CHECK (result IN ('processed','duplicate','ignored')),
	received_at                 TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	UNIQUE (provider, event_key),
	CHECK (length(btrim(event_key)) BETWEEN 1 AND 128),
	CHECK (length(btrim(order_id)) > 0)
);

CREATE INDEX IF NOT EXISTS idx_payments_user_id ON payments(user_id);
CREATE INDEX IF NOT EXISTS idx_payments_wallet_id ON payments(wallet_id);
CREATE INDEX IF NOT EXISTS idx_payments_status ON payments(status);
CREATE INDEX IF NOT EXISTS idx_payments_order_id ON payments(order_id);
CREATE INDEX IF NOT EXISTS idx_payments_provider_payment_id ON payments(provider_payment_id) WHERE provider_payment_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_payment_events_provider_order ON payment_events(provider, order_id);

INSERT INTO schema_migrations (version, name)
VALUES (4, 'payment')
ON CONFLICT (version) DO NOTHING;
