package handler

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"podlab/internal/middleware"
	"podlab/internal/repository"
	"podlab/internal/service"
)

const cookieName = "podlab_refresh"

// registerRequest is the payload for POST /api/v1/auth/register.
type registerRequest struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
}

// loginRequest is the payload for POST /api/v1/auth/login.
type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// AuthHandler handles authentication HTTP requests.
type AuthHandler struct {
	svc           service.AuthService
	refreshMaxAge int
	secureCookie  bool
}

func NewAuthHandler(svc service.AuthService, refreshTTL time.Duration, secureCookie bool) *AuthHandler {
	return &AuthHandler{
		svc:           svc,
		refreshMaxAge: int(refreshTTL.Seconds()),
		secureCookie:  secureCookie,
	}
}

// Register creates a new account with a normalized unique email.
func (h *AuthHandler) Register(c *gin.Context) {
	var req registerRequest
	if err := decodeStrictJSON(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	displayName := strings.TrimSpace(req.DisplayName)

	if email == "" || !strings.Contains(email, "@") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request", "message": "email is required"})
		return
	}
	if displayName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request", "message": "display name is required"})
		return
	}
	if utf8.RuneCountInString(req.Password) < 12 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request", "message": "password must be at least 12 characters"})
		return
	}
	if len(req.Password) > 128 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request", "message": "password must not exceed 128 bytes"})
		return
	}

	user, err := h.svc.Register(c.Request.Context(), email, displayName, req.Password)
	if err != nil {
		if errors.Is(err, repository.ErrDuplicateEmail) {
			c.JSON(http.StatusConflict, gin.H{"error": "email already registered"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "registration failed"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"user": user})
}

// Login verifies credentials and issues an access token plus an HttpOnly
// refresh cookie. The response is identical whether the email is unknown or
// the password is wrong.
func (h *AuthHandler) Login(c *gin.Context) {
	var req loginRequest
	if err := decodeStrictJSON(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	user, accessToken, refreshToken, err := h.svc.Login(c.Request.Context(), email, req.Password)
	if err != nil {
		if errors.Is(err, service.ErrInvalidCredentials) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid credentials"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}

	setRefreshCookie(c, refreshToken, h.refreshMaxAge, h.secureCookie)
	c.JSON(http.StatusOK, gin.H{"access_token": accessToken, "user": user})
}

// Refresh rotates the refresh token from the HttpOnly cookie and issues a new
// access token.
func (h *AuthHandler) Refresh(c *gin.Context) {
	refreshToken, err := c.Cookie(cookieName)
	if err != nil || refreshToken == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	accessToken, newRefreshToken, err := h.svc.Refresh(c.Request.Context(), refreshToken)
	if err != nil {
		if errors.Is(err, service.ErrInvalidCredentials) {
			clearRefreshCookie(c, h.secureCookie)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}

	setRefreshCookie(c, newRefreshToken, h.refreshMaxAge, h.secureCookie)
	c.JSON(http.StatusOK, gin.H{"access_token": accessToken})
}

// Logout revokes the current refresh token and clears its cookie.
func (h *AuthHandler) Logout(c *gin.Context) {
	refreshToken, _ := c.Cookie(cookieName)
	if err := h.svc.Logout(c.Request.Context(), refreshToken); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "logout failed"})
		return
	}
	clearRefreshCookie(c, h.secureCookie)
	c.JSON(http.StatusOK, gin.H{"status": "logged out"})
}

// Me returns the current user from a Bearer access JWT.
func (h *AuthHandler) Me(c *gin.Context) {
	userID, ok := middleware.CurrentUserID(c)
	if !ok || userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	user, err := h.svc.Me(c.Request.Context(), userID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"user": user})
}

// setRefreshCookie sends the refresh token only as an HttpOnly cookie. It is
// never placed in the response body.
func setRefreshCookie(c *gin.Context, token string, maxAge int, secure bool) {
	cookie := &http.Cookie{
		Name:     cookieName,
		Value:    token,
		Path:     "/api/v1/auth",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	}
	c.Header("Set-Cookie", cookie.String())
}

// clearRefreshCookie instructs the browser to delete the refresh cookie.
func clearRefreshCookie(c *gin.Context, secure bool) {
	setRefreshCookie(c, "", -1, secure)
}
