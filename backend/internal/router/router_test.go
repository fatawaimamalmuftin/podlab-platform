package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"podlab/internal/config"
)

const localFrontendOrigin = "http://127.0.0.1:5173"

func newTestRouter() http.Handler {
	cfg := &config.Config{
		Auth: config.AuthConfig{
			JWTSecret:   "router-test-secret-0123456789abcdef0123456789",
			JWTIssuer:   "podlab",
			JWTAudience: "podlab-api",
		},
		AllowedOrigins: []string{localFrontendOrigin, "https://podlab.example.com"},
	}
	return New(nil, cfg)
}

func TestAuthPreflightAllowsLocalFrontend(t *testing.T) {
	r := newTestRouter()
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/login", nil)
	req.Header.Set("Origin", localFrontendOrigin)
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	req.Header.Set("Access-Control-Request-Headers", "content-type,authorization,idempotency-key")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusNoContent)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != localFrontendOrigin {
		t.Fatalf("allow origin=%q, want %q", got, localFrontendOrigin)
	}
	if w.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatal("expected credentials to be allowed for the configured local origin")
	}
	if got := w.Header().Get("Access-Control-Allow-Headers"); !strings.Contains(strings.ToLower(got), "idempotency-key") {
		t.Fatalf("allowed headers=%q, expected Idempotency-Key", got)
	}
	if got := w.Header().Get("Access-Control-Allow-Methods"); got != "GET, POST, OPTIONS" {
		t.Fatalf("allowed methods=%q, want GET, POST, OPTIONS", got)
	}
	if got := w.Header().Get("Vary"); got != "Origin" {
		t.Fatalf("Vary=%q, want Origin", got)
	}
}

func TestAuthPreflightRejectsUnlistedOrigin(t *testing.T) {
	r := newTestRouter()
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/login", nil)
	req.Header.Set("Origin", "https://attacker.example")
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("unexpected CORS permission for unlisted origin")
	}
}

func TestAuthPreflightAllowsConfiguredHostedOrigin(t *testing.T) {
	r := newTestRouter()
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/login", nil)
	req.Header.Set("Origin", "https://podlab.example.com")
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != "https://podlab.example.com" {
		t.Fatalf("status=%d allow-origin=%q", w.Code, w.Header().Get("Access-Control-Allow-Origin"))
	}
}

func TestAuthPreflightRejectsOriginSuffixSpoof(t *testing.T) {
	r := newTestRouter()
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/login", nil)
	req.Header.Set("Origin", "https://podlab.example.com.attacker.test")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("unexpected CORS permission for origin suffix spoof")
	}
}

func TestWalletRoutesRequireAccessToken(t *testing.T) {
	r := newTestRouter()

	for _, route := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/wallet"},
		{http.MethodGet, "/api/v1/wallet/transactions"},
		{http.MethodPost, "/api/v1/wallet/transfers/prepare"},
		{http.MethodPost, "/api/v1/wallet/transfers/123e4567-e89b-12d3-a456-426614174000/confirm"},
	} {
		req := httptest.NewRequest(route.method, route.path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s status=%d, want %d", route.method, route.path, w.Code, http.StatusUnauthorized)
		}
	}
}

func TestMockCompletionRouteIsAbsentByDefault(t *testing.T) {
	r := newTestRouter()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/dev/mock-payments/payment-1/complete", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d, want %d when mock completion is disabled", w.Code, http.StatusNotFound)
	}
}

func TestMockCompletionRouteRequiresAuthenticationWhenEnabled(t *testing.T) {
	cfg := &config.Config{
		Auth: config.AuthConfig{
			JWTSecret:   "router-test-secret-0123456789abcdef0123456789",
			JWTIssuer:   "podlab",
			JWTAudience: "podlab-api",
		},
		Payment: config.PaymentConfig{
			Provider:                    "mock",
			EnableMockPaymentCompletion: true,
		},
	}
	r := New(nil, cfg)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/dev/mock-payments/payment-1/complete", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d, want %d for enabled route without authentication", w.Code, http.StatusUnauthorized)
	}
}

func TestContainerRoutesRequireAccessToken(t *testing.T) {
	r := newTestRouter()
	paths := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/container-templates"},
		{http.MethodPost, "/api/v1/containers"},
		{http.MethodGet, "/api/v1/containers"},
		{http.MethodGet, "/api/v1/containers/123e4567-e89b-12d3-a456-426614174000"},
		{http.MethodPost, "/api/v1/containers/123e4567-e89b-12d3-a456-426614174000/start"},
		{http.MethodPost, "/api/v1/containers/123e4567-e89b-12d3-a456-426614174000/stop"},
		{http.MethodPost, "/api/v1/containers/123e4567-e89b-12d3-a456-426614174000/remove"},
		{http.MethodGet, "/api/v1/containers/123e4567-e89b-12d3-a456-426614174000/jobs"},
	}
	for _, item := range paths {
		req := httptest.NewRequest(item.method, item.path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s status=%d, want %d", item.method, item.path, w.Code, http.StatusUnauthorized)
		}
	}
}

func TestAIRoutesRequireAccessToken(t *testing.T) {
	r := newTestRouter()
	paths := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/ai/models"},
		{http.MethodPost, "/api/v1/ai/completions"},
		{http.MethodGet, "/api/v1/ai/usage"},
	}
	for _, item := range paths {
		req := httptest.NewRequest(item.method, item.path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s status=%d, want %d", item.method, item.path, w.Code, http.StatusUnauthorized)
		}
	}
}

func TestAuthCredentialRoutesRequireTrustedOrigin(t *testing.T) {
	r := newTestRouter()
	paths := []string{
		"/api/v1/auth/register",
		"/api/v1/auth/login",
	}

	for _, path := range paths {
		for _, origin := range []string{"", "https://attacker.example"} {
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"email":"victim@example.com","password":"attacker-controlled"}`))
			req.Header.Set("Content-Type", "text/plain")
			if origin != "" {
				req.Header.Set("Origin", origin)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusForbidden {
				t.Errorf("POST %s Origin=%q status=%d, want 403", path, origin, w.Code)
			}
		}

		// A configured Origin passes the origin gate and reaches the rate
		// limiter. The test router has no database pool, so the limiter fails
		// closed with 503 before the handler can mutate state.
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "text/plain")
		req.Header.Set("Origin", localFrontendOrigin)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("POST %s with trusted Origin status=%d, want 503 from unavailable rate-limit store", path, w.Code)
		}
	}
}

func TestCookieSessionRoutesRequireTrustedOrigin(t *testing.T) {
	r := newTestRouter()
	paths := []string{
		"/api/v1/auth/refresh",
		"/api/v1/auth/logout",
	}

	for _, path := range paths {
		for _, origin := range []string{"", "https://attacker.example"} {
			req := httptest.NewRequest(http.MethodPost, path, nil)
			if origin != "" {
				req.Header.Set("Origin", origin)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusForbidden {
				t.Errorf("POST %s Origin=%q status=%d, want 403", path, origin, w.Code)
			}
		}

		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set("Origin", "http://127.0.0.1:5173")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("POST %s with trusted Origin status=%d, want 503 from unavailable PostgreSQL rate-limit store", path, w.Code)
		}
	}
}

func TestAPIRoutesIncludeSecurityHeaders(t *testing.T) {
	r := newTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/wallet", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	for key, value := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "strict-origin-when-cross-origin",
		"Permissions-Policy":     "camera=(), microphone=(), geolocation=()",
		"Cache-Control":          "no-store",
	} {
		if got := w.Header().Get(key); got != value {
			t.Errorf("%s=%q, want %q", key, got, value)
		}
	}
}
