package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

type RateLimitStore interface {
	Allow(ctx context.Context, clientID string) (bool, time.Duration, error)
}

// PostgresRateLimiter stores fixed-window counters in PostgreSQL so all API
// instances share the same limits without a separate cache service.
type PostgresRateLimiter struct {
	pool   *pgxpool.Pool
	scope  string
	limit  int
	window time.Duration
	now    func() time.Time
}

func NewPostgresRateLimiter(pool *pgxpool.Pool, scope string, limit int, window time.Duration) *PostgresRateLimiter {
	return &PostgresRateLimiter{pool: pool, scope: scope, limit: limit, window: window, now: time.Now}
}

func (l *PostgresRateLimiter) withClock(now func() time.Time) *PostgresRateLimiter {
	l.now = now
	return l
}

func (l *PostgresRateLimiter) Allow(ctx context.Context, clientID string) (bool, time.Duration, error) {
	if l == nil || l.pool == nil {
		return false, 0, errors.New("PostgreSQL rate limiter is not configured")
	}
	if !validRateLimitScope(l.scope) || l.limit < 1 || l.window <= 0 || clientID == "" {
		return false, 0, errors.New("PostgreSQL rate limiter has invalid settings")
	}

	now := l.now()
	windowNanos := l.window.Nanoseconds()
	windowID := now.UnixNano() / windowNanos
	windowStart := time.Unix(0, windowID*windowNanos).UTC()
	expiresAt := windowStart.Add(2 * l.window)
	clientHash := sha256.Sum256([]byte(clientID))

	var count int64
	err := l.pool.QueryRow(ctx, `
		INSERT INTO public.rate_limit_buckets
			(scope, client_hash, window_start, request_count, expires_at)
		VALUES ($1, $2, $3, 1, $4)
		ON CONFLICT (scope, client_hash, window_start)
		DO UPDATE SET
			request_count = public.rate_limit_buckets.request_count + 1,
			expires_at = EXCLUDED.expires_at
		RETURNING request_count
	`, l.scope, clientHash[:], windowStart, expiresAt).Scan(&count)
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

func (l *PostgresRateLimiter) CleanupExpired(ctx context.Context, batchSize int) (int64, error) {
	if l == nil || l.pool == nil {
		return 0, errors.New("PostgreSQL rate limiter is not configured")
	}
	if batchSize < 1 || batchSize > 1000 {
		return 0, fmt.Errorf("cleanup batch size must be between 1 and 1000")
	}
	var deleted int64
	err := l.pool.QueryRow(ctx, "SELECT public.cleanup_expired_rate_limit_buckets($1)", batchSize).Scan(&deleted)
	return deleted, err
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

// RateLimitMiddleware fails closed when the shared store is unavailable.
func PostgresRateLimitMiddleware(limiter RateLimitStore, trustRenderIngress, trustVercelIngress bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if limiter == nil {
			c.Header("Retry-After", "1")
			c.AbortWithStatusJSON(503, gin.H{"error": "rate limit service unavailable"})
			return
		}
		clientIP := rateLimitClientIP(c, trustRenderIngress, trustVercelIngress)
		allowed, retryAfter, err := limiter.Allow(c.Request.Context(), clientIP)
		if err != nil {
			c.Header("Retry-After", "1")
			c.AbortWithStatusJSON(503, gin.H{"error": "rate limit service unavailable"})
			return
		}
		if !allowed {
			retrySeconds := int((retryAfter + time.Second - 1) / time.Second)
			if retrySeconds < 1 {
				retrySeconds = 1
			}
			c.Header("Retry-After", strconv.Itoa(retrySeconds))
			c.AbortWithStatusJSON(429, gin.H{"error": "too many requests"})
			return
		}
		c.Next()
	}
}
