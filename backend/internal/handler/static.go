package handler

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"podlab/internal/middleware"
)

// ServeStaticFrontend serves a built single-page application while forwarding
// API and health routes to the application handler. An empty or incomplete
// frontend directory leaves the API handler unchanged.
func ServeStaticFrontend(staticDir string, next http.Handler) http.Handler {
	indexPath := filepath.Join(staticDir, "index.html")
	if _, err := os.Stat(indexPath); err != nil {
		return next
	}

	files := http.FileServer(http.Dir(staticDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", middleware.DefaultContentSecurityPolicy)

		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			next.ServeHTTP(w, r)
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}

		relativePath := strings.TrimPrefix(r.URL.Path, "/")
		if relativePath == "" {
			relativePath = "index.html"
		}
		if !filepath.IsLocal(filepath.FromSlash(relativePath)) {
			http.NotFound(w, r)
			return
		}

		filePath := filepath.Join(staticDir, filepath.FromSlash(relativePath))
		if info, err := os.Stat(filePath); err == nil && !info.IsDir() {
			files.ServeHTTP(w, r)
			return
		}

		if strings.Contains(filepath.Base(relativePath), ".") {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, indexPath)
	})
}
