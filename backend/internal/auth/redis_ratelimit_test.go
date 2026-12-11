package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func newTestRedisRateLimiter(t *testing.T, limit int, window time.Duration) (*miniredis.Miniredis, *redis.Client, *RedisRateLimiter) {
	t.Helper()

	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		_ = client.Close()
	})

	return server, client, NewRedisRateLimiter(client, limit, window)
}

func TestRedisRateLimiterAllowsUpToLimitPerClient(t *testing.T) {
	server, _, limiter := newTestRedisRateLimiter(t, 2, time.Minute)

	for i := 0; i < 2; i++ {
		allowed, _, err := limiter.Allow(t.Context(), "10.0.0.1")
		if err != nil || !allowed {
			t.Fatalf("request %d allowed=%t error=%v, want allowed", i+1, allowed, err)
		}
	}

	allowed, retryAfter, err := limiter.Allow(t.Context(), "10.0.0.1")
	if err != nil || allowed || retryAfter <= 0 {
		t.Fatalf("third request allowed=%t retry=%s error=%v, want a limited request", allowed, retryAfter, err)
	}

	allowed, _, err = limiter.Allow(t.Context(), "10.0.0.2")
	if err != nil || !allowed {
		t.Fatalf("different client allowed=%t error=%v, want allowed", allowed, err)
	}

	for _, key := range server.Keys() {
		if strings.Contains(key, "10.0.0.1") {
			t.Fatalf("Redis key exposed the client IP: %q", key)
		}
	}
}

func TestRedisRateLimiterSharesCountersAcrossInstances(t *testing.T) {
	// Both limiter instances share the same miniredis server.
	server := miniredis.RunT(t)
	clientA := redis.NewClient(&redis.Options{Addr: server.Addr()})
	clientB := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer clientA.Close()
	defer clientB.Close()

	first := NewRedisRateLimiter(clientA, 10, time.Minute)
	second := NewRedisRateLimiter(clientB, 10, time.Minute)

	// Keep all concurrent requests in one fixed window. Using the wall clock
	// can make this test cross a minute boundary and legitimately use two buckets.
	fixedNow := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	first.withClock(func() time.Time { return fixedNow })
	second.withClock(func() time.Time { return fixedNow })

	const requests = 100
	var allowed atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})

	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			limiter := first
			if i%2 == 1 {
				limiter = second
			}
			ok, _, err := limiter.Allow(t.Context(), "203.0.113.10")
			if err != nil {
				t.Errorf("Allow() error: %v", err)
				return
			}
			if ok {
				allowed.Add(1)
			}
		}(i)
	}

	close(start)
	wg.Wait()
	if got := allowed.Load(); got != 10 {
		t.Fatalf("allowed requests=%d, want 10 across both instances", got)
	}
}

func TestRedisRateLimiterWindowExpires(t *testing.T) {
	_, _, limiter := newTestRedisRateLimiter(t, 1, time.Minute)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	limiter.withClock(func() time.Time { return now })

	allowed, _, err := limiter.Allow(t.Context(), "10.0.0.1")
	if err != nil || !allowed {
		t.Fatalf("first request allowed=%t error=%v", allowed, err)
	}
	allowed, _, err = limiter.Allow(t.Context(), "10.0.0.1")
	if err != nil || allowed {
		t.Fatalf("second request allowed=%t error=%v, want limited", allowed, err)
	}

	now = now.Add(time.Minute)
	allowed, _, err = limiter.Allow(t.Context(), "10.0.0.1")
	if err != nil || !allowed {
		t.Fatalf("request in the next window allowed=%t error=%v", allowed, err)
	}
}

func TestRedisRateLimitMiddlewareRejectsAfterLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	_, _, limiter := newTestRedisRateLimiter(t, 1, time.Minute)

	router := gin.New()
	router.SetTrustedProxies(nil)
	router.Use(RedisRateLimitMiddleware(limiter, false, false))
	router.POST("/transfer", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	request := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/transfer", nil)
		req.RemoteAddr = "192.0.2.10:12345"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	if got := request().Code; got != http.StatusNoContent {
		t.Fatalf("first request status=%d, want 204", got)
	}
	rejected := request()
	if rejected.Code != http.StatusTooManyRequests {
		t.Fatalf("second request status=%d, want 429", rejected.Code)
	}
	if rejected.Header().Get("Retry-After") == "" {
		t.Fatal("429 response must include Retry-After")
	}
}

