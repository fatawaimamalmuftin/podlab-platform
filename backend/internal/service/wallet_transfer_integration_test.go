package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func prepareWalletTransferForTest(
	t *testing.T,
	ctx context.Context,
	transfers WalletTransferService,
	senderID, recipientEmail, key string,
	amount int64,
) *WalletTransferIntentDTO {
	t.Helper()
	intent, err := transfers.Prepare(ctx, WalletTransferPrepareInput{
		SenderUserID:   senderID,
		RecipientEmail: recipientEmail,
		AmountMinor:    amount,
		Currency:       "IDR",
		Note:           "Untuk project",
		IdempotencyKey: key,
	})
	if err != nil {
		t.Fatalf("prepare transfer: %v", err)
	}
	return intent
}

func confirmWalletTransferForTest(
	t *testing.T,
	ctx context.Context,
	transfers WalletTransferService,
	senderID string,
	intent *WalletTransferIntentDTO,
) *WalletTransferDTO {
	t.Helper()
	result, err := transfers.Confirm(ctx, WalletTransferConfirmInput{
		SenderUserID:    senderID,
		IntentID:        intent.ID,
		ConfirmPassword: "integration-test-password",
	})
	if err != nil {
		t.Fatalf("confirm transfer: %v", err)
	}
	return result
}

