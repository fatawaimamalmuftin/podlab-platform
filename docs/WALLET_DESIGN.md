# PodLab — Wallet & Ledger Design

Status: **wallet ledger, two-step internal transfers, shared PostgreSQL rate limiting, and expired-intent cleanup implemented and hosted as a portfolio preview**. Migrations 0007–0010 are applied to the local development database, isolated `podlab_test` database, and Neon `main` on 2026-12-11. The complete database-enabled Go integration suite now passes, including container-service tests; backend race tests/vet/build and frontend tests/TypeScript/lint/build also pass. The hosted API uses the restricted `podlab_runtime` role and pooled Neon connection with `verify-full` TLS. Payment completion remains mock-only and disabled in the hosted environment; this is not a real-money wallet.

Scope: IDR wallet, append-only ledger behavior, internal transfer between existing PodLab users, and current mock payment intent flow. External payouts/withdrawals and live payment-provider integration remain out of scope.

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

The core credit/debit/reserve/capture/release methods remain internal and are not exposed as generic HTTP balance mutations. Wallet transfers use a two-step flow: Prepare persists an immutable five-minute intent and returns the resolved recipient name/email and requested amount without changing balances; Confirm requires the current password and locks both wallet rows plus the intent before atomically inserting the transfer, updating both balances, writing both ledger rows, and marking the intent completed. Repeated confirmation returns the same transfer without a second debit. Reservation settlement is called by the server-side AI/container billing services with server-generated references and idempotency keys. Future provider calls must not be made while a wallet lock/transaction is open.

On an idempotent replay after later transactions, the returned wallet snapshot represents the original entry's after-balances; reservation details are read in their current state. The ledger event remains the audit record.

## 7. HTTP API

Client-accessible:
- `GET /api/v1/wallet` — authenticated user's wallet and available/reserved balance.
- `GET /api/v1/wallet/transactions?limit=50&offset=0` — authenticated user's paginated ledger history; default limit 50, maximum 100.
- `POST /api/v1/wallet/transfers/prepare` — creates or replays a five-minute preview intent. Requires `Idempotency-Key`, `recipient_email`, positive integer `amount_minor`, optional `currency=IDR`, and optional `note` (maximum 140 characters). It returns the resolved recipient name/email and expiry; no funds move at this stage.
- `POST /api/v1/wallet/transfers/{id}/confirm` — confirms an intent owned by the authenticated sender and requires `confirm_password`. It returns the completed transfer; repeated confirmation returns the original transfer.
- `GET /api/v1/wallet/transactions` also returns `counterparty_name` and `counterparty_email` for internal transfer ledger entries, scoped to the authenticated wallet.

The sender identity always comes from the validated Bearer access JWT. The API does not accept a sender user ID or wallet ID from the client. Recipient lookup is case-insensitive by registered email. Self-transfers, unknown recipients, unsupported currency, insufficient balance, incorrect password confirmation, expired intents, over-limit amounts, and conflicting idempotency retries are rejected.

Prepare persists the recipient wallet/user IDs, request hash, amount, currency, note, and idempotency key in `wallet_transfer_intents`; a unique sender-wallet/idempotency constraint prevents duplicate drafts. The intent expires five minutes after creation. The API returns the resolved recipient display name and registered email for review. The intent is owned by the sender user ID and cannot be confirmed by another account.

Confirm verifies the current password with the stored Argon2id hash. The submitted password is not included in the request hash or persisted. The server enforces a maximum of Rp5,000,000 per transfer and Rp20,000,000 of outgoing transfers per Asia/Jakarta calendar day. Both routes share a PostgreSQL-backed fixed-window limit of 10 requests per minute per client IP across API instances. IP addresses are SHA-256 hashed before being stored in PostgreSQL. If PostgreSQL is unavailable, the API fails closed with HTTP 503 rather than using a per-process fallback. Behind Vercel, set `PODLAB_TRUST_VERCEL_INGRESS=true` to use Vercel's overwritten single-IP `X-Forwarded-For` header; the value must parse as one IP address, and comma-separated chains are rejected. The flag remains false by default. Confirm rechecks available funds, the daily total, currency, and recipient overflow inside the transaction after acquiring wallet locks in stable UUID order. It also locks the intent row; successful transfer rows, wallet updates, debit/credit ledger entries, and completed intent state commit atomically. A repeated confirm returns the original transfer without moving funds again.

The runtime database role can SELECT/INSERT transfer intents and UPDATE only the `status`, `transfer_id`, and `confirmed_at` columns. It cannot change the draft's sender, recipient, amount, currency, idempotency key, or note. Transfer ledger history resolves the other account's display name and registered email using the authenticated wallet's own transfer row.

Not exposed:
- External bank/e-wallet withdrawals or payouts
- Public credit/top-up or balance-setting endpoint
- Public debit, reserve, capture, or release endpoint
- Refund endpoint

The existing QRIS/payment-intent UI still uses the mock provider. A real provider webhook/settlement integration is required before a real top-up can credit a wallet.

