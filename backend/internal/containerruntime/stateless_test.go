package containerruntime

import (
	"context"
	"errors"
	"testing"
)

func TestStatelessFakeRuntimeSupportsJobsAcrossWorkerInstances(t *testing.T) {
	ctx := context.Background()
	firstWorker := NewStatelessFakeRuntime()
	secondWorker := NewStatelessFakeRuntime()

	firstID, err := firstWorker.Create(ctx, "python-basic", "persisted-create-job")
	if err != nil {
		t.Fatalf("first Create() error = %v", err)
	}
	secondID, err := secondWorker.Create(ctx, "python-basic", "persisted-create-job")
	if err != nil {
		t.Fatalf("second Create() error = %v", err)
	}
	if firstID != secondID {
		t.Fatalf("runtime IDs differ across worker instances: %q != %q", firstID, secondID)
	}

	if err := secondWorker.Start(ctx, firstID); err != nil {
		t.Fatalf("Start() on a fresh worker = %v", err)
	}
	if err := NewStatelessFakeRuntime().Stop(ctx, firstID); err != nil {
		t.Fatalf("Stop() on another fresh worker = %v", err)
	}
	if err := NewStatelessFakeRuntime().Remove(ctx, firstID); err != nil {
		t.Fatalf("Remove() on another fresh worker = %v", err)
	}
}

func TestStatelessFakeRuntimeValidatesRequests(t *testing.T) {
	runtime := NewStatelessFakeRuntime()
	if _, err := runtime.Create(context.Background(), "unknown-template", "job-1"); !errors.Is(err, ErrTemplateNotFound) {
		t.Fatalf("Create() error = %v, want ErrTemplateNotFound", err)
	}
	if err := runtime.Start(context.Background(), "not-a-fake-runtime-id"); !errors.Is(err, ErrRuntimeNotFound) {
		t.Fatalf("Start() error = %v, want ErrRuntimeNotFound", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := runtime.Stop(ctx, "fake-container-0123456789abcdef"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Stop() error = %v, want context.Canceled", err)
	}
}