func TestWalletTransferDatabaseFlow(t *testing.T) {
	db, wallets, authSvc := setupWalletIntegration(t)
	senderID, senderEmail := registerWalletTestUser(t, db, authSvc, "transfer-sender")
	recipientID, recipientEmail := registerWalletTestUser(t, db, authSvc, "transfer-recipient")

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if _, err := wallets.Credit(ctx, MutationInput{
		UserID: senderID, AmountMinor: 50000, IdempotencyKey: "transfer-fixture-credit",
	}); err != nil {
		t.Fatalf("credit sender: %v", err)
	}
	if _, err := wallets.Credit(ctx, MutationInput{
		UserID: recipientID, AmountMinor: 4000, IdempotencyKey: "transfer-recipient-fixture-credit",
	}); err != nil {
		t.Fatalf("credit recipient: %v", err)
	}
	if _, err := wallets.Reserve(ctx, MutationInput{
		UserID: senderID, AmountMinor: 7000, IdempotencyKey: "transfer-sender-reserve",
		ReferenceType: "test", ReferenceID: "transfer-sender-reserve",
	}); err != nil {
		t.Fatalf("reserve sender: %v", err)
	}
	if _, err := wallets.Reserve(ctx, MutationInput{
		UserID: recipientID, AmountMinor: 1500, IdempotencyKey: "transfer-recipient-reserve",
		ReferenceType: "test", ReferenceID: "transfer-recipient-reserve",
	}); err != nil {
		t.Fatalf("reserve recipient: %v", err)
	}

	transfers := NewWalletTransferService(db)
	intent := prepareWalletTransferForTest(t, ctx, transfers, senderID, recipientEmail, "transfer-test-001", 12500)
	if intent.Status != "pending" || intent.RecipientName != "PodLab Wallet Integration" ||
		intent.RecipientEmail != recipientEmail || intent.AmountMinor != 12500 ||
		!intent.ExpiresAt.After(time.Now()) {
		t.Fatalf("unexpected preview: %+v", intent)
	}

	senderWallet, err := wallets.GetWallet(ctx, senderID)
	if err != nil {
		t.Fatalf("get sender wallet before confirmation: %v", err)
	}
	recipientWallet, err := wallets.GetWallet(ctx, recipientID)
	if err != nil {
		t.Fatalf("get recipient wallet before confirmation: %v", err)
	}
	if senderWallet.AvailableMinor != 43000 || recipientWallet.AvailableMinor != 2500 {
		t.Fatalf("prepare changed wallet balances: sender=%+v recipient=%+v", senderWallet, recipientWallet)
	}

	wrongPassword, err := transfers.Confirm(ctx, WalletTransferConfirmInput{
		SenderUserID: senderID, IntentID: intent.ID, ConfirmPassword: "incorrect-password",
	})
	if wrongPassword != nil || !errors.Is(err, ErrTransferConfirmationFailed) {
		t.Fatalf("wrong password result=%+v error=%v", wrongPassword, err)
	}
	senderWallet, err = wallets.GetWallet(ctx, senderID)
	if err != nil {
		t.Fatalf("get sender wallet after wrong password: %v", err)
	}
	senderLedger, err := wallets.ListTransactions(ctx, senderID, 100, 0)
	if err != nil {
		t.Fatalf("list sender ledger after wrong password: %v", err)
	}
	if senderWallet.AvailableMinor != 43000 || len(senderLedger) != 2 {
		t.Fatalf("wrong password changed wallet state: wallet=%+v ledger_entries=%d", senderWallet, len(senderLedger))
	}

	result := confirmWalletTransferForTest(t, ctx, transfers, senderID, intent)
	if result.Status != "completed" || result.AmountMinor != 12500 ||
		result.RecipientName != "PodLab Wallet Integration" || result.RecipientEmail != recipientEmail {
		t.Fatalf("unexpected transfer result: %+v", result)
	}

	senderWallet, err = wallets.GetWallet(ctx, senderID)
	if err != nil {
		t.Fatalf("get sender wallet: %v", err)
	}
	recipientWallet, err = wallets.GetWallet(ctx, recipientID)
	if err != nil {
		t.Fatalf("get recipient wallet: %v", err)
	}
	if senderWallet.AvailableMinor != 30500 || senderWallet.ReservedMinor != 7000 ||
		recipientWallet.AvailableMinor != 15000 || recipientWallet.ReservedMinor != 1500 {
		t.Fatalf("unexpected balances: sender=%+v recipient=%+v", senderWallet, recipientWallet)
	}

	senderLedger, err = wallets.ListTransactions(ctx, senderID, 100, 0)
	if err != nil {
		t.Fatalf("list sender ledger: %v", err)
	}
	recipientLedger, err := wallets.ListTransactions(ctx, recipientID, 100, 0)
	if err != nil {
		t.Fatalf("list recipient ledger: %v", err)
	}
	if len(senderLedger) != 3 || senderLedger[0].Operation != OperationDebit || senderLedger[0].ReferenceType != "transfer" {
		t.Fatalf("sender transfer ledger entry missing: %+v", senderLedger)
	}
	if senderLedger[0].CounterpartyName != "PodLab Wallet Integration" || senderLedger[0].CounterpartyEmail != recipientEmail ||
		senderLedger[0].ReservedAfterMinor != 7000 {
		t.Fatalf("sender transfer ledger is incorrect: %+v", senderLedger[0])
	}
	if len(recipientLedger) != 3 || recipientLedger[0].Operation != OperationCredit || recipientLedger[0].ReferenceType != "transfer" {
		t.Fatalf("recipient transfer ledger entry missing: %+v", recipientLedger)
	}
	if recipientLedger[0].CounterpartyName != "PodLab Wallet Integration" || recipientLedger[0].CounterpartyEmail != senderEmail ||
		recipientLedger[0].ReservedAfterMinor != 1500 {
		t.Fatalf("recipient transfer ledger is incorrect: %+v", recipientLedger[0])
	}

	replayed, err := transfers.Confirm(ctx, WalletTransferConfirmInput{
		SenderUserID: senderID, IntentID: intent.ID, ConfirmPassword: "integration-test-password",
	})
	if err != nil || replayed == nil || replayed.ID != result.ID {
		t.Fatalf("replay confirmation result=%+v error=%v", replayed, err)
	}
	replayedIntent, err := transfers.Prepare(ctx, WalletTransferPrepareInput{
		SenderUserID: senderID, RecipientEmail: recipientEmail, AmountMinor: 12500,
		Currency: "IDR", Note: "Untuk project", IdempotencyKey: "transfer-test-001",
	})
	if err != nil || replayedIntent == nil || replayedIntent.ID != intent.ID || replayedIntent.Status != "completed" {
		t.Fatalf("replay prepare result=%+v error=%v", replayedIntent, err)
	}

	conflict := WalletTransferPrepareInput{
		SenderUserID: senderID, RecipientEmail: recipientEmail, AmountMinor: 15000,
		Currency: "IDR", Note: "Untuk project", IdempotencyKey: "transfer-test-001",
	}
	if _, err := transfers.Prepare(ctx, conflict); !errors.Is(err, ErrTransferIdempotencyConflict) {
		t.Fatalf("conflicting prepare error=%v, want ErrTransferIdempotencyConflict", err)
	}

	selfTransfer := WalletTransferPrepareInput{
		SenderUserID: senderID, RecipientEmail: senderEmail, AmountMinor: 100,
		Currency: "IDR", IdempotencyKey: "transfer-self",
	}
	if _, err := transfers.Prepare(ctx, selfTransfer); !errors.Is(err, ErrTransferToSelf) {
		t.Fatalf("self transfer error=%v, want ErrTransferToSelf", err)
	}

	overLimit := WalletTransferPrepareInput{
		SenderUserID: senderID, RecipientEmail: recipientEmail,
		AmountMinor: MaxTransferAmountMinor + 1, Currency: "IDR", IdempotencyKey: "transfer-over-limit",
	}
	if _, err := transfers.Prepare(ctx, overLimit); !errors.Is(err, ErrTransferAmountLimitExceeded) {
		t.Fatalf("over-limit error=%v, want ErrTransferAmountLimitExceeded", err)
	}

	insufficientIntent := prepareWalletTransferForTest(t, ctx, transfers, senderID, recipientEmail, "transfer-insufficient", 40000)
	if _, err := transfers.Confirm(ctx, WalletTransferConfirmInput{
		SenderUserID: senderID, IntentID: insufficientIntent.ID, ConfirmPassword: "integration-test-password",
	}); !errors.Is(err, ErrTransferInsufficientFunds) {
		t.Fatalf("insufficient transfer error=%v, want ErrTransferInsufficientFunds", err)
	}
}

