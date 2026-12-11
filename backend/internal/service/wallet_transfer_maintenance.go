package service

import (
	"context"
	"errors"

	"podlab/internal/platform/postgres"
)

const (
	TransferIntentCleanupBatchSize = 500
	MaxTransferIntentCleanupBatch  = 1000
)

var ErrTransferIntentCleanupBatchInvalid = errors.New("transfer intent cleanup batch must be between 1 and 1000")

type WalletTransferMaintenanceService struct {
	db *postgres.Pool
}

func NewWalletTransferMaintenanceService(db *postgres.Pool) *WalletTransferMaintenanceService {
	return &WalletTransferMaintenanceService{db: db}
}

// CleanupExpiredIntents deletes only pending/expired intents whose expiry is
// older than the fixed 30-day retention period. The database function runs
// with narrowly scoped definer privileges; the runtime role has no table DELETE.
func (s *WalletTransferMaintenanceService) CleanupExpiredIntents(ctx context.Context, limit int) (int64, error) {
	if limit < 1 || limit > MaxTransferIntentCleanupBatch {
		return 0, ErrTransferIntentCleanupBatchInvalid
	}

	var deleted int64
	err := s.db.QueryRow(ctx,
		"SELECT public.cleanup_expired_wallet_transfer_intents($1)",
		limit,
	).Scan(&deleted)
	if err != nil {
		return 0, err
	}
	return deleted, nil
}
