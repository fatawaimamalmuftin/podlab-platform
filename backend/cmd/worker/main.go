package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"podlab/internal/config"
	"podlab/internal/containerruntime"
	"podlab/internal/platform/postgres"
	"podlab/internal/service"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal("load configuration failed")
	}

	db, err := postgres.Open(cfg.DatabaseURL(), cfg.Database.MaxOpenConns)
	if err != nil {
		log.Fatal("open PostgreSQL failed")
	}
	defer db.Close()

	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "podlab-worker"
	}
	workerID := fmt.Sprintf("%s-%d", host, os.Getpid())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// This phase uses only an in-memory FakeRuntime. It never connects to Docker.
	worker := service.NewContainerService(db, containerruntime.NewFakeRuntime())
	log.Print("PodLab FakeRuntime worker started")

	for {
		select {
		case <-ctx.Done():
			log.Print("PodLab FakeRuntime worker stopped")
			return
		default:
		}

		processed, err := worker.ProcessNextJob(ctx, workerID)
		if err != nil {
			log.Print("container job processing failed; retrying")
			if !sleep(ctx, 2*time.Second) {
				return
			}
			continue
		}
		if !processed && !sleep(ctx, time.Second) {
			return
		}
	}
}

func sleep(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
