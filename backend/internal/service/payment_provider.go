package service

import "context"

// PaymentProvider is the interface for creating payments with external providers.
type PaymentProvider interface {
	CreatePayment(ctx context.Context, in ProviderCreateInput) (*CreatePaymentOutput, error)
}

// ProviderCreateInput is the normalized input for creating a payment with a provider.
type ProviderCreateInput struct {
	UserID         string
	WalletID       string
	OrderID        string
	AmountMinor    int64
	Currency       string
	PaymentMethod  string
	IdempotencyKey string
	RequestHash    string
}

// CreatePaymentOutput is the result from a payment provider.
type CreatePaymentOutput struct {
	ProviderPaymentID string
	CheckoutURL       string
	PaymentCode       string
	Status            string
}

// NewMockPaymentProvider returns a deterministic local mock payment provider.
// It never makes network calls. All returned identifiers are clearly marked MOCK.
func NewMockPaymentProvider() PaymentProvider {
	return &mockPaymentProvider{}
}

type mockPaymentProvider struct{}

func (m *mockPaymentProvider) CreatePayment(ctx context.Context, in ProviderCreateInput) (*CreatePaymentOutput, error) {
	// Deterministic mock provider: generates a mock provider payment ID,
	// checkout URL, and payment code without any network call.
	// All identifiers are clearly fake and cannot represent real payments.
	return &CreatePaymentOutput{
		ProviderPaymentID: "MOCK-" + in.OrderID,
		CheckoutURL:       "mock://pay/" + in.OrderID,
		PaymentCode:       "MOCK-CODE-" + in.OrderID,
		Status:            "pending",
	}, nil
}
