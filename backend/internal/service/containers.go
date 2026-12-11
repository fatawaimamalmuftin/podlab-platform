package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"podlab/internal/containerruntime"
	"podlab/internal/platform/postgres"
	"podlab/internal/repository"
)

const (
	ContainerStateProvisioning = "provisioning"
	ContainerStateStopped      = "stopped"
	ContainerStateStarting     = "starting"
	ContainerStateRunning      = "running"
	ContainerStateStopping     = "stopping"
	ContainerStateDeleting     = "deleting"
	ContainerStateDeleted      = "deleted"
	ContainerStateFailed       = "failed"

	ContainerJobQueued    = "queued"
	ContainerJobRunning   = "running"
	ContainerJobRetryable = "retryable"
	ContainerJobSucceeded = "succeeded"
	ContainerJobFailed    = "failed"

	ContainerActionCreate = "create"
	ContainerActionStart  = "start"
	ContainerActionStop   = "stop"
	ContainerActionRemove = "remove"

	containerMaxAttempts  = 3
	containerLeaseSeconds = 30
)

var (
	ErrContainerInvalidID             = errors.New("container ID must be a valid UUID")
	ErrContainerInvalidTemplate       = errors.New("unknown container template")
	ErrContainerInvalidIdempotencyKey = errors.New("idempotency key is required and must be at most 128 characters")
	ErrContainerIdempotencyConflict   = errors.New("idempotency key was already used with a different request")
	ErrContainerNotFound              = errors.New("container not found")
	ErrContainerInvalidState          = errors.New("container is not in a state that allows this action")
	ErrContainerOperationPending      = errors.New("container already has an active job")
	ErrContainerInvalidWorker         = errors.New("worker ID is required and must be at most 128 characters")
)

var containerIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type ContainerTemplateDTO struct {
	Code              string `json:"code"`
	Name              string `json:"name"`
	Description       string `json:"description"`
	CPUQuotaMilli     int    `json:"cpu_quota_milli"`
	MemoryLimitMB     int    `json:"memory_limit_mb"`
	PIDsLimit         int    `json:"pids_limit"`
	MaxRuntimeSeconds int    `json:"max_runtime_seconds"`
}

type ContainerDTO struct {
	ID              string    `json:"id"`
	TemplateCode    string    `json:"template_code"`
	TemplateVersion int       `json:"template_version"`
	State           string    `json:"state"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type ContainerJobDTO struct {
	ID           string     `json:"id"`
	ContainerID  string     `json:"container_id"`
	Action       string     `json:"action"`
	State        string     `json:"state"`
	AttemptCount int        `json:"attempt_count"`
	MaxAttempts  int        `json:"max_attempts"`
	ErrorCode    string     `json:"error_code,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
}

type ContainerResultDTO struct {
	Container *ContainerDTO    `json:"container"`
	Job       *ContainerJobDTO `json:"job"`
}

type ContainerService interface {
	ListTemplates() []ContainerTemplateDTO
	CreateContainer(ctx context.Context, userID, templateCode, idempotencyKey string) (*ContainerResultDTO, error)
	ListContainers(ctx context.Context, userID string) ([]*ContainerDTO, error)
	GetContainer(ctx context.Context, containerID, userID string) (*ContainerDTO, error)
	StartContainer(ctx context.Context, containerID, userID, idempotencyKey string) (*ContainerResultDTO, error)
	StopContainer(ctx context.Context, containerID, userID, idempotencyKey string) (*ContainerResultDTO, error)
	RemoveContainer(ctx context.Context, containerID, userID, idempotencyKey string) (*ContainerResultDTO, error)
	ListContainerJobs(ctx context.Context, containerID, userID string) ([]*ContainerJobDTO, error)
	ProcessNextJob(ctx context.Context, workerID string) (bool, error)
}

type ContainerServiceImpl struct {
	containers *repository.ContainerRepository
	db         *postgres.Pool
	runtime    containerruntime.Runtime
}

func NewContainerService(db *postgres.Pool, runtime containerruntime.Runtime) ContainerService {
	return &ContainerServiceImpl{
		containers: repository.NewContainerRepository(db),
		db:         db,
		runtime:    runtime,
	}
}

