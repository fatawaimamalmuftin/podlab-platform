# PodLab

PodLab is a full-stack SaaS proof of concept that brings together account authentication, a wallet and transaction ledger, mock payment intents, managed container templates, and an AI service marketplace in one web application.

It is built as a portfolio and learning project to demonstrate backend API design, frontend integration, database transactions, idempotency, background job processing, and security-conscious development.

> **Project status:** Local proof of concept. Payment and AI providers are deterministic mocks, and container lifecycle operations use FakeRuntime. This project does not process real money, call a real AI provider, or run user workloads in Docker. It is not production-ready.

## Features

- **Authentication:** Account registration and login, Argon2id password hashing, short-lived JWT access tokens, HttpOnly refresh-cookie sessions, refresh-token rotation, exact-Origin protection for refresh/logout, and Redis-shared rate limiting.
- **Dashboard:** Authenticated workspace with account information, wallet summary, and navigation to the main modules.
- **Wallet:** IDR balance and paginated transaction history backed by a PostgreSQL ledger. Balance changes are handled by backend services and transactional workflows, not direct client-side updates.
- **Payments:** Create and check payment intents through a clearly labelled local mock provider. No real payment gateway, QRIS settlement, provider callback, or real-money transaction is enabled.
- **Container management:** Browse a fixed template catalog, request container lifecycle actions, and view job history. Requests are queued in PostgreSQL and processed by a separate FakeRuntime worker; no Docker image is pulled and no user code is executed.
- **AI marketplace:** Browse a fixed model catalog, submit prompts to a deterministic mock provider, and view usage history. Usage billing demonstrates wallet reservation, capture, release, and idempotency; no external AI API is called.
- **API contract:** OpenAPI specification is available at [backend/api/openapi.yaml](backend/api/openapi.yaml).

## Technology stack

| Area | Technology |
|---|---|
| Frontend | React, TypeScript, Vite |
| Styling | CSS |
| Backend | Go, Gin |
| API style | REST, JSON, OpenAPI |
| Database | PostgreSQL |
| Authentication | JWT, Argon2id, HttpOnly refresh cookie |
| Background processing | Separate Go worker, PostgreSQL job queue, FakeRuntime |
| Testing | Go test, race detector, Vitest, Testing Library |
| Code quality | go vet, TypeScript, Oxlint |
| Container build | Multi-stage Dockerfile, distroless non-root runtime |
| Local database environment | Docker Engine, Docker Compose |

Redis is used for shared authentication and wallet-transfer rate limiting. Local development runs an authenticated Redis container; hosted API deployments must provide an authenticated TLS Redis URL. The API fails closed when Redis is unavailable.

## Architecture

The application is split into two main parts:

- `frontend/` — React single-page application and typed API client.
- `backend/` — Go REST API and worker. Backend code follows a handler → service → repository structure.

The root `Dockerfile` provides separate `api` and `worker` build targets. The `api` image includes the Vite production build and serves the frontend and REST API from the same origin; the `worker` image contains only the background worker binary.

PostgreSQL stores accounts, refresh-token hashes, wallet balances and ledger entries, payment intents/events, container/job records, and AI usage records. The API and worker use a restricted runtime database role; schema migrations use a separate migrator role.

## Requirements

For local development, install:

- Git
- Go 1.27.5 or later (the backend module requires the patched 1.27.5 toolchain)
- Node.js 20.19+ or 22.12+ and npm
- Docker Engine and Docker Compose
- PostgreSQL client tools (`psql`)
- OpenSSL

The database container uses PostgreSQL 16.

## Clone the repository

```bash
git clone https://github.com/fatawaimamalmuftin/podlab-platform.git
cd podlab-platform
```

## Local setup

The following steps describe a fresh local development database. They are intended for a new disposable installation, not for an existing database that already contains data.

### 1. Configure local environment

```bash
cp .env.example .env
```

Edit `.env` and set a unique local PostgreSQL bootstrap password in `PODLAB_DB_PASSWORD`. For the documented setup commands, keep the default database name and bootstrap username as `podlab`; only change the password. Generate a random JWT signing secret for the private API secret file in a later step:

```bash
openssl rand -base64 32
chmod 600 .env
./scripts/local/setup-redis-secret.sh
```

The Redis helper generates a strong local password, adds it to the ignored project `.env` with mode 600, and stores the Redis URL in a private file outside the repository. It does not print the password.

