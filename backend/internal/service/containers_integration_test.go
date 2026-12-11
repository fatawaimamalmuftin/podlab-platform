package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"podlab/internal/containerruntime"
	"podlab/internal/repository"
)

func setupContainerIntegration(t *testing.T) (*repository.ContainerRepository, *ContainerServiceImpl, *containerruntime.FakeRuntime, string, AuthService) {
	t.Helper()
	db, _, authSvc := setupWalletIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var migrationApplied bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = 5)`).Scan(&migrationApplied); err != nil {
		t.Fatalf("check container migration: %v", err)
	}
	if !migrationApplied {
		t.Skip("apply backend/migrations/0005_containers.sql before running container integration tests")
	}

	userID, _ := registerWalletTestUser(t, db, authSvc, "container")
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		if _, err := db.Exec(cleanupCtx, `DELETE FROM container_jobs WHERE user_id = $1`, userID); err != nil {
			t.Errorf("cleanup container jobs: %v", err)
		}
		if _, err := db.Exec(cleanupCtx, `DELETE FROM containers WHERE user_id = $1`, userID); err != nil {
			t.Errorf("cleanup containers: %v", err)
		}
	})

	runtime := containerruntime.NewFakeRuntime()
	svc := NewContainerService(db, runtime).(*ContainerServiceImpl)
	return repository.NewContainerRepository(db), svc, runtime, userID, authSvc
}

func TestContainerServiceDatabaseLifecycleOwnershipAndIdempotency(t *testing.T) {
	_, svc, _, userID, authSvc := setupContainerIntegration(t)
	otherUserID, _ := registerWalletTestUser(t, svc.db, authSvc, "container-other")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	created, err := svc.CreateContainer(ctx, userID, "python-basic", "container-create-1")
	if err != nil {
		t.Fatalf("CreateContainer(): %v", err)
	}
	if created.Container.State != ContainerStateProvisioning || created.Job.State != ContainerJobQueued {
		t.Fatalf("new container/job state = %s/%s, want provisioning/queued", created.Container.State, created.Job.State)
	}

	replayed, err := svc.CreateContainer(ctx, userID, "python-basic", "container-create-1")
	if err != nil {
		t.Fatalf("CreateContainer() replay: %v", err)
	}
	if replayed.Container.ID != created.Container.ID || replayed.Job.ID != created.Job.ID {
		t.Fatal("create replay returned a different container or job")
	}
	if _, err := svc.CreateContainer(ctx, userID, "go-basic", "container-create-1"); !errors.Is(err, ErrContainerIdempotencyConflict) {
		t.Fatalf("same key with changed template error = %v, want conflict", err)
	}

	processed, err := svc.ProcessNextJob(ctx, "worker-test-1")
	if err != nil || !processed {
		t.Fatalf("ProcessNextJob(create) = %v, %v; want true, nil", processed, err)
	}
	container, err := svc.GetContainer(ctx, created.Container.ID, userID)
	if err != nil || container.State != ContainerStateStopped {
		t.Fatalf("created container = %+v, error=%v; want stopped", container, err)
	}

	started, err := svc.StartContainer(ctx, container.ID, userID, "container-start-1")
	if err != nil {
		t.Fatalf("StartContainer(): %v", err)
	}
	if started.Container.State != ContainerStateStarting || started.Job.State != ContainerJobQueued {
		t.Fatalf("start queued state = %s/%s", started.Container.State, started.Job.State)
	}
	if _, err := svc.StopContainer(ctx, container.ID, userID, "container-start-1"); !errors.Is(err, ErrContainerIdempotencyConflict) {
		t.Fatalf("reusing key for another action error = %v, want conflict", err)
	}
	processed, err = svc.ProcessNextJob(ctx, "worker-test-1")
	if err != nil || !processed {
		t.Fatalf("ProcessNextJob(start) = %v, %v", processed, err)
	}
	container, err = svc.GetContainer(ctx, container.ID, userID)
	if err != nil || container.State != ContainerStateRunning {
		t.Fatalf("running container = %+v, error=%v", container, err)
	}

	if _, err := svc.StopContainer(ctx, container.ID, userID, "container-stop-1"); err != nil {
		t.Fatalf("StopContainer(): %v", err)
	}
	if processed, err = svc.ProcessNextJob(ctx, "worker-test-1"); err != nil || !processed {
		t.Fatalf("ProcessNextJob(stop) = %v, %v", processed, err)
	}
	container, err = svc.GetContainer(ctx, container.ID, userID)
	if err != nil || container.State != ContainerStateStopped {
		t.Fatalf("stopped container = %+v, error=%v", container, err)
	}

	if _, err := svc.RemoveContainer(ctx, container.ID, userID, "container-remove-1"); err != nil {
		t.Fatalf("RemoveContainer(): %v", err)
	}
	if processed, err = svc.ProcessNextJob(ctx, "worker-test-1"); err != nil || !processed {
		t.Fatalf("ProcessNextJob(remove) = %v, %v", processed, err)
	}
	container, err = svc.GetContainer(ctx, container.ID, userID)
	if err != nil || container.State != ContainerStateDeleted {
		t.Fatalf("removed container = %+v, error=%v", container, err)
	}

	jobs, err := svc.ListContainerJobs(ctx, container.ID, userID)
	if err != nil {
		t.Fatalf("ListContainerJobs(): %v", err)
	}
	if len(jobs) != 4 {
		t.Fatalf("job count = %d, want 4", len(jobs))
	}
	for _, job := range jobs {
		if job.State != ContainerJobSucceeded {
			t.Errorf("job %s state = %q, want succeeded", job.ID, job.State)
		}
	}

	if _, err := svc.GetContainer(ctx, container.ID, otherUserID); !errors.Is(err, ErrContainerNotFound) {
		t.Fatalf("other user's GetContainer() error = %v, want not found", err)
	}
	if _, err := svc.StartContainer(ctx, container.ID, otherUserID, "foreign-start"); !errors.Is(err, ErrContainerNotFound) {
		t.Fatalf("other user's StartContainer() error = %v, want not found", err)
	}
	if _, err := svc.ListContainerJobs(ctx, container.ID, otherUserID); !errors.Is(err, ErrContainerNotFound) {
		t.Fatalf("other user's ListContainerJobs() error = %v, want not found", err)
	}
	otherContainers, err := svc.ListContainers(ctx, otherUserID)
	if err != nil || len(otherContainers) != 0 {
		t.Fatalf("other user's container list = %v, %v; want empty", otherContainers, err)
	}
}

func TestContainerServiceDatabaseRetriesFailedRuntimeOperation(t *testing.T) {
	_, svc, runtime, userID, _ := setupContainerIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	created, err := svc.CreateContainer(ctx, userID, "node-basic", "container-retry-create")
	if err != nil {
		t.Fatal(err)
	}
	runtime.FailNext(containerruntime.OperationCreate, errors.New("deliberate test failure"))
	processed, err := svc.ProcessNextJob(ctx, "worker-retry")
	if err != nil || !processed {
		t.Fatalf("failed attempt ProcessNextJob() = %v, %v", processed, err)
	}

	job, err := svc.containers.GetJobByUserAndIdempotencyKey(ctx, svc.db, userID, "container-retry-create")
	if err != nil || job.State != ContainerJobRetryable || job.AttemptCount != 1 {
		t.Fatalf("retry job = %+v, error=%v; want retryable attempt 1", job, err)
	}
	container, err := svc.GetContainer(ctx, created.Container.ID, userID)
	if err != nil || container.State != ContainerStateProvisioning {
		t.Fatalf("container after retryable create = %+v, error=%v", container, err)
	}

	processed, err = svc.ProcessNextJob(ctx, "worker-retry")
	if err != nil || !processed {
		t.Fatalf("retry ProcessNextJob() = %v, %v", processed, err)
	}
	job, err = svc.containers.GetJobByUserAndIdempotencyKey(ctx, svc.db, userID, "container-retry-create")
	if err != nil || job.State != ContainerJobSucceeded || job.AttemptCount != 2 {
		t.Fatalf("completed retry job = %+v, error=%v; want succeeded attempt 2", job, err)
	}

	runtime.FailNext(containerruntime.OperationStart, errors.New("deliberate start failure"))
	if _, err := svc.StartContainer(ctx, created.Container.ID, userID, "container-retry-start"); err != nil {
		t.Fatal(err)
	}
	processed, err = svc.ProcessNextJob(ctx, "worker-retry")
	if err != nil || !processed {
		t.Fatalf("failed start ProcessNextJob() = %v, %v", processed, err)
	}
	container, err = svc.GetContainer(ctx, created.Container.ID, userID)
	if err != nil || container.State != ContainerStateStopped {
		t.Fatalf("container after failed start = %+v, error=%v; want stopped", container, err)
	}
	if _, err := svc.containers.GetJobByUserAndIdempotencyKey(ctx, svc.db, userID, "container-retry-start"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartContainer(ctx, created.Container.ID, userID, "container-start-while-retry-pending"); !errors.Is(err, ErrContainerOperationPending) {
		t.Fatalf("new action while a retryable job exists = %v, want ErrContainerOperationPending", err)
	}
	processed, err = svc.ProcessNextJob(ctx, "worker-retry")
	if err != nil || !processed {
		t.Fatalf("retry start ProcessNextJob() = %v, %v", processed, err)
	}
	container, err = svc.GetContainer(ctx, created.Container.ID, userID)
	if err != nil || container.State != ContainerStateRunning {
		t.Fatalf("container after successful start retry = %+v, error=%v", container, err)
	}
}

func TestContainerRepositoryLeaseReclaimAndExhaustedRecovery(t *testing.T) {
	repo, svc, _, userID, _ := setupContainerIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	created, err := svc.CreateContainer(ctx, userID, "go-basic", "container-lease-test")
	if err != nil {
		t.Fatal(err)
	}
	first, err := repo.ClaimNextJob(ctx, svc.db, "worker-A", containerLeaseSeconds)
	if err != nil || first.ID != created.Job.ID || first.AttemptCount != 1 {
		t.Fatalf("first claim = %+v, error=%v", first, err)
	}
	if _, err := repo.ClaimNextJob(ctx, svc.db, "worker-B", containerLeaseSeconds); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("second worker claimed an active lease: %v", err)
	}
	if _, err := svc.db.Exec(ctx, `UPDATE container_jobs SET lease_until = NOW() - INTERVAL '1 second' WHERE id = $1`, first.ID); err != nil {
		t.Fatal(err)
	}
	second, err := repo.ClaimNextJob(ctx, svc.db, "worker-B", containerLeaseSeconds)
	if err != nil || second.ID != first.ID || second.AttemptCount != 2 || second.LeaseOwner == nil || *second.LeaseOwner != "worker-B" {
		t.Fatalf("reclaimed job = %+v, error=%v", second, err)
	}

	if _, err := svc.db.Exec(ctx, `UPDATE container_jobs SET attempt_count = max_attempts, lease_until = NOW() - INTERVAL '1 second' WHERE id = $1`, second.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecoverExhaustedJobs(ctx, svc.db); err != nil {
		t.Fatalf("RecoverExhaustedJobs(): %v", err)
	}
	failed, err := repo.GetJobByUserAndIdempotencyKey(ctx, svc.db, userID, "container-lease-test")
	if err != nil || failed.State != ContainerJobFailed {
		t.Fatalf("exhausted job = %+v, error=%v; want failed", failed, err)
	}
	container, err := svc.GetContainer(ctx, created.Container.ID, userID)
	if err != nil || container.State != ContainerStateFailed {
		t.Fatalf("container after exhausted create lease = %+v, error=%v; want failed", container, err)
	}
}

func TestContainerServiceConcurrentCreateUsesOneIdempotentJob(t *testing.T) {
	_, svc, _, userID, _ := setupContainerIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	const workers = 8
	results := make(chan string, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func() {
			result, err := svc.CreateContainer(ctx, userID, "python-basic", "container-concurrent-create")
			if err != nil {
				errs <- err
				return
			}
			results <- fmt.Sprintf("%s:%s", result.Container.ID, result.Job.ID)
		}()
	}
	var expected string
	for i := 0; i < workers; i++ {
		select {
		case err := <-errs:
			t.Fatalf("concurrent create: %v", err)
		case result := <-results:
			if expected == "" {
				expected = result
			} else if result != expected {
				t.Fatalf("concurrent create returned different IDs: %q != %q", result, expected)
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for concurrent create calls")
		}
	}
}
