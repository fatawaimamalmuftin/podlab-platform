package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"podlab/internal/platform/postgres"
	"podlab/internal/repository"
)

// Wallet operation names stored in the ledger.
const (
	OperationCredit  = "credit"
	OperationDebit   = "debit"
	OperationReserve = "reserve"
	OperationCapture = "capture"
	OperationRelease = "release"
)

// DefaultCurrency is the only currency supported in this POC slice.
const DefaultCurrency = "IDR"

const (
	maxIdempotencyKeyLength = 128
	maxReferenceLength      = 128
	defaultLedgerPageSize   = 50
	maxLedgerPageSize       = 100
)

var (
	ErrInvalidAmount                     = errors.New("amount must be a positive integer")
	ErrInvalidCurrency                   = errors.New("unsupported currency")
	ErrInvalidIdempotencyKey             = errors.New("idempotency key is required and must be at most 128 characters")
	ErrInvalidReference                  = errors.New("reference fields must be at most 128 characters")
	ErrInsufficientFunds                 = errors.New("insufficient funds")
	ErrIdempotencyConflict               = errors.New("idempotency key was already used with a different request")
	ErrWalletNotFound                    = errors.New("wallet not found")
	ErrReservationNotFound               = errors.New("reservation not found")
	ErrReservationOwnershipMismatch      = errors.New("reservation does not belong to this wallet")
	ErrReservationSettled                = errors.New("reservation is already settled")
	ErrReservationAmountExceedsRemaining = errors.New("amount exceeds remaining reservation amount")
	ErrAmountOverflow                    = errors.New("amount would overflow the balance")
)

// WalletDTO is the wallet read model returned by the internal service.
type WalletDTO struct {
	ID             string `json:"id"`
	UserID         string `json:"user_id"`
	Currency       string `json:"currency"`
	AvailableMinor int64  `json:"available_balance_minor"`
	ReservedMinor  int64  `json:"reserved_balance_minor"`
}

// LedgerEntryDTO is the read model for one immutable ledger row.
type LedgerEntryDTO struct {
	ID                  string    `json:"id"`
	WalletID            string    `json:"wallet_id"`
	IdempotencyKey      string    `json:"-"`
	RequestHash         string    `json:"-"`
	Operation           string    `json:"operation"`
	AmountMinor         int64     `json:"amount_minor"`
	Currency            string    `json:"currency"`
	AvailableDeltaMinor int64     `json:"available_delta_minor"`
	ReservedDeltaMinor  int64     `json:"reserved_delta_minor"`
	AvailableAfterMinor int64     `json:"available_balance_after_minor"`
	ReservedAfterMinor  int64     `json:"reserved_balance_after_minor"`
	ReferenceType       string    `json:"reference_type,omitempty"`
	ReferenceID         string    `json:"reference_id,omitempty"`
	CounterpartyName    string    `json:"counterparty_name,omitempty"`
	CounterpartyEmail   string    `json:"counterparty_email,omitempty"`
	CreatedAt           time.Time `json:"created_at"`
}

// ReservationDTO is the read model for a reservation's lifecycle.
type ReservationDTO struct {
	ID             string `json:"id"`
	WalletID       string `json:"wallet_id"`
	ReserveEntryID string `json:"reserve_entry_id"`
	InitialMinor   int64  `json:"initial_amount_minor"`
	RemainingMinor int64  `json:"remaining_amount_minor"`
	CapturedMinor  int64  `json:"captured_amount_minor"`
	ReleasedMinor  int64  `json:"released_amount_minor"`
	State          string `json:"state"`
	ReferenceType  string `json:"reference_type,omitempty"`
	ReferenceID    string `json:"reference_id,omitempty"`
}

// MutationInput carries the inputs for credit, debit, and reserve. All
// amounts are integer minor units; no floating point is ever used.
type MutationInput struct {
	UserID         string
	AmountMinor    int64
	Currency       string // empty means IDR; anything other than IDR is rejected
	IdempotencyKey string
	ReferenceType  string
	ReferenceID    string
}