func TestWalletTransferDailyLimitDatabaseFlow(t *testing.T) {
	db, wallets, authSvc := setupWalletIntegration(t)
	senderID, _ := registerWalletTestUser(t, db, authSvc, "daily-limit-sender")
	_, recipientEmail := registerWalletTestUser(t, db, authSvc, "daily-limit-recipient")

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if _, err := wallets.Credit(ctx, MutationInput{
		UserID: senderID, AmountMinor: DailyTransferLimitMinor + 5_000_000,
		IdempotencyKey: "daily-limit-fixture-credit",
	}); err != nil {
		t.Fatalf("credit sender: %v", err)
	}

	transfers := NewWalletTransferService(db)
	for i := 0; i < 4; i++ {
		intent := prepareWalletTransferForTest(t, ctx, transfers, senderID, recipientEmail,
			fmt.Sprintf("daily-limit-transfer-%d", i), MaxTransferAmountMinor)
		confirmWalletTransferForTest(t, ctx, transfers, senderID, intent)
	}

	fifthIntent := prepareWalletTransferForTest(t, ctx, transfers, senderID, recipientEmail, "daily-limit-transfer-fifth", 1)
	_, err := transfers.Confirm(ctx, WalletTransferConfirmInput{
		SenderUserID: senderID, IntentID: fifthIntent.ID, ConfirmPassword: "integration-test-password",
	})
	if !errors.Is(err, ErrTransferDailyLimitExceeded) {
		t.Fatalf("fifth transfer error=%v, want ErrTransferDailyLimitExceeded", err)
	}

	senderWallet, err := wallets.GetWallet(ctx, senderID)
	if err != nil {
		t.Fatalf("get sender wallet: %v", err)
	}
	if senderWallet.AvailableMinor != 5_000_000 {
		t.Fatalf("daily limit changed sender balance unexpectedly: %+v", senderWallet)
	}
}

