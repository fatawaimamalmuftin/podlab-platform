package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"podlab/internal/auth"
	"podlab/internal/config"
)

// DefaultContentSecurityPolicy matches the same-origin Vite build. The app
// has no inline scripts/styles or third-party resource origins, so it does not
// need unsafe-inline, unsafe-eval, or wildcard sources.
const DefaultContentSecurityPolicy = "default-src 'self'; base-uri 'self'; object-src 'none'; script-src 'self'; script-src-attr 'none'; style-src 'self'; style-src-attr 'none'; img-src 'self'; font-src 'self'; connect-src 'self'; media-src 'self'; frame-src 'none'; frame-ancestors 'none'; form-action 'self'; manifest-src 'self'; worker-src 'self'"

type userIDKeyType int

const userIDKey userIDKeyType = 1

// AuthMiddleware requires a valid Bearer access JWT. Only one role ("user")
// exists in this phase, so a valid token is sufficient for authorization.
func AuthMiddleware(cfg config.AuthConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.GetHeader("Authorization")
		const prefix = "Bearer "
		if !strings.HasPrefix(header, prefix) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}

		tokenString := strings.TrimSpace(header[len(prefix):])
		claims, err := auth.ValidateAccessToken(tokenString, cfg.JWTIssuer, cfg.JWTAudience, []byte(cfg.JWTSecret))
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}

		c.Set(userIDKey, claims.Subject)
		c.Next()
	}
}

// CurrentUserID returns the user ID stored in the request context by
// AuthMiddleware.
func CurrentUserID(c *gin.Context) (string, bool) {
	value, ok := c.Get(userIDKey)
	if !ok {
		return "", false
	}
	userID, ok := value.(string)
	return userID, ok
}

// CORSMiddleware allows only configured exact frontend origins with credentials.
// No wildcard origin is accepted.
func CORSMiddleware(origins []string) gin.HandlerFunc {
	allowed := make(map[string]struct{}, len(origins))
	for _, origin := range origins {
		allowed[origin] = struct{}{}
	}
	if len(allowed) == 0 {
		allowed["http://127.0.0.1:5173"] = struct{}{}
	}

	return func(c *gin.Context) {
		origin := c.Request.Header.Get("Origin")
		if _, ok := allowed[origin]; ok {
			c.Header("Vary", "Origin")
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")

			if c.Request.Method == http.MethodOptions {
				c.Header("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
				c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key")
				c.Header("Access-Control-Max-Age", "86400")
				c.AbortWithStatus(http.StatusNoContent)
				return
			}
		}
		c.Next()
	}
}

// RequireTrustedOrigin protects cookie-authenticated endpoints from
// cross-origin requests. These endpoints are browser-session-only and require
// an exact Origin match; requests without Origin are rejected.
func RequireTrustedOrigin(origins []string) gin.HandlerFunc {
	allowed := make(map[string]struct{}, len(origins))
	for _, origin := range origins {
		allowed[origin] = struct{}{}
	}

	return func(c *gin.Context) {
		origin := c.Request.Header.Get("Origin")
		if origin == "" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "origin not allowed"})
			return
		}
		if _, ok := allowed[origin]; !ok {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "origin not allowed"})
			return
		}
		c.Next()
	}
}

// SecurityHeadersMiddleware adds baseline browser protections to API responses.
// HSTS is left to the HTTPS hosting edge so local HTTP development is unaffected.
func SecurityHeadersMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Header("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.Header("Cache-Control", "no-store")
		}
		c.Next()
	}
}
