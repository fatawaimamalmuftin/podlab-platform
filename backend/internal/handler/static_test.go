package handler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestServeStaticFrontendServesIndexAndAssets(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<main>PodLab</main>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "app.js"), []byte("console.log('PodLab')"), 0o644); err != nil {
		t.Fatal(err)
	}

	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	handler := ServeStaticFrontend(dir, next)

	for _, path := range []string{"/", "/dashboard"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK || w.Body.String() != "<main>PodLab</main>" {
			t.Errorf("GET %s = %d %q, want the SPA index", path, w.Code, w.Body.String())
		}
		if got := w.Header().Get("Content-Security-Policy"); got == "" {
			t.Errorf("GET %s did not include Content-Security-Policy", path)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/assets/app.js", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Body.String() != "console.log('PodLab')" {
		t.Fatalf("asset response = %d %q", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Security-Policy"); got == "" {
		t.Fatal("static asset response did not include Content-Security-Policy")
	}
}

func TestServeStaticFrontendForwardsAPIAndHealthRoutes(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("index"), 0o644); err != nil {
		t.Fatal(err)
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	handler := ServeStaticFrontend(dir, next)

	for _, path := range []string{"/api/v1/auth/login", "/healthz", "/readyz"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusAccepted {
			t.Errorf("GET %s = %d, want forwarded status %d", path, w.Code, http.StatusAccepted)
		}
		if got := w.Header().Get("Content-Security-Policy"); got == "" {
			t.Errorf("GET %s did not include Content-Security-Policy", path)
		}
	}
}

func TestServeStaticFrontendReturns404ForMissingAsset(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("index"), 0o644); err != nil {
		t.Fatal(err)
	}
	handler := ServeStaticFrontend(dir, http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d, want 404", w.Code)
	}
}
