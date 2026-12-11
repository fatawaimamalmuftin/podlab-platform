package repository

import (
	"context"

	"podlab/internal/platform/postgres"
)

type Health struct {
	db *postgres.Pool
}

func NewHealth(db *postgres.Pool) *Health {
	return &Health{db: db}
}

func (r *Health) Ping(ctx context.Context) error {
	return r.db.Ping(ctx)
}
