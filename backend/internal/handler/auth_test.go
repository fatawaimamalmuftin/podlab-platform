package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"podlab/internal/auth"
	"podlab/internal/config"
	"podlab/internal/middleware"
	"podlab/internal/repository"
	"podlab/internal/service"
)

type fakeAuthService struct {
	loginErr   error
	refreshErr error
	meErr      error
	logoutErr  error
	user       *service.UserDTO
	access     string
	refresh    string
}

func (f *fakeAuthService) Register(ctx context.Context, email, displayName, password string) (*service.UserDTO, error) {
	return f.user, nil
}

func (f *fakeAuthService) Login(ctx context.Context, email, password string) (*service.UserDTO, string, string, error) {
	if f.loginErr != nil {
		return nil, "", "", f.loginErr
	}
	return f.user, f.access, f.refresh, nil
}

func (f *fakeAuthService) Refresh(ctx context.Context, refreshToken string) (string, string, error) {
	if f.refreshErr != nil {
		return "", "", f.refreshErr
	}
	return f.access, f.refresh, nil
}

func (f *fakeAuthService) Logout(ctx context.Context, refreshToken string) error {
	return f.logoutErr
}

func (f *fakeAuthService) Me(ctx context.Context, userID string) (*service.UserDTO, error) {
	if f.meErr != nil {
		return nil, f.meErr
	}
	return f.user, nil
}

var testAuthCfg = config.AuthConfig{
	JWTSecret:   "handler-test-secret-0123456789abcdef0123456789",
	JWTIssuer:   "podlab",
	JWTAudience: "podlab-api",
}

func newAuthRouter(h *AuthHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/register", h.Register)
	r.POST("/login", h.Login)
	r.POST("/refresh", h.Refresh)
	r.POST("/logout", h.Logout)
	r.GET("/me", middleware.AuthMiddleware(testAuthCfg), h.Me)
	return r
}

func makeToken(t *testing.T) string {
	t.Helper()
	token, err := auth.GenerateAccessToken(
		"user-1",
		testAuthCfg.JWTIssuer,
		testAuthCfg.JWTAudience,
		[]byte(testAuthCfg.JWTSecret),
		time.Minute,
	)
	if err != nil {
		t.Fatalf("GenerateAccessToken: %v", err)
	}
	return token
}

