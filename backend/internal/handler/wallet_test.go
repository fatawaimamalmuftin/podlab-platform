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

var walletHandlerAuthConfig = config.AuthConfig{
	JWTSecret:   "wallet-handler-test-secret-0123456789abcdef",
	JWTIssuer:   "podlab",
	JWTAudience: "podlab-api",
}

type fakeWalletService struct {
	wallet    *service.WalletDTO
	entries   []*service.LedgerEntryDTO
	getErr    error
	listErr   error
	gotUserID string
	gotLimit  int
	gotOffset int
}

func (f *fakeWalletService) GetWallet(ctx context.Context, userID string) (*service.WalletDTO, error) {
	f.gotUserID = userID
	return f.wallet, f.getErr
}

func (f *fakeWalletService) ListTransactions(ctx context.Context, userID string, limit, offset int) ([]*service.LedgerEntryDTO, error) {
	f.gotUserID = userID
	f.gotLimit = limit
	f.gotOffset = offset
	return f.entries, f.listErr
}

func (f *fakeWalletService) Credit(context.Context, service.MutationInput) (*service.MutationResult, error) {
	return nil, errors.New("not used by read-only handler")
}
func (f *fakeWalletService) Debit(context.Context, service.MutationInput) (*service.MutationResult, error) {
	return nil, errors.New("not used by read-only handler")
}
func (f *fakeWalletService) Reserve(context.Context, service.MutationInput) (*service.MutationResult, error) {
	return nil, errors.New("not used by read-only handler")
}
func (f *fakeWalletService) CaptureReservation(context.Context, service.ReservationMutationInput) (*service.MutationResult, error) {
	return nil, errors.New("not used by read-only handler")
}
func (f *fakeWalletService) ReleaseReservation(context.Context, service.ReservationMutationInput) (*service.MutationResult, error) {
	return nil, errors.New("not used by read-only handler")
}
func (f *fakeWalletService) ReconcileWallet(context.Context, string) (*service.ReconcileResult, error) {
	return nil, errors.New("not used by read-only handler")
}

func newWalletHandlerRouter(h *WalletHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/wallet", middleware.AuthMiddleware(walletHandlerAuthConfig), h.Get)
	r.GET("/wallet/transactions", middleware.AuthMiddleware(walletHandlerAuthConfig), h.Transactions)
	return r
}

func walletHandlerToken(t *testing.T) string {
	t.Helper()
	token, err := auth.GenerateAccessToken(
		"user-owner",
		walletHandlerAuthConfig.JWTIssuer,
		walletHandlerAuthConfig.JWTAudience,
		[]byte(walletHandlerAuthConfig.JWTSecret),
		time.Minute,
	)
	if err != nil {
		t.Fatalf("GenerateAccessToken: %v", err)
	}
	return token
}

func TestWalletGetUsesAuthenticatedUser(t *testing.T) {
	fake := &fakeWalletService{
		wallet: &service.WalletDTO{
			ID:             "wallet-owner",
			UserID:         "user-owner",
			Currency:       "IDR",
			AvailableMinor: 125000,
		},
	}
	r := newWalletHandlerRouter(NewWalletHandler(fake))
	req := httptest.NewRequest(http.MethodGet, "/wallet?user_id=somebody-else", nil)
	req.Header.Set("Authorization", "Bearer "+walletHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, want %d: %s", w.Code, http.StatusOK, w.Body.String())
	}
	if fake.gotUserID != "user-owner" {
		t.Fatalf("service user ID=%q, want authenticated user", fake.gotUserID)
	}
}

func TestWalletTransactionsUsesAuthenticatedUserAndPagination(t *testing.T) {
	fake := &fakeWalletService{
		entries: []*service.LedgerEntryDTO{
			{
				ID:             "entry-1",
				Operation:      service.OperationCredit,
				AmountMinor:    100,
				IdempotencyKey: "internal-idempotency-key",
				RequestHash:    "internal-request-hash",
				CreatedAt:      time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC),
			},
		},
	}
	r := newWalletHandlerRouter(NewWalletHandler(fake))
	req := httptest.NewRequest(http.MethodGet, "/wallet/transactions?limit=25&offset=10&user_id=somebody-else", nil)
	req.Header.Set("Authorization", "Bearer "+walletHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, want %d: %s", w.Code, http.StatusOK, w.Body.String())
	}
	if fake.gotUserID != "user-owner" || fake.gotLimit != 25 || fake.gotOffset != 10 {
		t.Fatalf("service args user=%q limit=%d offset=%d", fake.gotUserID, fake.gotLimit, fake.gotOffset)
	}
	if strings.Contains(w.Body.String(), "internal-idempotency-key") || strings.Contains(w.Body.String(), "internal-request-hash") {
		t.Fatalf("internal idempotency metadata leaked in response: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "created_at") {
		t.Fatalf("ledger creation time missing from response: %s", w.Body.String())
	}
}

func TestWalletTransactionsRejectsInvalidPagination(t *testing.T) {
	for _, query := range []string{"limit=0", "limit=101", "limit=bad", "offset=-1", "offset=bad"} {
		t.Run(query, func(t *testing.T) {
			fake := &fakeWalletService{}
			r := newWalletHandlerRouter(NewWalletHandler(fake))
			req := httptest.NewRequest(http.MethodGet, "/wallet/transactions?"+query, nil)
			req.Header.Set("Authorization", "Bearer "+walletHandlerToken(t))
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status=%d, want %d", w.Code, http.StatusBadRequest)
			}
		})
	}
}

func TestWalletHandlerRequiresAccessToken(t *testing.T) {
	fake := &fakeWalletService{}
	r := newWalletHandlerRouter(NewWalletHandler(fake))
	req := httptest.NewRequest(http.MethodGet, "/wallet", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusUnauthorized)
	}
	if fake.gotUserID != "" {
		t.Fatalf("service called without authentication: %q", fake.gotUserID)
	}
}

func TestWalletHandlerMapsErrors(t *testing.T) {
	t.Run("missing wallet", func(t *testing.T) {
		fake := &fakeWalletService{getErr: service.ErrWalletNotFound}
		r := newWalletHandlerRouter(NewWalletHandler(fake))
		req := httptest.NewRequest(http.MethodGet, "/wallet", nil)
		req.Header.Set("Authorization", "Bearer "+walletHandlerToken(t))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Fatalf("status=%d, want %d", w.Code, http.StatusNotFound)
		}
	})

	t.Run("internal failure", func(t *testing.T) {
		fake := &fakeWalletService{getErr: errors.New("database unavailable")}
		r := newWalletHandlerRouter(NewWalletHandler(fake))
		req := httptest.NewRequest(http.MethodGet, "/wallet", nil)
		req.Header.Set("Authorization", "Bearer "+walletHandlerToken(t))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status=%d, want %d", w.Code, http.StatusInternalServerError)
		}
		if w.Body.String() == "" {
			t.Fatal("expected a generic error response")
		}
		if strings.Contains(w.Body.String(), "database unavailable") {
			t.Fatalf("internal error leaked: %s", w.Body.String())
		}
	})
}