func TestWalletTransferConcurrentDailyLimitDatabaseFlow(t *testing.T) {
	db, wallets, authSvc := setupWalletIntegration(t)
	senderID, _ := registerWalletTestUser(t, db, authSvc, "daily-concurrent-sender")

	const concurrentCalls = 10
	recipientEmails := make([]string, concurrentCalls)
	recipientIDs := make([]string, concurrentCalls)
	for i := 0; i < concurrentCalls; i++ {
		recipientIDs[i], recipientEmails[i] = registerWalletTestUser(
			t, db, authSvc, fmt.Sprintf("daily-concurrent-recipient-%d", i),
		)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	if _, err := wallets.Credit(ctx, MutationInput{
		UserID: senderID, AmountMinor: DailyTransferLimitMinor + 10_000_000,
		IdempotencyKey: "daily-concurrent-fixture-credit",
	}); err != nil {
		t.Fatalf("credit sender: %v", err)
	}

	transfers := NewWalletTransferService(db)
	intents := make([]*WalletTransferIntentDTO, concurrentCalls)
	for i := 0; i < concurrentCalls; i++ {
		intents[i] = prepareWalletTransferForTest(t, ctx, transfers, senderID, recipientEmails[i],
			fmt.Sprintf("daily-concurrent-transfer-%d", i), MaxTransferAmountMinor)
	}

	start := make(chan struct{})
	errs := make([]error, concurrentCalls)
	var wg sync.WaitGroup
	for i := 0; i < concurrentCalls; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			callCtx, callCancel := context.WithTimeout(ctx, 90*time.Second)
			defer callCancel()
			_, errs[i] = transfers.Confirm(callCtx, WalletTransferConfirmInput{
				SenderUserID: senderID, IntentID: intents[i].ID,
				ConfirmPassword: "integration-test-password",
			})
		}(i)
	}

	close(start)
	wg.Wait()

	successes := 0
	dailyLimitRejections := 0
	for i, err := range errs {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrTransferDailyLimitExceeded):
			dailyLimitRejections++
		default:
			t.Errorf("concurrent confirmation %d returned unexpected error: %v", i, err)
		}
	}
	if successes != 4 || dailyLimitRejections != concurrentCalls-4 {
		t.Fatalf("concurrent outcomes: successes=%d daily_limit_rejections=%d; want 4 and %d",
			successes, dailyLimitRejections, concurrentCalls-4)
	}

	senderWallet, err := wallets.GetWallet(ctx, senderID)
	if err != nil {
		t.Fatalf("get sender wallet: %v", err)
	}
	if senderWallet.AvailableMinor != 10_000_000 || senderWallet.ReservedMinor != 0 {
		t.Fatalf("unexpected sender balance after concurrent confirmations: %+v", senderWallet)
	}

	var recipientTotal int64
	for i, recipientID := range recipientIDs {
		recipientWallet, err := wallets.GetWallet(ctx, recipientID)
		if err != nil {
			t.Fatalf("get recipient %d wallet: %v", i, err)
		}
		recipientTotal += recipientWallet.AvailableMinor
	}
	if recipientTotal != DailyTransferLimitMinor {
		t.Fatalf("recipients received %d, want exactly %d", recipientTotal, DailyTransferLimitMinor)
	}

	senderLedger, err := wallets.ListTransactions(ctx, senderID, 100, 0)
	if err != nil {
		t.Fatalf("list sender ledger: %v", err)
	}
	if len(senderLedger) != 5 {
		t.Fatalf("sender ledger entries=%d, want 5 (one credit + four transfers)", len(senderLedger))
	}
	reconciled, err := wallets.ReconcileWallet(ctx, senderID)
	if err != nil {
		t.Fatalf("reconcile sender wallet: %v", err)
	}
	if !reconciled.Matches {
		t.Fatalf("sender ledger does not reconcile after concurrency: %+v", reconciled)
	}
}

func TestWalletTransferConcurrentConfirmIsIdempotent(t *testing.T) {
	db, wallets, authSvc := setupWalletIntegration(t)
	senderID, _ := registerWalletTestUser(t, db, authSvc, "confirm-replay-sender")
	recipientID, recipientEmail := registerWalletTestUser(t, db, authSvc, "confirm-replay-recipient")

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	if _, err := wallets.Credit(ctx, MutationInput{
		UserID: senderID, AmountMinor: 100000, IdempotencyKey: "confirm-replay-credit",
	}); err != nil {
		t.Fatalf("credit sender: %v", err)
	}
	transfers := NewWalletTransferService(db)
	intent := prepareWalletTransferForTest(t, ctx, transfers, senderID, recipientEmail, "confirm-replay-intent", 20000)

	const callers = 10
	results := make([]*WalletTransferDTO, callers)
	errs := make([]error, callers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			callCtx, callCancel := context.WithTimeout(ctx, 60*time.Second)
			defer callCancel()
			results[i], errs[i] = transfers.Confirm(callCtx, WalletTransferConfirmInput{
				SenderUserID: senderID, IntentID: intent.ID,
				ConfirmPassword: "integration-test-password",
			})
		}(i)
	}
	close(start)
	wg.Wait()

	var transferID string
	for i := 0; i < callers; i++ {
		if errs[i] != nil {
			t.Fatalf("confirmation caller %d error: %v", i, errs[i])
		}
		if results[i] == nil {
			t.Fatalf("confirmation caller %d returned nil", i)
		}
		if transferID == "" {
			transferID = results[i].ID
		} else if results[i].ID != transferID {
			t.Fatalf("caller %d returned transfer %q, want %q", i, results[i].ID, transferID)
		}
	}

	senderWallet, err := wallets.GetWallet(ctx, senderID)
	if err != nil {
		t.Fatalf("get sender wallet: %v", err)
	}
	recipientWallet, err := wallets.GetWallet(ctx, recipientID)
	if err != nil {
		t.Fatalf("get recipient wallet: %v", err)
	}
	if senderWallet.AvailableMinor != 80000 || recipientWallet.AvailableMinor != 20000 {
		t.Fatalf("duplicate confirmation changed balances: sender=%+v recipient=%+v", senderWallet, recipientWallet)
	}
	senderLedger, err := wallets.ListTransactions(ctx, senderID, 100, 0)
	if err != nil {
		t.Fatalf("list sender ledger: %v", err)
	}
	if len(senderLedger) != 2 {
		t.Fatalf("sender ledger entries=%d, want 2", len(senderLedger))
	}
}

