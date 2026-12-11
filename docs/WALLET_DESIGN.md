# PodLab — Wallet & Ledger Design

Status: **first Wallet & Ledger slice implemented and verified locally**. Migration 0003 is applied; unit, handler, router, PostgreSQL integration, concurrency, race, vet, and build checks have passed. Phase 3 remains in progress because payments/top-up, frontend, and the wider security audit are out of scope for this slice.

Scope: wallet/accounting primitives and read-only wallet API. No payment integration, real top-up, frontend, or container/AI billing in this phase.

## 1. Goals and invariants

The wallet guarantees:

1. Available and reserved balances never become negative.
2. Every successful balance mutation has exactly one ledger entry.
3. Same idempotency key + same request returns the original ledger event without a second mutation.
4. Same idempotency key + different request is rejected.
5. A mutation, its ledger row, and any reservation change commit or roll back together.
6. Clients cannot set balances or invoke capture/release directly.
7. A wallet belongs to exactly one authenticated user.
8. All monetary arithmetic uses integers; floating-point values are not used.

## 2. Monetary representation

Provisional local POC default: **IDR**. This is a project default, not a pricing decision.

Store amounts as signed 64-bit integers in the currency's smallest supported unit:
- For IDR, one stored unit is one rupiah.
- Never use Go `float32`/`float64`, SQL `REAL`, or SQL `DOUBLE PRECISION` for money.
- Reject amount <= 0 and guard int64 overflow before balance additions.
- Currency is stored on wallet and ledger entries. The server-side currency registry currently accepts only IDR.
- Multi-currency and fractional currency scale are out of scope for this phase.

No top-up amount, fees, minimum spend, AI price, or container price is defined by this design.

## 3. Schema (migration 0003)

### wallets
One wallet per user for the initial single-currency POC:
- id UUID primary key
- user_id UUID NOT NULL UNIQUE REFERENCES users(id)
- currency CHAR(3) NOT NULL DEFAULT 'IDR'
- available_balance_minor BIGINT NOT NULL DEFAULT 0 CHECK >= 0
- reserved_balance_minor BIGINT NOT NULL DEFAULT 0 CHECK >= 0
- created_at, updated_at TIMESTAMPTZ

The two balance columns are a synchronous materialized projection for fast reads and row-lock-based writes. They are updated only in the same PostgreSQL transaction that inserts a ledger event. The append-only ledger remains the audit record. Reconciliation compares the projection against summed ledger deltas.

### wallet_ledger_entries (append-only by application API)
- id UUID primary key
- wallet_id UUID NOT NULL REFERENCES wallets(id)
- idempotency_key TEXT NOT NULL
- request_hash CHAR(64) NOT NULL (SHA-256 of canonical operation inputs)
- operation TEXT NOT NULL CHECK IN ('credit','debit','reserve','capture','release','refund')
- amount_minor BIGINT NOT NULL CHECK > 0
- currency CHAR(3) NOT NULL
- available_delta_minor BIGINT NOT NULL
- reserved_delta_minor BIGINT NOT NULL
- available_balance_after_minor BIGINT NOT NULL CHECK >= 0
- reserved_balance_after_minor BIGINT NOT NULL CHECK >= 0
- reference_type TEXT NULL
- reference_id TEXT NULL
- created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
- UNIQUE(wallet_id, idempotency_key)
- CHECK at least one delta is non-zero

Application code has no update/delete method for ledger rows. A dedicated least-privilege database role or trigger may strengthen this before production use. The `refund` operation value is reserved in the schema; no refund service method exists yet.

### wallet_reservations
- id UUID primary key
- wallet_id UUID NOT NULL REFERENCES wallets(id)
- reserve_entry_id UUID NOT NULL UNIQUE REFERENCES wallet_ledger_entries(id)
- initial_amount_minor BIGINT NOT NULL CHECK > 0
- remaining_amount_minor BIGINT NOT NULL CHECK >= 0
- captured_amount_minor BIGINT NOT NULL DEFAULT 0 CHECK >= 0
- released_amount_minor BIGINT NOT NULL DEFAULT 0 CHECK >= 0
- state TEXT NOT NULL CHECK IN ('active','settled')
- optional reference fields and timestamps
- CHECK initial = remaining + captured + released

Capture/release entries refer to their reservation. Service methods lock wallet first, reservation second and verify ownership. A reservation is settled when remaining reaches zero.

No expiry/reaper job is implemented. Reservations remain active until captured or released. Expiry policy is deferred until an AI/container job needs it.

## 4. Balance movements

For a wallet currently at available=1000, reserved=0:

| Operation | Available delta | Reserved delta | Result |
|---|---:|---:|---|
| Credit 500 | +500 | 0 | 1500 / 0 |
| Debit 100 | -100 | 0 | 1400 / 0 |
| Reserve 300 | -300 | +300 | 1100 / 300 |
| Capture 200 | 0 | -200 | 1100 / 100 |
| Release 100 | +100 | -100 | 1200 / 0 |

