package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"podlab/internal/auth"
	"podlab/internal/config"
	"podlab/internal/middleware"
	"podlab/internal/service"
)

var walletTransferHandlerAuthConfig = config.AuthConfig{
	JWTSecret:   "wallet-transfer-handler-test-secret-0123456789",
	JWTIssuer:   "podlab",
	JWTAudience: "podlab-api",
}

type fakeWalletTransferService struct {
	prepareInput service.WalletTransferPrepareInput
	confirmInput service.WalletTransferConfirmInput
	intent       *service.WalletTransferIntentDTO
	transfer     *service.WalletTransferDTO
	prepareErr   error
	confirmErr   error
}

func (f *fakeWalletTransferService) Prepare(_ context.Context, in service.WalletTransferPrepareInput) (*service.WalletTransferIntentDTO, error) {
	f.prepareInput = in
	return f.intent, f.prepareErr
}

func (f *fakeWalletTransferService) Confirm(_ context.Context, in service.WalletTransferConfirmInput) (*service.WalletTransferDTO, error) {
	f.confirmInput = in
	return f.transfer, f.confirmErr
}

func walletTransferHandlerToken(t *testing.T) string {
	t.Helper()
	token, err := auth.GenerateAccessToken(
		"wallet-transfer-owner",
		walletTransferHandlerAuthConfig.JWTIssuer,
		walletTransferHandlerAuthConfig.JWTAudience,
		[]byte(walletTransferHandlerAuthConfig.JWTSecret),
		time.Minute,
	)
	if err != nil {
		t.Fatalf("GenerateAccessToken: %v", err)
	}
	return token
}

func newWalletTransferHandlerRouter(h *WalletTransferHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	authMiddleware := middleware.AuthMiddleware(walletTransferHandlerAuthConfig)
	r.POST("/wallet/transfers/prepare", authMiddleware, h.Prepare)
	r.POST("/wallet/transfers/:id/confirm", authMiddleware, h.Confirm)
	return r
}

func TestWalletTransferPrepareUsesAuthenticatedOwner(t *testing.T) {
	fake := &fakeWalletTransferService{
		intent: &service.WalletTransferIntentDTO{
			ID:            "123e4567-e89b-12d3-a456-426614174000",
			RecipientName: "Recipient", RecipientEmail: "recipient@example.com",
			AmountMinor: 25000, Currency: "IDR", Status: "pending",
			ExpiresAt: time.Now().Add(5 * time.Minute),
		},
	}
	r := newWalletTransferHandlerRouter(NewWalletTransferHandler(fake))
	req := httptest.NewRequest(http.MethodPost, "/wallet/transfers/prepare", strings.NewReader(
		`{"recipient_email":"recipient@example.com","amount_minor":25000,"currency":"IDR","note":"hello"}`,
	))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "transfer-key-1")
	req.Header.Set("Authorization", "Bearer "+walletTransferHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status=%d, want %d: %s", w.Code, http.StatusCreated, w.Body.String())
	}
	if fake.prepareInput.SenderUserID != "wallet-transfer-owner" {
		t.Fatalf("sender user ID=%q, want authenticated user", fake.prepareInput.SenderUserID)
	}
	if fake.prepareInput.RecipientEmail != "recipient@example.com" || fake.prepareInput.AmountMinor != 25000 ||
		fake.prepareInput.Currency != "IDR" || fake.prepareInput.Note != "hello" ||
		fake.prepareInput.IdempotencyKey != "transfer-key-1" {
		t.Fatalf("unexpected prepare input: %+v", fake.prepareInput)
	}
	if !strings.Contains(w.Body.String(), "recipient@example.com") {
		t.Fatalf("preview response omitted recipient email: %s", w.Body.String())
	}
}

func TestWalletTransferConfirmUsesAuthenticatedOwner(t *testing.T) {
	fake := &fakeWalletTransferService{
		transfer: &service.WalletTransferDTO{
			ID: "transfer-1", RecipientName: "Recipient", RecipientEmail: "recipient@example.com",
			AmountMinor: 25000, Currency: "IDR", Status: "completed",
		},
	}
	r := newWalletTransferHandlerRouter(NewWalletTransferHandler(fake))
	req := httptest.NewRequest(http.MethodPost,
		"/wallet/transfers/123e4567-e89b-12d3-a456-426614174000/confirm",
		strings.NewReader(`{"confirm_password":"sample-test-pass-12345"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+walletTransferHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, want %d: %s", w.Code, http.StatusOK, w.Body.String())
	}
	if fake.confirmInput.SenderUserID != "wallet-transfer-owner" ||
		fake.confirmInput.IntentID != "123e4567-e89b-12d3-a456-426614174000" ||
		fake.confirmInput.ConfirmPassword != "sample-test-pass-12345" {
		t.Fatalf("unexpected confirmation input: %+v", fake.confirmInput)
	}
}

func TestWalletTransferHandlersRequireAuthentication(t *testing.T) {
	fake := &fakeWalletTransferService{}
	r := newWalletTransferHandlerRouter(NewWalletTransferHandler(fake))
	for _, path := range []string{
		"/wallet/transfers/prepare",
		"/wallet/transfers/123e4567-e89b-12d3-a456-426614174000/confirm",
	} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s status=%d, want %d", path, w.Code, http.StatusUnauthorized)
		}
	}
	if fake.prepareInput.SenderUserID != "" || fake.confirmInput.SenderUserID != "" {
		t.Fatal("service called without authentication")
	}
}

func TestWalletTransferPrepareRequiresIdempotencyKey(t *testing.T) {
	fake := &fakeWalletTransferService{}
	r := newWalletTransferHandlerRouter(NewWalletTransferHandler(fake))
	req := httptest.NewRequest(http.MethodPost, "/wallet/transfers/prepare", strings.NewReader(
		`{"recipient_email":"recipient@example.com","amount_minor":100}`,
	))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+walletTransferHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusBadRequest)
	}
	if fake.prepareInput.SenderUserID != "" {
		t.Fatal("service called without idempotency key")
	}
}

func TestWalletTransferHandlersMapBusinessErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"recipient missing", service.ErrTransferRecipientNotFound, http.StatusNotFound},
		{"insufficient funds", service.ErrTransferInsufficientFunds, http.StatusConflict},
		{"self transfer", service.ErrTransferToSelf, http.StatusBadRequest},
		{"idempotency conflict", service.ErrTransferIdempotencyConflict, http.StatusConflict},
		{"password confirmation", service.ErrTransferConfirmationFailed, http.StatusUnauthorized},
		{"per-transfer limit", service.ErrTransferAmountLimitExceeded, http.StatusBadRequest},
		{"daily limit", service.ErrTransferDailyLimitExceeded, http.StatusConflict},
		{"intent expired", service.ErrTransferIntentExpired, http.StatusGone},
		{"intent missing", service.ErrTransferIntentNotFound, http.StatusNotFound},
		{"internal error", errors.New("database unavailable"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeWalletTransferService{prepareErr: tc.err}
			r := newWalletTransferHandlerRouter(NewWalletTransferHandler(fake))
			req := httptest.NewRequest(http.MethodPost, "/wallet/transfers/prepare", strings.NewReader(
				`{"recipient_email":"recipient@example.com","amount_minor":100}`,
			))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", "transfer-key-1")
			req.Header.Set("Authorization", "Bearer "+walletTransferHandlerToken(t))
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("status=%d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
			if tc.name == "internal error" && strings.Contains(w.Body.String(), "database unavailable") {
				t.Fatalf("internal error leaked: %s", w.Body.String())
			}
		})
	}
}
