package repository

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type Container struct {
	ID              string
	UserID          string
	TemplateCode    string
	TemplateVersion int
	State           string
	RuntimeID       *string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type ContainerJob struct {
	ID             string
	ContainerID    string
	UserID         string
	Action         string
	State          string
	AttemptCount   int
	MaxAttempts    int
	IdempotencyKey string
	RequestHash    string
	PreviousState  *string
	LeaseOwner     *string
	LeaseUntil     *time.Time
	ErrorCode      *string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	StartedAt      *time.Time
	FinishedAt     *time.Time
}

type ContainerRepository struct {
	db executor
}

func NewContainerRepository(db executor) *ContainerRepository {
	return &ContainerRepository{db: db}
}

func (r *ContainerRepository) CreateContainer(ctx context.Context, ex executor, c *Container) (*Container, error) {
	const q = `
INSERT INTO containers (user_id, template_code, template_version, state)
VALUES ($1, $2, $3, $4)
RETURNING id, user_id, template_code, template_version, state, runtime_id, created_at, updated_at`
	return scanContainer(ex.QueryRow(ctx, q, c.UserID, c.TemplateCode, c.TemplateVersion, c.State))
}

func (r *ContainerRepository) GetContainerByIDForUser(ctx context.Context, ex executor, id, userID string) (*Container, error) {
	const q = `
SELECT id, user_id, template_code, template_version, state, runtime_id, created_at, updated_at
FROM containers WHERE id = $1 AND user_id = $2`
	return scanContainer(ex.QueryRow(ctx, q, id, userID))
}

func (r *ContainerRepository) GetContainerByIDForUserForUpdate(ctx context.Context, ex executor, id, userID string) (*Container, error) {
	const q = `
SELECT id, user_id, template_code, template_version, state, runtime_id, created_at, updated_at
FROM containers WHERE id = $1 AND user_id = $2 FOR UPDATE`
	return scanContainer(ex.QueryRow(ctx, q, id, userID))
}

func (r *ContainerRepository) ListContainersByUser(ctx context.Context, ex executor, userID string) ([]*Container, error) {
	const q = `
SELECT id, user_id, template_code, template_version, state, runtime_id, created_at, updated_at
FROM containers WHERE user_id = $1 ORDER BY created_at DESC, id DESC`
	rows, err := ex.Query(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]*Container, 0)
	for rows.Next() {
		item, err := scanContainer(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

func (r *ContainerRepository) UpdateContainer(ctx context.Context, ex executor, id, userID, state string, runtimeID *string) (*Container, error) {
	const q = `
UPDATE containers
SET state = $3, runtime_id = $4, updated_at = NOW()
WHERE id = $1 AND user_id = $2
RETURNING id, user_id, template_code, template_version, state, runtime_id, created_at, updated_at`
	return scanContainer(ex.QueryRow(ctx, q, id, userID, state, runtimeID))
}

// LockIdempotencyKey serializes operations using the same per-user key
// before checking/inserting its durable job row.
func (r *ContainerRepository) LockIdempotencyKey(ctx context.Context, ex executor, userID, key string) error {
	_, err := ex.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", userID+":"+key)
	return err
}

// RecoverExhaustedJobs fails expired leases that already used all attempts
// and restores the container to the state recorded before that operation.
func (r *ContainerRepository) RecoverExhaustedJobs(ctx context.Context, ex executor) error {
	const q = `
WITH exhausted AS (
    UPDATE container_jobs
    SET state = 'failed', lease_owner = NULL, lease_until = NULL,
        error_code = 'runtime_operation_failed', finished_at = NOW(), updated_at = NOW()
    WHERE state = 'running' AND lease_until < NOW() AND attempt_count >= max_attempts
    RETURNING container_id, user_id, previous_container_state
)
UPDATE containers AS c
SET state = COALESCE(exhausted.previous_container_state, 'failed'),
    updated_at = NOW()
FROM exhausted
WHERE c.id = exhausted.container_id AND c.user_id = exhausted.user_id`
	_, err := ex.Exec(ctx, q)
	return err
}

func (r *ContainerRepository) GetJobByUserAndIdempotencyKey(ctx context.Context, ex executor, userID, key string) (*ContainerJob, error) {
	const q = `
SELECT id, container_id, user_id, action, state, attempt_count, max_attempts,
       idempotency_key, request_hash, previous_container_state, lease_owner,
       lease_until, error_code, created_at, updated_at, started_at, finished_at
FROM container_jobs WHERE user_id = $1 AND idempotency_key = $2`
	return scanContainerJob(ex.QueryRow(ctx, q, userID, key))
}

func (r *ContainerRepository) GetActiveJobByContainer(ctx context.Context, ex executor, containerID, userID string) (*ContainerJob, error) {
	const q = `
SELECT id, container_id, user_id, action, state, attempt_count, max_attempts,
       idempotency_key, request_hash, previous_container_state, lease_owner,
       lease_until, error_code, created_at, updated_at, started_at, finished_at
FROM container_jobs
WHERE container_id = $1 AND user_id = $2
  AND state IN ('queued', 'running', 'retryable')
ORDER BY created_at, id
LIMIT 1`
	return scanContainerJob(ex.QueryRow(ctx, q, containerID, userID))
}

func (r *ContainerRepository) CreateJob(ctx context.Context, ex executor, job *ContainerJob) (*ContainerJob, error) {
	const q = `
INSERT INTO container_jobs (
    container_id, user_id, action, state, max_attempts,
    idempotency_key, request_hash, previous_container_state)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING id, container_id, user_id, action, state, attempt_count, max_attempts,
          idempotency_key, request_hash, previous_container_state, lease_owner,
          lease_until, error_code, created_at, updated_at, started_at, finished_at`
	return scanContainerJob(ex.QueryRow(ctx, q,
		job.ContainerID, job.UserID, job.Action, job.State, job.MaxAttempts,
		job.IdempotencyKey, job.RequestHash, job.PreviousState,
	))
}

func (r *ContainerRepository) ListJobsByContainerAndUser(ctx context.Context, ex executor, containerID, userID string) ([]*ContainerJob, error) {
	const q = `
SELECT id, container_id, user_id, action, state, attempt_count, max_attempts,
       idempotency_key, request_hash, previous_container_state, lease_owner,
       lease_until, error_code, created_at, updated_at, started_at, finished_at
FROM container_jobs WHERE container_id = $1 AND user_id = $2
ORDER BY created_at DESC, id DESC`
	rows, err := ex.Query(ctx, q, containerID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]*ContainerJob, 0)
	for rows.Next() {
		item, err := scanContainerJob(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

// ClaimNextJob leases one queued/retryable job or reclaims an expired lease.
func (r *ContainerRepository) ClaimNextJob(ctx context.Context, ex executor, workerID string, leaseSeconds int) (*ContainerJob, error) {
	const q = `
WITH next_job AS (
    SELECT id FROM container_jobs
    WHERE attempt_count < max_attempts
      AND (state IN ('queued', 'retryable') OR (state = 'running' AND lease_until < NOW()))
    ORDER BY created_at, id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
UPDATE container_jobs AS job
SET state = 'running',
    attempt_count = job.attempt_count + 1,
    lease_owner = $1,
    lease_until = NOW() + ($2 * INTERVAL '1 second'),
    started_at = COALESCE(job.started_at, NOW()),
    updated_at = NOW(),
    error_code = NULL
FROM next_job
WHERE job.id = next_job.id
RETURNING job.id, job.container_id, job.user_id, job.action, job.state,
          job.attempt_count, job.max_attempts, job.idempotency_key,
          job.request_hash, job.previous_container_state, job.lease_owner,
          job.lease_until, job.error_code, job.created_at, job.updated_at,
          job.started_at, job.finished_at`
	return scanContainerJob(ex.QueryRow(ctx, q, workerID, leaseSeconds))
}

func (r *ContainerRepository) CompleteJob(ctx context.Context, ex executor, jobID, workerID string) error {
	const q = `
UPDATE container_jobs
SET state = 'succeeded', lease_owner = NULL, lease_until = NULL,
    error_code = NULL, finished_at = NOW(), updated_at = NOW()
WHERE id = $1 AND state = 'running' AND lease_owner = $2`
	tag, err := ex.Exec(ctx, q, jobID, workerID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	return nil
}

func (r *ContainerRepository) FailJob(ctx context.Context, ex executor, jobID, workerID, errorCode string, retryable bool) error {
	state := "failed"
	if retryable {
		state = "retryable"
	}
	const q = `
UPDATE container_jobs
SET state = $3, lease_owner = NULL, lease_until = NULL,
    error_code = $4, finished_at = CASE WHEN $3 = 'failed' THEN NOW() ELSE NULL END,
    updated_at = NOW()
WHERE id = $1 AND state = 'running' AND lease_owner = $2`
	tag, err := ex.Exec(ctx, q, jobID, workerID, state, errorCode)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	return nil
}

func scanContainer(row pgx.Row) (*Container, error) {
	var c Container
	var runtimeID pgtype.Text
	err := row.Scan(&c.ID, &c.UserID, &c.TemplateCode, &c.TemplateVersion, &c.State,
		&runtimeID, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if runtimeID.Valid {
		c.RuntimeID = &runtimeID.String
	}
	return &c, nil
}

func scanContainerJob(row pgx.Row) (*ContainerJob, error) {
	var job ContainerJob
	var previousState, leaseOwner, errorCode pgtype.Text
	var leaseUntil, startedAt, finishedAt pgtype.Timestamptz
	err := row.Scan(&job.ID, &job.ContainerID, &job.UserID, &job.Action, &job.State,
		&job.AttemptCount, &job.MaxAttempts, &job.IdempotencyKey, &job.RequestHash,
		&previousState, &leaseOwner, &leaseUntil, &errorCode, &job.CreatedAt,
		&job.UpdatedAt, &startedAt, &finishedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if previousState.Valid {
		job.PreviousState = &previousState.String
	}
	if leaseOwner.Valid {
		job.LeaseOwner = &leaseOwner.String
	}
	if leaseUntil.Valid {
		job.LeaseUntil = &leaseUntil.Time
	}
	if errorCode.Valid {
		job.ErrorCode = &errorCode.String
	}
	if startedAt.Valid {
		job.StartedAt = &startedAt.Time
	}
	if finishedAt.Valid {
		job.FinishedAt = &finishedAt.Time
	}
	return &job, nil
}
