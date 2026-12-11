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

var paymentHandlerAuthConfig = config.AuthConfig{
	JWTSecret:   "payment-handler-test-secret-0123456789abcdef",
	JWTIssuer:   "podlab",
	JWTAudience: "podlab-api",
}

type fakePaymentService struct {
	createdInput service.CreatePaymentInput
	created      *service.PaymentDTO
	createErr    error
	gotPaymentID string
	gotUserID    string
	getPayment   *service.PaymentDTO
	getErr       error
	completeID   string
	completeUser string
	completeErr  error
}

func (f *fakePaymentService) CreatePayment(_ context.Context, in service.CreatePaymentInput) (*service.PaymentDTO, error) {
	f.createdInput = in
	return f.created, f.createErr
}

func (f *fakePaymentService) GetPayment(_ context.Context, paymentID, userID string) (*service.PaymentDTO, error) {
	f.gotPaymentID = paymentID
	f.gotUserID = userID
	return f.getPayment, f.getErr
}

func (f *fakePaymentService) ProcessCompletionEvent(context.Context, service.PaymentEventInput) error {
	return errors.New("not used by payment HTTP handler")
}

func (f *fakePaymentService) CompleteMockPayment(_ context.Context, paymentID, userID string) error {
	f.completeID = paymentID
	f.completeUser = userID
	return f.completeErr
}

func newPaymentHandlerRouter(h *PaymentHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/payments", middleware.AuthMiddleware(paymentHandlerAuthConfig), h.Create)
	r.GET("/payments/:id", middleware.AuthMiddleware(paymentHandlerAuthConfig), h.Get)
	r.POST("/dev/mock-payments/:id/complete", middleware.AuthMiddleware(paymentHandlerAuthConfig), h.CompleteMock)
	return r
}

func paymentHandlerToken(t *testing.T) string {
	t.Helper()
	token, err := auth.GenerateAccessToken(
		"payment-owner",
		paymentHandlerAuthConfig.JWTIssuer,
		paymentHandlerAuthConfig.JWTAudience,
		[]byte(paymentHandlerAuthConfig.JWTSecret),
		time.Minute,
	)
	if err != nil {
		t.Fatalf("GenerateAccessToken: %v", err)
	}
	return token
}

func TestPaymentCreateUsesAuthenticatedUserAndIdempotencyHeader(t *testing.T) {
	fake := &fakePaymentService{
		created: &service.PaymentDTO{
			ID:            "payment-1",
			UserID:        "payment-owner",
			AmountMinor:   25000,
			Currency:      "IDR",
			PaymentMethod: "QRIS",
			Status:        service.PaymentStatusPending,
		},
	}
	r := newPaymentHandlerRouter(NewPaymentHandler(fake))
	body := `{"amount_minor":25000,"currency":"IDR","payment_method":"QRIS"}`
	req := httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "topup-001")
	req.Header.Set("Authorization", "Bearer "+paymentHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status=%d, want %d: %s", w.Code, http.StatusCreated, w.Body.String())
	}
	if fake.createdInput.UserID != "payment-owner" {
		t.Fatalf("service user ID=%q, want authenticated user", fake.createdInput.UserID)
	}
	if fake.createdInput.IdempotencyKey != "topup-001" {
		t.Fatalf("idempotency key=%q", fake.createdInput.IdempotencyKey)
	}
	if fake.createdInput.AmountMinor != 25000 || fake.createdInput.Currency != "IDR" || fake.createdInput.PaymentMethod != "QRIS" {
		t.Fatalf("unexpected payment input: %+v", fake.createdInput)
	}
	if strings.Contains(w.Body.String(), "attacker") || strings.Contains(w.Body.String(), "other") {
		t.Fatalf("client-supplied owner fields leaked into response: %s", w.Body.String())
	}
}

func TestPaymentCreateRequiresAuthenticationAndIdempotencyKey(t *testing.T) {
	t.Run("authentication", func(t *testing.T) {
		fake := &fakePaymentService{}
		r := newPaymentHandlerRouter(NewPaymentHandler(fake))
		req := httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(`{"amount_minor":100}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "key-1")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status=%d, want %d", w.Code, http.StatusUnauthorized)
		}
		if fake.createdInput.UserID != "" {
			t.Fatal("service called without authentication")
		}
	})

	t.Run("missing idempotency key", func(t *testing.T) {
		fake := &fakePaymentService{}
		r := newPaymentHandlerRouter(NewPaymentHandler(fake))
		req := httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(`{"amount_minor":100}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+paymentHandlerToken(t))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status=%d, want %d", w.Code, http.StatusBadRequest)
		}
		if fake.createdInput.UserID != "" {
			t.Fatal("service called without idempotency key")
		}
	})
}

