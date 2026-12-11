# Northflank deployment guide — portfolio preview

This deployment uses one Northflank API service (which also serves the built React app), one always-on FakeRuntime worker service, and one private PostgreSQL addon. The app and API share one HTTPS origin, so the HttpOnly refresh cookie remains first-party; Vercel is not required.

The Northflank Developer Sandbox currently allows two services, two jobs, and one database/addon, with up to US$20/month in Northflank Cloud resource usage. It is explicitly intended for testing/hobby projects, not production. A payment method is required before creating resources; Northflank states this is for verification. Review current usage and configure billing alerts before provisioning anything.

Official references:

- [Sandbox pricing](https://northflank.com/pricing)
- [Billing and Sandbox eligibility](https://northflank.com/docs/v1/application/billing/pricing-on-northflank)
- [Deploy PostgreSQL, TLS, and custom database name](https://northflank.com/docs/v1/application/databases-and-persistence/deploy-databases-on-northflank/deploy-postgresql-on-northflank)
- [Database access and private networking](https://northflank.com/docs/v1/application/databases-and-persistence/access-a-database)
- [Northflank public ingress headers](https://northflank.com/docs/v1/application/network/networking-on-northflank)

## 1. Create the project and PostgreSQL addon

1. Create a Northflank project in the region nearest your intended users.
2. Create one PostgreSQL addon named `podlab-db`, version 16.
3. In Advanced options, set the **custom database name** to `podlab` because the checked-in migration and role-verification SQL expects that name. This name cannot be changed after creation.
4. Enable TLS. Keep addon accessibility internal to the same Northflank project; do not make the database public.
5. Link the addon to a restricted secret group. Alias only the addon's `HOST` and `PORT` values to `PODLAB_DB_HOST` and `PODLAB_DB_PORT`. Set `PODLAB_DB_NAME=podlab` and `PODLAB_DB_USER=podlab_runtime` as ordinary runtime variables after the role handover. Create a separate secret named `PODLAB_DB_PASSWORD` containing the password you explicitly set for `podlab_runtime` with `\password` in step 2. **Do not alias the addon's default `PASSWORD`, `USERNAME`, or any `_ADMIN` secret to the API/worker runtime group.** Those administrator credentials must remain separate and must not be injected into app services.

The PostgreSQL addon supplies an administrator connection for maintenance. Use that identity only for the one-time schema/role setup and controlled maintenance. Confirm that it satisfies the superuser and role-management checks in `scripts/postgres/role_handover.sql`; if it does not, stop and design a provider-compatible least-privilege role handover rather than weakening the SQL checks.

## 2. Initialize the database and create roles

Use Northflank's documented local port-forward command for the addon. This keeps PostgreSQL private; it is not necessary to enable a public database endpoint.

With the local port-forward active, connect as the addon administrator to database `podlab`. For a freshly created, empty database only:

1. Run `scripts/postgres/migrate_all_as_bootstrap.psql` using the bootstrap/admin identity. It applies migrations 0001–0006 to the empty database.
2. Run `scripts/postgres/role_handover.sql` as the administrator. It creates `podlab_owner`, `podlab_migrator`, and `podlab_runtime`, transfers schema/table ownership, and applies explicit runtime grants.
3. Run `scripts/postgres/finalize_database_owner.sql` outside a transaction to transfer database ownership to `podlab_owner`.
4. Set strong, unique passwords for `podlab_migrator` and `podlab_runtime` using `\\password` in `psql`.
5. Run `scripts/postgres/verify_runtime_role.sql` and confirm all checks pass.

Do not run these initialization/role-handover scripts against an existing database or against the local development DB. Do not expose the admin password in build arguments, Docker image layers, Git, or logs. If the provider's admin role cannot satisfy the checked-in preconditions, pause here; do not use the admin account as the application runtime identity.

## 3. Build the API + frontend service

Create a Northflank Service from the public GitHub repository `fatawaimamalmuftin/podlab-platform`:

- Build type: Dockerfile
- Dockerfile: `Dockerfile`
- Build target: `api`
- Public HTTP port: `8080`
- Health check: `GET /readyz`
- Keep the service at one instance for this POC because auth rate limiting is process-local.

Set these runtime variables. Link DB host/port/password from the PostgreSQL secret group rather than copying them into source or Docker configuration.

| Variable | Value |
|---|---|
| `PODLAB_API_HOST` | `0.0.0.0` |
| `PODLAB_API_PORT` | `8080` (or let the app use the platform `PORT`) |
| `PODLAB_COOKIE_SECURE` | `true` |
| `PODLAB_ALLOWED_ORIGINS` | `https://YOUR_NORTHFLANK_SERVICE_DOMAIN` (exact origin; the same-origin UI does not require cross-origin CORS, but the allowlist can name the hosted origin explicitly) |
| `PODLAB_DB_HOST` | Addon internal `HOST` secret, aliased in the runtime secret group |
| `PODLAB_DB_PORT` | Addon internal `PORT` secret, aliased in the runtime secret group |
| `PODLAB_DB_USER` | `podlab_runtime` |
| `PODLAB_DB_PASSWORD` | Secret created from the new `podlab_runtime` password; never the addon admin password |
| `PODLAB_DB_NAME` | `podlab` |
| `PODLAB_DB_SSLMODE` | `verify-full` |
| `PODLAB_DB_MAX_OPEN_CONNS` | `10` |
| `PODLAB_JWT_ISSUER` | `podlab` |
| `PODLAB_JWT_AUDIENCE` | `podlab-api` |
| `PODLAB_JWT_SECRET` | Set a new secret of at least 32 bytes in a secret group |
| `PODLAB_TRUST_NORTHFLANK_INGRESS` | `true` |
| `PODLAB_PAYMENT_PROVIDER` | `mock` |
| `PODLAB_ENABLE_MOCK_PAYMENT_COMPLETION` | `false` |
| `GIN_MODE` | `release` |

The Dockerfile builds Vite with `VITE_API_BASE_URL=same-origin` and the Go API serves the static files from `/app/frontend/dist`. `/api/*`, `/healthz`, and `/readyz` are forwarded to the Go router; other paths use the SPA fallback.

Northflank documents `X-Envoy-External-Address` as a public-ingress header whose value is replaced with the connecting client IP. The application trusts that header for login/register rate limiting only when `PODLAB_TRUST_NORTHFLANK_INGRESS=true`. Do not enable that setting on another host/proxy or when the service is not reached through Northflank public ingress. If a CDN or another proxy is placed in front, the header identifies that proxy, not the browser client.

## 4. Build the worker service

Create a second Northflank Service from the same repository and Dockerfile:

- Build type: Dockerfile
- Dockerfile: `Dockerfile`
- Build target: `worker`
- No public port
- One instance only
- Link the same restricted database runtime secret group as the API. Use the exact variable names shown below.

The worker needs the same `PODLAB_DB_HOST`, `PODLAB_DB_PORT`, `PODLAB_DB_NAME=podlab`, `PODLAB_DB_USER=podlab_runtime`, and `PODLAB_DB_PASSWORD` secret as the API. Link the `podlab_runtime` password secret to the worker; never link the addon administrator password. Set `PODLAB_DB_SSLMODE=verify-full`, `PODLAB_API_HOST=0.0.0.0`, and `PODLAB_COOKIE_SECURE=true` because the shared config loader validates these values even in the worker process. It does not need `PODLAB_JWT_SECRET` for worker business logic only if the current config loader is changed to make it optional; until then, set the same secret-group reference as the API without exposing its value.

Keep exactly one worker replica. FakeRuntime state is in-memory and ephemeral; a worker restart loses simulated runtime state. The worker polls once per second while idle, so monitor resource usage against the Sandbox allowance. It will process every queued job in the hosted database. Start it only after confirming the hosted database contains only intended synthetic/demo records and no stale jobs.

## 5. First deployment smoke checks

1. Open the Northflank service's HTTPS domain and confirm the SPA loads from the same origin as the API.
2. Check `/healthz` and `/readyz`.
3. Register/login with a synthetic `example.invalid` test account.
4. Inspect the browser cookie: `HttpOnly`, `Secure`, `SameSite=Strict`, and path `/api/v1/auth`.
5. Reload and verify refresh-cookie restoration; logout and verify cookie clearing.
6. Exercise read-only dashboard, wallet, container-template, and AI catalog screens. Payment and AI remain mocks.
7. Only after API/browser checks pass, enable the single FakeRuntime worker and test a container job with the synthetic account. Do not use Docker-backed execution.
8. Verify the API and worker use `podlab_runtime`, not the administrator or migrator account. Confirm the PostgreSQL addon remains private and TLS is enabled.

## Cost and project limits

The Developer Sandbox includes up to US$20/month of Northflank Cloud resource usage, but this is a resource allowance, not a guarantee that any selected CPU/RAM/database sizing will fit for free. The current public price list has compute plans as small as `nf-compute-10` (0.1 vCPU, 256 MiB RAM) and charges compute and memory by the second. The API, always-on worker, PostgreSQL compute/storage, builds, logs, and network egress all contribute to usage.

Before provisioning:

1. Use the Northflank calculator and review the exact monthly estimate for both services and the PostgreSQL addon. Start with the smallest plan that can run the service reliably; do not assume 256 MiB is enough for PostgreSQL.
2. Check the billing page's current usage allowance and invoice settings. Northflank documentation says new accounts have a US$50 default billing threshold; reaching it can trigger an invoice and a charge to the payment method. That threshold is not a US$20 hard spending cap.
3. Do not add a card or create resources until you understand the potential charge. Set billing alerts and review usage while testing. If the combined resource estimate exceeds the included allowance, reduce scope or choose another approach instead of treating overage as free.
4. Remember that the continuously polling worker remains active and consumes compute even when no one is visiting the app.

This topology is a candidate for a small portfolio preview, not a confirmed zero-cost deployment. No exact cost can be guaranteed until the region, database plan, disk size, service sizing, build usage, and runtime duration are selected in the Northflank calculator.

This is a hosted portfolio preview, not production. It still uses mock payment/AI providers, FakeRuntime, a process-local rate limiter, and a single worker. Do not onboard real customers, process money, run user-supplied code, or make production availability/security claims.
