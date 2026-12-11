package repository

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type AIUsage struct {
	ID             string
	UserID         string
	ModelCode      string
	Provider       string
	IdempotencyKey string
	RequestHash    string
	InputTokens    int
	OutputTokens   int
	TotalTokens    int
	AmountMinor    int64
	Currency       string
	ResponseText   string
	CreatedAt      time.Time
}

type AIRepository struct {
	db executor
}

func NewAIRepository(db executor) *AIRepository {
	return &AIRepository{db: db}
}

func (r *AIRepository) CreateUsage(ctx context.Context, ex executor, usage *AIUsage) (*AIUsage, error) {
	const q = "INSERT INTO ai_usage_records (user_id, model_code, provider, idempotency_key, request_hash, input_tokens, output_tokens, total_tokens, amount_minor, currency, response_text) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id, created_at"
	created := *usage
	err := ex.QueryRow(ctx, q,
		usage.UserID, usage.ModelCode, usage.Provider, usage.IdempotencyKey, usage.RequestHash,
		usage.InputTokens, usage.OutputTokens, usage.TotalTokens, usage.AmountMinor,
		usage.Currency, usage.ResponseText,
	).Scan(&created.ID, &created.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &created, nil
}

func (r *AIRepository) GetByUserAndIdempotencyKey(ctx context.Context, ex executor, userID, key string) (*AIUsage, error) {
	const q = "SELECT id, user_id, model_code, provider, idempotency_key, request_hash, input_tokens, output_tokens, total_tokens, amount_minor, currency, response_text, created_at FROM ai_usage_records WHERE user_id = $1 AND idempotency_key = $2"
	return scanAIUsage(ex.QueryRow(ctx, q, userID, key))
}

// NextWalletAttempt returns the attempt number to use for a wallet reservation.
// An active reservation is reused by concurrent retries. A fully released
// reservation with no captured amount starts a new attempt.
func (r *AIRepository) NextWalletAttempt(ctx context.Context, ex executor, userID, referenceID, referenceType string) (int, error) {
	const q = `
WITH attempts AS (
    SELECT e.id, e.created_at, e.reference_type, r.state, r.captured_amount_minor
    FROM wallet_ledger_entries e
    JOIN wallets w ON w.id = e.wallet_id
    JOIN wallet_reservations r ON r.reserve_entry_id = e.id
    WHERE w.user_id = $1
      AND e.operation = 'reserve'
      AND e.reference_id = $2
    ORDER BY e.created_at DESC, e.id DESC
)
SELECT COUNT(*)::BIGINT,
       COALESCE((SELECT reference_type FROM attempts LIMIT 1), ''),
       COALESCE((SELECT state FROM attempts LIMIT 1), ''),
       COALESCE((SELECT captured_amount_minor FROM attempts LIMIT 1), 0)
FROM attempts`

	var count int64
	var latestReferenceType string
	var latestState string
	var latestCaptured int64
	if err := ex.QueryRow(ctx, q, userID, referenceID).Scan(&count, &latestReferenceType, &latestState, &latestCaptured); err != nil {
		return 0, err
	}
	if count == 0 {
		return 1, nil
	}
	if latestReferenceType != referenceType {
		return 0, ErrNotFound
	}
	if latestState == "settled" && latestCaptured == 0 {
		return int(count) + 1, nil
	}
	return int(count), nil
}

func (r *AIRepository) ListByUser(ctx context.Context, ex executor, userID string, limit, offset int) ([]*AIUsage, error) {
	const q = "SELECT id, user_id, model_code, provider, idempotency_key, request_hash, input_tokens, output_tokens, total_tokens, amount_minor, currency, response_text, created_at FROM ai_usage_records WHERE user_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3"
	rows, err := ex.Query(ctx, q, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	usages := []*AIUsage{}
	for rows.Next() {
		usage, err := scanAIUsage(rows)
		if err != nil {
			return nil, err
		}
		usages = append(usages, usage)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return usages, nil
}

func scanAIUsage(row pgx.Row) (*AIUsage, error) {
	var usage AIUsage
	err := row.Scan(
		&usage.ID, &usage.UserID, &usage.ModelCode, &usage.Provider, &usage.IdempotencyKey,
		&usage.RequestHash, &usage.InputTokens, &usage.OutputTokens, &usage.TotalTokens,
		&usage.AmountMinor, &usage.Currency, &usage.ResponseText, &usage.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &usage, nil
}