func TestWalletTransferIntentIsOwnerScoped(t *testing.T) {
	db, wallets, authSvc := setupWalletIntegration(t)
	senderID, _ := registerWalletTestUser(t, db, authSvc, "owner-scope-sender")
	otherUserID, _ := registerWalletTestUser(t, db, authSvc, "owner-scope-other")
	recipientID, recipientEmail := registerWalletTestUser(t, db, authSvc, "owner-scope-recipient")

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if _, err := wallets.Credit(ctx, MutationInput{
		UserID: senderID, AmountMinor: 100000, IdempotencyKey: "owner-scope-sender-credit",
	}); err != nil {
		t.Fatalf("credit sender: %v", err)
	}

	transfers := NewWalletTransferService(db)
	intent := prepareWalletTransferForTest(t, ctx, transfers, senderID, recipientEmail, "owner-scope-intent", 25000)
	if _, err := transfers.Confirm(ctx, WalletTransferConfirmInput{
		SenderUserID: otherUserID, IntentID: intent.ID,
		ConfirmPassword: "integration-test-password",
	}); !errors.Is(err, ErrTransferIntentNotFound) {
		t.Fatalf("cross-account confirm error=%v, want ErrTransferIntentNotFound", err)
	}

	senderWallet, err := wallets.GetWallet(ctx, senderID)
	if err != nil {
		t.Fatalf("get sender wallet: %v", err)
	}
	recipientWallet, err := wallets.GetWallet(ctx, recipientID)
	if err != nil {
		t.Fatalf("get recipient wallet: %v", err)
	}
	otherWallet, err := wallets.GetWallet(ctx, otherUserID)
	if err != nil {
		t.Fatalf("get other wallet: %v", err)
	}
	if senderWallet.AvailableMinor != 100000 || recipientWallet.AvailableMinor != 0 || otherWallet.AvailableMinor != 0 {
		t.Fatalf("cross-account confirmation moved funds: sender=%+v recipient=%+v other=%+v",
			senderWallet, recipientWallet, otherWallet)
	}
}