Never commit `.env` or paste secret values into source code, issue trackers, or chat messages. The committed `.env.example` contains placeholders only.

### 2. Start PostgreSQL and Redis, then apply the initial schema

```bash
make db-up
make migrate-bootstrap
```

Wait until both PostgreSQL and Redis are healthy before starting the API. The Redis container is bound to loopback only and requires the generated password.

### 3. Create restricted database roles

After the initial schema migrations have completed, connect to the local `podlab` database as its bootstrap PostgreSQL administrator and run the one-time role-handover scripts:

```bash
psql -X -W -h 127.0.0.1 -p 5432 -U podlab -d podlab
```

At the `psql` prompt, run:

```sql
\i scripts/postgres/role_handover.sql
\i scripts/postgres/finalize_database_owner.sql
\password podlab_migrator
\password podlab_runtime
\q
```

These scripts create a non-login schema owner plus separate migrator and restricted runtime logins. They are a **one-time operation** for a freshly initialized database. Do not rerun them against an existing or previously handed-over database. For an existing database, take and verify a backup and plan the role migration separately before changing ownership or privileges.

### 4. Create private API secrets

Run the setup helper:

```bash
./scripts/local/setup-api-secret-files.sh
```

It prompts without echoing for the `podlab_runtime` database password and JWT signing secret, then stores them outside the repository under `~/.config/podlab` (or `$XDG_CONFIG_HOME/podlab`) with restrictive permissions. Enter the same runtime password configured in the previous step and a JWT secret of at least 32 characters. The helper does not read or modify `.env`. The API launcher also reads the private Redis URL created in step 1.

### 5. Apply application migrations and start the API

```bash
make migrate
make run
```

The API listens on `http://127.0.0.1:8080`.

Local defaults keep the API and database loopback-bound, use `PODLAB_COOKIE_SECURE=false`, and allow only `http://127.0.0.1:5173` as a cross-origin frontend. The hosted Vercel + Neon preview uses Vercel Services to route the React frontend and Go API through the same HTTPS origin. A deployment of this Redis-backed API must also provide `PODLAB_REDIS_URL` as a secret `rediss://` URL with authentication; the loopback development default is not suitable for a hosted deployment. The API uses `PODLAB_API_HOST=0.0.0.0`, `PODLAB_COOKIE_SECURE=true`, and `PODLAB_DB_SSLMODE=verify-full`; see [deploy/vercel-neon/README.md](deploy/vercel-neon/README.md) for the hosted setup. `PODLAB_ALLOWED_ORIGINS` remains a comma-separated list of exact origins; never use wildcard CORS origins with credentialed requests.

Health endpoints:

- `GET http://127.0.0.1:8080/healthz`
- `GET http://127.0.0.1:8080/readyz`

### 6. Start the frontend

Open another terminal:

```bash
cd frontend
npm install
npm run dev
```

