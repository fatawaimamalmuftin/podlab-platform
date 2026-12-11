.PHONY: build test test-integration test-integration-env vet run run-worker fmt db-up db-down migrate migrate-bootstrap migrate-test-db help

BACKEND_DIR := backend
COMPOSE_FILE := deploy/docker-compose.yml
COMPOSE := docker compose --env-file .env -f $(COMPOSE_FILE)

help:
	@echo "PodLab Makefile"
	@echo "  build     - build the Go backend"
	@echo "  test      - run Go tests (database integration skipped)"
	@echo "  test-integration - require explicit separate test DB environment variables"
	@echo "  test-integration-env - run DB tests without reading .env"
	@echo "  vet       - run go vet"
	@echo "  run       - run API as podlab_runtime using private secret files"
	@echo "  run-worker - run FakeRuntime worker as podlab_runtime using private secret files"
	@echo "  db-up     - start PostgreSQL with loopback-only port binding (Compose reads .env)"
	@echo "  db-down   - stop PostgreSQL without removing its volume"
	@echo "  migrate-bootstrap - initial schema only, before role handover"
	@echo "  migrate   - apply SQL migrations as podlab_owner using podlab_migrator"
	@echo "  migrate-test-db - apply migrations to the isolated integration-test database"

build:
	cd $(BACKEND_DIR) && go build ./...

test:
	cd $(BACKEND_DIR) && go test ./... -count=1

test-integration: test-integration-env

test-integration-env:
	@test "$$(printenv PODLAB_RUN_DB_INTEGRATION)" = "1" || (echo "Set PODLAB_RUN_DB_INTEGRATION=1 first" && exit 1)
	@test "$$(printenv PODLAB_TEST_DB_USER)" = "podlab_test" || (echo "Refusing integration tests unless PODLAB_TEST_DB_USER=podlab_test" && exit 1)
	@test "$$(printenv PODLAB_TEST_DB_NAME)" = "podlab_test" || (echo "Refusing integration tests unless PODLAB_TEST_DB_NAME=podlab_test" && exit 1)
	@test -n "$$(printenv PODLAB_TEST_DB_PASSWORD)$(printenv PODLAB_TEST_DB_PASSWORD_FILE)" || (echo "Set a dedicated test database password or password file" && exit 1)
	cd $(BACKEND_DIR) && GOPROXY=off go test ./... -count=1

vet:
	cd $(BACKEND_DIR) && go vet ./...

fmt:
	cd $(BACKEND_DIR) && go fmt ./...

run:
	PODLAB_API_PORT=8080 ./scripts/local/run-api-runtime-role.sh

run-worker:
	./scripts/local/run-worker-runtime-role.sh

db-up:
	$(COMPOSE) up -d postgres redis

db-down:
	$(COMPOSE) down

migrate-bootstrap:
	./scripts/local/migrate-bootstrap.sh

migrate-test-db:
	./scripts/local/migrate-test-db.sh

migrate:
	./scripts/local/migrate-as-owner.sh
