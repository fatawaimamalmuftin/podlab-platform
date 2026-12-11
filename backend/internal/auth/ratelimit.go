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

// renderClientIP returns the final address in Render's X-Forwarded-For
// chain when it is valid. A malformed final address falls back to the socket peer.
func renderClientIP(value string) string {
	parts := strings.Split(value, ",")
	if len(parts) == 0 {
		return ""
	}
	ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1]))
	if ip == nil {
		return ""
	}
	return ip.String()
}

// rateLimitClientIP resolves the address used by request rate limiters.
// Forwarded headers are trusted only when the matching managed ingress option
// is explicitly enabled. All forwarded headers remain untrusted by default.
func rateLimitClientIP(c *gin.Context, trustRenderIngress, trustVercelIngress bool) string {
	if trustVercelIngress {
		if forwardedIP := vercelClientIP(c.GetHeader("X-Forwarded-For")); forwardedIP != "" {
			return forwardedIP
		}
	}

	clientIP := c.ClientIP()
	if trustRenderIngress {
		// Render's managed ingress appends the visitor address to this chain.
		// Do not enable this outside Render's public ingress.
		if forwardedIP := renderClientIP(c.GetHeader("X-Forwarded-For")); forwardedIP != "" {
			clientIP = forwardedIP
		}
	}
	return clientIP
}

func vercelClientIP(value string) string {
	// Vercel documents X-Forwarded-For as a single client public IP and
	// overwrites it at ingress to prevent spoofing. Reject proxy chains.
	if strings.Contains(value, ",") {
		return ""
	}
	ip := net.ParseIP(strings.TrimSpace(value))
	if ip == nil {
		return ""
	}
	return ip.String()
}

func RateLimitMiddleware(limiter *RateLimiter, trustRenderIngress, trustVercelIngress bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		clientIP := rateLimitClientIP(c, trustRenderIngress, trustVercelIngress)
		if !limiter.Allow(clientIP) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many requests"})
			return
		}
		c.Next()
	}
}