func newLoginRequest() *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"email":"user@example.com","password":"correct-horse-battery"}`))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestLoginSuccessKeepsRefreshTokenInHttpOnlyCookie(t *testing.T) {
	fake := &fakeAuthService{
		user:    &service.UserDTO{ID: "user-1", Email: "user@example.com", DisplayName: "User", Role: "user"},
		access:  "access-token-value",
		refresh: "refresh-token-secret-value",
	}
	h := NewAuthHandler(fake, time.Hour, false)
	r := newAuthRouter(h)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, newLoginRequest())

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusOK)
	}
	cookie := w.Header().Get("Set-Cookie")
	for _, expected := range []string{"HttpOnly", "SameSite=Strict", "Path=/api/v1/auth"} {
		if !strings.Contains(cookie, expected) {
			t.Errorf("Set-Cookie missing %q: %s", expected, cookie)
		}
	}
	if strings.Contains(w.Body.String(), fake.refresh) {
		t.Fatal("refresh token must not appear in the JSON response")
	}
	if !strings.Contains(w.Body.String(), fake.access) {
		t.Fatal("access token missing from successful login response")
	}
}

func TestLoginSecureCookieIsEnabledForHostedMode(t *testing.T) {
	fake := &fakeAuthService{
		user:    &service.UserDTO{ID: "user-1", Email: "user@example.com", DisplayName: "User", Role: "user"},
		access:  "access-token-value",
		refresh: "refresh-token-secret-value",
	}
	h := NewAuthHandler(fake, time.Hour, true)
	r := newAuthRouter(h)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, newLoginRequest())

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusOK)
	}
	cookie := w.Header().Get("Set-Cookie")
	if !strings.Contains(cookie, "Secure") {
		t.Fatalf("hosted refresh cookie missing Secure attribute: %s", cookie)
	}
}

func TestLoginBadCredentials401(t *testing.T) {
	h := NewAuthHandler(&fakeAuthService{loginErr: service.ErrInvalidCredentials}, time.Hour, false)
	r := newAuthRouter(h)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, newLoginRequest())
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusUnauthorized)
	}
	if strings.Contains(w.Body.String(), "database") {
		t.Fatalf("response leaked internal details: %s", w.Body.String())
	}
}

func TestLoginInternalError500(t *testing.T) {
	h := NewAuthHandler(&fakeAuthService{loginErr: errors.New("database unavailable")}, time.Hour, false)
	r := newAuthRouter(h)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, newLoginRequest())
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusInternalServerError)
	}
	if strings.Contains(w.Body.String(), "database unavailable") {
		t.Fatalf("response leaked internal details: %s", w.Body.String())
	}
}

func TestRefreshInvalidCredentialsClearsCookie(t *testing.T) {
	h := NewAuthHandler(&fakeAuthService{refreshErr: service.ErrInvalidCredentials}, time.Hour, false)
	r := newAuthRouter(h)
	req := httptest.NewRequest(http.MethodPost, "/refresh", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: "invalid-token"})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusUnauthorized)
	}
	if !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatal("expected refresh cookie to be cleared")
	}
}

func TestRefreshInvalidCredentialsClearsSecureCookie(t *testing.T) {
	h := NewAuthHandler(&fakeAuthService{refreshErr: service.ErrInvalidCredentials}, time.Hour, true)
	r := newAuthRouter(h)
	req := httptest.NewRequest(http.MethodPost, "/refresh", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: "invalid-token"})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusUnauthorized)
	}
	cookie := w.Header().Get("Set-Cookie")
	if !strings.Contains(cookie, "Secure") || !strings.Contains(cookie, "Max-Age=0") {
		t.Fatalf("hosted cookie was not securely cleared: %s", cookie)
	}
}

func TestRefreshInternalErrorPreservesCookie(t *testing.T) {
	h := NewAuthHandler(&fakeAuthService{refreshErr: errors.New("database unavailable")}, time.Hour, false)
	r := newAuthRouter(h)
	req := httptest.NewRequest(http.MethodPost, "/refresh", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: "possibly-valid-token"})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusInternalServerError)
	}
	if w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("unexpected Set-Cookie on internal failure: %s", w.Header().Get("Set-Cookie"))
	}
}

func TestMeNotFoundReturns401(t *testing.T) {
	h := NewAuthHandler(&fakeAuthService{meErr: repository.ErrNotFound}, time.Hour, false)
	r := newAuthRouter(h)
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer "+makeToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestMeInternalErrorReturns500(t *testing.T) {
	h := NewAuthHandler(&fakeAuthService{meErr: errors.New("database unavailable")}, time.Hour, false)
	r := newAuthRouter(h)
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer "+makeToken(t))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusInternalServerError)
	}
	if strings.Contains(w.Body.String(), "database unavailable") {
		t.Fatalf("response leaked internal details: %s", w.Body.String())
	}
}

func TestLogoutPersistenceFailureReturns500(t *testing.T) {
	h := NewAuthHandler(&fakeAuthService{logoutErr: errors.New("database unavailable")}, time.Hour, false)
	r := newAuthRouter(h)
	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: "refresh-token"})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d, want %d", w.Code, http.StatusInternalServerError)
	}
	if w.Header().Get("Set-Cookie") != "" {
		t.Fatal("cookie should not be cleared when revocation persistence fails")
	}
}

func TestLoginRejectsOversizedAndNonStrictJSON(t *testing.T) {
	h := NewAuthHandler(&fakeAuthService{user: &service.UserDTO{ID: "user-1"}, access: "access", refresh: "refresh"}, time.Hour, false)
	r := newAuthRouter(h)
	tests := []struct {
		name string
		body string
	}{
		{name: "oversized", body: `{"email":"` + strings.Repeat("a", maxAPIRequestBytes) + `","password":"correct-horse-battery"}`},
		{name: "unknown field", body: `{"email":"user@example.com","password":"correct-horse-battery","role":"admin"}`},
		{name: "multiple JSON values", body: `{"email":"user@example.com","password":"correct-horse-battery"} {}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status=%d, want %d: %s", w.Code, http.StatusBadRequest, w.Body.String())
			}
		})
	}
}

func TestRegisterRejectsOversizedAndUnknownJSONFields(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "oversized", body: `{"email":"user@example.invalid","display_name":"User","password":"correct-horse-battery","padding":"` + strings.Repeat("a", maxAPIRequestBytes) + `"}`},
		{name: "unknown role field", body: `{"email":"user@example.invalid","display_name":"User","password":"correct-horse-battery","role":"admin"}`},
		{name: "multiple JSON values", body: `{"email":"user@example.invalid","display_name":"User","password":"correct-horse-battery"} {}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeAuthService{user: &service.UserDTO{ID: "user-1"}}
			r := newAuthRouter(NewAuthHandler(fake, time.Hour, false))
			req := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status=%d, want %d: %s", w.Code, http.StatusBadRequest, w.Body.String())
			}
		})
	}
}
