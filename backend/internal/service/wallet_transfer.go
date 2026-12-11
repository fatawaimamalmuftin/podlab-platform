package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"podlab/internal/auth"
	"podlab/internal/platform/postgres"
)

var (
	ErrTransferRecipientNotFound   = errors.New("transfer recipient not found")
	ErrTransferToSelf              = errors.New("cannot transfer to the same account")
	ErrTransferInsufficientFunds   = errors.New("insufficient funds")
	ErrTransferBalanceOverflow     = errors.New("recipient balance would overflow")
	ErrTransferIdempotencyConflict = errors.New("transfer idempotency key was used with a different request")
	ErrTransferInvalidInput        = errors.New("invalid transfer input")
	ErrTransferConfirmationFailed  = errors.New("transfer password confirmation failed")
	ErrTransferAmountLimitExceeded = errors.New("transfer amount limit exceeded")
	ErrTransferDailyLimitExceeded  = errors.New("daily transfer limit exceeded")
	ErrTransferIntentNotFound      = errors.New("transfer intent not found")
	ErrTransferIntentExpired       = errors.New("transfer intent expired")
)

const (
	MaxTransferAmountMinor  int64 = 5_000_000
	DailyTransferLimitMinor int64 = 20_000_000
	TransferIntentTTL             = 5 * time.Minute
)

type WalletTransferPrepareInput struct {
	SenderUserID   string
	RecipientEmail string
	AmountMinor    int64
	Currency       string
	Note           string
	IdempotencyKey string
}

type WalletTransferConfirmInput struct {
	SenderUserID    string
	IntentID        string
	ConfirmPassword string
}

type WalletTransferIntentDTO struct {
	ID             string    `json:"id"`
	RecipientName  string    `json:"recipient_name"`
	RecipientEmail string    `json:"recipient_email"`
	AmountMinor    int64     `json:"amount_minor"`
	Currency       string    `json:"currency"`
	Note           string    `json:"note,omitempty"`
	Status         string    `json:"status"`
	ExpiresAt      time.Time `json:"expires_at"`
	CreatedAt      time.Time `json:"created_at"`
}

type WalletTransferDTO struct {
	ID             string    `json:"id"`
	RecipientName  string    `json:"recipient_name"`
	RecipientEmail string    `json:"recipient_email"`
	AmountMinor    int64     `json:"amount_minor"`
	Currency       string    `json:"currency"`
	Note           string    `json:"note,omitempty"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
}

type WalletTransferService interface {
	Prepare(ctx context.Context, in WalletTransferPrepareInput) (*WalletTransferIntentDTO, error)
	Confirm(ctx context.Context, in WalletTransferConfirmInput) (*WalletTransferDTO, error)
}

type WalletTransferServiceImpl struct {
	db *postgres.Pool
}

func NewWalletTransferService(db *postgres.Pool) WalletTransferService {
	return &WalletTransferServiceImpl{db: db}
}

type transferWallet struct {
	ID             string
	UserID         string
	Currency       string
	AvailableMinor int64
	ReservedMinor  int64
	DisplayName    string
	Email          string
}

func (s *WalletTransferServiceImpl) Prepare(ctx context.Context, in WalletTransferPrepareInput) (*WalletTransferIntentDTO, error) {
	in.SenderUserID = strings.TrimSpace(in.SenderUserID)
	in.RecipientEmail = strings.ToLower(strings.TrimSpace(in.RecipientEmail))
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)
	in.Note = strings.TrimSpace(in.Note)

	if in.SenderUserID == "" || in.RecipientEmail == "" || len(in.RecipientEmail) > 254 || !strings.Contains(in.RecipientEmail, "@") {
		return nil, ErrTransferInvalidInput
	}
	if in.AmountMinor <= 0 {
		return nil, ErrInvalidAmount
	}
	if in.AmountMinor > MaxTransferAmountMinor {
		return nil, ErrTransferAmountLimitExceeded
	}
	if in.Currency == "" {
		in.Currency = DefaultCurrency
	}
	if in.Currency != DefaultCurrency {
		return nil, ErrInvalidCurrency
	}
	if in.IdempotencyKey == "" || len(in.IdempotencyKey) > maxIdempotencyKeyLength {
		return nil, ErrInvalidIdempotencyKey
	}
	if utf8.RuneCountInString(in.Note) > 140 {
		return nil, ErrTransferInvalidInput
	}

	sender, err := s.findWalletByUserID(ctx, in.SenderUserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrWalletNotFound
		}
		return nil, err
	}
	recipient, err := s.findWalletByEmail(ctx, in.RecipientEmail)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrTransferRecipientNotFound
		}
		return nil, err
	}
	if sender.UserID == recipient.UserID {
		return nil, ErrTransferToSelf
	}
	if sender.Currency != in.Currency || recipient.Currency != in.Currency {
		return nil, ErrInvalidCurrency
	}

	requestHash := transferRequestHash(sender.ID, recipient.ID, in.AmountMinor, in.Currency, in.Note)
	_, err = s.db.Exec(ctx, `
INSERT INTO wallet_transfer_intents (
    sender_wallet_id, recipient_wallet_id, sender_user_id, recipient_user_id,
    idempotency_key, request_hash, amount_minor, currency, note)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, ''))
