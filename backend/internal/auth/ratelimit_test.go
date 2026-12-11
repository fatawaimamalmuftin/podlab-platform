package auth

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestRateLimiterAllowsUpToLimit(t *testing.T) {
	l := NewRateLimiter(2, time.Minute)
	ip := "10.0.0.1"

	for i := 0; i < 2; i++ {
		if !l.Allow(ip) {
			t.Fatalf("request %d should be allowed", i+1)
		}
	}
	if l.Allow(ip) {
		t.Fatal("third request should be rejected")
	}
}

func TestRateLimiterIsPerIP(t *testing.T) {
	l := NewRateLimiter(1, time.Minute)

	if !l.Allow("10.0.0.1") {
		t.Fatal("first request for IP 1 should be allowed")
	}
	if l.Allow("10.0.0.1") {
		t.Fatal("second request for IP 1 should be rejected")
	}
	if !l.Allow("10.0.0.2") {
		t.Fatal("first request for IP 2 should be allowed despite IP 1 being limited")
	}
}

func TestRateLimiterWindowExpires(t *testing.T) {
	// Use a fake clock for deterministic window expiry testing
	var now time.Time
	fakeClock := ClockFunc(func() time.Time { return now })

	l := NewRateLimiter(1, time.Minute).withClock(fakeClock)
	ip := "10.0.0.1"

	now = time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC)
	if !l.Allow(ip) {
		t.Fatal("first request should be allowed")
	}
	if l.Allow(ip) {
		t.Fatal("second request should be rejected")
	}

	// Advance clock past the window
	now = now.Add(2 * time.Minute)
	if !l.Allow(ip) {
		t.Fatal("request after window expiry should be allowed again")
	}
}

func TestRateLimitMiddlewareRejectsAfterLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var now time.Time
	fakeClock := ClockFunc(func() time.Time { return now })

	l := NewRateLimiter(1, time.Minute).withClock(fakeClock)

	router := gin.New()
	router.Use(RateLimitMiddleware(l, false, false))
	router.POST("/login", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	now = time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC)

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/login", nil)
		req.RemoteAddr = "10.0.0.1:12345"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if i == 0 {
			if w.Code != http.StatusNoContent {
				t.Fatalf("request %d: status = %d, want %d", i+1, w.Code, http.StatusNoContent)
			}
		} else {
			if w.Code != http.StatusTooManyRequests {
				t.Fatalf("request %d: status = %d, want %d", i+1, w.Code, http.StatusTooManyRequests)
			}
		}
	}

	// Advance clock past the window, should allow again
	now = now.Add(2 * time.Minute)
	req := httptest.NewRequest(http.MethodPost, "/login", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("request after window: status = %d, want %d", w.Code, http.StatusNoContent)
	}
}

// ClockFunc implements Clock with a function.
type ClockFunc func() time.Time

func (f ClockFunc) Now() time.Time { return f() }

func TestRateLimiterConcurrentAccessRespectsLimit(t *testing.T) {
	const limit = 10
	const requests = 100

	l := NewRateLimiter(limit, time.Minute)
	var wg sync.WaitGroup
	var allowed atomic.Int32

	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.Allow("10.0.0.1") {
				allowed.Add(1)
			}
		}()
	}

	wg.Wait()
	if got := allowed.Load(); got != limit {
		t.Fatalf("allowed requests = %d, want %d", got, limit)
	}
}

func TestRateLimiterBoundsClientBucketsAndFailsClosed(t *testing.T) {
	var now time.Time
	fakeClock := ClockFunc(func() time.Time { return now })
	l := NewRateLimiter(1, time.Minute).withClock(fakeClock)
	l.maxClients = 2
	now = time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC)

	if !l.Allow("10.0.0.1") || !l.Allow("10.0.0.2") {
		t.Fatal("expected initial client buckets to be admitted")
	}
	if l.Allow("10.0.0.3") {
		t.Fatal("new client must be rejected when the bucket cap is reached")
	}
	if got := len(l.hits); got != 2 {
		t.Fatalf("bucket count=%d, want 2", got)
	}

	now = now.Add(2 * time.Minute)
	if !l.Allow("10.0.0.3") {
		t.Fatal("expired buckets should be cleaned before admitting a new client")
	}
	if got := len(l.hits); got != 1 {
		t.Fatalf("bucket count after cleanup=%d, want 1", got)
	}
}