// ReservationMutationInput carries the inputs for capture and release.
type ReservationMutationInput struct {
	UserID         string
	ReservationID  string
	AmountMinor    int64
	Currency       string // empty means IDR; anything other than IDR is rejected
	IdempotencyKey string
	ReferenceType  string
	ReferenceID    string
}

// MutationResult is the outcome of one successful (or replayed) mutation.
type MutationResult struct {
	Wallet      WalletDTO
	Entry       LedgerEntryDTO
	Reservation *ReservationDTO // nil for credit and debit
}

// ReconcileResult compares the wallet projection with the ledger sums.
type ReconcileResult struct {
	Wallet               WalletDTO
	LedgerAvailableDelta int64
	LedgerReservedDelta  int64
	AvailableMatches     bool
	ReservedMatches      bool
	Matches              bool
}

// WalletService is the internal wallet business-logic interface. None of
// its mutating methods are exposed over HTTP in this phase; only future
// domain services (payments, AI, containers) call them server-side.
type WalletService interface {
	GetWallet(ctx context.Context, userID string) (*WalletDTO, error)
	ListTransactions(ctx context.Context, userID string, limit, offset int) ([]*LedgerEntryDTO, error)
	Credit(ctx context.Context, in MutationInput) (*MutationResult, error)
	Debit(ctx context.Context, in MutationInput) (*MutationResult, error)
	Reserve(ctx context.Context, in MutationInput) (*MutationResult, error)
	CaptureReservation(ctx context.Context, in ReservationMutationInput) (*MutationResult, error)
	ReleaseReservation(ctx context.Context, in ReservationMutationInput) (*MutationResult, error)
	ReconcileWallet(ctx context.Context, userID string) (*ReconcileResult, error)
}

type WalletServiceImpl struct {
	wallets *repository.WalletRepository
	db      *postgres.Pool
}

func NewWalletService(db *postgres.Pool) WalletService {
	return &WalletServiceImpl{
		wallets: repository.NewWalletRepository(db),
		db:      db,
	}
}

func (s *WalletServiceImpl) GetWallet(ctx context.Context, userID string) (*WalletDTO, error) {
	w, err := s.wallets.GetByUserID(ctx, s.db, userID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrWalletNotFound
		}
		return nil, err
	}
	return toWalletDTO(w), nil
}

func (s *WalletServiceImpl) ListTransactions(ctx context.Context, userID string, limit, offset int) ([]*LedgerEntryDTO, error) {
	w, err := s.wallets.GetByUserID(ctx, s.db, userID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrWalletNotFound
		}
		return nil, err
	}

	if limit <= 0 {
		limit = defaultLedgerPageSize
	}
	if limit > maxLedgerPageSize {
		limit = maxLedgerPageSize
	}
	if offset < 0 {
		offset = 0
	}

	entries, err := s.wallets.ListLedgerByWallet(ctx, s.db, w.ID, limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]*LedgerEntryDTO, 0, len(entries))
	for _, e := range entries {
		out = append(out, toLedgerEntryDTO(e))
	}
	return out, nil
}

func (s *WalletServiceImpl) Credit(ctx context.Context, in MutationInput) (*MutationResult, error) {
	return s.applyMutation(ctx, mutationRequest{
		operation:      OperationCredit,
		userID:         in.UserID,
		amountMinor:    in.AmountMinor,
		currency:       in.Currency,
		idempotencyKey: in.IdempotencyKey,
		referenceType:  in.ReferenceType,
		referenceID:    in.ReferenceID,
	})
}

func (s *WalletServiceImpl) Debit(ctx context.Context, in MutationInput) (*MutationResult, error) {
	return s.applyMutation(ctx, mutationRequest{
		operation:      OperationDebit,
		userID:         in.UserID,
		amountMinor:    in.AmountMinor,
		currency:       in.Currency,
		idempotencyKey: in.IdempotencyKey,
		referenceType:  in.ReferenceType,
		referenceID:    in.ReferenceID,
	})
}

