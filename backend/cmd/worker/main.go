package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"podlab/internal/config"
	"podlab/internal/containerruntime"
	"podlab/internal/platform/postgres"
	"podlab/internal/service"
)

func main() {
	maxJobs, err := workerMaxJobs(os.Getenv("PODLAB_WORKER_MAX_JOBS"))
	if err != nil {
		log.Fatal("invalid worker job limit")
	}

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

	// This phase uses a stateless FakeRuntime adapter; durable lifecycle state lives in PostgreSQL. It never connects to Docker.
	worker := service.NewContainerService(db, containerruntime.NewStatelessFakeRuntime())
	log.Print("PodLab FakeRuntime worker started")
	processedJobs := 0

	for {
		select {
		case <-ctx.Done():
			log.Print("PodLab FakeRuntime worker stopped")
			return
		default:
		}

		processed, err := worker.ProcessNextJob(ctx, workerID)
		if err != nil {
			if maxJobs > 0 {
				log.Fatal("container job processing failed")
			}
			log.Print("container job processing failed; retrying")
			if !sleep(ctx, 2*time.Second) {
				return
			}
			continue
		}
		if !processed {
			if maxJobs > 0 {
				log.Printf("worker queue drained after %d jobs", processedJobs)
				return
			}
			if !sleep(ctx, time.Second) {
				return
			}
			continue
		}

		processedJobs++
		if maxJobs > 0 && processedJobs >= maxJobs {
			log.Printf("worker job limit reached: %d", processedJobs)
			return
		}
	}
}

func workerMaxJobs(value string) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}

	maxJobs, err := strconv.Atoi(value)
	if err != nil || maxJobs < 1 || maxJobs > 100 {
		return 0, fmt.Errorf("PODLAB_WORKER_MAX_JOBS must be between 1 and 100")
	}
	return maxJobs, nil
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