func TestRedisRateLimitMiddlewareUsesRenderClientIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	_, _, limiter := newTestRedisRateLimiter(t, 1, time.Minute)

	router := gin.New()
	router.SetTrustedProxies(nil)
	router.Use(RedisRateLimitMiddleware(limiter, true, false))
	router.GET("/transfer", func(c *gin.Context) { c.Status(http.StatusOK) })

	request := func(clientIP string) int {
		req := httptest.NewRequest(http.MethodGet, "/transfer", nil)
		req.RemoteAddr = "192.0.2.10:12345"
		req.Header.Set("X-Forwarded-For", "198.51.100.1, "+clientIP)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}

	if got := request("203.0.113.10"); got != http.StatusOK {
		t.Fatalf("first client status=%d, want 200", got)
	}
	if got := request("203.0.113.10"); got != http.StatusTooManyRequests {
		t.Fatalf("repeat client status=%d, want 429", got)
	}
	if got := request("203.0.113.11"); got != http.StatusOK {
		t.Fatalf("different client status=%d, want 200", got)
	}
}

func TestRedisRateLimitMiddlewareUsesVercelClientIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	_, _, limiter := newTestRedisRateLimiter(t, 1, time.Minute)

	router := gin.New()
	router.SetTrustedProxies(nil)
	router.Use(RedisRateLimitMiddleware(limiter, false, true))
	router.GET("/transfer", func(c *gin.Context) { c.Status(http.StatusOK) })

	request := func(header string) int {
		req := httptest.NewRequest(http.MethodGet, "/transfer", nil)
		req.RemoteAddr = "192.0.2.10:12345"
		req.Header.Set("X-Forwarded-For", header)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}

	if got := request("203.0.113.10"); got != http.StatusOK {
		t.Fatalf("first Vercel client status=%d, want 200", got)
	}
	if got := request("203.0.113.10"); got != http.StatusTooManyRequests {
		t.Fatalf("same Vercel client status=%d, want 429", got)
	}
	if got := request("203.0.113.11"); got != http.StatusOK {
		t.Fatalf("different Vercel client status=%d, want 200", got)
	}
	// A proxy chain is rejected; the middleware falls back to the socket peer
	// rather than trusting an ambiguous forwarded chain.
	if got := request("203.0.113.12, 198.51.100.12"); got != http.StatusOK {
		t.Fatalf("first ambiguous forwarded chain status=%d, want fallback to socket peer (200)", got)
	}
	if got := request("203.0.113.12, 198.51.100.12"); got != http.StatusTooManyRequests {
		t.Fatalf("repeat ambiguous forwarded chain status=%d, want same socket peer limit (429)", got)
	}
}

func TestRedisRateLimitMiddlewareFailsClosedWithoutRedis(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(RedisRateLimitMiddleware(nil, false, false))
	router.GET("/transfer", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/transfer", nil)
	req.RemoteAddr = "192.0.2.10:12345"
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d, want 503 when Redis is unavailable", w.Code)
	}
	if w.Header().Get("Retry-After") != "1" {
		t.Fatalf("Retry-After=%q, want 1", w.Header().Get("Retry-After"))
	}
}

func TestRedisRateLimiterSeparatesScopes(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()

	authLimiter := NewRedisRateLimiterWithScope(client, "auth", 1, time.Minute)
	transferLimiter := NewRedisRateLimiterWithScope(client, "wallet-transfer", 1, time.Minute)

	allowed, _, err := authLimiter.Allow(t.Context(), "203.0.113.20")
	if err != nil || !allowed {
		t.Fatalf("first auth request allowed=%t error=%v", allowed, err)
	}
	allowed, _, err = authLimiter.Allow(t.Context(), "203.0.113.20")
	if err != nil || allowed {
		t.Fatalf("second auth request allowed=%t error=%v, want rate limited", allowed, err)
	}

	allowed, _, err = transferLimiter.Allow(t.Context(), "203.0.113.20")
	if err != nil || !allowed {
		t.Fatalf("wallet transfer bucket should be independent; allowed=%t error=%v", allowed, err)
	}
}

func TestRedisRateLimiterRejectsInvalidScope(t *testing.T) {
	_, _, limiter := newTestRedisRateLimiter(t, 1, time.Minute)
	limiter.scope = "bad scope"

	if _, _, err := limiter.Allow(t.Context(), "203.0.113.20"); err == nil {
		t.Fatal("expected invalid scope error")
	}
}