func (s *WalletServiceImpl) Reserve(ctx context.Context, in MutationInput) (*MutationResult, error) {
	return s.applyMutation(ctx, mutationRequest{
		operation:      OperationReserve,
		userID:         in.UserID,
		amountMinor:    in.AmountMinor,
		currency:       in.Currency,
		idempotencyKey: in.IdempotencyKey,
		referenceType:  in.ReferenceType,
		referenceID:    in.ReferenceID,
	})
}

func (s *WalletServiceImpl) CaptureReservation(ctx context.Context, in ReservationMutationInput) (*MutationResult, error) {
	return s.applyMutation(ctx, mutationRequest{
		operation:      OperationCapture,
		userID:         in.UserID,
		amountMinor:    in.AmountMinor,
		currency:       in.Currency,
		idempotencyKey: in.IdempotencyKey,
		referenceType:  in.ReferenceType,
		referenceID:    in.ReferenceID,
		reservationID:  in.ReservationID,
	})
}

func (s *WalletServiceImpl) ReleaseReservation(ctx context.Context, in ReservationMutationInput) (*MutationResult, error) {
	return s.applyMutation(ctx, mutationRequest{
		operation:      OperationRelease,
		userID:         in.UserID,
		amountMinor:    in.AmountMinor,
		currency:       in.Currency,
		idempotencyKey: in.IdempotencyKey,
		referenceType:  in.ReferenceType,
		referenceID:    in.ReferenceID,
		reservationID:  in.ReservationID,
	})
}

func (s *WalletServiceImpl) ReconcileWallet(ctx context.Context, userID string) (*ReconcileResult, error) {
	// Mutations lock this wallet row before changing the projection and
	// appending the ledger entry. Taking the same lock keeps both reads in
	// this reconciliation on one consistent state.
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	w, err := s.wallets.GetByUserIDForUpdate(ctx, tx, userID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrWalletNotFound
		}
		return nil, err
	}

	availDelta, resDelta, err := s.wallets.SumLedgerDeltas(ctx, tx, w.ID)
	if err != nil {
		return nil, err
	}

	result := &ReconcileResult{
		Wallet:               *toWalletDTO(w),
		LedgerAvailableDelta: availDelta,
		LedgerReservedDelta:  resDelta,
		AvailableMatches:     availDelta == w.AvailableMinor,
		ReservedMatches:      resDelta == w.ReservedMinor,
	}
	result.Matches = result.AvailableMatches && result.ReservedMatches

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return result, nil
}

// mutationRequest is the normalized internal form of every mutation.
type mutationRequest struct {
	operation      string
	userID         string
	amountMinor    int64
	currency       string
	idempotencyKey string
	referenceType  string
	referenceID    string
	reservationID  string
}

