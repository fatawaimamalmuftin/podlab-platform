package repository

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type Payment struct {
	ID                string
	UserID            string
	WalletID          string
	Provider          string
	OrderID           string
	ProviderPaymentID *string
	IdempotencyKey    string
	RequestHash       string
	AmountMinor       int64
	Currency          string
	PaymentMethod     string
	Status            string
	CheckoutURL       *string
	PaymentCode       *string
	CreatedAt         time.Time
	UpdatedAt         time.Time
	CompletedAt       *time.Time
}

type PaymentEvent struct {
	ID          string
	Provider    string
	EventKey    string
	EventType   string
	OrderID     string
	PayloadHash string
	Result      string
	ReceivedAt  time.Time
}

type PaymentRepository struct {
	db executor
}

func NewPaymentRepository(db executor) *PaymentRepository {
	return &PaymentRepository{db: db}
}

func (r *PaymentRepository) Create(ctx context.Context, ex executor, p *Payment) (*Payment, error) {
	const q = `
INSERT INTO payments (
    user_id, wallet_id, provider, order_id, provider_payment_id,
    idempotency_key, request_hash, amount_minor, currency, payment_method,
    status, checkout_url, payment_code)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
RETURNING id, created_at, updated_at`

	var inserted Payment
	inserted = *p
	err := ex.QueryRow(ctx, q,
		p.UserID, p.WalletID, p.Provider, p.OrderID, p.ProviderPaymentID,
		p.IdempotencyKey, p.RequestHash, p.AmountMinor, p.Currency, p.PaymentMethod,
		p.Status, p.CheckoutURL, p.PaymentCode,
	).Scan(&inserted.ID, &inserted.CreatedAt, &inserted.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &inserted, nil
}

func (r *PaymentRepository) GetByIDForUpdate(ctx context.Context, ex executor, id string) (*Payment, error) {
	const q = `
SELECT id, user_id, wallet_id, provider, order_id, provider_payment_id,
       idempotency_key, request_hash, amount_minor, currency, payment_method,
       status, checkout_url, payment_code, created_at, updated_at, completed_at
FROM payments
WHERE id = $1
FOR UPDATE`
	return scanPaymentRow(ex.QueryRow(ctx, q, id))
}

func (r *PaymentRepository) GetByID(ctx context.Context, ex executor, id string) (*Payment, error) {
	const q = `
SELECT id, user_id, wallet_id, provider, order_id, provider_payment_id,
       idempotency_key, request_hash, amount_minor, currency, payment_method,
       status, checkout_url, payment_code, created_at, updated_at, completed_at
FROM payments
WHERE id = $1`
	return scanPaymentRow(ex.QueryRow(ctx, q, id))
}

func (r *PaymentRepository) GetByUserAndIdempotencyKey(ctx context.Context, ex executor, userID, idempotencyKey string) (*Payment, error) {
	const q = `
SELECT id, user_id, wallet_id, provider, order_id, provider_payment_id,
       idempotency_key, request_hash, amount_minor, currency, payment_method,
       status, checkout_url, payment_code, created_at, updated_at, completed_at
FROM payments
WHERE user_id = $1 AND idempotency_key = $2`
	return scanPaymentRow(ex.QueryRow(ctx, q, userID, idempotencyKey))
}

func (r *PaymentRepository) GetByOrderID(ctx context.Context, ex executor, orderID string) (*Payment, error) {
	const q = `
SELECT id, user_id, wallet_id, provider, order_id, provider_payment_id,
       idempotency_key, request_hash, amount_minor, currency, payment_method,
       status, checkout_url, payment_code, created_at, updated_at, completed_at
FROM payments
WHERE order_id = $1`
	return scanPaymentRow(ex.QueryRow(ctx, q, orderID))
}

func (r *PaymentRepository) UpdateStatusAndProviderID(ctx context.Context, ex executor, id, status, providerPaymentID string, completedAt *time.Time) (*Payment, error) {
	const q = `
UPDATE payments
SET status = $2,
    provider_payment_id = $3,
    completed_at = $4,
    updated_at = NOW()
WHERE id = $1
RETURNING id, user_id, wallet_id, provider, order_id, provider_payment_id,
          idempotency_key, request_hash, amount_minor, currency, payment_method,
          status, checkout_url, payment_code, created_at, updated_at, completed_at`
	return scanPaymentRow(ex.QueryRow(ctx, q, id, status, providerPaymentID, completedAt))
}

func (r *PaymentRepository) InsertPaymentEvent(ctx context.Context, ex executor, e *PaymentEvent) (*PaymentEvent, error) {
	const q = `
INSERT INTO payment_events (provider, event_key, event_type, order_id, payload_hash, result)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (provider, event_key) DO NOTHING
RETURNING id, received_at`

	var inserted PaymentEvent
	inserted = *e
	err := ex.QueryRow(ctx, q,
		e.Provider, e.EventKey, e.EventType, e.OrderID, e.PayloadHash, e.Result,
	).Scan(&inserted.ID, &inserted.ReceivedAt)
	if err != nil {
		return nil, err
	}
	return &inserted, nil
}

func (r *PaymentRepository) GetPaymentEvent(ctx context.Context, ex executor, provider, eventKey string) (*PaymentEvent, error) {
	const q = `
SELECT id, provider, event_key, event_type, order_id, payload_hash, result, received_at
FROM payment_events
WHERE provider = $1 AND event_key = $2`
	return scanPaymentEventRow(ex.QueryRow(ctx, q, provider, eventKey))
}

func scanPaymentRow(row pgx.Row) (*Payment, error) {
	var p Payment
	var providerPaymentID, checkoutURL, paymentCode pgtype.Text
	var completedAt pgtype.Timestamptz
	err := row.Scan(
		&p.ID, &p.UserID, &p.WalletID, &p.Provider, &p.OrderID, &providerPaymentID,
		&p.IdempotencyKey, &p.RequestHash, &p.AmountMinor, &p.Currency, &p.PaymentMethod,
		&p.Status, &checkoutURL, &paymentCode, &p.CreatedAt, &p.UpdatedAt, &completedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	p.ProviderPaymentID = textPtr(providerPaymentID)
	p.CheckoutURL = textPtr(checkoutURL)
	p.PaymentCode = textPtr(paymentCode)
	if completedAt.Valid {
		p.CompletedAt = &completedAt.Time
	}
	return &p, nil
}

func scanPaymentEventRow(row pgx.Row) (*PaymentEvent, error) {
	var e PaymentEvent
	err := row.Scan(
		&e.ID, &e.Provider, &e.EventKey, &e.EventType, &e.OrderID, &e.PayloadHash, &e.Result, &e.ReceivedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &e, nil
}
