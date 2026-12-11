package containerruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
)

var (
	ErrTemplateNotFound = errors.New("container template not found")
	ErrRuntimeNotFound  = errors.New("runtime container not found")
	ErrInvalidState     = errors.New("invalid runtime container state")
	ErrCreateConflict   = errors.New("create idempotency key was reused with a different template")
)

const (
	OperationCreate = "create"
	OperationStart  = "start"
	OperationStop   = "stop"
	OperationRemove = "remove"
)

type Template struct {
	Code              string
	Name              string
	Description       string
	ImageReference    string
	CPUQuotaMilli     int
	MemoryLimitMB     int
	PIDsLimit         int
	MaxRuntimeSeconds int
}

var templates = []Template{
	{
		Code: "python-basic", Name: "Python Basic",
		Description:    "Inert catalog entry for the local FakeRuntime proof of concept.",
		ImageReference: "fake://python-basic", CPUQuotaMilli: 500,
		MemoryLimitMB: 256, PIDsLimit: 64, MaxRuntimeSeconds: 900,
	},
	{
		Code: "node-basic", Name: "Node.js Basic",
		Description:    "Inert catalog entry for the local FakeRuntime proof of concept.",
		ImageReference: "fake://node-basic", CPUQuotaMilli: 500,
		MemoryLimitMB: 256, PIDsLimit: 64, MaxRuntimeSeconds: 900,
	},
	{
		Code: "go-basic", Name: "Go Basic",
		Description:    "Inert catalog entry for the local FakeRuntime proof of concept.",
		ImageReference: "fake://go-basic", CPUQuotaMilli: 500,
		MemoryLimitMB: 256, PIDsLimit: 64, MaxRuntimeSeconds: 900,
	},
}

func ListTemplates() []Template {
	result := make([]Template, len(templates))
	copy(result, templates)
	return result
}

func GetTemplate(code string) (Template, error) {
	for _, template := range templates {
		if template.Code == code {
			return template, nil
		}
	}
	return Template{}, ErrTemplateNotFound
}

type Runtime interface {
	Create(ctx context.Context, templateCode, idempotencyKey string) (string, error)
	Start(ctx context.Context, runtimeID string) error
	Stop(ctx context.Context, runtimeID string) error
	Remove(ctx context.Context, runtimeID string) error
}

type fakeContainer struct {
	state string
}

type FakeRuntime struct {
	mu              sync.Mutex
	containers      map[string]fakeContainer
	createKeys      map[string]string
	createTemplates map[string]string
	failNext        map[string]error
}

func NewFakeRuntime() *FakeRuntime {
	return &FakeRuntime{
		containers:      make(map[string]fakeContainer),
		createKeys:      make(map[string]string),
		createTemplates: make(map[string]string),
		failNext:        make(map[string]error),
	}
}

// FailNext injects one deterministic operation failure for tests.
func (r *FakeRuntime) FailNext(operation string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil {
		err = errors.New("injected fake runtime failure")
	}
	r.failNext[operation] = err
}

func (r *FakeRuntime) takeFailure(operation string) error {
	err := r.failNext[operation]
	delete(r.failNext, operation)
	return err
}

func (r *FakeRuntime) Create(ctx context.Context, templateCode, idempotencyKey string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if _, err := GetTemplate(templateCode); err != nil {
		return "", err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if idempotencyKey == "" {
		return "", errors.New("create idempotency key is required")
	}
	if runtimeID, ok := r.createKeys[idempotencyKey]; ok {
		if r.createTemplates[idempotencyKey] != templateCode {
			return "", ErrCreateConflict
		}
		if _, exists := r.containers[runtimeID]; !exists {
			r.containers[runtimeID] = fakeContainer{state: "stopped"}
		}
		return runtimeID, nil
	}
	if err := r.takeFailure(OperationCreate); err != nil {
		return "", err
	}
	keyHash := sha256.Sum256([]byte(idempotencyKey))
	runtimeID := "fake-container-" + hex.EncodeToString(keyHash[:8])
	r.containers[runtimeID] = fakeContainer{state: "stopped"}
	r.createKeys[idempotencyKey] = runtimeID
	r.createTemplates[idempotencyKey] = templateCode
	return runtimeID, nil
}

func (r *FakeRuntime) Start(ctx context.Context, runtimeID string) error {
	return r.changeState(ctx, runtimeID, OperationStart, "stopped", "running")
}

func (r *FakeRuntime) Stop(ctx context.Context, runtimeID string) error {
	return r.changeState(ctx, runtimeID, OperationStop, "running", "stopped")
}

func (r *FakeRuntime) changeState(ctx context.Context, runtimeID, operation, from, to string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.takeFailure(operation); err != nil {
		return err
	}
	container, ok := r.containers[runtimeID]
	if !ok {
		return ErrRuntimeNotFound
	}
	if container.state == to {
		return nil
	}
	if container.state != from {
		return ErrInvalidState
	}
	container.state = to
	r.containers[runtimeID] = container
	return nil
}

func (r *FakeRuntime) Remove(ctx context.Context, runtimeID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.takeFailure(OperationRemove); err != nil {
		return err
	}
	container, ok := r.containers[runtimeID]
	if !ok {
		return nil
	}
	if container.state != "stopped" {
		return ErrInvalidState
	}
	delete(r.containers, runtimeID)
	return nil
}

// State is intentionally exposed only for deterministic tests and local demos.
func (r *FakeRuntime) State(runtimeID string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	container, ok := r.containers[runtimeID]
	return container.state, ok
}
