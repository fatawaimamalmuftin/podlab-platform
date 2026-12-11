package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"podlab/internal/config"
)

var testCfg = config.AuthConfig{
	JWTSecret:   "middleware-test-secret-0123456789abcdef", // 40 bytes
	JWTIssuer:   "podlab",
	JWTAudience: "podlab-api",
}

func newTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(AuthMiddleware(testCfg))
	router.GET("/me", func(c *gin.Context) {
		userID, ok := CurrentUserID(c)
		if !ok {
			c.Status(http.StatusInternalServerError)
			return
		}
		c.String(http.StatusOK, userID)
	})
	return router
}

func bearer(token string) string { return "Bearer " + token }

func generateTestToken(t *testing.T, claims func(*jwt.RegisteredClaims), secret string) string {
	t.Helper()
	rc := &jwt.RegisteredClaims{
		Subject:   "user-42",
		ID:        "jti-test",
		Issuer:    testCfg.JWTIssuer,
		Audience:  jwt.ClaimStrings{testCfg.JWTAudience},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute)),
		IssuedAt:  jwt.NewNumericDate(time.Now()),
	}
	if claims != nil {
		claims(rc)
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, rc)
	signed, err := token.SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("SignedString: %v", err)
	}
	return signed
}

func TestAuthMiddlewareRejectsMissingToken(t *testing.T) {
	router := newTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestAuthMiddlewareRejectsWrongScheme(t *testing.T) {
	router := newTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Basic user:pass")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestAuthMiddlewareAcceptsValidToken(t *testing.T) {
	token := generateTestToken(t, nil, testCfg.JWTSecret)

	router := newTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", bearer(token))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if w.Body.String() != "user-42" {
		t.Errorf("body = %q, want user-42", w.Body.String())
	}
}

func TestAuthMiddlewareRejectsExpiredToken(t *testing.T) {
	token := generateTestToken(t, func(rc *jwt.RegisteredClaims) {
		rc.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
	}, testCfg.JWTSecret)

	router := newTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", bearer(token))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestAuthMiddlewareRejectsWrongSecret(t *testing.T) {
	token := generateTestToken(t, nil, "other-secret-0123456789abcdef0123")

	router := newTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", bearer(token))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestAuthMiddlewareRejectsWrongIssuer(t *testing.T) {
	token := generateTestToken(t, func(rc *jwt.RegisteredClaims) { rc.Issuer = "other-issuer" }, testCfg.JWTSecret)

	router := newTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", bearer(token))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestAuthMiddlewareRejectsWrongAudience(t *testing.T) {
	token := generateTestToken(t, func(rc *jwt.RegisteredClaims) { rc.Audience = jwt.ClaimStrings{"other-audience"} }, testCfg.JWTSecret)

	router := newTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", bearer(token))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestAuthMiddlewareRejectsMissingSubject(t *testing.T) {
	token := generateTestToken(t, func(rc *jwt.RegisteredClaims) { rc.Subject = "" }, testCfg.JWTSecret)

	router := newTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", bearer(token))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestAuthMiddlewareRejectsMissingJTI(t *testing.T) {
	token := generateTestToken(t, func(rc *jwt.RegisteredClaims) { rc.ID = "" }, testCfg.JWTSecret)

	router := newTestRouter()
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", bearer(token))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}