Examples only; no pricing policy is implied.

## 5. Transaction and concurrency algorithm

All wallet mutations run in one PostgreSQL transaction:

1. Begin transaction.
2. Lock the wallet row with `SELECT ... FOR UPDATE`.
3. Validate positive integer amount, supported currency, idempotency key, and bounded references.
4. Compute canonical request hash from operation, wallet ID, currency, amount, reservation ID, and references.
5. Look for (wallet_id, idempotency_key):
   - Same request hash: return the original ledger event; do not mutate again.
   - Different request hash: reject with idempotency conflict.
6. For capture/release, lock reservation after wallet and verify wallet ownership and remaining amount.
7. Check available/reserved funds and int64 overflow.
8. Update wallet projection, append one ledger event, and create/update reservation in the same transaction.
9. Commit.

The unique idempotency constraint is the final backstop. Wallet row locking serializes different mutation keys for the same wallet. All operations use the same lock order: wallet, then reservation. No remote provider call is made while holding a wallet transaction open.

Insufficient funds, invalid operation, over-capture/release, and DB failure leave the transaction rolled back. A retry after a lost response reads the committed idempotency event and does not duplicate the mutation.

Reconciliation also locks the wallet row while reading both projection and ledger sums. This prevents a concurrent mutation from creating a false mismatch between separate reads.

## 6. Service operations

Implemented internal service interface:
- GetWallet
- ListTransactions
- Credit (internal only; used as test fixture and future verified payment adapter operation)
- Debit
- Reserve
- CaptureReservation
- ReleaseReservation
- ReconcileWallet

Mutating service methods are not exposed over HTTP. Reservation settlement will later be called only by an authorized AI/container job with a server-generated reference and idempotency key. Future provider calls must not be made while a wallet lock/transaction is open.

On an idempotent replay after later transactions, the returned wallet snapshot represents the original entry's after-balances; reservation details are read in their current state. The ledger event remains the audit record.

## 7. HTTP API (read-only)

Client-accessible:
- `GET /api/v1/wallet` — authenticated user's wallet and available/reserved balance.
- `GET /api/v1/wallet/transactions?limit=50&offset=0` — authenticated user's paginated ledger history; default limit 50, maximum 100.

Ownership comes from the validated Bearer access JWT. The API never accepts a wallet ID or user ID to select a different user's wallet. Request attempts to include a `user_id` query parameter are ignored. Invalid pagination is rejected.

Not exposed:
- Public credit/top-up
- Public debit
- Public reserve/capture/release
- Balance-setting endpoint

Payment/top-up belongs to Phase 4 after official provider details are confirmed.

## 8. Wallet creation and migration

Migration 0003:
1. Creates wallets, ledger, and reservation tables/indexes/constraints.
2. Backfills one empty IDR wallet for every existing user using `INSERT ... SELECT ... ON CONFLICT DO NOTHING`.
3. Preserves existing users and refresh tokens.

The migration has been applied locally. The database contains migration records 1, 2, and 3. At the time it was applied there were no pre-existing users to backfill.

New registration creates user and initial empty wallet in the same PostgreSQL transaction. A wallet-creation failure rolls back account creation.

## 9. Test evidence

Verified unit tests:
- positive amount validation;
- IDR-only currency handling;
- idempotency key validation;
- checked add/subtract overflow;
- request-hash stability and sensitivity;
- expected balance deltas for credit/debit/reserve/capture/release.

Verified PostgreSQL integration tests:
- empty wallet on registration;
- credit/debit and insufficient-funds rollback;
- duplicate idempotency replay and payload conflict;
- reserve, partial capture, partial release, settle;
- cross-user reservation capture rejected;
- ledger/projection reconciliation;
- 50 concurrent spend/reserve attempts against a 1000-unit balance, exactly 25 succeed;
- 20 concurrent retries with the same idempotency key yield one ledger row and one balance mutation;
- Auth lifecycle still passes after user+wallet registration transaction.

Verified handler/router tests:
- wallet reads require a valid access JWT;
- service receives the user ID from the JWT, not a supplied query parameter;
- limit/offset validation;
- generic internal error mapping;
- routes are registered and protected.

## 10. Decisions intentionally left open

- Currency: provisional IDR-only POC default; confirm before multi-currency.
- Minimum top-up/spend, fees, and pricing: not defined.
- Reservation TTL and cleanup policy: deferred.
- Refund eligibility and limits: future payment/business policy.
- User-to-user transfers: out of scope.
- Admin role and manual credit controls: not defined.
- Ledger retention/export and stronger database immutability privileges: future security review.

## 11. Remaining scope

Phase 3 first slice is verified locally, but the wider product remains unfinished:
- no real payment/top-up or refunds;
- no AI/container billing;
- no frontend wallet screen;
- no reservation expiry/reaper;
- no production least-privilege DB role or database-enforced ledger append-only policy;
- no complete security audit.
