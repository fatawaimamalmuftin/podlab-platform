package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"podlab/internal/service"
)

func TestWorkerMaxJobs(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    int
		wantErr bool
	}{
		{name: "empty runs continuously", value: "", want: 0},
		{name: "whitespace runs continuously", value: "  ", want: 0},
		{name: "valid limit", value: "5", want: 5},
		{name: "trims whitespace", value: " 12 ", want: 12},
		{name: "zero rejected", value: "0", wantErr: true},
		{name: "negative rejected", value: "-1", wantErr: true},
		{name: "over maximum rejected", value: "101", wantErr: true},
		{name: "non integer rejected", value: "many", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := workerMaxJobs(tt.value)
			if (err != nil) != tt.wantErr {
				t.Fatalf("workerMaxJobs(%q) error = %v, wantErr %v", tt.value, err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Fatalf("workerMaxJobs(%q) = %d, want %d", tt.value, got, tt.want)
			}
		})
	}
}

func TestNextIntentCleanupDelay(t *testing.T) {
	cleanupErr := errors.New("database unavailable")
	tests := []struct {
		name       string
		deleted    int64
		cleanupErr error
		want       time.Duration
	}{
		{name: "database error retries in five minutes", cleanupErr: cleanupErr, want: 5 * time.Minute},
		{name: "no expired rows waits one hour", deleted: 0, want: time.Hour},
		{name: "partial batch waits one hour", deleted: 12, want: time.Hour},
		{name: "full batch immediately continues", deleted: int64(service.TransferIntentCleanupBatchSize), want: 0},
		{name: "more than one batch immediately continues", deleted: int64(service.TransferIntentCleanupBatchSize + 1), want: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := nextIntentCleanupDelay(tt.deleted, tt.cleanupErr)
			if got != tt.want {
				t.Fatalf("nextIntentCleanupDelay(%d, %v) = %s, want %s", tt.deleted, tt.cleanupErr, got, tt.want)
			}
		})
	}
}

func TestSleepStopsWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if sleep(ctx, time.Hour) {
		t.Fatal("sleep returned true after context cancellation")
	}
}
