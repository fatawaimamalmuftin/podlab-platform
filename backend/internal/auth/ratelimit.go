package auth

import (
	"net"
	"net/http"
	"strings"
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
// Northflank's externally overwritten X-Envoy-External-Address header is
// considered only when the application is explicitly configured for its
// public ingress. All other forwarded headers remain untrusted.
func RateLimitMiddleware(limiter *RateLimiter, trustNorthflankIngress bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		clientIP := c.ClientIP()
		if trustNorthflankIngress {
			// Northflank's public ingress replaces this header with the
			// connecting client IP. Do not enable this outside that ingress.
			if forwardedIP := net.ParseIP(strings.TrimSpace(c.GetHeader("X-Envoy-External-Address"))); forwardedIP != nil {
				clientIP = forwardedIP.String()
			}
		}
		if !limiter.Allow(clientIP) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many requests"})
			return
		}
		c.Next()
	}
}
