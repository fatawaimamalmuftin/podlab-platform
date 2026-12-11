package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

const redisRateLimitScript = `
local count = redis.call("INCR", KEYS[1])
if count == 1 then
    redis.call("PEXPIRE", KEYS[1], ARGV[1])
end
return count
`

// RedisRateLimiter shares fixed-window counters across API instances.
// Client identifiers are hashed before they are used as Redis keys.
type RedisRateLimiter struct {
	client redis.UniversalClient
	scope  string
	limit  int
	window time.Duration
	now    func() time.Time
}

func NewRedisRateLimiter(client redis.UniversalClient, limit int, window time.Duration) *RedisRateLimiter {
	return NewRedisRateLimiterWithScope(client, "wallet-transfer", limit, window)
}

// NewRedisRateLimiterWithScope keeps independent counters for different API
// actions while sharing them across every API instance.
func NewRedisRateLimiterWithScope(client redis.UniversalClient, scope string, limit int, window time.Duration) *RedisRateLimiter {
	return &RedisRateLimiter{
		client: client,
		scope:  scope,
		limit:  limit,
		window: window,
		now:    time.Now,
	}
}

func (l *RedisRateLimiter) withClock(now func() time.Time) *RedisRateLimiter {
	l.now = now
	return l
}

// Allow records one request and reports whether it is inside the limit.
func (l *RedisRateLimiter) Allow(ctx context.Context, clientID string) (bool, time.Duration, error) {
	if l == nil || l.client == nil {
		return false, 0, errors.New("Redis rate limiter is not configured")
	}
	if !validRateLimitScope(l.scope) || l.limit < 1 || l.window <= 0 || clientID == "" {
		return false, 0, errors.New("Redis rate limiter has invalid settings")
	}

	now := l.now()
	windowNanos := l.window.Nanoseconds()
	windowID := now.UnixNano() / windowNanos
	digest := sha256.Sum256([]byte(clientID))
	key := fmt.Sprintf("podlab:ratelimit:%s:{%x}:%d", l.scope, digest[:16], windowID)

	// Keep expired window keys only briefly. The bucket changes at the
	// boundary, so this TTL is only for reclaiming old counters.
	ttl := l.window.Milliseconds() * 2
	if ttl < 1000 {
		ttl = 1000
	}
	count, err := l.client.Eval(ctx, redisRateLimitScript, []string{key}, ttl).Int64()
	if err != nil {
		return false, 0, err
	}
	if count > int64(l.limit) {
		remaining := time.Duration(windowNanos - now.UnixNano()%windowNanos)
		if remaining <= 0 {
			remaining = l.window
		}
		return false, remaining, nil
	}
	return true, 0, nil
}

func validRateLimitScope(scope string) bool {
	if scope == "" || len(scope) > 32 {
		return false
	}
	for _, r := range scope {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// RedisRateLimitMiddleware fails closed when Redis is unavailable. It does
// not silently fall back to process-local counters on an individual instance.
func RedisRateLimitMiddleware(limiter *RedisRateLimiter, trustRenderIngress, trustVercelIngress bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		clientIP := rateLimitClientIP(c, trustRenderIngress, trustVercelIngress)
		allowed, retryAfter, err := limiter.Allow(c.Request.Context(), clientIP)
		if err != nil {
			c.Header("Retry-After", "1")
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "rate limit service unavailable"})
			return
		}
		if !allowed {
			retrySeconds := int((retryAfter + time.Second - 1) / time.Second)
			if retrySeconds < 1 {
				retrySeconds = 1
			}
			c.Header("Retry-After", strconv.Itoa(retrySeconds))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many requests"})
			return
		}
		c.Next()
	}
}
