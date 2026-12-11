package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"podlab/internal/platform/postgres"
	"podlab/internal/repository"
	"podlab/internal/service"
)

func TestHealthzReturnsOK(t *testing.T) {
	gin.SetMode(gin.TestMode)

	db, err := postgres.Open("postgres://podlab:pass@127.0.0.1:1/x?sslmode=disable", 1)
	if err != nil {
		t.Fatalf("postgres.Open: %v", err)
	}
	defer db.Close()

	h := NewHealthHandler(service.NewHealth(repository.NewHealth(db)))
	router := gin.New()
	router.GET("/healthz", h.Healthz)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("Healthz status = %d, want %d", w.Code, http.StatusOK)
	}
	if !strings.Contains(w.Body.String(), `"status":"ok"`) {
		t.Errorf("Healthz body = %q, want ok", w.Body.String())
	}
}

func TestReadyzReturns503WhenDatabaseUnreachable(t *testing.T) {
	gin.SetMode(gin.TestMode)

	db, err := postgres.Open("postgres://podlab:pass@127.0.0.1:1/x?sslmode=disable", 1)
	if err != nil {
		t.Fatalf("postgres.Open: %v", err)
	}
	defer db.Close()

	h := NewHealthHandler(service.NewHealth(repository.NewHealth(db)))
	router := gin.New()
	router.GET("/readyz", h.Readyz)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	router.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("Readyz status = %d, want %d", w.Code, http.StatusServiceUnavailable)
	}
	if !strings.Contains(w.Body.String(), `"status":"not ready"`) {
		t.Errorf("Readyz body = %q, want not ready", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "connection refused") || strings.Contains(w.Body.String(), "127.0.0.1:1") {
		t.Errorf("Readyz response exposed internal database details: %q", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"error":"database unavailable"`) {
		t.Errorf("Readyz body = %q, want generic database error", w.Body.String())
	}
}
