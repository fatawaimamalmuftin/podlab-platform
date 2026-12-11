package auth

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// Clock allows time to be controlled in tests.
type Clock interface {
	Now() time.Time
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

var defaultClock Clock = realClock{}

// RateLimiter is a small process-local sliding-window limiter keyed by client
// IP. It is not safe for distributed deployments; it is intended for the
// single-host POC only.
const maxRateLimitClients = 4096

type RateLimiter struct {
	mu          sync.Mutex
	hits        map[string][]time.Time
	limit       int
	window      time.Duration
	clock       Clock
	lastCleanup time.Time
	maxClients  int
}

// NewRateLimiter returns a limiter allowing `limit` requests per `window` per
// client IP.
func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		hits:       make(map[string][]time.Time),
		limit:      limit,
		window:     window,
		clock:      defaultClock,
		maxClients: maxRateLimitClients,
	}
}

// withClock sets a custom clock for testing.
func (l *RateLimiter) withClock(clock Clock) *RateLimiter {
	l.clock = clock
	return l
}

// Allow reports whether a request from `ip` is permitted. It records the hit
// when allowed.
func (l *RateLimiter) Allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.clock.Now()
	windowStart := now.Add(-l.window)
	if l.lastCleanup.IsZero() || now.Sub(l.lastCleanup) >= l.window {
		for clientIP, hits := range l.hits {
			recentHits := hits[:0]
			for _, hit := range hits {
				if hit.After(windowStart) {
					recentHits = append(recentHits, hit)
				}
			}
			if len(recentHits) == 0 {
				delete(l.hits, clientIP)
			} else {
				l.hits[clientIP] = recentHits
			}
		}
		l.lastCleanup = now
	}

	recent := l.hits[ip][:0]
	for _, hit := range l.hits[ip] {
		if hit.After(windowStart) {
			recent = append(recent, hit)
		}
	}
	if len(recent) == 0 {
		delete(l.hits, ip)
	}
	if len(recent) >= l.limit {
		l.hits[ip] = recent
		return false
	}
	if len(recent) == 0 && len(l.hits) >= l.maxClients {
		return false
	}

	l.hits[ip] = append(recent, now)
	return true
}

// RateLimitMiddleware returns a Gin handler that rate limits by client IP.
// With no trusted proxies configured, Gin's ClientIP() falls back to the
// direct connection remote address, so X-Forwarded-For from untrusted proxies
// is never trusted.
func RateLimitMiddleware(limiter *RateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !limiter.Allow(c.ClientIP()) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many requests"})
			return
		}
		c.Next()
	}
}