func TestRateLimitMiddlewareUsesRenderClientIPWhenEnabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	limiter := NewRateLimiter(1, time.Minute)
	router := gin.New()
	router.SetTrustedProxies(nil)
	router.Use(RateLimitMiddleware(limiter, true, false))
	router.GET("/login", func(c *gin.Context) { c.Status(http.StatusOK) })

	request := func(clientIP string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/login", nil)
		req.RemoteAddr = "192.0.2.10:12345"
		req.Header.Set("X-Forwarded-For", "198.51.100.99, "+clientIP)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	if got := request("203.0.113.10").Code; got != http.StatusOK {
		t.Fatalf("first client status=%d, want 200", got)
	}
	if got := request("203.0.113.10").Code; got != http.StatusTooManyRequests {
		t.Fatalf("repeat client status=%d, want 429", got)
	}
	if got := request("203.0.113.11").Code; got != http.StatusOK {
		t.Fatalf("different client status=%d, want 200", got)
	}
}

func TestRateLimitMiddlewareIgnoresForwardedHeaderWhenDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	limiter := NewRateLimiter(1, time.Minute)
	router := gin.New()
	router.SetTrustedProxies(nil)
	router.Use(RateLimitMiddleware(limiter, false, false))
	router.GET("/login", func(c *gin.Context) { c.Status(http.StatusOK) })

	request := func(headerIP string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/login", nil)
		req.RemoteAddr = "192.0.2.10:12345"
		req.Header.Set("X-Forwarded-For", headerIP)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	if got := request("203.0.113.10").Code; got != http.StatusOK {
		t.Fatalf("first request status=%d, want 200", got)
	}
	if got := request("203.0.113.11").Code; got != http.StatusTooManyRequests {
		t.Fatalf("spoofed header changed rate-limit identity, status=%d want 429", got)
	}
}

func TestRateLimitMiddlewareFallsBackWhenRenderIPHeaderIsInvalid(t *testing.T) {
	gin.SetMode(gin.TestMode)
	limiter := NewRateLimiter(1, time.Minute)
	router := gin.New()
	router.SetTrustedProxies(nil)
	router.Use(RateLimitMiddleware(limiter, true, false))
	router.GET("/login", func(c *gin.Context) { c.Status(http.StatusOK) })

	request := func(headerIP string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/login", nil)
		req.RemoteAddr = "192.0.2.10:12345"
		req.Header.Set("X-Forwarded-For", headerIP)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	if got := request("not-an-ip").Code; got != http.StatusOK {
		t.Fatalf("first request status=%d, want 200", got)
	}
	if got := request("still-not-an-ip").Code; got != http.StatusTooManyRequests {
		t.Fatalf("invalid header should fall back to socket IP; status=%d want 429", got)
	}
}

func TestRenderClientIPUsesFinalAddress(t *testing.T) {
	if got := renderClientIP("198.51.100.1, 203.0.113.20"); got != "203.0.113.20" {
		t.Fatalf("renderClientIP() = %q, want 203.0.113.20", got)
	}
	if got := renderClientIP("not-an-ip, 203.0.113.21"); got != "203.0.113.21" {
		t.Fatalf("renderClientIP() with malformed prefix = %q, want 203.0.113.21", got)
	}
	if got := renderClientIP("203.0.113.21, not-an-ip"); got != "" {
		t.Fatalf("renderClientIP() with malformed final address = %q, want empty", got)
	}
	if got := renderClientIP("not-an-ip"); got != "" {
		t.Fatalf("renderClientIP() with invalid chain = %q, want empty", got)
	}
}
