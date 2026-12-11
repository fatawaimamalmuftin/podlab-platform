package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

type testRateLimitStore struct {
	allowed  bool
	retry    time.Duration
	err      error
	calls    int
	clientID string
}

func (s *testRateLimitStore) Allow(_ context.Context, clientID string) (bool, time.Duration, error) {
	s.calls++
	s.clientID = clientID
	return s.allowed, s.retry, s.err
}

func TestPostgresRateLimitMiddlewareRejectsAfterLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := &testRateLimitStore{allowed: false, retry: 1500 * time.Millisecond}
	router := gin.New()
	router.Use(PostgresRateLimitMiddleware(store, false, false))
	router.GET("/limited", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/limited", nil)
	req.RemoteAddr = "192.0.2.10:12345"
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "2" {
		t.Fatalf("status=%d Retry-After=%q, want 429 and 2", w.Code, w.Header().Get("Retry-After"))
	}
	if store.calls != 1 {
		t.Fatalf("store calls=%d, want 1", store.calls)
	}
}

func TestPostgresRateLimitMiddlewareFailsClosedOnStoreError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := &testRateLimitStore{err: errors.New("database unavailable")}
	router := gin.New()
	router.Use(PostgresRateLimitMiddleware(store, false, false))
	router.GET("/limited", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/limited", nil)
	req.RemoteAddr = "192.0.2.10:12345"
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "1" {
		t.Fatalf("status=%d Retry-After=%q, want 503 and 1", w.Code, w.Header().Get("Retry-After"))
	}
}

func TestPostgresRateLimitMiddlewareAllowsRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := &testRateLimitStore{allowed: true}
	router := gin.New()
	router.Use(PostgresRateLimitMiddleware(store, false, false))
	router.GET("/limited", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	req := httptest.NewRequest(http.MethodGet, "/limited", nil)
	req.RemoteAddr = "192.0.2.10:12345"
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("status=%d, want 204", w.Code)
	}
}

func TestPostgresRateLimiterRejectsInvalidSettings(t *testing.T) {
	limiter := &PostgresRateLimiter{scope: "invalid scope", limit: 1, window: time.Minute, now: time.Now}
	if _, _, err := limiter.Allow(t.Context(), "203.0.113.20"); err == nil {
		t.Fatal("expected invalid scope error")
	}
}

func TestPostgresRateLimitMiddlewareUsesVercelClientIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := &testRateLimitStore{allowed: true}
	router := gin.New()
	router.SetTrustedProxies(nil)
	router.Use(PostgresRateLimitMiddleware(store, false, true))
	router.GET("/limited", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/limited", nil)
	req.RemoteAddr = "192.0.2.10:12345"
	req.Header.Set("X-Forwarded-For", "203.0.113.30")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK || store.clientID != "203.0.113.30" {
		t.Fatalf("status=%d clientID=%q, want 200 and trusted Vercel IP", w.Code, store.clientID)
	}
}

func TestPostgresRateLimitMiddlewareIgnoresForwardedIPByDefault(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := &testRateLimitStore{allowed: true}
	router := gin.New()
	router.SetTrustedProxies(nil)
	router.Use(PostgresRateLimitMiddleware(store, false, false))
	router.GET("/limited", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/limited", nil)
	req.RemoteAddr = "192.0.2.10:12345"
	req.Header.Set("X-Forwarded-For", "203.0.113.30")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK || store.clientID != "192.0.2.10" {
		t.Fatalf("status=%d clientID=%q, want socket peer IP", w.Code, store.clientID)
	}
}

func TestPostgresRateLimitMiddlewareUsesRenderClientIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := &testRateLimitStore{allowed: true}
	router := gin.New()
	router.SetTrustedProxies(nil)
	router.Use(PostgresRateLimitMiddleware(store, true, false))
	router.GET("/limited", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/limited", nil)
	req.RemoteAddr = "192.0.2.10:12345"
	req.Header.Set("X-Forwarded-For", "198.51.100.1, 203.0.113.40")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK || store.clientID != "203.0.113.40" {
		t.Fatalf("status=%d clientID=%q, want 200 and final Render IP", w.Code, store.clientID)
	}
}

func TestPostgresRateLimitMiddlewareRejectsVercelProxyChain(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := &testRateLimitStore{allowed: true}
	router := gin.New()
	router.SetTrustedProxies(nil)
	router.Use(PostgresRateLimitMiddleware(store, false, true))
	router.GET("/limited", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/limited", nil)
	req.RemoteAddr = "192.0.2.10:12345"
	req.Header.Set("X-Forwarded-For", "203.0.113.40, 198.51.100.40")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK || store.clientID != "192.0.2.10" {
		t.Fatalf("status=%d clientID=%q, want 200 and socket peer fallback", w.Code, store.clientID)
	}
}