func (s *ContainerServiceImpl) ListTemplates() []ContainerTemplateDTO {
	items := containerruntime.ListTemplates()
	out := make([]ContainerTemplateDTO, 0, len(items))
	for _, item := range items {
		out = append(out, ContainerTemplateDTO{
			Code: item.Code, Name: item.Name, Description: item.Description,
			CPUQuotaMilli: item.CPUQuotaMilli, MemoryLimitMB: item.MemoryLimitMB,
			PIDsLimit: item.PIDsLimit, MaxRuntimeSeconds: item.MaxRuntimeSeconds,
		})
	}
	return out
}

func (s *ContainerServiceImpl) CreateContainer(ctx context.Context, userID, templateCode, idempotencyKey string) (*ContainerResultDTO, error) {
	templateCode = strings.TrimSpace(templateCode)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if _, err := containerruntime.GetTemplate(templateCode); err != nil {
		return nil, ErrContainerInvalidTemplate
	}
	if err := validateContainerIdempotencyKey(idempotencyKey); err != nil {
		return nil, err
	}
	requestHash := containerRequestHash(userID, ContainerActionCreate, "", templateCode)

	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if err := s.containers.LockIdempotencyKey(ctx, tx, userID, idempotencyKey); err != nil {
		return nil, err
	}
	existing, err := s.containers.GetJobByUserAndIdempotencyKey(ctx, tx, userID, idempotencyKey)
	if err == nil {
		if existing.RequestHash != requestHash {
			return nil, ErrContainerIdempotencyConflict
		}
		container, err := s.containers.GetContainerByIDForUser(ctx, tx, existing.ContainerID, userID)
		if err != nil {
			return nil, mapContainerNotFound(err)
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		return &ContainerResultDTO{Container: toContainerDTO(container), Job: toContainerJobDTO(existing)}, nil
	}
	if !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}

	container, err := s.containers.CreateContainer(ctx, tx, &repository.Container{
		UserID: userID, TemplateCode: templateCode, TemplateVersion: 1,
		State: ContainerStateProvisioning,
	})
	if err != nil {
		return nil, err
	}

	job, err := s.containers.CreateJob(ctx, tx, &repository.ContainerJob{
		ContainerID: container.ID, UserID: userID, Action: ContainerActionCreate,
		State: ContainerJobQueued, MaxAttempts: containerMaxAttempts,
		IdempotencyKey: idempotencyKey, RequestHash: requestHash,
	})
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &ContainerResultDTO{Container: toContainerDTO(container), Job: toContainerJobDTO(job)}, nil
}

func (s *ContainerServiceImpl) ListContainers(ctx context.Context, userID string) ([]*ContainerDTO, error) {
	items, err := s.containers.ListContainersByUser(ctx, s.db, userID)
	if err != nil {
		return nil, err
	}
	out := make([]*ContainerDTO, 0, len(items))
	for _, item := range items {
		out = append(out, toContainerDTO(item))
	}
	return out, nil
}

func (s *ContainerServiceImpl) GetContainer(ctx context.Context, containerID, userID string) (*ContainerDTO, error) {
	if err := validateContainerID(containerID); err != nil {
		return nil, err
	}
	container, err := s.containers.GetContainerByIDForUser(ctx, s.db, containerID, userID)
	if err != nil {
		return nil, mapContainerNotFound(err)
	}
	return toContainerDTO(container), nil
}

func (s *ContainerServiceImpl) StartContainer(ctx context.Context, containerID, userID, key string) (*ContainerResultDTO, error) {
	return s.queueAction(ctx, containerID, userID, key, ContainerActionStart)
}

func (s *ContainerServiceImpl) StopContainer(ctx context.Context, containerID, userID, key string) (*ContainerResultDTO, error) {
	return s.queueAction(ctx, containerID, userID, key, ContainerActionStop)
}

func (s *ContainerServiceImpl) RemoveContainer(ctx context.Context, containerID, userID, key string) (*ContainerResultDTO, error) {
	return s.queueAction(ctx, containerID, userID, key, ContainerActionRemove)
}