func TestWalletTransferIntentCleanupDatabaseFlow(t *testing.T) {
	db, wallets, authSvc := setupWalletIntegration(t)
	senderID, _ := registerWalletTestUser(t, db, authSvc, "intent-cleanup-sender")
	_, recipientEmail := registerWalletTestUser(t, db, authSvc, "intent-cleanup-recipient")

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if _, err := wallets.Credit(ctx, MutationInput{
		UserID: senderID, AmountMinor: 100000, IdempotencyKey: "intent-cleanup-fixture-credit",
	}); err != nil {
		t.Fatalf("credit sender: %v", err)
	}

	transfers := NewWalletTransferService(db)
	expiredIntent := prepareWalletTransferForTest(t, ctx, transfers, senderID, recipientEmail, "intent-cleanup-expired", 1000)
	pendingIntent := prepareWalletTransferForTest(t, ctx, transfers, senderID, recipientEmail, "intent-cleanup-pending", 1000)
	completedIntent := prepareWalletTransferForTest(t, ctx, transfers, senderID, recipientEmail, "intent-cleanup-completed", 1000)
	recentIntent := prepareWalletTransferForTest(t, ctx, transfers, senderID, recipientEmail, "intent-cleanup-recent", 1000)
	confirmWalletTransferForTest(t, ctx, transfers, senderID, completedIntent)

	if _, err := db.Exec(ctx, `
UPDATE wallet_transfer_intents
SET status = 'expired', expires_at = NOW() - INTERVAL '31 days'
WHERE id = $1::uuid`, expiredIntent.ID); err != nil {
		t.Fatalf("age expired intent fixture: %v", err)
	}
	if _, err := db.Exec(ctx, `
UPDATE wallet_transfer_intents
SET expires_at = NOW() - INTERVAL '31 days'
WHERE id = $1::uuid`, pendingIntent.ID); err != nil {
		t.Fatalf("age pending intent fixture: %v", err)
	}
	if _, err := db.Exec(ctx, `
UPDATE wallet_transfer_intents
SET expires_at = NOW() - INTERVAL '31 days'
WHERE id = $1::uuid`, completedIntent.ID); err != nil {
		t.Fatalf("age completed intent fixture: %v", err)
	}

	maintenance := NewWalletTransferMaintenanceService(db)
	if _, err := maintenance.CleanupExpiredIntents(ctx, 0); !errors.Is(err, ErrTransferIntentCleanupBatchInvalid) {
		t.Fatalf("zero cleanup batch error=%v, want ErrTransferIntentCleanupBatchInvalid", err)
	}
	if _, err := maintenance.CleanupExpiredIntents(ctx, MaxTransferIntentCleanupBatch+1); !errors.Is(err, ErrTransferIntentCleanupBatchInvalid) {
		t.Fatalf("oversized cleanup batch error=%v, want ErrTransferIntentCleanupBatchInvalid", err)
	}

	deleted, err := maintenance.CleanupExpiredIntents(ctx, 1)
	if err != nil || deleted != 1 {
		t.Fatalf("first cleanup deleted=%d error=%v, want one row", deleted, err)
	}
	deleted, err = maintenance.CleanupExpiredIntents(ctx, 10)
	if err != nil || deleted != 1 {
		t.Fatalf("second cleanup deleted=%d error=%v, want one row", deleted, err)
	}
	deleted, err = maintenance.CleanupExpiredIntents(ctx, 10)
	if err != nil || deleted != 0 {
		t.Fatalf("final cleanup deleted=%d error=%v, want zero rows", deleted, err)
	}

	var oldIntentCount int
	if err := db.QueryRow(ctx, `
SELECT COUNT(*)
FROM wallet_transfer_intents
WHERE id IN ($1::uuid, $2::uuid)`, expiredIntent.ID, pendingIntent.ID).Scan(&oldIntentCount); err != nil {
		t.Fatalf("count old intents: %v", err)
	}
	if oldIntentCount != 0 {
		t.Fatalf("old expired intents remaining=%d, want 0", oldIntentCount)
	}

	var retainedCount int
	if err := db.QueryRow(ctx, `
SELECT COUNT(*)
FROM wallet_transfer_intents
WHERE id IN ($1::uuid, $2::uuid)
  AND ((id = $1::uuid AND status = 'completed' AND transfer_id IS NOT NULL)
       OR (id = $2::uuid AND status = 'pending' AND expires_at > NOW()))`,
		completedIntent.ID, recentIntent.ID,
	).Scan(&retainedCount); err != nil {
		t.Fatalf("count retained intents: %v", err)
	}
	if retainedCount != 2 {
		t.Fatalf("retained completed/recent intents=%d, want 2", retainedCount)
	}
}

func TestWalletTransferExpiredIntentCannotBeConfirmed(t *testing.T) {
	db, wallets, authSvc := setupWalletIntegration(t)
	senderID, _ := registerWalletTestUser(t, db, authSvc, "expired-intent-sender")
	_, recipientEmail := registerWalletTestUser(t, db, authSvc, "expired-intent-recipient")

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if _, err := wallets.Credit(ctx, MutationInput{
		UserID: senderID, AmountMinor: 100000, IdempotencyKey: "expired-intent-credit",
	}); err != nil {
		t.Fatalf("credit sender: %v", err)
	}
	transfers := NewWalletTransferService(db)
	intent := prepareWalletTransferForTest(t, ctx, transfers, senderID, recipientEmail, "expired-intent-key", 20000)

	if _, err := db.Exec(ctx, `
UPDATE wallet_transfer_intents
SET expires_at = NOW() - INTERVAL '1 second'
WHERE id = $1::uuid`, intent.ID); err != nil {
		t.Fatalf("expire transfer intent fixture: %v", err)
	}

	if _, err := transfers.Confirm(ctx, WalletTransferConfirmInput{
		SenderUserID: senderID, IntentID: intent.ID, ConfirmPassword: "integration-test-password",
	}); !errors.Is(err, ErrTransferIntentExpired) {
		t.Fatalf("expired confirmation error=%v, want ErrTransferIntentExpired", err)
	}

	senderWallet, err := wallets.GetWallet(ctx, senderID)
	if err != nil {
		t.Fatalf("get sender wallet: %v", err)
	}
	if senderWallet.AvailableMinor != 100000 {
		t.Fatalf("expired intent changed sender balance: %+v", senderWallet)
	}
}