## 8. Wallet creation and migration

Migration 0003:
1. Creates wallets, ledger, and reservation tables/indexes/constraints.
2. Backfills one empty IDR wallet for every existing user using `INSERT ... SELECT ... ON CONFLICT DO NOTHING`.
3. Preserves existing users and refresh tokens.

Migration 0007:
1. Creates `wallet_transfers` with unique sender idempotency keys and sender/recipient wallet ownership foreign keys.
2. Adds chronological indexes for sent and received transfers.
3. Grants the runtime database role only `SELECT` and `INSERT` on the transfer table.

Migration 0008:
1. Creates `wallet_transfer_intents` with sender/recipient ownership, request hash, amount, five-minute expiry, and pending/completed/expired state.
2. Adds indexes for sender history and pending-intent expiry.
3. Grants the runtime role `SELECT` and `INSERT`, plus column-level UPDATE only for `status`, `transfer_id`, and `confirmed_at`.

Migration 0009:
1. Adds a `SECURITY DEFINER` function that deletes only pending/expired intents whose expiry is older than 30 days, in a caller-bounded batch of up to 1,000 rows using `FOR UPDATE SKIP LOCKED`.
2. Revokes PUBLIC execution and grants only `EXECUTE` on that function to `podlab_runtime`; the runtime role still has no direct table DELETE privilege.

All migrations are additive and do not rewrite existing wallet balances or ledger entries. Apply them with the repository migration runner before starting the updated API.

New registration creates user and initial empty wallet in the same PostgreSQL transaction. A wallet-creation failure rolls back account creation.

## 9. Test evidence

Verified unit tests:
- PostgreSQL fixed-window rate limit allows 10 requests per client IP per minute across independent limiter instances;
- PostgreSQL stores hashed client IPs rather than raw IP addresses;
- PostgreSQL middleware returns 429 with Retry-After and fails closed with 503 when unavailable;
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
- Auth lifecycle still passes after user+wallet registration transaction;
- internal transfer between two registered users updates both balances and both ledger sides atomically;
- sender/recipient reserved balances remain unchanged and are preserved in the transfer ledger snapshots;
- same-key transfer retry returns the original transfer without charging again;
- idempotency payload conflicts, self-transfer, and insufficient funds are rejected;
- wrong password confirmation and amounts above Rp5,000,000 are rejected;
- the fifth Rp5,000,000 transfer within the same WIB calendar day is rejected after the Rp20,000,000 daily limit is reached;
- preparing a transfer returns recipient identity and expiry without changing wallet balances or ledger entries;
- wrong password confirmation leaves balances and ledger unchanged;
- a successful confirmation updates both wallets and both ledger sides atomically and returns correct counterparty details;
- repeated prepare with the same key replays the same intent, while a changed payload conflicts;
- repeated confirmation returns the original transfer without a second balance mutation;
- an expired intent cannot be confirmed and does not move funds;
- ten concurrent confirmations of one sender's intents to ten recipients produce exactly four successes and six daily-limit rejections; sender and recipient balances total exactly Rp20,000,000 and the sender ledger reconciles;
- ten concurrent confirmations of the same intent all return the same transfer ID and produce exactly one balance movement;
- another authenticated account cannot confirm an intent it does not own;
- runtime-role verification confirms the API role can insert/select/lock an intent and update only `status`, `transfer_id`, and `confirmed_at`; attempts to update `amount_minor` are denied;
- cleanup removes only pending/expired intents older than 30 days in caller-bounded batches and retains completed intents and recent pending drafts;
- runtime role can execute the cleanup function but still cannot DELETE directly from the intents table;
- transfer ledger entries return the correct counterparty name and email for both sender and recipient.

The database-enabled service integration suite, including container lifecycle, failed-runtime retry, lease-reclaim, wallet, payment, AI, auth, and wallet transfer flows, passes against the isolated local `podlab_test` database. Earlier container test failures were caused by stale queued test jobs and were resolved by draining that test queue before rerunning the suite.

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
- Internal user-to-user transfers: implemented for existing PodLab accounts using registered email; external payouts remain out of scope.
- Admin role and manual credit controls: not defined.
- Ledger retention/export and stronger database immutability privileges: future security review.

## 11. Remaining scope

Wallet transfer slice is verified locally, but the wider product remains unfinished:
- no real payment/top-up provider or refunds;
- no external bank/e-wallet payouts;
- no AI/container billing beyond the existing mock/service billing slices;
- no transfer fee policy, PIN/OTP step-up, transfer notifications, or dedicated fraud/risk controls yet;
- expired pending/expired transfer intents are deleted after a 30-day retention period in batches by the hourly worker; completed intents are retained. Old idempotency keys can be reused after the expired intent is removed;
- PostgreSQL rate limiting is shared across API instances and fails closed, but per-account/device controls, abuse analytics, and centralized monitoring are still future work;
- recipient-not-found responses disclose whether a registered email has a wallet to an authenticated caller. Review account-enumeration risk and add abuse monitoring before public exposure;
- no complete production security audit.
