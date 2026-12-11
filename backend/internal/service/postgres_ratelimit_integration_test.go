package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"podlab/internal/auth"
)

func TestPostgresRateLimiterSharesCountersAcrossInstances(t *testing.T) {
	db, _, _ := setupWalletIntegration(t)
	scope := fmt.Sprintf("test-%d", time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(func() {
		_, err := db.Exec(context.Background(), "DELETE FROM public.rate_limit_buckets WHERE scope = $1", scope)
		if err != nil {
			t.Errorf("clean rate-limit test buckets: %v", err)
		}
	})

	first := auth.NewPostgresRateLimiter(db.Pool, scope, 5, 24*time.Hour)
	second := auth.NewPostgresRateLimiter(db.Pool, scope, 5, 24*time.Hour)

	const requests = 40
	var allowed atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			limiter := first
			if i%2 == 1 {
				limiter = second
			}
			ok, _, err := limiter.Allow(ctx, "203.0.113.44")
			if err != nil {
				t.Errorf("Allow() error: %v", err)
				return
			}
			if ok {
				allowed.Add(1)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if got := allowed.Load(); got != 5 {
		t.Fatalf("allowed requests=%d, want exactly 5 across both instances", got)
	}

	var storedHash []byte
	if err := db.QueryRow(ctx, "SELECT client_hash FROM public.rate_limit_buckets WHERE scope = $1 ORDER BY window_start DESC LIMIT 1", scope).Scan(&storedHash); err != nil {
		t.Fatalf("read stored client hash: %v", err)
	}
	wantHash := sha256.Sum256([]byte("203.0.113.44"))
	if len(storedHash) != len(wantHash) || string(storedHash) != string(wantHash[:]) {
		t.Fatal("rate-limit storage did not contain the expected SHA-256 client hash")
	}

	ok, _, err := first.Allow(ctx, "203.0.113.45")
	if err != nil || !ok {
		t.Fatalf("different client allowed=%t error=%v, want allowed", ok, err)
	}
}

func TestPostgresRateLimiterFailsWhenStorageIsUnavailable(t *testing.T) {
	limiter := auth.NewPostgresRateLimiter(nil, "auth", 5, time.Minute)
	if _, _, err := limiter.Allow(context.Background(), "203.0.113.1"); err == nil {
		t.Fatal("expected unavailable storage error")
	}
}

func TestPostgresRateLimiterCleansExpiredBuckets(t *testing.T) {
	db, _, _ := setupWalletIntegration(t)
	scope := fmt.Sprintf("cleanup-%d", time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	clientHash := sha256.Sum256([]byte("203.0.113.77"))
	_, err := db.Exec(ctx, `
		INSERT INTO public.rate_limit_buckets
			(scope, client_hash, window_start, request_count, expires_at)
		VALUES ($1, $2, $3, 1, $4)
	`, scope, clientHash[:], time.Now().Add(-3*time.Minute), time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatalf("insert expired test bucket: %v", err)
	}
	t.Cleanup(func() {
		_, err := db.Exec(context.Background(), "DELETE FROM public.rate_limit_buckets WHERE scope = $1", scope)
		if err != nil {
			t.Errorf("clean expired-bucket test row: %v", err)
		}
	})

	limiter := auth.NewPostgresRateLimiter(db.Pool, scope, 5, time.Minute)
	deleted, err := limiter.CleanupExpired(ctx, 100)
	if err != nil {
		t.Fatalf("CleanupExpired() error: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted=%d, want 1 expired bucket", deleted)
	}
}
