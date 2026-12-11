# PodLab — Container Management Design (Phase 5)

Status: local FakeRuntime slice implemented and tested. Docker-backed runtime remains a separate approval and security-review gate.

## Goals

Build a local-only, portfolio-grade managed-container workflow without exposing the host to arbitrary code execution. The first implementation must use a deterministic in-memory FakeRuntime; it must not call Docker or another host runtime.

## Explicit non-goals

- No Docker socket access, Docker SDK/CLI calls, image pulls, or real container creation.
- No arbitrary image, command, entrypoint, arguments, environment variables, mounts, devices, capabilities, network mode, or host port input from clients.
- No privileged containers, host networking, host filesystem mounts, Docker socket mounts, or public port exposure.
- No cleanup/prune/delete of existing Docker resources.
- No production multi-tenant isolation claim.
- FakeRuntime state is process-local and ephemeral. Run one FakeRuntime worker process for the current POC; do not run multiple independent FakeRuntime workers or expect runtime state to survive a worker restart.

## Proposed module boundaries

- domain: template, managed container, job state and safe error codes.
- containerruntime: small Runtime interface and deterministic FakeRuntime.
- repository: PostgreSQL persistence for managed containers and jobs.
- service: owner checks, state transitions, idempotency, job orchestration.
- handler: authenticated HTTP endpoints; accepts only template code or lifecycle intent.
- worker: later process that claims persisted jobs; FakeRuntime first. Real Docker worker is a separate approval gate.

Keep the existing handler -> service -> repository flow and beginner-readable code. Do not create microservices or introduce Redis for this module.

## Template policy

Templates are compiled/server-side constants, not database or client-supplied executable configuration. Each entry should define:
- stable code and human-readable display name;
- fixed image reference pinned by digest before any Docker-backed phase;
- documented purpose;
- CPU, memory, PID, disk/log, and wall-clock limits;
- non-root user requirement;
- read-only root filesystem where compatible;
- drop all Linux capabilities and disallow privilege escalation;
- no host mounts, devices, host network, or Docker socket;
- no public host port mapping.

For FakeRuntime-only tests, use inert descriptive image identifiers; do not pull them.

## Runtime interface and FakeRuntime

Keep the interface small. Candidate operations: Create, Start, Stop, and Remove, each taking a context and an opaque runtime ID. Create receives only a validated server-owned template value. FakeRuntime should:
- be deterministic and in-memory;
- return stable fake IDs for test assertions;
- support injected failures for each operation;
- never execute commands or contact the host;
- expose no arbitrary command/exec method.

## Persistence and job model

Use PostgreSQL as the source of truth. Additive schema proposal:
- container_templates only if templates need versioned metadata; otherwise keep allowlist in code initially.
- containers: UUID, owner user ID, template code/version, safe lifecycle state, opaque runtime ID nullable, timestamps.
- container_jobs: UUID, owner/container relation, action, state, attempt count, idempotency key + request hash, lease owner/expiry, safe error code, timestamps.

Do not store raw runtime error output if it can contain host details or secrets. Do not expose runtime IDs or host paths to clients.

## State machine

Container states: provisioning, stopped, starting, running, stopping, deleting, deleted, failed.

Job states: queued, running, succeeded, failed, retryable.

Only valid transitions should be accepted. Duplicate idempotency keys with the same canonical request return the existing job/result; the same key with a different request conflicts. A worker claims jobs transactionally with a lease (PostgreSQL FOR UPDATE SKIP LOCKED is a candidate), executes the FakeRuntime operation outside the DB transaction, then persists the outcome. Expired leases may be reclaimed with bounded attempts.

Do not physically delete user or billing history as part of container removal. A remove action should become a lifecycle/tombstone state; retention policy is a later decision.

## API shape (proposal only)

- GET /api/v1/container-templates
- POST /api/v1/containers — accepts only template_code and idempotency key.
- GET /api/v1/containers
- GET /api/v1/containers/:id
- POST /api/v1/containers/:id/start
- POST /api/v1/containers/:id/stop
- POST /api/v1/containers/:id/remove
- GET /api/v1/containers/:id/jobs

All routes require authentication. The user identity comes only from the access token; never accept an owner/user ID from the request. Every read and mutation must enforce ownership server-side.

## Required tests before Docker review

- Template allowlist rejects unknown codes and ignores/rejects executable client fields.
- FakeRuntime create/start/stop/remove success and injected failures.
- Invalid state transitions and duplicate/replayed jobs.
- Two-user IDOR tests for list/get/start/stop/remove/job history.
- Worker lease contention, expiry, bounded retry, and crash/reclaim behavior.
- No host runtime calls in unit/integration test paths.
- No public port or network configuration in API input or template data.

## Docker approval gate

A separate written review must document:
- whether Docker is rootful or rootless and the host account's effective privileges;
- socket path and access controls;
- pinned image provenance/digests and update policy;
- namespace, cgroup, seccomp, AppArmor/SELinux, capability and filesystem constraints;
- CPU/memory/PID/disk/log/time limits;
- egress and port-binding policy;
- worker process identity and blast radius;
- safe stop/remove behavior and evidence of no unrelated resource impact.

Until that review is complete and the user explicitly approves Docker-backed work, the runtime remains FakeRuntime only.