func (s *ContainerServiceImpl) queueAction(ctx context.Context, containerID, userID, key, action string) (*ContainerResultDTO, error) {
	if err := validateContainerID(containerID); err != nil {
		return nil, err
	}
	key = strings.TrimSpace(key)
	if err := validateContainerIdempotencyKey(key); err != nil {
		return nil, err
	}
	requestHash := containerRequestHash(userID, action, containerID, "")

	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if err := s.containers.LockIdempotencyKey(ctx, tx, userID, key); err != nil {
		return nil, err
	}
	existing, err := s.containers.GetJobByUserAndIdempotencyKey(ctx, tx, userID, key)
	if err == nil {
		if existing.RequestHash != requestHash {
			return nil, ErrContainerIdempotencyConflict
		}
		container, err := s.containers.GetContainerByIDForUser(ctx, tx, existing.ContainerID, userID)
		if err != nil {
			return nil, mapContainerNotFound(err)
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		return &ContainerResultDTO{Container: toContainerDTO(container), Job: toContainerJobDTO(existing)}, nil
	}
	if !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}

	container, err := s.containers.GetContainerByIDForUserForUpdate(ctx, tx, containerID, userID)
	if err != nil {
		return nil, mapContainerNotFound(err)
	}
	if _, err := s.containers.GetActiveJobByContainer(ctx, tx, containerID, userID); err == nil {
		return nil, ErrContainerOperationPending
	} else if !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}
	previousState := container.State
	nextState, err := nextContainerState(action, previousState)
	if err != nil {
		return nil, err
	}

	updated, err := s.containers.UpdateContainer(ctx, tx, container.ID, userID, nextState, container.RuntimeID)
	if err != nil {
		return nil, err
	}
	job, err := s.containers.CreateJob(ctx, tx, &repository.ContainerJob{
		ContainerID: container.ID, UserID: userID, Action: action,
		State: ContainerJobQueued, MaxAttempts: containerMaxAttempts,
		IdempotencyKey: key, RequestHash: requestHash, PreviousState: &previousState,
	})
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &ContainerResultDTO{Container: toContainerDTO(updated), Job: toContainerJobDTO(job)}, nil
}

func nextContainerState(action, current string) (string, error) {
	switch action {
	case ContainerActionStart:
		if current == ContainerStateStopped {
			return ContainerStateStarting, nil
		}
	case ContainerActionStop:
		if current == ContainerStateRunning {
			return ContainerStateStopping, nil
		}
	case ContainerActionRemove:
		if current == ContainerStateStopped {
			return ContainerStateDeleting, nil
		}
	}
	return "", ErrContainerInvalidState
}

func (s *ContainerServiceImpl) ListContainerJobs(ctx context.Context, containerID, userID string) ([]*ContainerJobDTO, error) {
	if err := validateContainerID(containerID); err != nil {
		return nil, err
	}
	if _, err := s.containers.GetContainerByIDForUser(ctx, s.db, containerID, userID); err != nil {
		return nil, mapContainerNotFound(err)
	}
	items, err := s.containers.ListJobsByContainerAndUser(ctx, s.db, containerID, userID)
	if err != nil {
		return nil, err
	}
	out := make([]*ContainerJobDTO, 0, len(items))
	for _, item := range items {
		out = append(out, toContainerJobDTO(item))
	}
	return out, nil
}

