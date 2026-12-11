package handler

import (
	"context"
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

var aiHandlerAuthConfig = config.AuthConfig{
	JWTSecret: "ai-handler-test-secret-0123456789abcdef",
	JWTIssuer: "podlab", JWTAudience: "podlab-api",
}

type fakeAIService struct {
	completeInput service.AICompletionInput
	completeUsage *service.AIUsageDTO
	completeErr   error
	usageUserID   string
}

func (f *fakeAIService) ListModels() []service.AIModelDTO {
	return []service.AIModelDTO{{Code: service.AIModelPodLabTextBasic, Provider: service.AIProviderMock}}
}
func (f *fakeAIService) Complete(_ context.Context, in service.AICompletionInput) (*service.AIUsageDTO, error) {
	f.completeInput = in
	return f.completeUsage, f.completeErr
}
func (f *fakeAIService) ListUsage(_ context.Context, userID string, _, _ int) ([]*service.AIUsageDTO, error) {
	f.usageUserID = userID
	return []*service.AIUsageDTO{}, nil
}

func newAIHandlerRouter(h *AIHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/ai/models", middleware.AuthMiddleware(aiHandlerAuthConfig), h.ListModels)
	r.POST("/ai/completions", middleware.AuthMiddleware(aiHandlerAuthConfig), h.Complete)
	r.GET("/ai/usage", middleware.AuthMiddleware(aiHandlerAuthConfig), h.ListUsage)
	return r
}

func aiHandlerToken(t *testing.T) string {
	t.Helper()
	token, err := auth.GenerateAccessToken("ai-owner", aiHandlerAuthConfig.JWTIssuer, aiHandlerAuthConfig.JWTAudience, []byte(aiHandlerAuthConfig.JWTSecret), time.Minute)
	if err != nil {
		t.Fatalf("GenerateAccessToken: %v", err)
	}
	return token
}

func TestAICompleteUsesAuthenticatedUserAndRejectsUnknownFields(t *testing.T) {
	fake := &fakeAIService{completeUsage: &service.AIUsageDTO{ID: "usage-1", Provider: service.AIProviderMock}}
	r := newAIHandlerRouter(NewAIHandler(fake))
	req := httptest.NewRequest(http.MethodPost, "/ai/completions", strings.NewReader(`{"model_code":"podlab-text-basic","prompt":"hello","max_tokens":10,"user_id":"attacker"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "request-1")
	req.Header.Set("Authorization", "Bearer "+aiHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || fake.completeInput.UserID != "" {
		t.Fatalf("untrusted owner field was not rejected: status=%d body=%s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/ai/completions", strings.NewReader(`{"model_code":"podlab-text-basic","prompt":"hello","max_tokens":10}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "request-1")
	req.Header.Set("Authorization", "Bearer "+aiHandlerToken(t))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, want %d: %s", w.Code, http.StatusOK, w.Body.String())
	}
	if fake.completeInput.UserID != "ai-owner" || fake.completeInput.IdempotencyKey != "request-1" {
		t.Fatalf("unexpected service input: %+v", fake.completeInput)
	}
}

func TestAICompleteRequiresAuthenticationAndIdempotencyKey(t *testing.T) {
	fake := &fakeAIService{}
	r := newAIHandlerRouter(NewAIHandler(fake))
	req := httptest.NewRequest(http.MethodPost, "/ai/completions", strings.NewReader(`{"model_code":"podlab-text-basic","prompt":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d, want %d", w.Code, http.StatusUnauthorized)
	}

	req = httptest.NewRequest(http.MethodPost, "/ai/completions", strings.NewReader(`{"model_code":"podlab-text-basic","prompt":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+aiHandlerToken(t))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("missing key status=%d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestAICompleteMapsInsufficientFundsConflictAndUnknownModel(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{service.ErrAIInsufficientFunds, http.StatusPaymentRequired},
		{service.ErrAIIdempotencyConflict, http.StatusConflict},
		{service.ErrAIReservationRetryExhausted, http.StatusConflict},
		{service.ErrAIReservationCleanupFailed, http.StatusServiceUnavailable},
		{service.ErrAIModelNotFound, http.StatusNotFound},
	} {
		fake := &fakeAIService{completeErr: tc.err}
		r := newAIHandlerRouter(NewAIHandler(fake))
		req := httptest.NewRequest(http.MethodPost, "/ai/completions", strings.NewReader(`{"model_code":"podlab-text-basic","prompt":"hello"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "request-1")
		req.Header.Set("Authorization", "Bearer "+aiHandlerToken(t))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("error %v status=%d, want %d", tc.err, w.Code, tc.want)
		}
	}
}

func TestAIListUsageUsesAuthenticatedUser(t *testing.T) {
	fake := &fakeAIService{}
	r := newAIHandlerRouter(NewAIHandler(fake))
	req := httptest.NewRequest(http.MethodGet, "/ai/usage?user_id=attacker", nil)
	req.Header.Set("Authorization", "Bearer "+aiHandlerToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || fake.usageUserID != "ai-owner" {
		t.Fatalf("status=%d service user=%q body=%s", w.Code, fake.usageUserID, w.Body.String())
	}
}
