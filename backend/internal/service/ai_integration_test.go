package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func setupAIIntegration(t *testing.T) (AIService, WalletService, string) {
	t.Helper()
	return setupAIIntegrationWithProvider(t, NewMockAIProvider())
}

func setupAIIntegrationWithProvider(t *testing.T, provider AIProvider) (AIService, WalletService, string) {
	t.Helper()
	db, wallets, authSvc := setupWalletIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var migrationApplied bool
	if err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = 6)").Scan(&migrationApplied); err != nil {
		t.Fatalf("check AI migration: %v", err)
	}
	if !migrationApplied {
		t.Skip("apply backend/migrations/0006_ai_marketplace.sql before running AI integration tests")
	}
	userID, _ := registerWalletTestUser(t, db, authSvc, "ai")
	return NewAIService(db, provider, wallets), wallets, userID
}

func creditAIWallet(t *testing.T, ctx context.Context, wallets WalletService, userID, key string, amount int64) {
	t.Helper()
	if _, err := wallets.Credit(ctx, MutationInput{UserID: userID, AmountMinor: amount, Currency: "IDR", IdempotencyKey: key, ReferenceType: "test", ReferenceID: key}); err != nil {
		t.Fatalf("credit test wallet: %v", err)
	}
}

func TestAIServiceDatabaseBillingUsageAndIdempotency(t *testing.T) {
	svc, wallets, userID := setupAIIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	creditAIWallet(t, ctx, wallets, userID, "ai-test-credit", 1000)

	input := AICompletionInput{UserID: userID, ModelCode: AIModelPodLabTextBasic, Prompt: "hello from PodLab", MaxTokens: 20, IdempotencyKey: "ai-complete-1"}
	usage, err := svc.Complete(ctx, input)
	if err != nil {
		t.Fatalf("Complete(): %v", err)
	}
	if usage.Provider != AIProviderMock || usage.InputTokens != 3 || usage.OutputTokens == 0 || usage.TotalTokens != usage.InputTokens+usage.OutputTokens || usage.AmountMinor != 3+int64(usage.OutputTokens)*2 {
		t.Fatalf("unexpected AI usage: %+v", usage)
	}
	if usage.Currency != "IDR" || usage.Response == "" {
		t.Fatalf("incomplete AI result: %+v", usage)
	}
	wallet, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if wallet.AvailableMinor != 1000-usage.AmountMinor || wallet.ReservedMinor != 0 {
		t.Fatalf("wallet after AI completion=%+v, usage=%+v", wallet, usage)
	}

	replayed, err := svc.Complete(ctx, input)
	if err != nil {
		t.Fatalf("idempotent Complete(): %v", err)
	}
	if replayed.ID != usage.ID || replayed.AmountMinor != usage.AmountMinor {
		t.Fatalf("replay returned a different usage record: first=%+v replay=%+v", usage, replayed)
	}
	if _, err := svc.Complete(ctx, AICompletionInput{UserID: userID, ModelCode: AIModelPodLabTextBasic, Prompt: "different prompt", MaxTokens: 20, IdempotencyKey: input.IdempotencyKey}); !errors.Is(err, ErrAIIdempotencyConflict) {
		t.Fatalf("changed request error=%v, want ErrAIIdempotencyConflict", err)
	}

	entries, err := wallets.ListTransactions(ctx, userID, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	var reserveCount, captureCount, releaseCount int
	for _, entry := range entries {
		if !strings.HasPrefix(entry.ReferenceType, "ai_usage:") {
			continue
		}
		switch entry.Operation {
		case OperationReserve:
			reserveCount++
		case OperationCapture:
			captureCount++
		case OperationRelease:
			releaseCount++
		}
	}
	if reserveCount != 1 || captureCount != 1 || releaseCount != 1 {
		t.Fatalf("AI wallet ledger operations reserve/capture/release=%d/%d/%d", reserveCount, captureCount, releaseCount)
	}
	usages, err := svc.ListUsage(ctx, userID, 50, 0)
	if err != nil || len(usages) != 1 || usages[0].ID != usage.ID {
		t.Fatalf("ListUsage()=%v error=%v, want the created usage", usages, err)
	}
	reconciled, err := wallets.ReconcileWallet(ctx, userID)
	if err != nil || !reconciled.Matches {
		t.Fatalf("wallet reconciliation=%+v error=%v", reconciled, err)
	}
}

func TestAIServiceDatabaseInsufficientFundsDoesNotCreateUsage(t *testing.T) {
	svc, wallets, userID := setupAIIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := svc.Complete(ctx, AICompletionInput{UserID: userID, ModelCode: AIModelPodLabTextBasic, Prompt: "not funded", MaxTokens: 128, IdempotencyKey: "ai-no-funds"})
	if !errors.Is(err, ErrAIInsufficientFunds) {
		t.Fatalf("Complete() error=%v, want ErrAIInsufficientFunds", err)
	}
	wallet, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if wallet.AvailableMinor != 0 || wallet.ReservedMinor != 0 {
		t.Fatalf("insufficient-funds request changed wallet: %+v", wallet)
	}
	usages, err := svc.ListUsage(ctx, userID, 50, 0)
	if err != nil || len(usages) != 0 {
		t.Fatalf("usage list=%v err=%v, want empty", usages, err)
	}
}

func TestAIServiceDatabaseConcurrentSameKeyChargesOnce(t *testing.T) {
	svc, wallets, userID := setupAIIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	creditAIWallet(t, ctx, wallets, userID, "ai-concurrent-credit", 1000)

	const workers = 6
	input := AICompletionInput{UserID: userID, ModelCode: AIModelPodLabTextBasic, Prompt: "parallel mock billing", MaxTokens: 16, IdempotencyKey: "ai-concurrent"}
	results := make(chan *AIUsageDTO, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			usage, err := svc.Complete(ctx, input)
			if err != nil {
				errs <- err
				return
			}
			results <- usage
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	var expectedID string
	for err := range errs {
		t.Errorf("concurrent Complete(): %v", err)
	}
	count := 0
	for usage := range results {
		count++
		if expectedID == "" {
			expectedID = usage.ID
		} else if usage.ID != expectedID {
			t.Errorf("concurrent usage IDs differ: %q and %q", usage.ID, expectedID)
		}
	}
	if count != workers {
		t.Fatalf("successful concurrent results=%d, want %d", count, workers)
	}
	wallet, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	expectedCharge := int64(estimateAITokens(input.Prompt)) + int64(estimateAITokens("This is a deterministic mock response from PodLab."))*2
	if wallet.AvailableMinor != 1000-expectedCharge || wallet.ReservedMinor != 0 {
		t.Fatalf("wallet was charged more than once: %+v", wallet)
	}
	usages, err := svc.ListUsage(ctx, userID, 50, 0)
	if err != nil || len(usages) != 1 {
		t.Fatalf("usage rows=%d err=%v, want one", len(usages), err)
	}
}

type failingAIProvider struct{}

func (p *failingAIProvider) Generate(context.Context, AIProviderInput) (*AIProviderOutput, error) {
	return nil, errors.New("deliberate mock provider failure")
}

func TestAIServiceDatabaseProviderFailureReleasesReservation(t *testing.T) {
	svc, wallets, userID := setupAIIntegrationWithProvider(t, &failingAIProvider{})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	creditAIWallet(t, ctx, wallets, userID, "ai-provider-failure-credit", 1000)

	_, err := svc.Complete(ctx, AICompletionInput{
		UserID: userID, ModelCode: AIModelPodLabTextBasic,
		Prompt: "please generate", MaxTokens: 16, IdempotencyKey: "ai-provider-failure",
	})
	if !errors.Is(err, ErrAIProviderFailed) {
		t.Fatalf("Complete() error=%v, want ErrAIProviderFailed", err)
	}

	wallet, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if wallet.AvailableMinor != 1000 || wallet.ReservedMinor != 0 {
		t.Fatalf("provider failure changed available balance or left funds reserved: %+v", wallet)
	}
	usages, err := svc.ListUsage(ctx, userID, 50, 0)
	if err != nil || len(usages) != 0 {
		t.Fatalf("usage records=%v err=%v, want none", usages, err)
	}
	entries, err := wallets.ListTransactions(ctx, userID, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	var reserveCount, releaseCount, captureCount int
	for _, entry := range entries {
		if !strings.HasPrefix(entry.ReferenceType, "ai_usage:") {
			continue
		}
		switch entry.Operation {
		case OperationReserve:
			reserveCount++
		case OperationRelease:
			releaseCount++
		case OperationCapture:
			captureCount++
		}
	}
	if reserveCount != 1 || releaseCount != 1 || captureCount != 0 {
		t.Fatalf("provider failure ledger operations reserve/release/capture=%d/%d/%d", reserveCount, releaseCount, captureCount)
	}
}

type failOnceAIProvider struct {
	mu       sync.Mutex
	calls    int
	fallback AIProvider
}

func (p *failOnceAIProvider) Generate(ctx context.Context, in AIProviderInput) (*AIProviderOutput, error) {
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.mu.Unlock()
	if call == 1 {
		return nil, errors.New("temporary mock provider failure")
	}
	return p.fallback.Generate(ctx, in)
}

func TestAIServiceDatabaseSameKeyRetryAfterProviderFailure(t *testing.T) {
	provider := &failOnceAIProvider{fallback: NewMockAIProvider()}
	svc, wallets, userID := setupAIIntegrationWithProvider(t, provider)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	creditAIWallet(t, ctx, wallets, userID, "ai-retry-credit", 1000)

	input := AICompletionInput{
		UserID: userID, ModelCode: AIModelPodLabTextBasic,
		Prompt: "retry the same request", MaxTokens: 20,
		IdempotencyKey: "ai-retry-same-key",
	}
	if _, err := svc.Complete(ctx, input); !errors.Is(err, ErrAIProviderFailed) {
		t.Fatalf("first Complete() error=%v, want ErrAIProviderFailed", err)
	}

	wallet, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if wallet.AvailableMinor != 1000 || wallet.ReservedMinor != 0 {
		t.Fatalf("first failed attempt did not fully release the reserve: %+v", wallet)
	}

	changedInput := input
	changedInput.Prompt = "a different payload with the same key"
	if _, err := svc.Complete(ctx, changedInput); !errors.Is(err, ErrAIIdempotencyConflict) {
		t.Fatalf("changed payload error=%v, want ErrAIIdempotencyConflict", err)
	}

	usage, err := svc.Complete(ctx, input)
	if err != nil {
		t.Fatalf("retry with the same idempotency key failed: %v", err)
	}
	if usage.Provider != AIProviderMock || usage.Response == "" {
		t.Fatalf("retry returned an unexpected completion: %+v", usage)
	}

	wallet, err = wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	expectedCharge := int64(estimateAITokens(input.Prompt)) + int64(usage.OutputTokens)*2
	if wallet.AvailableMinor != 1000-expectedCharge || wallet.ReservedMinor != 0 {
		t.Fatalf("retry wallet settlement=%+v, expected charge=%d", wallet, expectedCharge)
	}

	entries, err := wallets.ListTransactions(ctx, userID, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	var reserveCount, releaseCount, captureCount int
	for _, entry := range entries {
		if !strings.HasPrefix(entry.ReferenceType, "ai_usage:") {
			continue
		}
		switch entry.Operation {
		case OperationReserve:
			reserveCount++
		case OperationRelease:
			releaseCount++
		case OperationCapture:
			captureCount++
		}
	}
	if reserveCount != 2 || releaseCount != 2 || captureCount != 1 {
		t.Fatalf("retry ledger reserve/release/capture=%d/%d/%d, want 2/2/1", reserveCount, releaseCount, captureCount)
	}

	usages, err := svc.ListUsage(ctx, userID, 50, 0)
	if err != nil || len(usages) != 1 || usages[0].ID != usage.ID {
		t.Fatalf("usage records=%v err=%v, want one successful record", usages, err)
	}
	if provider.calls != 2 {
		t.Fatalf("provider calls=%d, want 2", provider.calls)
	}
}
