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
	transferMaintenance := service.NewWalletTransferMaintenanceService(db)
	nextIntentCleanup := time.Now()
	log.Print("PodLab FakeRuntime worker started")
	processedJobs := 0

	for {
		select {
		case <-ctx.Done():
			log.Print("PodLab FakeRuntime worker stopped")
			return
		default:
		}

		if !time.Now().Before(nextIntentCleanup) {
			cleanupCtx, cleanupCancel := context.WithTimeout(ctx, 10*time.Second)
			deleted, cleanupErr := transferMaintenance.CleanupExpiredIntents(cleanupCtx, service.TransferIntentCleanupBatchSize)
			if cleanupErr != nil {
				log.Print("expired transfer intent cleanup failed; retrying later")
			} else if deleted > 0 {
				log.Printf("expired transfer intent cleanup removed %d old drafts", deleted)
			}

			var deletedRateLimitBuckets int64
			rateLimitCleanupErr := db.QueryRow(cleanupCtx, "SELECT public.cleanup_expired_rate_limit_buckets(500)").Scan(&deletedRateLimitBuckets)
			if rateLimitCleanupErr != nil {
				log.Print("rate-limit bucket cleanup failed; retrying on the next worker run")
			} else if deletedRateLimitBuckets > 0 {
				log.Printf("expired rate-limit cleanup removed %d buckets", deletedRateLimitBuckets)
			}
			cleanupCancel()
			nextIntentCleanup = time.Now().Add(nextIntentCleanupDelay(deleted, cleanupErr))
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

func nextIntentCleanupDelay(deleted int64, cleanupErr error) time.Duration {
	if cleanupErr != nil {
		return 5 * time.Minute
	}
	if deleted >= int64(service.TransferIntentCleanupBatchSize) {
		return 0
	}
	return time.Hour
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