ON CONFLICT (sender_wallet_id, idempotency_key) DO NOTHING`,
		sender.ID, recipient.ID, sender.UserID, recipient.UserID,
		in.IdempotencyKey, requestHash, in.AmountMinor, in.Currency, in.Note,
	)
	if err != nil {
		return nil, err
	}

	var intent WalletTransferIntentDTO
	var storedHash string
	var active bool
	err = s.db.QueryRow(ctx, `
SELECT intent.id::text, intent.request_hash, intent.amount_minor, intent.currency,
       COALESCE(intent.note, ''), intent.status, intent.expires_at, intent.created_at,
       recipient.display_name, recipient.email, (intent.expires_at > NOW())
FROM wallet_transfer_intents intent
JOIN users recipient ON recipient.id = intent.recipient_user_id
WHERE intent.sender_wallet_id = $1 AND intent.idempotency_key = $2`,
		sender.ID, in.IdempotencyKey,
	).Scan(
		&intent.ID, &storedHash, &intent.AmountMinor, &intent.Currency,
		&intent.Note, &intent.Status, &intent.ExpiresAt, &intent.CreatedAt,
		&intent.RecipientName, &intent.RecipientEmail, &active,
	)
	if err != nil {
		return nil, err
	}
	if storedHash != requestHash {
		return nil, ErrTransferIdempotencyConflict
	}
	if intent.Status == "expired" || (intent.Status == "pending" && !active) {
		return nil, ErrTransferIntentExpired
	}
	return &intent, nil
}

func (s *WalletTransferServiceImpl) Confirm(ctx context.Context, in WalletTransferConfirmInput) (*WalletTransferDTO, error) {
	in.SenderUserID = strings.TrimSpace(in.SenderUserID)
	in.IntentID = strings.TrimSpace(in.IntentID)
	if in.SenderUserID == "" || !validTransferIntentID(in.IntentID) {
		return nil, ErrTransferIntentNotFound
	}
	if in.ConfirmPassword == "" || len(in.ConfirmPassword) > maxPasswordBytes {
		return nil, ErrTransferConfirmationFailed
	}

	var senderWalletID, recipientWalletID, passwordHash string
	err := s.db.QueryRow(ctx, `
SELECT intent.sender_wallet_id::text, intent.recipient_wallet_id::text, users.password_hash
FROM wallet_transfer_intents intent
JOIN users ON users.id = intent.sender_user_id
WHERE intent.id = $1::uuid AND intent.sender_user_id = $2`,
		in.IntentID, in.SenderUserID,
	).Scan(&senderWalletID, &recipientWalletID, &passwordHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrTransferIntentNotFound
		}
		return nil, err
	}

	passwordMatches, err := auth.VerifyPassword(passwordHash, in.ConfirmPassword)
	if err != nil || !passwordMatches {
		return nil, ErrTransferConfirmationFailed
	}

	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	// Acquire wallet locks in a stable global order before locking the intent.
	walletIDs := []string{senderWalletID, recipientWalletID}
	sort.Strings(walletIDs)
	locked := make(map[string]*transferWallet, 2)
	for _, walletID := range walletIDs {
		wallet, lockErr := lockTransferWallet(ctx, tx, walletID)
		if lockErr != nil {
			if errors.Is(lockErr, pgx.ErrNoRows) {
				return nil, ErrWalletNotFound
			}
			return nil, lockErr
		}
		locked[walletID] = wallet
	}
	sender := locked[senderWalletID]
	recipient := locked[recipientWalletID]

	var intent struct {
		SenderUserID    string
		RecipientUserID string
		RequestHash     string
		AmountMinor     int64
		Currency        string
		Note            string
		Status          string
		TransferID      *string
		IdempotencyKey  string
		Active          bool
	}
	err = tx.QueryRow(ctx, `
