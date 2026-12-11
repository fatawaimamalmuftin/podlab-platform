package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"podlab/internal/auth"
	"podlab/internal/platform/postgres"
)

// setupWalletIntegration opens the local PostgreSQL pool. It is only used
// when PODLAB_RUN_DB_INTEGRATION=1 and migration 0003 has been applied.
func setupWalletIntegration(t *testing.T) (*postgres.Pool, WalletService, AuthService) {
	t.Helper()
	if os.Getenv("PODLAB_RUN_DB_INTEGRATION") != "1" {
		t.Skip("set PODLAB_RUN_DB_INTEGRATION=1 to run the local PostgreSQL integration test")
	}

	cfg := integrationTestConfig(t)
	db, err := postgres.Open(cfg.DatabaseURL(), cfg.Database.MaxOpenConns)
	if err != nil {
		t.Fatalf("open PostgreSQL: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	authSvc := NewAuthService(
		db,
		cfg.Auth.JWTSecret,
		cfg.Auth.JWTIssuer,
		cfg.Auth.JWTAudience,
		cfg.Auth.AccessTokenTTL,
		cfg.Auth.RefreshTokenTTL,
	)
	return db, NewWalletService(db), authSvc
}

// registerWalletTestUser creates one unique test user and arranges cleanup
// of exactly that user (plus its wallet rows) in a defer-style cleanup.
func registerWalletTestUser(t *testing.T, db *postgres.Pool, authSvc AuthService, prefix string) (userID, email string) {
	t.Helper()

	suffix, err := auth.RandomHex(8)
	if err != nil {
		t.Fatalf("generate test suffix: %v", err)
	}
	email = fmt.Sprintf("podlab-%s-%s@example.invalid", prefix, suffix)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// Delete only this test user's rows, in dependency order.
		stmts := []string{
			`DELETE FROM wallet_reservations WHERE wallet_id IN (SELECT id FROM wallets WHERE user_id IN (SELECT id FROM users WHERE email = $1))`,
			`DELETE FROM wallet_ledger_entries WHERE wallet_id IN (SELECT id FROM wallets WHERE user_id IN (SELECT id FROM users WHERE email = $1))`,
			`DELETE FROM wallets WHERE user_id IN (SELECT id FROM users WHERE email = $1)`,
			`DELETE FROM users WHERE email = $1`,
		}
		for _, stmt := range stmts {
			if _, err := db.Exec(ctx, stmt, email); err != nil {
				t.Errorf("cleanup test user %s: %v", email, err)
			}
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	user, err := authSvc.Register(ctx, email, "PodLab Wallet Integration", "integration-test-password")
	if err != nil {
		t.Fatalf("register test user: %v", err)
	}
	return user.ID, email
}

func TestWalletServiceDatabaseFlow(t *testing.T) {
	db, wallets, authSvc := setupWalletIntegration(t)
	userID, _ := registerWalletTestUser(t, db, authSvc, "wallet")

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Registration creates an empty IDR wallet.
	wallet, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatalf("get wallet after register: %v", err)
	}
	if wallet.Currency != "IDR" || wallet.AvailableMinor != 0 || wallet.ReservedMinor != 0 {
		t.Fatalf("unexpected initial wallet: %+v", wallet)
	}

	// Credit is an internal fixture in tests (never exposed over HTTP here).
	credited, err := wallets.Credit(ctx, MutationInput{
		UserID:         userID,
		AmountMinor:    1000,
		IdempotencyKey: "credit-1",
	})
	if err != nil {
		t.Fatalf("credit: %v", err)
	}
	if credited.Wallet.AvailableMinor != 1000 || credited.Entry.Operation != OperationCredit || credited.Entry.AvailableDeltaMinor != 1000 {
		t.Fatalf("unexpected credit result: %+v entry %+v", credited.Wallet, credited.Entry)
	}

	// Same key + same payload replays the original result, no double credit.
	replayed, err := wallets.Credit(ctx, MutationInput{
		UserID:         userID,
		AmountMinor:    1000,
		IdempotencyKey: "credit-1",
	})
	if err != nil {
		t.Fatalf("credit replay: %v", err)
	}
	if replayed.Entry.ID != credited.Entry.ID || replayed.Wallet.AvailableMinor != 1000 {
		t.Fatalf("replay did not return original result: %+v", replayed)
	}

	// Same key + different payload is a conflict.
	if _, err := wallets.Credit(ctx, MutationInput{
		UserID:         userID,
		AmountMinor:    999,
		IdempotencyKey: "credit-1",
	}); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("conflicting credit error = %v, want ErrIdempotencyConflict", err)
	}

	// Invalid amounts and currencies are rejected before any mutation.
	if _, err := wallets.Credit(ctx, MutationInput{UserID: userID, AmountMinor: 0, IdempotencyKey: "bad-amount"}); !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("zero credit error = %v, want ErrInvalidAmount", err)
	}
	if _, err := wallets.Credit(ctx, MutationInput{UserID: userID, AmountMinor: 10, Currency: "USD", IdempotencyKey: "bad-currency"}); !errors.Is(err, ErrInvalidCurrency) {
		t.Fatalf("USD credit error = %v, want ErrInvalidCurrency", err)
	}

	// Debit, then insufficient-funds debit rolls back with no ledger row.
	debited, err := wallets.Debit(ctx, MutationInput{
		UserID:         userID,
		AmountMinor:    200,
		IdempotencyKey: "debit-1",
	})
	if err != nil {
		t.Fatalf("debit: %v", err)
	}
	if debited.Wallet.AvailableMinor != 800 || debited.Entry.AvailableDeltaMinor != -200 {
		t.Fatalf("unexpected debit result: %+v", debited.Wallet)
	}
	if _, err := wallets.Debit(ctx, MutationInput{
		UserID:         userID,
		AmountMinor:    9999,
		IdempotencyKey: "debit-too-big",
	}); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("overspend debit error = %v, want ErrInsufficientFunds", err)
	}
	afterFailed, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatalf("get wallet after failed debit: %v", err)
	}
	if afterFailed.AvailableMinor != 800 {
		t.Fatalf("failed debit changed balance: %+v", afterFailed)
	}

	// Reserve, partial capture, partial release.
	reserved, err := wallets.Reserve(ctx, MutationInput{
		UserID:         userID,
		AmountMinor:    300,
		IdempotencyKey: "reserve-1",
		ReferenceType:  "test",
		ReferenceID:    "res-1",
	})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if reserved.Wallet.AvailableMinor != 500 || reserved.Wallet.ReservedMinor != 300 || reserved.Reservation == nil {
		t.Fatalf("unexpected reserve result: %+v reservation %+v", reserved.Wallet, reserved.Reservation)
	}
	reservationID := reserved.Reservation.ID
	if reserved.Reservation.RemainingMinor != 300 || reserved.Reservation.State != "active" {
		t.Fatalf("unexpected reservation: %+v", reserved.Reservation)
	}

	// Replay of the reserve returns the same entry/reservation, no re-reserve.
	reserveReplay, err := wallets.Reserve(ctx, MutationInput{
		UserID:         userID,
		AmountMinor:    300,
		IdempotencyKey: "reserve-1",
		ReferenceType:  "test",
		ReferenceID:    "res-1",
	})
	if err != nil {
		t.Fatalf("reserve replay: %v", err)
	}
	if reserveReplay.Entry.ID != reserved.Entry.ID || reserveReplay.Wallet.ReservedMinor != 300 {
		t.Fatalf("reserve replay changed state: %+v", reserveReplay)
	}

	// Another user cannot capture this reservation (ownership mismatch).
	otherUserID, _ := registerWalletTestUser(t, db, authSvc, "wallet-other")
	if _, err := wallets.CaptureReservation(ctx, ReservationMutationInput{
		UserID:         otherUserID,
		ReservationID:  reservationID,
		AmountMinor:    100,
		IdempotencyKey: "capture-foreign",
	}); !errors.Is(err, ErrReservationOwnershipMismatch) {
		t.Fatalf("foreign capture error = %v, want ErrReservationOwnershipMismatch", err)
	}

	captured, err := wallets.CaptureReservation(ctx, ReservationMutationInput{
		UserID:         userID,
		ReservationID:  reservationID,
		AmountMinor:    100,
		IdempotencyKey: "capture-1",
	})
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if captured.Wallet.AvailableMinor != 500 || captured.Wallet.ReservedMinor != 200 ||
		captured.Reservation.RemainingMinor != 200 || captured.Reservation.CapturedMinor != 100 ||
		captured.Reservation.State != "active" {
		t.Fatalf("unexpected capture result: wallet %+v reservation %+v", captured.Wallet, captured.Reservation)
	}
	if captured.Entry.ReferenceType != "reservation" || captured.Entry.ReferenceID != reservationID {
		t.Fatalf("capture entry should reference the reservation: %+v", captured.Entry)
	}

	// Capture more than the remaining amount is rejected, state unchanged.
	if _, err := wallets.CaptureReservation(ctx, ReservationMutationInput{
		UserID:         userID,
		ReservationID:  reservationID,
		AmountMinor:    201,
		IdempotencyKey: "capture-too-big",
	}); !errors.Is(err, ErrReservationAmountExceedsRemaining) {
		t.Fatalf("over-capture error = %v, want ErrReservationAmountExceedsRemaining", err)
	}

	released, err := wallets.ReleaseReservation(ctx, ReservationMutationInput{
		UserID:         userID,
		ReservationID:  reservationID,
		AmountMinor:    100,
		IdempotencyKey: "release-1",
	})
	if err != nil {
		t.Fatalf("release: %v", err)
	}
	if released.Wallet.AvailableMinor != 600 || released.Wallet.ReservedMinor != 100 ||
		released.Reservation.RemainingMinor != 100 || released.Reservation.ReleasedMinor != 100 {
		t.Fatalf("unexpected release result: wallet %+v reservation %+v", released.Wallet, released.Reservation)
	}

	// Capturing the remainder settles the reservation.
	settled, err := wallets.CaptureReservation(ctx, ReservationMutationInput{
		UserID:         userID,
		ReservationID:  reservationID,
		AmountMinor:    100,
		IdempotencyKey: "capture-2",
	})
	if err != nil {
		t.Fatalf("final capture: %v", err)
	}
	if settled.Reservation.RemainingMinor != 0 || settled.Reservation.State != "settled" ||
		settled.Reservation.CapturedMinor != 200 || settled.Reservation.ReleasedMinor != 100 {
		t.Fatalf("unexpected settled reservation: %+v", settled.Reservation)
	}
	if settled.Wallet.AvailableMinor != 600 || settled.Wallet.ReservedMinor != 0 {
		t.Fatalf("unexpected wallet after settle: %+v", settled.Wallet)
	}

	// A settled reservation rejects further capture attempts.
	if _, err := wallets.CaptureReservation(ctx, ReservationMutationInput{
		UserID:         userID,
		ReservationID:  reservationID,
		AmountMinor:    1,
		IdempotencyKey: "capture-after-settle",
	}); !errors.Is(err, ErrReservationSettled) {
		t.Fatalf("capture settled error = %v, want ErrReservationSettled", err)
	}

	// Ledger entries so far: credit, debit, reserve, capture, release, capture.
	entries, err := wallets.ListTransactions(ctx, userID, 100, 0)
	if err != nil {
		t.Fatalf("list transactions: %v", err)
	}
	if len(entries) != 6 {
		t.Fatalf("ledger entry count = %d, want 6: %+v", len(entries), entries)
	}

	// Projection reconciles with the sum of ledger deltas.
	reconciled, err := wallets.ReconcileWallet(ctx, userID)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if !reconciled.Matches || reconciled.LedgerAvailableDelta != 600 || reconciled.LedgerReservedDelta != 0 {
		t.Fatalf("reconciliation mismatch: %+v", reconciled)
	}
}