// applyMutation runs one wallet mutation in a single transaction:
//
//  1. lock the wallet row (FOR UPDATE), then the reservation row if any;
//  2. check the idempotency key and canonical request hash;
//  3. validate funds and compute new balances with overflow guards;
//  4. update the projection and insert the ledger entry;
//  5. create or update the reservation;
//  6. commit. Any error before commit rolls everything back.
func (s *WalletServiceImpl) applyMutation(ctx context.Context, req mutationRequest) (*MutationResult, error) {
	req.userID = strings.TrimSpace(req.userID)
	req.idempotencyKey = strings.TrimSpace(req.idempotencyKey)
	req.referenceType = strings.TrimSpace(req.referenceType)
	req.referenceID = strings.TrimSpace(req.referenceID)
	req.reservationID = strings.TrimSpace(req.reservationID)

	if err := validateAmount(req.amountMinor); err != nil {
		return nil, err
	}
	currency, err := normalizeCurrency(req.currency)
	if err != nil {
		return nil, err
	}
	req.currency = currency
	if err := validateIdempotencyKey(req.idempotencyKey); err != nil {
		return nil, err
	}
	if len(req.referenceType) > maxReferenceLength || len(req.referenceID) > maxReferenceLength {
		return nil, ErrInvalidReference
	}
	if req.userID == "" {
		return nil, ErrWalletNotFound
	}
	isReservationOp := req.operation == OperationCapture || req.operation == OperationRelease
	if isReservationOp && req.reservationID == "" {
		return nil, ErrReservationNotFound
	}

	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	wallet, err := s.wallets.GetByUserIDForUpdate(ctx, tx, req.userID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrWalletNotFound
		}
		return nil, err
	}
	if wallet.Currency != req.currency {
		return nil, ErrInvalidCurrency
	}

	requestHash := canonicalRequestHash(req.operation, wallet.ID, req.currency, req.amountMinor, req.reservationID, req.referenceType, req.referenceID)

	existing, err := s.wallets.GetLedgerByWalletAndKey(ctx, tx, wallet.ID, req.idempotencyKey)
	if err == nil {
		if existing.RequestHash != requestHash {
			return nil, ErrIdempotencyConflict
		}
		// Same key and same payload: replay the original result without
		// mutating balances again. The transaction holds only the wallet
		// lock and is rolled back (read-only) on return.
		return s.replayResult(ctx, tx, wallet, existing, req.reservationID)
	}
	if !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}

	var reservation *repository.Reservation
	if isReservationOp {
		// Lock order is always wallet first, reservation second.
		reservation, err = s.wallets.GetReservationForUpdate(ctx, tx, req.reservationID)
		if err != nil {
			if errors.Is(err, repository.ErrNotFound) {
				return nil, ErrReservationNotFound
			}
			return nil, err
		}
		if reservation.WalletID != wallet.ID {
			return nil, ErrReservationOwnershipMismatch
		}
		if reservation.State == "settled" || reservation.RemainingMinor == 0 {
			return nil, ErrReservationSettled
		}
		if req.amountMinor > reservation.RemainingMinor {
			return nil, ErrReservationAmountExceedsRemaining
		}
	}

	newAvailable, newReserved, availDelta, resDelta, err := computeBalances(req.operation, wallet.AvailableMinor, wallet.ReservedMinor, req.amountMinor)
	if err != nil {
		return nil, err
	}
	// Guard the invariants even if a future operation forgets a check.
	if newAvailable < 0 || newReserved < 0 {
		return nil, ErrInsufficientFunds
	}
	if req.operation == OperationCapture || req.operation == OperationRelease {
		if wallet.ReservedMinor < req.amountMinor {
			return nil, ErrInsufficientFunds
		}
	}

	updatedWallet, err := s.wallets.UpdateBalances(ctx, tx, wallet.ID, newAvailable, newReserved)
	if err != nil {
		return nil, err
	}

	refType, refID := req.referenceType, req.referenceID
	if isReservationOp && refType == "" && refID == "" {
		refType, refID = "reservation", req.reservationID
	}

	entry, err := s.wallets.InsertLedgerEntry(ctx, tx, &repository.LedgerEntry{
		WalletID:            wallet.ID,
		IdempotencyKey:      req.idempotencyKey,
		RequestHash:         requestHash,
		Operation:           req.operation,
		AmountMinor:         req.amountMinor,
		Currency:            req.currency,
		AvailableDeltaMinor: availDelta,
		ReservedDeltaMinor:  resDelta,
		AvailableAfterMinor: newAvailable,
		ReservedAfterMinor:  newReserved,
		ReferenceType:       strPtrOrNil(refType),
		ReferenceID:         strPtrOrNil(refID),
	})
	if err != nil {
		return nil, err
	}

	var resultReservation *ReservationDTO
	switch req.operation {
	case OperationReserve:
		created, err := s.wallets.CreateReservation(ctx, tx, &repository.Reservation{
			WalletID:       wallet.ID,
			ReserveEntryID: entry.ID,
			InitialMinor:   req.amountMinor,
			RemainingMinor: req.amountMinor,
			CapturedMinor:  0,
			ReleasedMinor:  0,
			State:          "active",
			ReferenceType:  strPtrOrNil(refType),
			ReferenceID:    strPtrOrNil(refID),
		})
		if err != nil {
			return nil, err
		}
		resultReservation = toReservationDTO(created)
	case OperationCapture, OperationRelease:
		updated, err := s.updateReservationAfterSettle(ctx, tx, reservation, req)
		if err != nil {
			return nil, err
		}
		resultReservation = toReservationDTO(updated)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return &MutationResult{
		Wallet:      *toWalletDTO(updatedWallet),
		Entry:       *toLedgerEntryDTO(entry),
		Reservation: resultReservation,
	}, nil
}