SELECT sender_user_id::text, recipient_user_id::text, request_hash,
       amount_minor, currency, COALESCE(note, ''), status, transfer_id::text,
       idempotency_key, (expires_at > NOW())
FROM wallet_transfer_intents
WHERE id = $1::uuid AND sender_user_id = $2
FOR UPDATE`, in.IntentID, in.SenderUserID).Scan(
		&intent.SenderUserID, &intent.RecipientUserID, &intent.RequestHash,
		&intent.AmountMinor, &intent.Currency, &intent.Note, &intent.Status,
		&intent.TransferID, &intent.IdempotencyKey, &intent.Active,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrTransferIntentNotFound
		}
		return nil, err
	}

	if intent.Status == "completed" {
		if intent.TransferID == nil {
			return nil, errors.New("completed transfer intent has no transfer reference")
		}
		transfer, loadErr := loadWalletTransfer(ctx, tx, *intent.TransferID, recipient)
		if loadErr != nil {
			return nil, loadErr
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		return transfer, nil
	}
	if intent.Status != "pending" {
		return nil, ErrTransferIntentExpired
	}
	if !intent.Active {
		if _, err := tx.Exec(ctx, `
UPDATE wallet_transfer_intents
SET status = 'expired'
WHERE id = $1::uuid AND status = 'pending'`, in.IntentID); err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		return nil, ErrTransferIntentExpired
	}
	if sender.UserID != intent.SenderUserID || recipient.UserID != intent.RecipientUserID {
		return nil, ErrTransferIntentNotFound
	}
	if sender.Currency != intent.Currency || recipient.Currency != intent.Currency {
		return nil, ErrInvalidCurrency
	}
	if sender.AvailableMinor < intent.AmountMinor {
		return nil, ErrTransferInsufficientFunds
	}

	var sentToday int64
	err = tx.QueryRow(ctx, `
SELECT COALESCE(SUM(amount_minor), 0)::BIGINT
FROM wallet_transfers
WHERE sender_wallet_id = $1
  AND created_at >= ((date_trunc('day', NOW() AT TIME ZONE 'Asia/Jakarta')) AT TIME ZONE 'Asia/Jakarta')`,
		sender.ID,
	).Scan(&sentToday)
	if err != nil {
		return nil, err
	}
	if sentToday > DailyTransferLimitMinor-intent.AmountMinor {
		return nil, ErrTransferDailyLimitExceeded
	}
	if recipient.AvailableMinor > math.MaxInt64-intent.AmountMinor {
		return nil, ErrTransferBalanceOverflow
	}

	var transfer WalletTransferDTO
	err = tx.QueryRow(ctx, `
INSERT INTO wallet_transfers (
    sender_wallet_id, recipient_wallet_id, sender_user_id, recipient_user_id,
    idempotency_key, request_hash, amount_minor, currency, note, status)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, ''), 'completed')
RETURNING id::text, amount_minor, currency, COALESCE(note, ''), status, created_at`,
		sender.ID, recipient.ID, sender.UserID, recipient.UserID,
		intent.IdempotencyKey, intent.RequestHash, intent.AmountMinor, intent.Currency, intent.Note,
	).Scan(&transfer.ID, &transfer.AmountMinor, &transfer.Currency, &transfer.Note, &transfer.Status, &transfer.CreatedAt)
	if err != nil {
		return nil, err
	}

	senderAfter := sender.AvailableMinor - intent.AmountMinor
	recipientAfter := recipient.AvailableMinor + intent.AmountMinor
	if _, err := tx.Exec(ctx, `
UPDATE wallets SET available_balance_minor = $2, updated_at = NOW() WHERE id = $1`,
		sender.ID, senderAfter,
	); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
UPDATE wallets SET available_balance_minor = $2, updated_at = NOW() WHERE id = $1`,
		recipient.ID, recipientAfter,
	); err != nil {
		return nil, err
	}
	if err := insertTransferLedgerEntry(ctx, tx, sender.ID, transfer.ID, "debit", intent.AmountMinor, intent.Currency, -intent.AmountMinor, senderAfter, sender.ReservedMinor); err != nil {
		return nil, err
	}
	if err := insertTransferLedgerEntry(ctx, tx, recipient.ID, transfer.ID, "credit", intent.AmountMinor, intent.Currency, intent.AmountMinor, recipientAfter, recipient.ReservedMinor); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