// ProcessNextJob claims at most one durable job. Runtime operations happen
// outside the database transaction; completion is persisted in a new
// transaction guarded by the lease owner.
func (s *ContainerServiceImpl) ProcessNextJob(ctx context.Context, workerID string) (bool, error) {
	workerID = strings.TrimSpace(workerID)
	if workerID == "" || len(workerID) > 128 {
		return false, ErrContainerInvalidWorker
	}
	if err := s.containers.RecoverExhaustedJobs(ctx, s.db); err != nil {
		return false, err
	}

	job, err := s.containers.ClaimNextJob(ctx, s.db, workerID, containerLeaseSeconds)
	if errors.Is(err, repository.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	container, err := s.containers.GetContainerByIDForUser(ctx, s.db, job.ContainerID, job.UserID)
	if err != nil {
		return false, err
	}

	var runtimeID *string
	var operationErr error
	switch job.Action {
	case ContainerActionCreate:
		id, createErr := s.runtime.Create(ctx, container.TemplateCode, job.ID)
		if createErr == nil {
			runtimeID = &id
		}
		operationErr = createErr
	case ContainerActionStart:
		if container.RuntimeID == nil {
			operationErr = errors.New("runtime ID missing")
		} else {
			operationErr = s.runtime.Start(ctx, *container.RuntimeID)
			runtimeID = container.RuntimeID
		}
	case ContainerActionStop:
		if container.RuntimeID == nil {
			operationErr = errors.New("runtime ID missing")
		} else {
			operationErr = s.runtime.Stop(ctx, *container.RuntimeID)
			runtimeID = container.RuntimeID
		}
	case ContainerActionRemove:
		if container.RuntimeID == nil {
			operationErr = errors.New("runtime ID missing")
		} else {
			operationErr = s.runtime.Remove(ctx, *container.RuntimeID)
		}
	default:
		operationErr = errors.New("unknown container job action")
	}

	if operationErr != nil {
		if err := s.failContainerJob(ctx, job, workerID); err != nil {
			return true, err
		}
		return true, nil
	}

	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return true, err
	}
	defer tx.Rollback(ctx)

	locked, err := s.containers.GetContainerByIDForUserForUpdate(ctx, tx, job.ContainerID, job.UserID)
	if err != nil {
		return true, err
	}
	nextState := ContainerStateFailed
	switch job.Action {
	case ContainerActionCreate:
		nextState = ContainerStateStopped
	case ContainerActionStart:
		nextState = ContainerStateRunning
	case ContainerActionStop:
		nextState = ContainerStateStopped
	case ContainerActionRemove:
		nextState = ContainerStateDeleted
	}
	if job.Action == ContainerActionRemove {
		runtimeID = nil
	} else if job.Action != ContainerActionCreate {
		runtimeID = locked.RuntimeID
	}
	if _, err := s.containers.UpdateContainer(ctx, tx, locked.ID, job.UserID, nextState, runtimeID); err != nil {
		return true, err
	}
	if err := s.containers.CompleteJob(ctx, tx, job.ID, workerID); err != nil {
		return true, err
	}
	if err := tx.Commit(ctx); err != nil {
		return true, err
	}
	return true, nil
}

func (s *ContainerServiceImpl) failContainerJob(ctx context.Context, job *repository.ContainerJob, workerID string) error {
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if job.PreviousState != nil {
		container, err := s.containers.GetContainerByIDForUserForUpdate(ctx, tx, job.ContainerID, job.UserID)
		if err != nil {
			return err
		}
		if _, err := s.containers.UpdateContainer(ctx, tx, container.ID, job.UserID, *job.PreviousState, container.RuntimeID); err != nil {
			return err
		}
	}
	retryable := job.AttemptCount < job.MaxAttempts
	if job.PreviousState == nil && !retryable {
		container, err := s.containers.GetContainerByIDForUserForUpdate(ctx, tx, job.ContainerID, job.UserID)
		if err != nil {
			return err
		}
		if _, err := s.containers.UpdateContainer(ctx, tx, container.ID, job.UserID, ContainerStateFailed, container.RuntimeID); err != nil {
			return err
		}
	}
	if err := s.containers.FailJob(ctx, tx, job.ID, workerID, "runtime_operation_failed", retryable); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func validateContainerID(id string) error {
	if !containerIDPattern.MatchString(id) {
		return ErrContainerInvalidID
	}
	return nil
}

func validateContainerIdempotencyKey(key string) error {
	if strings.TrimSpace(key) == "" || len(key) > 128 {
		return ErrContainerInvalidIdempotencyKey
	}
	return nil
}

func containerRequestHash(userID, action, containerID, templateCode string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{userID, action, containerID, templateCode}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func mapContainerNotFound(err error) error {
	if errors.Is(err, repository.ErrNotFound) {
		return ErrContainerNotFound
	}
	return err
}

func toContainerDTO(c *repository.Container) *ContainerDTO {
	return &ContainerDTO{
		ID: c.ID, TemplateCode: c.TemplateCode, TemplateVersion: c.TemplateVersion,
		State: c.State, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

func toContainerJobDTO(job *repository.ContainerJob) *ContainerJobDTO {
	out := &ContainerJobDTO{
		ID: job.ID, ContainerID: job.ContainerID, Action: job.Action, State: job.State,
		AttemptCount: job.AttemptCount, MaxAttempts: job.MaxAttempts,
		CreatedAt: job.CreatedAt, UpdatedAt: job.UpdatedAt,
		StartedAt: job.StartedAt, FinishedAt: job.FinishedAt,
	}
	if job.ErrorCode != nil {
		out.ErrorCode = *job.ErrorCode
	}
	return out
}
