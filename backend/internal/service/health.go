package service

import (
	"context"

	"podlab/internal/repository"
)

type Health struct {
	repo *repository.Health
}

func NewHealth(repo *repository.Health) *Health {
	return &Health{repo: repo}
}

func (h *Health) IsReady(ctx context.Context) error {
	return h.repo.Ping(ctx)
}