UPDATE wallet_transfer_intents
SET status = 'completed', transfer_id = $2::uuid, confirmed_at = NOW()
WHERE id = $1::uuid AND status = 'pending'`, in.IntentID, transfer.ID); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	transfer.RecipientName = recipient.DisplayName
	transfer.RecipientEmail = recipient.Email
	return &transfer, nil
}

func loadWalletTransfer(ctx context.Context, tx pgx.Tx, transferID string, recipient *transferWallet) (*WalletTransferDTO, error) {
	var transfer WalletTransferDTO
	err := tx.QueryRow(ctx, `
SELECT id::text, amount_minor, currency, COALESCE(note, ''), status, created_at
FROM wallet_transfers
WHERE id = $1::uuid`, transferID,
	).Scan(&transfer.ID, &transfer.AmountMinor, &transfer.Currency, &transfer.Note, &transfer.Status, &transfer.CreatedAt)
	if err != nil {
		return nil, err
	}
	transfer.RecipientName = recipient.DisplayName
	transfer.RecipientEmail = recipient.Email
	return &transfer, nil
}

func (s *WalletTransferServiceImpl) findWalletByUserID(ctx context.Context, userID string) (*transferWallet, error) {
	return scanTransferWallet(s.db.QueryRow(ctx, `
SELECT w.id::text, w.user_id::text, w.currency, w.available_balance_minor,
       w.reserved_balance_minor, u.display_name, u.email
FROM wallets w
JOIN users u ON u.id = w.user_id
WHERE w.user_id = $1::uuid`, userID))
}

func (s *WalletTransferServiceImpl) findWalletByEmail(ctx context.Context, email string) (*transferWallet, error) {
	return scanTransferWallet(s.db.QueryRow(ctx, `
SELECT w.id::text, w.user_id::text, w.currency, w.available_balance_minor,
       w.reserved_balance_minor, u.display_name, u.email
FROM wallets w
JOIN users u ON u.id = w.user_id
WHERE LOWER(u.email) = $1`, email))
}

func lockTransferWallet(ctx context.Context, tx pgx.Tx, walletID string) (*transferWallet, error) {
	return scanTransferWallet(tx.QueryRow(ctx, `
SELECT w.id::text, w.user_id::text, w.currency, w.available_balance_minor,
       w.reserved_balance_minor, u.display_name, u.email
FROM wallets w
JOIN users u ON u.id = w.user_id
WHERE w.id = $1::uuid
FOR UPDATE OF w`, walletID))
}

func scanTransferWallet(row pgx.Row) (*transferWallet, error) {
	var wallet transferWallet
	err := row.Scan(&wallet.ID, &wallet.UserID, &wallet.Currency, &wallet.AvailableMinor, &wallet.ReservedMinor, &wallet.DisplayName, &wallet.Email)
	if err != nil {
		return nil, err
	}
	return &wallet, nil
}

func validTransferIntentID(value string) bool {
	if len(value) != 36 || strings.Count(value, "-") != 4 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	_, err := hex.DecodeString(strings.ReplaceAll(value, "-", ""))
	return err == nil
}

func transferRequestHash(senderWalletID, recipientWalletID string, amount int64, currency, note string) string {
	raw := fmt.Sprintf("wallet-transfer-v1|%s|%s|%d|%s|%s", senderWalletID, recipientWalletID, amount, currency, note)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func insertTransferLedgerEntry(ctx context.Context, tx pgx.Tx, walletID, transferID, operation string, amount int64, currency string, availableDelta, availableAfter, reservedAfter int64) error {
	idempotencyKey := "transfer-" + transferID + "-" + operation
	raw := fmt.Sprintf("wallet-ledger-transfer-v1|%s|%s|%s|%d", walletID, transferID, operation, amount)
	sum := sha256.Sum256([]byte(raw))
	requestHash := hex.EncodeToString(sum[:])

	_, err := tx.Exec(ctx, `
INSERT INTO wallet_ledger_entries (
    wallet_id, idempotency_key, request_hash, operation, amount_minor, currency,
    available_delta_minor, reserved_delta_minor,
    available_balance_after_minor, reserved_balance_after_minor,
    reference_type, reference_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, 0, $8, $9, 'transfer', $10)`,
		walletID, idempotencyKey, requestHash, operation, amount, currency,
		availableDelta, availableAfter, reservedAfter, transferID,
	)
	return err
}
