package containerruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

// StatelessFakeRuntime is a database-backed demo runtime for short-lived
// worker processes. Container lifecycle state is persisted by ContainerService;
// this adapter deliberately does not keep an in-memory container registry.
type StatelessFakeRuntime struct{}

func NewStatelessFakeRuntime() *StatelessFakeRuntime {
	return &StatelessFakeRuntime{}
}

func (r *StatelessFakeRuntime) Create(ctx context.Context, templateCode, idempotencyKey string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if _, err := GetTemplate(templateCode); err != nil {
		return "", err
	}
	if strings.TrimSpace(idempotencyKey) == "" {
		return "", errors.New("create idempotency key is required")
	}

	keyHash := sha256.Sum256([]byte(idempotencyKey))
	return "fake-container-" + hex.EncodeToString(keyHash[:8]), nil
}

func (r *StatelessFakeRuntime) Start(ctx context.Context, runtimeID string) error {
	return r.validate(ctx, runtimeID)
}

func (r *StatelessFakeRuntime) Stop(ctx context.Context, runtimeID string) error {
	return r.validate(ctx, runtimeID)
}

func (r *StatelessFakeRuntime) Remove(ctx context.Context, runtimeID string) error {
	return r.validate(ctx, runtimeID)
}

func (r *StatelessFakeRuntime) validate(ctx context.Context, runtimeID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !strings.HasPrefix(runtimeID, "fake-container-") {
		return ErrRuntimeNotFound
	}
	encoded := strings.TrimPrefix(runtimeID, "fake-container-")
	if len(encoded) != 16 {
		return ErrRuntimeNotFound
	}
	if _, err := hex.DecodeString(encoded); err != nil {
		return ErrRuntimeNotFound
	}
	return nil
}
