package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"podlab/internal/auth"
	"podlab/internal/config"
)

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

// CORSMiddleware allows one exact local frontend origin with credentials.
// No wildcard origin is accepted.
func CORSMiddleware(origin string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Header.Get("Origin") == origin {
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