func TestWalletServiceConcurrentDebitsAndReserves(t *testing.T) {
	db, wallets, authSvc := setupWalletIntegration(t)
	userID, _ := registerWalletTestUser(t, db, authSvc, "wallet-conc")

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	if _, err := wallets.Credit(ctx, MutationInput{
		UserID:         userID,
		AmountMinor:    1000,
		IdempotencyKey: "seed-credit",
	}); err != nil {
		t.Fatalf("seed credit: %v", err)
	}

	// 50 goroutines each try to spend/reserve 40 units (total demand 2000
	// against a 1000 balance). Exactly 25 may succeed.
	const goroutines = 50
	const amount int64 = 40

	var successes atomic.Int64
	var reserveSuccesses atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			callCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			key := fmt.Sprintf("conc-%d", i)
			var err error
			if i%2 == 0 {
				_, err = wallets.Debit(callCtx, MutationInput{UserID: userID, AmountMinor: amount, IdempotencyKey: key})
			} else {
				_, err = wallets.Reserve(callCtx, MutationInput{UserID: userID, AmountMinor: amount, IdempotencyKey: key})
			}
			if err == nil {
				successes.Add(1)
				if i%2 != 0 {
					reserveSuccesses.Add(1)
				}
				return
			}
			if !errors.Is(err, ErrInsufficientFunds) {
				t.Errorf("goroutine %d: unexpected error: %v", i, err)
			}
		}(i)
	}
	wg.Wait()

	if got := successes.Load(); got != 25 {
		t.Fatalf("successful spends = %d, want exactly 25 (1000/40)", got)
	}

	wallet, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatalf("get wallet after concurrency: %v", err)
	}
	if wallet.AvailableMinor < 0 || wallet.ReservedMinor < 0 {
		t.Fatalf("negative balance after concurrency: %+v", wallet)
	}
	if wallet.AvailableMinor != 0 {
		t.Fatalf("available after concurrency = %d, want 0", wallet.AvailableMinor)
	}
	wantReserved := reserveSuccesses.Load() * amount
	if wallet.ReservedMinor != wantReserved {
		t.Fatalf("reserved after concurrency = %d, want %d", wallet.ReservedMinor, wantReserved)
	}

	entries, err := wallets.ListTransactions(ctx, userID, 100, 0)
	if err != nil {
		t.Fatalf("list transactions after concurrency: %v", err)
	}
	if len(entries) != 26 { // 1 seed credit + 25 successful spends
		t.Fatalf("ledger entry count = %d, want 26", len(entries))
	}

	reconciled, err := wallets.ReconcileWallet(ctx, userID)
	if err != nil {
		t.Fatalf("reconcile after concurrency: %v", err)
	}
	if !reconciled.Matches {
		t.Fatalf("ledger does not reconcile after concurrency: %+v wallet %+v", reconciled, wallet)
	}
}