// replayResult rebuilds the original result for an idempotent retry. The
// wallet balances come from the stored entry's after-values (the wallet may
// have moved on since), and the reservation is re-read in this transaction.
func (s *WalletServiceImpl) replayResult(ctx context.Context, tx pgx.Tx, wallet *repository.Wallet, existing *repository.LedgerEntry, reservationID string) (*MutationResult, error) {
	walletDTO := toWalletDTO(wallet)
	walletDTO.AvailableMinor = existing.AvailableAfterMinor
	walletDTO.ReservedMinor = existing.ReservedAfterMinor

	result := &MutationResult{
		Wallet: *walletDTO,
		Entry:  *toLedgerEntryDTO(existing),
	}

	switch existing.Operation {
	case OperationReserve:
		res, err := s.wallets.GetReservationByReserveEntryID(ctx, tx, existing.ID)
		if err != nil {
			return nil, err
		}
		// Note: if the reservation has since been partially captured or
		// released, this reflects its current state, not the state at
		// reserve time. The ledger entry remains the audit record.
		result.Reservation = toReservationDTO(res)
	case OperationCapture, OperationRelease:
		res, err := s.wallets.GetReservationByID(ctx, tx, reservationID)
		if err != nil {
			return nil, err
		}
		result.Reservation = toReservationDTO(res)
	}
	return result, nil
}

// updateReservationAfterSettle applies a capture or release to the locked
// reservation amounts and returns the updated row.
func (s *WalletServiceImpl) updateReservationAfterSettle(ctx context.Context, tx pgx.Tx, reservation *repository.Reservation, req mutationRequest) (*repository.Reservation, error) {
	remaining := reservation.RemainingMinor - req.amountMinor
	captured := reservation.CapturedMinor
	released := reservation.ReleasedMinor

	var err error
	if req.operation == OperationCapture {
		captured, err = checkedAdd(captured, req.amountMinor)
	} else {
		released, err = checkedAdd(released, req.amountMinor)
	}
	if err != nil {
		return nil, err
	}

	state := "active"
	if remaining == 0 {
		state = "settled"
	}
	return s.wallets.UpdateReservationAmounts(ctx, tx, reservation.ID, remaining, captured, released, state)
}

// computeBalances returns the new available/reserved balances and the signed
// deltas for one operation. It is pure so it can be unit tested directly.
func computeBalances(operation string, available, reserved, amount int64) (newAvailable, newReserved, availDelta, resDelta int64, err error) {
	switch operation {
	case OperationCredit:
		newAvailable, err = checkedAdd(available, amount)
		if err != nil {
			return 0, 0, 0, 0, err
		}
		return newAvailable, reserved, amount, 0, nil
	case OperationDebit:
		if available < amount {
			return 0, 0, 0, 0, ErrInsufficientFunds
		}
		return available - amount, reserved, -amount, 0, nil
	case OperationReserve:
		if available < amount {
			return 0, 0, 0, 0, ErrInsufficientFunds
		}
		newReserved, err = checkedAdd(reserved, amount)
		if err != nil {
			return 0, 0, 0, 0, err
		}
		return available - amount, newReserved, -amount, amount, nil
	case OperationCapture:
		if reserved < amount {
			return 0, 0, 0, 0, ErrInsufficientFunds
		}
		return available, reserved - amount, 0, -amount, nil
	case OperationRelease:
		if reserved < amount {
			return 0, 0, 0, 0, ErrInsufficientFunds
		}
		newAvailable, err = checkedAdd(available, amount)
		if err != nil {
			return 0, 0, 0, 0, err
		}
		return newAvailable, reserved - amount, amount, -amount, nil
	default:
		return 0, 0, 0, 0, fmt.Errorf("unknown wallet operation %q", operation)
	}
}