func TestPaymentCreateMapsIdempotencyConflict(t *testing.T) {
	fake := &fakePaymentService{createErr: service.ErrPaymentIdempotencyConflict}
	r := newPaymentHandlerRouter(NewPaymentHandler(fake))
	req := httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(`{"amount_minor":100}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "same-key")
	req.Header.Set("Authorization", "Bearer "+paymentHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusConflict {
		t.Fatalf("status=%d, want %d: %s", w.Code, http.StatusConflict, w.Body.String())
	}
}

func TestPaymentGetUsesAuthenticatedOwner(t *testing.T) {
	fake := &fakePaymentService{getPayment: &service.PaymentDTO{ID: "123e4567-e89b-12d3-a456-426614174000", UserID: "payment-owner"}}
	r := newPaymentHandlerRouter(NewPaymentHandler(fake))
	req := httptest.NewRequest(http.MethodGet, "/payments/123e4567-e89b-12d3-a456-426614174000?user_id=attacker", nil)
	req.Header.Set("Authorization", "Bearer "+paymentHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, want %d: %s", w.Code, http.StatusOK, w.Body.String())
	}
	if fake.gotPaymentID != "123e4567-e89b-12d3-a456-426614174000" || fake.gotUserID != "payment-owner" {
		t.Fatalf("service arguments payment=%q user=%q", fake.gotPaymentID, fake.gotUserID)
	}
}

func TestPaymentGetMapsInvalidIDToBadRequest(t *testing.T) {
	fake := &fakePaymentService{getErr: service.ErrPaymentInvalidID}
	r := newPaymentHandlerRouter(NewPaymentHandler(fake))
	req := httptest.NewRequest(http.MethodGet, "/payments/not-a-uuid", nil)
	req.Header.Set("Authorization", "Bearer "+paymentHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want %d: %s", w.Code, http.StatusBadRequest, w.Body.String())
	}
}

func TestPaymentGetHidesOwnershipMismatch(t *testing.T) {
	fake := &fakePaymentService{getErr: service.ErrPaymentOwnershipMismatch}
	r := newPaymentHandlerRouter(NewPaymentHandler(fake))
	req := httptest.NewRequest(http.MethodGet, "/payments/123e4567-e89b-12d3-a456-426614174000", nil)
	req.Header.Set("Authorization", "Bearer "+paymentHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusNotFound)
	}
}

func TestCompleteMockPaymentUsesAuthenticatedOwner(t *testing.T) {
	fake := &fakePaymentService{}
	r := newPaymentHandlerRouter(NewPaymentHandler(fake))
	req := httptest.NewRequest(http.MethodPost, "/dev/mock-payments/123e4567-e89b-12d3-a456-426614174000/complete", nil)
	req.Header.Set("Authorization", "Bearer "+paymentHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, want %d: %s", w.Code, http.StatusOK, w.Body.String())
	}
	if fake.completeID != "123e4567-e89b-12d3-a456-426614174000" || fake.completeUser != "payment-owner" {
		t.Fatalf("complete service arguments payment=%q user=%q", fake.completeID, fake.completeUser)
	}
}

func TestCompleteMockPaymentMapsInvalidIDToBadRequest(t *testing.T) {
	fake := &fakePaymentService{completeErr: service.ErrPaymentInvalidID}
	r := newPaymentHandlerRouter(NewPaymentHandler(fake))
	req := httptest.NewRequest(http.MethodPost, "/dev/mock-payments/not-a-uuid/complete", nil)
	req.Header.Set("Authorization", "Bearer "+paymentHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want %d: %s", w.Code, http.StatusBadRequest, w.Body.String())
	}
}

func TestCompleteMockPaymentMapsDisabledToNotFound(t *testing.T) {
	fake := &fakePaymentService{completeErr: service.ErrPaymentMockCompletionDisabled}
	r := newPaymentHandlerRouter(NewPaymentHandler(fake))
	req := httptest.NewRequest(http.MethodPost, "/dev/mock-payments/123e4567-e89b-12d3-a456-426614174000/complete", nil)
	req.Header.Set("Authorization", "Bearer "+paymentHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusNotFound)
	}
}

func TestPaymentCreateRejectsOversizedAndUnknownFields(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "oversized", body: `{"amount_minor":100,"padding":"` + strings.Repeat("a", maxAPIRequestBytes) + `"}`},
		{name: "unknown owner field", body: `{"amount_minor":100,"user_id":"attacker"}`},
		{name: "multiple JSON values", body: `{"amount_minor":100} {}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakePaymentService{}
			r := newPaymentHandlerRouter(NewPaymentHandler(fake))
			req := httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", "strict-json-test")
			req.Header.Set("Authorization", "Bearer "+paymentHandlerToken(t))
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status=%d, want %d: %s", w.Code, http.StatusBadRequest, w.Body.String())
			}
			if fake.createdInput.UserID != "" {
				t.Fatal("payment service must not be called for invalid JSON")
			}
		})
	}
}