func TestWalletServiceConcurrentSameIdempotencyKey(t *testing.T) {
	db, wallets, authSvc := setupWalletIntegration(t)
	userID, _ := registerWalletTestUser(t, db, authSvc, "wallet-replay")

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	const callers = 20
	results := make([]*MutationResult, callers)
	errs := make([]error, callers)

	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			callCtx, callCancel := context.WithTimeout(ctx, 30*time.Second)
			defer callCancel()
			results[i], errs[i] = wallets.Credit(callCtx, MutationInput{
				UserID:         userID,
				AmountMinor:    250,
				IdempotencyKey: "same-key-concurrent",
			})
		}(i)
	}
	wg.Wait()

	var entryID string
	for i := 0; i < callers; i++ {
		if errs[i] != nil {
			t.Fatalf("caller %d returned error: %v", i, errs[i])
		}
		if results[i] == nil {
			t.Fatalf("caller %d returned nil result", i)
		}
		if entryID == "" {
			entryID = results[i].Entry.ID
		} else if results[i].Entry.ID != entryID {
			t.Fatalf("caller %d returned different ledger entry %q, want %q", i, results[i].Entry.ID, entryID)
		}
	}

	wallet, err := wallets.GetWallet(ctx, userID)
	if err != nil {
		t.Fatalf("get wallet: %v", err)
	}
	if wallet.AvailableMinor != 250 || wallet.ReservedMinor != 0 {
		t.Fatalf("concurrent retries applied more than once: %+v", wallet)
	}

	entries, err := wallets.ListTransactions(ctx, userID, 100, 0)
	if err != nil {
		t.Fatalf("list transactions: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("ledger entries = %d, want 1", len(entries))
	}

	reconciled, err := wallets.ReconcileWallet(ctx, userID)
	if err != nil {
		t.Fatalf("reconcile wallet: %v", err)
	}
	if !reconciled.Matches {
		t.Fatalf("ledger does not reconcile: %+v", reconciled)
	}
}
