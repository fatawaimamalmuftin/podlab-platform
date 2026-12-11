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

	"github.com/redis/go-redis/v9"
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

	redisOptions, err := redis.ParseURL(cfg.Redis.URL)
	if err != nil {
		log.Fatal("Redis configuration is invalid")
	}
	redisOptions.DialTimeout = 3 * time.Second
	redisOptions.ReadTimeout = 2 * time.Second
	redisOptions.WriteTimeout = 2 * time.Second
	redisOptions.PoolSize = cfg.Database.MaxOpenConns
	redisClient := redis.NewClient(redisOptions)
	defer redisClient.Close()

	redisCtx, redisCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := redisClient.Ping(redisCtx).Err(); err != nil {
		redisCancel()
		log.Fatal("Redis is unavailable; wallet transfer rate limiting requires Redis")
	}
	redisCancel()

	appHandler := http.Handler(router.New(db, cfg, redisClient))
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
