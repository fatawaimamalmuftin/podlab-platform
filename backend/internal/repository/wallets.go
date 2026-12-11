package repository

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Wallet is the materialized balance projection for one user. The ledger is
// the audit record; these balances are updated only in the same transaction
// that inserts a ledger entry.
type Wallet struct {
	ID             string
	UserID         string
	Currency       string
	AvailableMinor int64
	ReservedMinor  int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// LedgerEntry is one immutable journal row. ReferenceType/ReferenceID are
// nil when the caller supplied no reference.
type LedgerEntry struct {
	ID                  string
	WalletID            string
	IdempotencyKey      string
	RequestHash         string
	Operation           string
	AmountMinor         int64
	CounterpartyName    *string
	CounterpartyEmail   *string
	Currency            string
	AvailableDeltaMinor int64
	ReservedDeltaMinor  int64
	AvailableAfterMinor int64
	ReservedAfterMinor  int64
	ReferenceType       *string
	ReferenceID         *string
	CreatedAt           time.Time
}

// Reservation is the remaining lifecycle of money moved to the reserved
// balance by one reserve ledger entry.
type Reservation struct {
	ID             string
	WalletID       string
	ReserveEntryID string
	InitialMinor   int64
	RemainingMinor int64
	CapturedMinor  int64
	ReleasedMinor  int64
	State          string
	ReferenceType  *string
	ReferenceID    *string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// WalletRepository persists wallets, ledger entries, and reservations.
// Every method takes an executor so the service layer can run a group of
// statements inside one transaction.
type WalletRepository struct {
	db executor
}

func NewWalletRepository(db executor) *WalletRepository {
	return &WalletRepository{db: db}
}

// CreateForUser inserts the empty IDR wallet for a new user. If the wallet
// already exists (for example after the migration backfill) it returns the
// existing wallet instead of failing.
func (r *WalletRepository) CreateForUser(ctx context.Context, ex executor, userID string) (*Wallet, error) {
	const q = `
INSERT INTO wallets (user_id, currency, available_balance_minor, reserved_balance_minor)
VALUES ($1, 'IDR', 0, 0)
ON CONFLICT (user_id) DO NOTHING
RETURNING id, user_id, currency, available_balance_minor, reserved_balance_minor, created_at, updated_at`

	w, err := scanWalletRow(ex.QueryRow(ctx, q, userID))
	if err == nil {
		return w, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	return r.GetByUserID(ctx, ex, userID)
}

func (r *WalletRepository) GetByUserID(ctx context.Context, ex executor, userID string) (*Wallet, error) {
	const q = `
SELECT id, user_id, currency, available_balance_minor, reserved_balance_minor, created_at, updated_at
FROM wallets
WHERE user_id = $1`
	return scanWalletRow(ex.QueryRow(ctx, q, userID))
}

// GetByUserIDForUpdate locks the wallet row. The caller must hold a
// transaction; this serializes all mutations for that wallet.
func (r *WalletRepository) GetByUserIDForUpdate(ctx context.Context, ex executor, userID string) (*Wallet, error) {
	const q = `
SELECT id, user_id, currency, available_balance_minor, reserved_balance_minor, created_at, updated_at
FROM wallets
WHERE user_id = $1
FOR UPDATE`
	return scanWalletRow(ex.QueryRow(ctx, q, userID))
}

// UpdateBalances sets the materialized projection. The caller must already
// hold the wallet row lock and have validated the new values are
// non-negative; the CHECK constraints are a final backstop.
func (r *WalletRepository) UpdateBalances(ctx context.Context, ex executor, walletID string, availableMinor, reservedMinor int64) (*Wallet, error) {
	const q = `
UPDATE wallets
SET available_balance_minor = $2,
    reserved_balance_minor = $3,
    updated_at = NOW()
WHERE id = $1
RETURNING id, user_id, currency, available_balance_minor, reserved_balance_minor, created_at, updated_at`
	return scanWalletRow(ex.QueryRow(ctx, q, walletID, availableMinor, reservedMinor))
}

// GetLedgerByWalletAndKey returns the existing entry for an idempotency key,
// or ErrNotFound when no entry exists yet.
func (r *WalletRepository) GetLedgerByWalletAndKey(ctx context.Context, ex executor, walletID, idempotencyKey string) (*LedgerEntry, error) {
	const q = `
SELECT id, wallet_id, idempotency_key, request_hash, operation, amount_minor, currency,
       available_delta_minor, reserved_delta_minor,
       available_balance_after_minor, reserved_balance_after_minor,
       reference_type, reference_id, created_at
FROM wallet_ledger_entries
WHERE wallet_id = $1 AND idempotency_key = $2`
	return scanLedgerRow(ex.QueryRow(ctx, q, walletID, idempotencyKey))
}

// InsertLedgerEntry appends one immutable journal row and returns it with
// its generated ID and timestamp.
func (r *WalletRepository) InsertLedgerEntry(ctx context.Context, ex executor, e *LedgerEntry) (*LedgerEntry, error) {
	const q = `
INSERT INTO wallet_ledger_entries (
    wallet_id, idempotency_key, request_hash, operation, amount_minor, currency,
    available_delta_minor, reserved_delta_minor,
    available_balance_after_minor, reserved_balance_after_minor,
    reference_type, reference_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING id, created_at`

	var inserted LedgerEntry
	inserted = *e
	err := ex.QueryRow(ctx, q,
		e.WalletID, e.IdempotencyKey, e.RequestHash, e.Operation, e.AmountMinor, e.Currency,
		e.AvailableDeltaMinor, e.ReservedDeltaMinor,
		e.AvailableAfterMinor, e.ReservedAfterMinor,
		e.ReferenceType, e.ReferenceID,
	).Scan(&inserted.ID, &inserted.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &inserted, nil
}

// ListLedgerByWallet returns one page of ledger entries, newest first.
func (r *WalletRepository) ListLedgerByWallet(ctx context.Context, ex executor, walletID string, limit, offset int) ([]*LedgerEntry, error) {
	const q = `
SELECT entry.id, entry.wallet_id, entry.idempotency_key, entry.request_hash, entry.operation, entry.amount_minor, entry.currency,
       entry.available_delta_minor, entry.reserved_delta_minor,
       entry.available_balance_after_minor, entry.reserved_balance_after_minor,
       entry.reference_type, entry.reference_id,
       CASE
           WHEN transfer.id IS NULL THEN NULL
           WHEN transfer.sender_wallet_id = entry.wallet_id THEN recipient.display_name
           ELSE sender.display_name
       END AS counterparty_name,
       CASE
           WHEN transfer.id IS NULL THEN NULL
           WHEN transfer.sender_wallet_id = entry.wallet_id THEN recipient.email
           ELSE sender.email
       END AS counterparty_email,
       entry.created_at
FROM wallet_ledger_entries entry
LEFT JOIN wallet_transfers transfer
    ON entry.reference_type = 'transfer' AND transfer.id::text = entry.reference_id
LEFT JOIN users sender ON sender.id = transfer.sender_user_id
LEFT JOIN users recipient ON recipient.id = transfer.recipient_user_id
WHERE entry.wallet_id = $1
ORDER BY entry.created_at DESC, entry.id DESC
LIMIT $2 OFFSET $3`

	rows, err := ex.Query(ctx, q, walletID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := []*LedgerEntry{}
	for rows.Next() {
		e, err := scanLedgerRows(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

// SumLedgerDeltas sums the signed ledger deltas for reconciliation.
func (r *WalletRepository) SumLedgerDeltas(ctx context.Context, ex executor, walletID string) (availableDelta, reservedDelta int64, err error) {
	const q = `
SELECT COALESCE(SUM(available_delta_minor), 0),
       COALESCE(SUM(reserved_delta_minor), 0)
FROM wallet_ledger_entries
WHERE wallet_id = $1`
	err = ex.QueryRow(ctx, q, walletID).Scan(&availableDelta, &reservedDelta)
	return availableDelta, reservedDelta, err
}

// CreateReservation records a new reservation linked to its reserve entry.
func (r *WalletRepository) CreateReservation(ctx context.Context, ex executor, res *Reservation) (*Reservation, error) {
	const q = `
INSERT INTO wallet_reservations (
    wallet_id, reserve_entry_id, initial_amount_minor, remaining_amount_minor,
    captured_amount_minor, released_amount_minor, state, reference_type, reference_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING id, created_at, updated_at`

	var inserted Reservation
	inserted = *res
	err := ex.QueryRow(ctx, q,
		res.WalletID, res.ReserveEntryID, res.InitialMinor, res.RemainingMinor,
		res.CapturedMinor, res.ReleasedMinor, res.State, res.ReferenceType, res.ReferenceID,
	).Scan(&inserted.ID, &inserted.CreatedAt, &inserted.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &inserted, nil
}

func (r *WalletRepository) GetReservationByID(ctx context.Context, ex executor, id string) (*Reservation, error) {
	const q = reservationSelect + ` WHERE id = $1`
	return scanReservationRow(ex.QueryRow(ctx, q, id))
}

// GetReservationByReserveEntryID finds the reservation created by a reserve
// ledger entry. Used to return the original result on an idempotent replay.
func (r *WalletRepository) GetReservationByReserveEntryID(ctx context.Context, ex executor, reserveEntryID string) (*Reservation, error) {
	const q = reservationSelect + ` WHERE reserve_entry_id = $1`
	return scanReservationRow(ex.QueryRow(ctx, q, reserveEntryID))
}

// GetReservationForUpdate locks the reservation row. The caller must lock
// the wallet row first, then the reservation (fixed lock order).
func (r *WalletRepository) GetReservationForUpdate(ctx context.Context, ex executor, id string) (*Reservation, error) {
	const q = reservationSelect + ` WHERE id = $1 FOR UPDATE`
	return scanReservationRow(ex.QueryRow(ctx, q, id))
}

// UpdateReservationAmounts writes the new remaining/captured/released
// amounts and state after a capture or release.
func (r *WalletRepository) UpdateReservationAmounts(ctx context.Context, ex executor, id string, remainingMinor, capturedMinor, releasedMinor int64, state string) (*Reservation, error) {
	const q = `
UPDATE wallet_reservations
SET remaining_amount_minor = $2,
    captured_amount_minor = $3,
    released_amount_minor = $4,
    state = $5,
    updated_at = NOW()
WHERE id = $1
RETURNING id, wallet_id, reserve_entry_id, initial_amount_minor, remaining_amount_minor,
          captured_amount_minor, released_amount_minor, state, reference_type, reference_id,
          created_at, updated_at`
	return scanReservationRow(ex.QueryRow(ctx, q, id, remainingMinor, capturedMinor, releasedMinor, state))
}

const reservationSelect = `
SELECT id, wallet_id, reserve_entry_id, initial_amount_minor, remaining_amount_minor,
       captured_amount_minor, released_amount_minor, state, reference_type, reference_id,
       created_at, updated_at
FROM wallet_reservations`

func scanWalletRow(row pgx.Row) (*Wallet, error) {
	var w Wallet
	err := row.Scan(
		&w.ID, &w.UserID, &w.Currency, &w.AvailableMinor, &w.ReservedMinor, &w.CreatedAt, &w.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &w, nil
}

func scanLedgerRow(row pgx.Row) (*LedgerEntry, error) {
	var e LedgerEntry
	var refType, refID pgtype.Text
	err := row.Scan(
		&e.ID, &e.WalletID, &e.IdempotencyKey, &e.RequestHash, &e.Operation, &e.AmountMinor, &e.Currency,
		&e.AvailableDeltaMinor, &e.ReservedDeltaMinor,
		&e.AvailableAfterMinor, &e.ReservedAfterMinor,
		&refType, &refID, &e.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	e.ReferenceType = textPtr(refType)
	e.ReferenceID = textPtr(refID)
	return &e, nil
}

func scanLedgerRows(rows pgx.Rows) (*LedgerEntry, error) {
	var e LedgerEntry
	var refType, refID, counterpartyName, counterpartyEmail pgtype.Text
	err := rows.Scan(
		&e.ID, &e.WalletID, &e.IdempotencyKey, &e.RequestHash, &e.Operation, &e.AmountMinor, &e.Currency,
		&e.AvailableDeltaMinor, &e.ReservedDeltaMinor,
		&e.AvailableAfterMinor, &e.ReservedAfterMinor,
		&refType, &refID, &counterpartyName, &counterpartyEmail, &e.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	e.ReferenceType = textPtr(refType)
	e.ReferenceID = textPtr(refID)
	e.CounterpartyName = textPtr(counterpartyName)
	e.CounterpartyEmail = textPtr(counterpartyEmail)
	return &e, nil
}

func scanReservationRow(row pgx.Row) (*Reservation, error) {
	var res Reservation
	var refType, refID pgtype.Text
	err := row.Scan(
		&res.ID, &res.WalletID, &res.ReserveEntryID, &res.InitialMinor, &res.RemainingMinor,
		&res.CapturedMinor, &res.ReleasedMinor, &res.State, &refType, &refID,
		&res.CreatedAt, &res.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	res.ReferenceType = textPtr(refType)
	res.ReferenceID = textPtr(refID)
	return &res, nil
}

// textPtr converts a nullable database text value to a *string (nil for NULL).
func textPtr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	s := t.String
	return &s
}
