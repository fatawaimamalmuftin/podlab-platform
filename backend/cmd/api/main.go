package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"podlab/internal/config"
	"podlab/internal/handler"
	"podlab/internal/platform/postgres"
	"podlab/internal/router"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	db, err := postgres.Open(cfg.DatabaseURL(), cfg.Database.MaxOpenConns)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer db.Close()

	rateLimitCtx, rateLimitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if _, err := db.Exec(rateLimitCtx, "SELECT 1 FROM public.rate_limit_buckets LIMIT 0"); err != nil {
		rateLimitCancel()
		log.Fatal("PostgreSQL rate-limit migration is missing or unavailable")
	}
	rateLimitCancel()

	// Expired fixed-window counters are cleaned in small batches.
	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				var deleted int64
				err := db.QueryRow(ctx, "SELECT public.cleanup_expired_rate_limit_buckets(500)").Scan(&deleted)
				cancel()
				if err != nil {
					log.Print("rate-limit cleanup failed")
				}
			}
		}
	}()

	appHandler := http.Handler(router.New(db, cfg))
	if staticDir := os.Getenv("PODLAB_STATIC_DIR"); staticDir != "" {
		appHandler = handler.ServeStaticFrontend(staticDir, appHandler)
	}

	srv := &http.Server{
		Addr:              cfg.BindAddr(),
		Handler:           appHandler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(quit)

	select {
	case <-quit:
		log.Print("shutdown signal received")
	case err := <-serverErr:
		log.Printf("server stopped: %v", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("graceful shutdown failed: %v", err)
	}
}
