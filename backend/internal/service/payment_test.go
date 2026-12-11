package service

import (
	"context"
	"errors"
	"testing"
)

func TestValidatePaymentID(t *testing.T) {
	if err := validatePaymentID("123e4567-e89b-12d3-a456-426614174000"); err != nil {
		t.Fatalf("valid UUID rejected: %v", err)
	}

	invalid := []string{
		"",
		"payment-1",
		"123e4567e89b12d3a456426614174000",
		"123e4567-e89b-12d3-a456-42661417400g",
		"123e4567-e89b-12d3-a456-42661417400",
	}
	for _, id := range invalid {
		if err := validatePaymentID(id); !errors.Is(err, ErrPaymentInvalidID) {
			t.Errorf("validatePaymentID(%q) error = %v, want ErrPaymentInvalidID", id, err)
		}
	}
}

func TestPaymentServiceRejectsMalformedIDBeforeDatabaseAccess(t *testing.T) {
	svc := &paymentService{}

	if _, err := svc.GetPayment(context.Background(), "not-a-uuid", "user-1"); !errors.Is(err, ErrPaymentInvalidID) {
		t.Fatalf("GetPayment() error = %v, want ErrPaymentInvalidID", err)
	}
	if err := svc.CompleteMockPayment(context.Background(), "not-a-uuid", "user-1"); !errors.Is(err, ErrPaymentInvalidID) {
		t.Fatalf("CompleteMockPayment() error = %v, want ErrPaymentInvalidID", err)
	}
}

func TestValidatePaymentAmount(t *testing.T) {
	if err := validatePaymentAmount(1); err != nil {
		t.Fatalf("positive amount rejected: %v", err)
	}
	for _, amount := range []int64{0, -1, -100} {
		if err := validatePaymentAmount(amount); !errors.Is(err, ErrPaymentInvalidAmount) {
			t.Errorf("validatePaymentAmount(%d) error = %v, want ErrPaymentInvalidAmount", amount, err)
		}
	}
}

func TestNormalizePaymentCurrency(t *testing.T) {
	for _, input := range []string{"", "IDR", "idr", " idr "} {
		got, err := normalizePaymentCurrency(input)
		if err != nil || got != paymentDefaultCurrency {
			t.Errorf("normalizePaymentCurrency(%q) = %q, %v; want IDR, nil", input, got, err)
		}
	}
	for _, input := range []string{"USD", "EUR", "ID", "IDR1"} {
		if _, err := normalizePaymentCurrency(input); !errors.Is(err, ErrPaymentInvalidCurrency) {
			t.Errorf("normalizePaymentCurrency(%q) error = %v, want ErrPaymentInvalidCurrency", input, err)
		}
	}
}

func TestValidatePaymentMethod(t *testing.T) {
	for _, input := range []string{"QRIS", "qris", " QRIS "} {
		if err := validatePaymentMethod(input); err != nil {
			t.Errorf("validatePaymentMethod(%q) rejected valid method: %v", input, err)
		}
	}
	for _, input := range []string{"", "VA", "CREDIT_CARD"} {
		if err := validatePaymentMethod(input); !errors.Is(err, ErrPaymentInvalidPaymentMethod) {
			t.Errorf("validatePaymentMethod(%q) error = %v, want ErrPaymentInvalidPaymentMethod", input, err)
		}
	}
}

func TestValidatePaymentIdempotencyKey(t *testing.T) {
	if err := validatePaymentIdempotencyKey("payment-request-1"); err != nil {
		t.Fatalf("valid idempotency key rejected: %v", err)
	}
	for _, key := range []string{"", "   ", string(make([]byte, paymentMaxIdempotencyKeyLength+1))} {
		if err := validatePaymentIdempotencyKey(key); !errors.Is(err, ErrPaymentInvalidIdempotencyKey) {
			t.Errorf("validatePaymentIdempotencyKey(%q) error = %v, want ErrPaymentInvalidIdempotencyKey", key, err)
		}
	}
}

func TestPaymentRequestHashStableAndSensitive(t *testing.T) {
	base := paymentRequestHash("user-1", "wallet-1", 10000, "IDR", "QRIS")
	again := paymentRequestHash("user-1", "wallet-1", 10000, "IDR", "QRIS")
	if base != again {
		t.Fatalf("hash is not stable: %q != %q", base, again)
	}
	if len(base) != 64 {
		t.Fatalf("hash length = %d, want 64", len(base))
	}

	changed := []string{
		paymentRequestHash("user-2", "wallet-1", 10000, "IDR", "QRIS"),
		paymentRequestHash("user-1", "wallet-2", 10000, "IDR", "QRIS"),
		paymentRequestHash("user-1", "wallet-1", 10001, "IDR", "QRIS"),
		paymentRequestHash("user-1", "wallet-1", 10000, "USD", "QRIS"),
		paymentRequestHash("user-1", "wallet-1", 10000, "IDR", "VA"),
	}
	for i, hash := range changed {
		if hash == base {
			t.Errorf("changed input %d produced the same request hash", i)
		}
	}
}