// validateAmount rejects zero and negative amounts.
func validateAmount(amount int64) error {
	if amount <= 0 {
		return ErrInvalidAmount
	}
	return nil
}

// normalizeCurrency applies the server-side currency registry. An empty
// currency means the POC default (IDR); anything else is rejected.
func normalizeCurrency(currency string) (string, error) {
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if currency == "" {
		return DefaultCurrency, nil
	}
	if currency != DefaultCurrency {
		return "", ErrInvalidCurrency
	}
	return currency, nil
}

// creditInTransaction credits a wallet within an existing transaction.
// It locks the wallet row inside that transaction and is used by PaymentService
// after the payment row has been locked, preserving payment-to-wallet lock order.
// The idempotencyKey must be stable (e.g., "payment:<paymentUUID>:completed").
func (s *WalletServiceImpl) creditInTransaction(ctx context.Context, tx pgx.Tx, userID, walletID string, amountMinor int64, idempotencyKey, referenceType, referenceID string) (*MutationResult, error) {
	return s.applyMutationInTransaction(ctx, tx, mutationRequest{
		operation:      OperationCredit,
		userID:         userID,
		amountMinor:    amountMinor,
		currency:       DefaultCurrency,
		idempotencyKey: idempotencyKey,
		referenceType:  referenceType,
		referenceID:    referenceID,
	}, walletID)
}

// applyMutationInTransaction is like applyMutation but uses a caller-provided transaction
// and a pre-known walletID. It locks the wallet row inside the supplied transaction.
func (s *WalletServiceImpl) applyMutationInTransaction(ctx context.Context, tx pgx.Tx, req mutationRequest, walletID string) (*MutationResult, error) {
	req.userID = strings.TrimSpace(req.userID)
	req.idempotencyKey = strings.TrimSpace(req.idempotencyKey)
	req.referenceType = strings.TrimSpace(req.referenceType)
	req.referenceID = strings.TrimSpace(req.referenceID)
	req.reservationID = strings.TrimSpace(req.reservationID)

	if err := validateAmount(req.amountMinor); err != nil {
		return nil, err
	}
	currency, err := normalizeCurrency(req.currency)
	if err != nil {
		return nil, err
	}
	req.currency = currency
	if err := validateIdempotencyKey(req.idempotencyKey); err != nil {
		return nil, err
	}
	if len(req.referenceType) > maxReferenceLength || len(req.referenceID) > maxReferenceLength {
		return nil, ErrInvalidReference
	}
	if req.userID == "" {
		return nil, ErrWalletNotFound
	}

	wallet, err := s.wallets.GetByUserIDForUpdate(ctx, tx, req.userID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrWalletNotFound
		}
		return nil, err
	}
	if wallet.ID != walletID {
		return nil, ErrWalletNotFound
	}
	if wallet.Currency != req.currency {
		return nil, ErrInvalidCurrency
	}

	requestHash := canonicalRequestHash(req.operation, wallet.ID, req.currency, req.amountMinor, req.reservationID, req.referenceType, req.referenceID)

	existing, err := s.wallets.GetLedgerByWalletAndKey(ctx, tx, wallet.ID, req.idempotencyKey)
	if err == nil {
		if existing.RequestHash != requestHash {
			return nil, ErrIdempotencyConflict
		}
		return s.replayResult(ctx, tx, wallet, existing, req.reservationID)
	}
	if !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}

	newAvailable, newReserved, availDelta, resDelta, err := computeBalances(req.operation, wallet.AvailableMinor, wallet.ReservedMinor, req.amountMinor)
	if err != nil {
		return nil, err
	}
	if newAvailable < 0 || newReserved < 0 {
		return nil, ErrInsufficientFunds
	}

	updatedWallet, err := s.wallets.UpdateBalances(ctx, tx, wallet.ID, newAvailable, newReserved)
	if err != nil {
		return nil, err
	}

	refType, refID := req.referenceType, req.referenceID

	entry, err := s.wallets.InsertLedgerEntry(ctx, tx, &repository.LedgerEntry{
		WalletID:            wallet.ID,
		IdempotencyKey:      req.idempotencyKey,
		RequestHash:         requestHash,
		Operation:           req.operation,
		AmountMinor:         req.amountMinor,
		Currency:            req.currency,
		AvailableDeltaMinor: availDelta,
		ReservedDeltaMinor:  resDelta,
		AvailableAfterMinor: newAvailable,
		ReservedAfterMinor:  newReserved,
		ReferenceType:       strPtrOrNil(refType),
		ReferenceID:         strPtrOrNil(refID),
	})
	if err != nil {
		return nil, err
	}

	return &MutationResult{
		Wallet:      *toWalletDTO(updatedWallet),
		Entry:       *toLedgerEntryDTO(entry),
		Reservation: nil,
	}, nil
}