Open [http://127.0.0.1:5173](http://127.0.0.1:5173).

The frontend origin is intentionally restricted to the local development address above.

### 7. (Optional) Start the FakeRuntime worker

Container lifecycle requests are stored as jobs and require the worker to process them. In another terminal, from the repository root:

```bash
make run-worker
```

The worker uses FakeRuntime only. It does not connect to Docker or execute arbitrary workloads. It also runs the restricted PostgreSQL cleanup function at startup and then hourly to remove pending/expired transfer drafts older than 30 days. Completed transfer intents are retained.

## Run tests and quality checks

From the repository root:

```bash
make test
make vet
make build
```

From `frontend/`:

```bash
npm test
npx tsc -b --pretty false
npm run lint
npm run build
npm audit --audit-level=low
```

PostgreSQL integration tests require a separate disposable database named `podlab_test` and a dedicated `podlab_test` login. Never point integration tests at a database containing development or personal data. To prepare a fresh test database, connect to the local PostgreSQL server as its bootstrap administrator:

```bash
psql -X -W -h 127.0.0.1 -p 5432 -U podlab -d postgres
```

At the `psql` prompt, create a restricted test login and its own database (these statements are for a new local setup only):

```sql
CREATE ROLE podlab_test LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS CONNECTION LIMIT 10;
CREATE DATABASE podlab_test OWNER podlab_test;
REVOKE ALL PRIVILEGES ON DATABASE podlab_test FROM PUBLIC;
GRANT CONNECT, TEMPORARY ON DATABASE podlab_test TO podlab_test;
\password podlab_test
\q
```

Store the test password outside the repository, then apply the guarded migrations:

```bash
./scripts/local/setup-test-db-secret-file.sh
make migrate-test-db
```

Run the integration suite using only that dedicated database and its private password file:

```bash
PODLAB_RUN_DB_INTEGRATION=1 \
PODLAB_TEST_DB_USER=podlab_test \
PODLAB_TEST_DB_NAME=podlab_test \
PODLAB_TEST_DB_PASSWORD_FILE="$HOME/.config/podlab/test-db-password" \
make test-integration
```

The test configuration and migration script both reject any database other than `podlab_test`. Do not reuse the production runtime login or run these tests against `podlab`.

## API documentation

The OpenAPI contract is maintained at [backend/api/openapi.yaml](backend/api/openapi.yaml).

## Security and limitations

- Local API and PostgreSQL listeners are configured for loopback development.
- The local refresh cookie uses `Secure=false` because the development app uses plain HTTP. Set `PODLAB_COOKIE_SECURE=true` behind HTTPS; hosted bind mode rejects an insecure refresh cookie.
- A remote PostgreSQL hostname requires `PODLAB_DB_SSLMODE=verify-full`; configure an explicit trusted CA if the provider does not use a system-trusted certificate.
- CORS uses exact origins from `PODLAB_ALLOWED_ORIGINS`. The hosted Vercel Services project builds the frontend with `VITE_API_BASE_URL=same-origin` and routes `/api/*` requests to Go on the same origin, preserving the first-party HttpOnly refresh-cookie flow.
- Authentication throttling is Redis-backed at 5 requests per client IP per minute across register, login, refresh, and logout; wallet-transfer throttling is separately Redis-backed at 10 requests per client IP per minute. Both fail closed with HTTP 503 if Redis is unavailable. Refresh/logout also require an exact configured `Origin`. Keep `PODLAB_TRUST_RENDER_INGRESS` false unless the API is actually behind the specifically configured Render ingress. Set `PODLAB_TRUST_VERCEL_INGRESS=true` only for requests reaching the API through Vercel; otherwise keep it false.
- The payment provider and AI provider are mocks; their flows do not represent real external services.
- FakeRuntime is not a container security boundary. It does not provide Docker isolation or execute untrusted workloads.
- Production deployment requires a separate review of HTTPS, cookie settings, CORS origins, database TLS/networking, Redis TLS/authentication, secrets management, account/device abuse controls, provider integrations, and runtime isolation.

Do not expose a local-development instance directly to the public internet. Use the separate [Vercel + Neon hosted portfolio guide](deploy/vercel-neon/README.md) for its HTTPS, secret, and database-role requirements; that setup is still not production-ready.

## Hosted portfolio preview

The Dockerfile retains local/container build targets, while the hosted preview uses Vercel Services to build the React frontend and Go API as separate services behind one HTTPS origin. Neon Free provides PostgreSQL in Singapore, and GitHub Actions runs the bounded FakeRuntime worker on a schedule. The API now uses separate shared Redis-backed authentication and wallet-transfer limiters. The hosted and Docker static frontend applies a restrictive same-origin Content Security Policy; see the pre-deployment security checklist before releasing. The hosted and Docker static frontend applies a restrictive same-origin Content Security Policy; see the pre-deployment security checklist before releasing. Local development provisions Redis through Docker Compose; hosted deployments must provide an authenticated TLS Redis URL before deploying this API version. See [deploy/vercel-neon/README.md](deploy/vercel-neon/README.md) for setup steps, free-tier limits, and security boundaries. Vercel Hobby is free for personal, non-commercial projects and has monthly resource limits; its Go runtime and Services are Beta features. Neon Free has finite compute, storage, and transfer allowances. Do not add a payment method or upgrade a service. This remains a portfolio preview, not production.

## Project documentation

- [Pre-deployment Security Checklist](docs/PRE_DEPLOYMENT_SECURITY_CHECKLIST.md)
- [Pre-deployment Security Checklist](docs/PRE_DEPLOYMENT_SECURITY_CHECKLIST.md)
- [Wallet Design](docs/WALLET_DESIGN.md)
- [Payment Design](docs/PAYMENT_DESIGN.md)
- [Container Design](docs/CONTAINER_DESIGN.md)
- [AI Marketplace Design](docs/AI_DESIGN.md)

## License

No open-source license has been added yet. Unless a license is added, the source is shared for review but is not automatically granted for reuse, modification, or redistribution.
