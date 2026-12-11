package service

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"podlab/internal/config"
	"podlab/internal/platform/postgres"
)

func setupPaymentIntegration(t *testing.T) (*postgres.Pool, WalletService, *paymentService, string, AuthService) {
	t.Helper()

	db, wallets, authSvc := setupWalletIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var migrationApplied bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = 4)`).Scan(&migrationApplied); err != nil {
		t.Fatalf("check payment migration: %v", err)
	}
	if !migrationApplied {
		t.Skip("apply backend/migrations/0004_payment.sql before running payment integration tests")
	}

	userID, _ := registerWalletTestUser(t, db, authSvc, "payment")
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		if _, err := db.Exec(cleanupCtx,
			`DELETE FROM payment_events
			  WHERE provider = 'mock'
			    AND order_id IN (SELECT order_id FROM payments WHERE user_id = $1)`, userID); err != nil {
			t.Errorf("cleanup payment events for test user: %v", err)
		}
		if _, err := db.Exec(cleanupCtx, `DELETE FROM payments WHERE user_id = $1`, userID); err != nil {
			t.Errorf("cleanup payments for test user: %v", err)
		}
	})

	paymentCfg := &config.PaymentConfig{
		Provider:                    "mock",
		EnableMockPaymentCompletion: true,
	}
	paymentSvc := NewPaymentService(
		db,
		NewMockPaymentProvider(),
		paymentCfg,
		wallets.(*WalletServiceImpl),
	).(*paymentService)

	return db, wallets, paymentSvc, userID, authSvc
}

func createPaymentForIntegration(t *testing.T, ctx context.Context, svc *paymentService, userID, key string, amount int64) *PaymentDTO {
	t.Helper()
	payment, err := svc.CreatePayment(ctx, CreatePaymentInput{
		UserID:         userID,
		AmountMinor:    amount,
		Currency:       "IDR",
		PaymentMethod:  "QRIS",
		IdempotencyKey: key,
	})
	if err != nil {
		t.Fatalf("CreatePayment(): %v", err)
	}
	return payment
}

func completionInputForIntegration(payment *PaymentDTO, eventKey, eventType string) PaymentEventInput {
	return PaymentEventInput{
		Provider:          "mock",
		EventKey:          eventKey,
		EventType:         eventType,
		OrderID:           payment.OrderID,
		ProviderPaymentID: payment.ProviderPaymentID,
		AmountMinor:       payment.AmountMinor,
		Currency:          payment.Currency,
	}
}

func TestPaymentServiceDatabaseCreateIdempotencyAndNoCredit(t *testing.T) {
	_, wallets, paymentSvc, userID, _ := setupPaymentIntegration(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	payment := createPaymentForIntegration(t, ctx, paymentSvc, userID, "payment-create-1", 25000)
	if payment.Status != PaymentStatusPending {
		t.Fatalf("new payment status=%q, want pending", payment.Status)
	}
	if payment.Provider != "mock" || payment.ProviderPaymentID == "" || !strings.HasPrefix(payment.CheckoutURL, "mock://") {
		t.Fatalf("payment does not contain fake mock provider values: %+v", payment)
	}

	replayed, err := paymentSvc.CreatePayment(ctx, CreatePaymentInput{
		UserID:         userID,
		AmountMinor:    25000,
		Currency:       "IDR",
		PaymentMethod:  "QRIS",
		IdempotencyKey: "payment-create-1",
	})
	if err != nil {
		t.Fatalf("idempotent replay failed: %v", err)
	}
	if replayed.ID != payment.ID {
		t.Fatalf("replay payment ID=%q, want original %q", replayed.ID, payment.ID)
	}

	if _, err := paymentSvc.CreatePayment(ctx, CreatePaymentInput{
		UserID:         userID,
		AmountMinor:    25001,
		Currency:       "IDR",
		PaymentMethod:  "QRIS",
		IdempotencyKey: "payment-create-1",
	}); !errors.Is(err, ErrPaymentIdempotencyConflict) {
		t.Fatalf("changed request error=%v, want ErrPaymentIdempotencyConflict", err)
	}

	wallet, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatalf("GetWallet(): %v", err)
	}
	if wallet.AvailableMinor != 0 || wallet.ReservedMinor != 0 {
		t.Fatalf("creating a payment changed wallet balance: %+v", wallet)
	}
	entries, err := wallets.ListTransactions(ctx, userID, 100, 0)
	if err != nil {
		t.Fatalf("ListTransactions(): %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("payment creation inserted %d wallet ledger entries, want 0", len(entries))
	}
}

func TestPaymentServiceDatabaseCompletionIsAtomicAndIdempotent(t *testing.T) {
	_, wallets, paymentSvc, userID, _ := setupPaymentIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	payment := createPaymentForIntegration(t, ctx, paymentSvc, userID, "payment-complete-1", 42000)
	if err := paymentSvc.CompleteMockPayment(ctx, payment.ID, userID); err != nil {
		t.Fatalf("CompleteMockPayment(): %v", err)
	}
	// A retry after the committed completion is an idempotent replay.
	if err := paymentSvc.CompleteMockPayment(ctx, payment.ID, userID); err != nil {
		t.Fatalf("duplicate CompleteMockPayment(): %v", err)
	}

	updated, err := paymentSvc.GetPayment(ctx, payment.ID, userID)
	if err != nil {
		t.Fatalf("GetPayment(): %v", err)
	}
	if updated.Status != PaymentStatusCompleted || updated.CompletedAt == nil {
		t.Fatalf("payment not completed: %+v", updated)
	}

	wallet, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatalf("GetWallet(): %v", err)
	}
	if wallet.AvailableMinor != payment.AmountMinor {
		t.Fatalf("wallet balance=%d, want exactly %d", wallet.AvailableMinor, payment.AmountMinor)
	}
	entries, err := wallets.ListTransactions(ctx, userID, 100, 0)
	if err != nil {
		t.Fatalf("ListTransactions(): %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("ledger entries=%d, want exactly one", len(entries))
	}
	if entries[0].Operation != OperationCredit || entries[0].ReferenceType != "payment" || entries[0].ReferenceID != payment.ID {
		t.Fatalf("unexpected payment ledger entry: %+v", entries[0])
	}
}

func TestPaymentServiceDatabaseFailedAndExpiredEventsNeverCredit(t *testing.T) {
	_, wallets, paymentSvc, userID, _ := setupPaymentIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cases := []struct {
		name        string
		eventType   string
		wantStatus  string
		idempotency string
	}{
		{name: "failed", eventType: EventTypeFailed, wantStatus: PaymentStatusFailed, idempotency: "payment-failed-1"},
		{name: "expired", eventType: EventTypeExpired, wantStatus: PaymentStatusExpired, idempotency: "payment-expired-1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payment := createPaymentForIntegration(t, ctx, paymentSvc, userID, tc.idempotency, 10000)
			event := completionInputForIntegration(payment, "event-"+tc.name+"-"+payment.ID, tc.eventType)
			if err := paymentSvc.ProcessCompletionEvent(ctx, event); err != nil {
				t.Fatalf("ProcessCompletionEvent(): %v", err)
			}

			updated, err := paymentSvc.GetPayment(ctx, payment.ID, userID)
			if err != nil {
				t.Fatalf("GetPayment(): %v", err)
			}
			if updated.Status != tc.wantStatus {
				t.Fatalf("payment status=%q, want %q", updated.Status, tc.wantStatus)
			}
		})
	}

	wallet, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatalf("GetWallet(): %v", err)
	}
	if wallet.AvailableMinor != 0 {
		t.Fatalf("failed/expired events credited wallet: %+v", wallet)
	}
	entries, err := wallets.ListTransactions(ctx, userID, 100, 0)
	if err != nil {
		t.Fatalf("ListTransactions(): %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed/expired events created %d ledger entries, want 0", len(entries))
	}
}

func TestPaymentServiceDatabaseMockCompletionRejectsFailedPayment(t *testing.T) {
	_, wallets, paymentSvc, userID, _ := setupPaymentIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	payment := createPaymentForIntegration(t, ctx, paymentSvc, userID, "payment-late-completion-1", 18000)
	failedEvent := completionInputForIntegration(payment, "event-failed-before-mock-"+payment.ID, EventTypeFailed)
	if err := paymentSvc.ProcessCompletionEvent(ctx, failedEvent); err != nil {
		t.Fatalf("ProcessCompletionEvent(failed): %v", err)
	}

	if err := paymentSvc.CompleteMockPayment(ctx, payment.ID, userID); !errors.Is(err, ErrPaymentNotPending) {
		t.Fatalf("CompleteMockPayment() error=%v, want ErrPaymentNotPending", err)
	}

	updated, err := paymentSvc.GetPayment(ctx, payment.ID, userID)
	if err != nil {
		t.Fatalf("GetPayment(): %v", err)
	}
	if updated.Status != PaymentStatusFailed {
		t.Fatalf("payment status=%q, want failed", updated.Status)
	}

	wallet, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatalf("GetWallet(): %v", err)
	}
	if wallet.AvailableMinor != 0 {
		t.Fatalf("ignored completion credited wallet: %+v", wallet)
	}
}

func TestPaymentServiceDatabaseOwnershipAndEventPayloadConflict(t *testing.T) {
	db, _, paymentSvc, userID, authSvc := setupPaymentIntegration(t)
	otherUserID, _ := registerWalletTestUser(t, db, authSvc, "payment-other")

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	payment := createPaymentForIntegration(t, ctx, paymentSvc, userID, "payment-owner-1", 12000)
	if _, err := paymentSvc.GetPayment(ctx, payment.ID, otherUserID); !errors.Is(err, ErrPaymentOwnershipMismatch) {
		t.Fatalf("foreign GetPayment() error=%v, want ErrPaymentOwnershipMismatch", err)
	}
	if err := paymentSvc.CompleteMockPayment(ctx, payment.ID, otherUserID); !errors.Is(err, ErrPaymentOwnershipMismatch) {
		t.Fatalf("foreign CompleteMockPayment() error=%v, want ErrPaymentOwnershipMismatch", err)
	}

	event := completionInputForIntegration(payment, "event-payload-conflict-"+payment.ID, EventTypeCompleted)
	if err := paymentSvc.ProcessCompletionEvent(ctx, event); err != nil {
		t.Fatalf("first completion event: %v", err)
	}

	changedPayload := event
	changedPayload.EventType = EventTypeFailed
	if err := paymentSvc.ProcessCompletionEvent(ctx, changedPayload); !errors.Is(err, ErrPaymentIdempotencyConflict) {
		t.Fatalf("same event key with changed payload error=%v, want ErrPaymentIdempotencyConflict", err)
	}

	wallet, err := NewWalletService(db).GetWallet(ctx, userID)
	if err != nil {
		t.Fatalf("GetWallet(): %v", err)
	}
	if wallet.AvailableMinor != payment.AmountMinor {
		t.Fatalf("wallet balance=%d, want %d", wallet.AvailableMinor, payment.AmountMinor)
	}
}

func TestPaymentServiceDatabaseCompletionRollback(t *testing.T) {
	db, wallets, paymentSvc, userID, _ := setupPaymentIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	payment := createPaymentForIntegration(t, ctx, paymentSvc, userID, "payment-rollback-1", 50)
	if _, err := db.Exec(ctx,
		`UPDATE wallets SET available_balance_minor = $1 WHERE id = $2`,
		int64(math.MaxInt64), payment.WalletID); err != nil {
		t.Fatalf("set test wallet near overflow: %v", err)
	}

	event := completionInputForIntegration(payment, "event-rollback-"+payment.ID, EventTypeCompleted)
	if err := paymentSvc.ProcessCompletionEvent(ctx, event); !errors.Is(err, ErrAmountOverflow) {
		t.Fatalf("ProcessCompletionEvent() error=%v, want ErrAmountOverflow", err)
	}

	updated, err := paymentSvc.GetPayment(ctx, payment.ID, userID)
	if err != nil {
		t.Fatalf("GetPayment(): %v", err)
	}
	if updated.Status != PaymentStatusPending {
		t.Fatalf("failed transaction left payment status=%q, want pending", updated.Status)
	}
	entries, err := wallets.ListTransactions(ctx, userID, 100, 0)
	if err != nil {
		t.Fatalf("ListTransactions(): %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("rolled-back completion left %d ledger entries, want 0", len(entries))
	}
}

func TestPaymentServiceDatabaseConcurrentDuplicateCompletion(t *testing.T) {
	_, wallets, paymentSvc, userID, _ := setupPaymentIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	payment := createPaymentForIntegration(t, ctx, paymentSvc, userID, "payment-concurrent-1", 33000)
	event := completionInputForIntegration(payment, "event-concurrent-"+payment.ID, EventTypeCompleted)

	const workers = 8
	var wg sync.WaitGroup
	errorsOut := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errorsOut <- paymentSvc.ProcessCompletionEvent(ctx, event)
		}()
	}
	wg.Wait()
	close(errorsOut)

	for err := range errorsOut {
		if err != nil {
			t.Errorf("concurrent completion returned error: %v", err)
		}
	}

	wallet, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatalf("GetWallet(): %v", err)
	}
	if wallet.AvailableMinor != payment.AmountMinor {
		t.Fatalf("wallet balance=%d, want exactly %d", wallet.AvailableMinor, payment.AmountMinor)
	}
	entries, err := wallets.ListTransactions(ctx, userID, 100, 0)
	if err != nil {
		t.Fatalf("ListTransactions(): %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("concurrent completion created %d ledger entries, want exactly one", len(entries))
	}
}

func TestPaymentServiceDatabaseRejectsEventAmountMismatch(t *testing.T) {
	_, wallets, paymentSvc, userID, _ := setupPaymentIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	payment := createPaymentForIntegration(t, ctx, paymentSvc, userID, "payment-mismatch-1", 15000)
	event := completionInputForIntegration(payment, "event-amount-mismatch-"+payment.ID, EventTypeCompleted)
	event.AmountMinor++
	if err := paymentSvc.ProcessCompletionEvent(ctx, event); !errors.Is(err, ErrPaymentEventAmountMismatch) {
		t.Fatalf("amount mismatch error=%v, want ErrPaymentEventAmountMismatch", err)
	}

	wallet, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatalf("GetWallet(): %v", err)
	}
	if wallet.AvailableMinor != 0 {
		t.Fatalf("mismatched event credited wallet: %+v", wallet)
	}
}

func TestPaymentServiceDatabaseConcurrentCreateUsesSinglePayment(t *testing.T) {
	db, _, paymentSvc, userID, _ := setupPaymentIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	const workers = 8
	var wg sync.WaitGroup
	paymentIDs := make(chan string, workers)
	errorsOut := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			payment, err := paymentSvc.CreatePayment(ctx, CreatePaymentInput{
				UserID:         userID,
				AmountMinor:    17500,
				Currency:       "IDR",
				PaymentMethod:  "QRIS",
				IdempotencyKey: "payment-concurrent-create",
			})
			if err != nil {
				errorsOut <- err
				return
			}
			paymentIDs <- payment.ID
		}()
	}

	wg.Wait()
	close(paymentIDs)
	close(errorsOut)

	for err := range errorsOut {
		t.Errorf("concurrent CreatePayment() returned error: %v", err)
	}

	var firstID string
	for id := range paymentIDs {
		if firstID == "" {
			firstID = id
			continue
		}
		if id != firstID {
			t.Errorf("concurrent create returned multiple payment IDs: %q and %q", firstID, id)
		}
	}
	if firstID == "" {
		t.Fatal("concurrent create returned no successful payment")
	}

	var count int
	if err := db.QueryRow(ctx,
		`SELECT COUNT(*) FROM payments WHERE user_id = $1 AND idempotency_key = $2`,
		userID, "payment-concurrent-create").Scan(&count); err != nil {
		t.Fatalf("count concurrent payment rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("concurrent create inserted %d payment rows, want exactly one", count)
	}
}