func validateIdempotencyKey(key string) error {
	if key == "" || len(key) > maxIdempotencyKeyLength {
		return ErrInvalidIdempotencyKey
	}
	return nil
}

// canonicalRequestHash is the SHA-256 of the canonical operation inputs.
// The same retry always produces the same hash; any changed input does not.
func canonicalRequestHash(operation, walletID, currency string, amountMinor int64, reservationID, referenceType, referenceID string) string {
	canonical := strings.Join([]string{
		operation,
		walletID,
		currency,
		strconv.FormatInt(amountMinor, 10),
		reservationID,
		referenceType,
		referenceID,
	}, "\x1f")
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

// checkedAdd adds two int64 values and reports overflow instead of wrapping.
func checkedAdd(a, b int64) (int64, error) {
	if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) {
		return 0, ErrAmountOverflow
	}
	return a + b, nil
}

// checkedSub subtracts b from a and reports overflow instead of wrapping.
func checkedSub(a, b int64) (int64, error) {
	if (b > 0 && a < math.MinInt64+b) || (b < 0 && a > math.MaxInt64+b) {
		return 0, ErrAmountOverflow
	}
	return a - b, nil
}

func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func strValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func toWalletDTO(w *repository.Wallet) *WalletDTO {
	return &WalletDTO{
		ID:             w.ID,
		UserID:         w.UserID,
		Currency:       w.Currency,
		AvailableMinor: w.AvailableMinor,
		ReservedMinor:  w.ReservedMinor,
	}
}

func toLedgerEntryDTO(e *repository.LedgerEntry) *LedgerEntryDTO {
	return &LedgerEntryDTO{
		ID:                  e.ID,
		WalletID:            e.WalletID,
		IdempotencyKey:      e.IdempotencyKey,
		RequestHash:         e.RequestHash,
		Operation:           e.Operation,
		AmountMinor:         e.AmountMinor,
		Currency:            e.Currency,
		AvailableDeltaMinor: e.AvailableDeltaMinor,
		ReservedDeltaMinor:  e.ReservedDeltaMinor,
		AvailableAfterMinor: e.AvailableAfterMinor,
		ReservedAfterMinor:  e.ReservedAfterMinor,
		ReferenceType:       strValue(e.ReferenceType),
		ReferenceID:         strValue(e.ReferenceID),
		CounterpartyName:    strValue(e.CounterpartyName),
		CounterpartyEmail:   strValue(e.CounterpartyEmail),
		CreatedAt:           e.CreatedAt,
	}
}

func toReservationDTO(r *repository.Reservation) *ReservationDTO {
	return &ReservationDTO{
		ID:             r.ID,
		WalletID:       r.WalletID,
		ReserveEntryID: r.ReserveEntryID,
		InitialMinor:   r.InitialMinor,
		RemainingMinor: r.RemainingMinor,
		CapturedMinor:  r.CapturedMinor,
		ReleasedMinor:  r.ReleasedMinor,
		State:          r.State,
		ReferenceType:  strValue(r.ReferenceType),
		ReferenceID:    strValue(r.ReferenceID),
	}
}