func TestEventPayloadHashStableAndSensitive(t *testing.T) {
	base := eventPayloadHash("mock", "event-1", EventTypeCompleted, "order-1", "MOCK-order-1", 10000, "IDR")
	again := eventPayloadHash("mock", "event-1", EventTypeCompleted, "order-1", "MOCK-order-1", 10000, "IDR")
	if base != again {
		t.Fatalf("event hash is not stable: %q != %q", base, again)
	}
	if len(base) != 64 {
		t.Fatalf("event hash length = %d, want 64", len(base))
	}

	changed := []string{
		eventPayloadHash("mock", "event-2", EventTypeCompleted, "order-1", "MOCK-order-1", 10000, "IDR"),
		eventPayloadHash("mock", "event-1", EventTypeFailed, "order-1", "MOCK-order-1", 10000, "IDR"),
		eventPayloadHash("mock", "event-1", EventTypeCompleted, "order-2", "MOCK-order-1", 10000, "IDR"),
		eventPayloadHash("mock", "event-1", EventTypeCompleted, "order-1", "MOCK-other", 10000, "IDR"),
		eventPayloadHash("mock", "event-1", EventTypeCompleted, "order-1", "MOCK-order-1", 10001, "IDR"),
		eventPayloadHash("mock", "event-1", EventTypeCompleted, "order-1", "MOCK-order-1", 10000, "USD"),
	}
	for i, hash := range changed {
		if hash == base {
			t.Errorf("changed event input %d produced the same payload hash", i)
		}
	}
}

func TestMockPaymentProviderReturnsClearlyFakeValues(t *testing.T) {
	provider := NewMockPaymentProvider()
	out, err := provider.CreatePayment(context.Background(), ProviderCreateInput{
		OrderID: "ord-test-123",
	})
	if err != nil {
		t.Fatalf("CreatePayment() error = %v", err)
	}
	if out == nil {
		t.Fatal("CreatePayment() returned nil output")
	}
	if out.ProviderPaymentID != "MOCK-ord-test-123" {
		t.Errorf("provider payment ID = %q", out.ProviderPaymentID)
	}
	if out.CheckoutURL != "mock://pay/ord-test-123" {
		t.Errorf("checkout URL = %q", out.CheckoutURL)
	}
	if out.PaymentCode != "MOCK-CODE-ord-test-123" {
		t.Errorf("payment code = %q", out.PaymentCode)
	}
	if out.Status != PaymentStatusPending {
		t.Errorf("status = %q, want pending", out.Status)
	}
}

func TestValidatePaymentEventInput(t *testing.T) {
	valid := PaymentEventInput{
		Provider:          "mock",
		EventKey:          "event-1",
		EventType:         EventTypeCompleted,
		OrderID:           "order-1",
		ProviderPaymentID: "MOCK-order-1",
		AmountMinor:       100,
		Currency:          "IDR",
	}
	if err := validatePaymentEventInput(valid); err != nil {
		t.Fatalf("valid event rejected: %v", err)
	}

	invalid := []PaymentEventInput{
		{EventKey: "event-1", EventType: EventTypeCompleted, OrderID: "order-1", ProviderPaymentID: "MOCK-1", AmountMinor: 1, Currency: "IDR"},
		{Provider: "mock", EventType: EventTypeCompleted, OrderID: "order-1", ProviderPaymentID: "MOCK-1", AmountMinor: 1, Currency: "IDR"},
		{Provider: "mock", EventKey: "event-1", EventType: EventTypeCompleted, ProviderPaymentID: "MOCK-1", AmountMinor: 1, Currency: "IDR"},
		{Provider: "mock", EventKey: "event-1", EventType: EventTypeCompleted, OrderID: "order-1", AmountMinor: 1, Currency: "IDR"},
		{Provider: "mock", EventKey: "event-1", EventType: EventTypeCompleted, OrderID: "order-1", ProviderPaymentID: "MOCK-1", AmountMinor: 0, Currency: "IDR"},
		{Provider: "sumopod", EventKey: "event-1", EventType: EventTypeCompleted, OrderID: "order-1", ProviderPaymentID: "provider-1", AmountMinor: 1, Currency: "IDR"},
	}
	for i, input := range invalid {
		if err := validatePaymentEventInput(input); !errors.Is(err, ErrPaymentInvalidEvent) {
			t.Errorf("invalid event %d error = %v, want ErrPaymentInvalidEvent", i, err)
		}
	}

	invalidType := valid
	invalidType.EventType = "payment.refunded"
	if err := validatePaymentEventInput(invalidType); !errors.Is(err, ErrPaymentInvalidEventType) {
		t.Errorf("invalid event type error = %v, want ErrPaymentInvalidEventType", err)
	}

	invalidCurrency := valid
	invalidCurrency.Currency = "USD"
	if err := validatePaymentEventInput(invalidCurrency); !errors.Is(err, ErrPaymentInvalidCurrency) {
		t.Errorf("invalid currency error = %v, want ErrPaymentInvalidCurrency", err)
	}
}
