# Free hosting guide — PodLab portfolio preview

PodLab's hosted portfolio preview uses one Vercel project for the React frontend and Go/Gin API, Neon Free for PostgreSQL in Singapore, and GitHub Actions for the short FakeRuntime worker runs. The API uses the existing Neon PostgreSQL database for shared authentication and wallet-transfer rate limiting; no additional cache service is required.

This is a personal, non-commercial proof of concept. Payments and AI are deterministic mocks. FakeRuntime does not create real containers, execute user code, or provide container isolation. Do not process real money, store real customer data, or run untrusted workloads.

Do not add a payment method or upgrade a service as part of this guide. Vercel documents that its free plans do not require a payment method. If the signup or deployment flow asks for a card, stop and do not continue with a paid plan.

## Hosting layout

- Vercel Hobby + Services (Beta): React/Vite frontend and Go/Gin API in one project and on one HTTPS origin.
- Neon Free: PostgreSQL 16, database `podlab`, region Singapore (`aws-ap-southeast-1`).
- GitHub Actions: scheduled, bounded runs of the Go FakeRuntime worker.

The root `vercel.json` declares two services. Vercel builds them independently and routes `/api/*`, `/healthz`, and `/readyz` to Go; all other paths go to the React service. The backend service root is `backend/`, where `go.mod` and `cmd/api/main.go` already exist. The Go server reads Vercel's `PORT` environment variable when `PODLAB_API_PORT` is unset.

## Free plan notes

- Vercel Hobby is intended for personal, non-commercial use. It includes monthly limits for function invocations, execution time, compute, and transfer. When Hobby limits are reached, features or deployments can be paused until the allowance resets; there is no automatic paid overage on Hobby.
- Vercel Services and the Go runtime are Beta features. They are documented as available on all plans; behavior and limits may change.
- Neon Free includes 1 GB storage, 100 CU-hours, and 5 GB outbound transfer per project each month. The database compute scales to zero after inactivity. Keep the existing 0.25 CU compute setting.
- GitHub Actions scheduled workflows can be delayed or dropped during high load and are not real-time. Public-repository standard runners are included under GitHub's free usage.
- Vercel's Hobby and Go-service limits are sufficient for a portfolio preview, not a production SLA.

## 1. Import the repository into Vercel

1. Sign in to Vercel with GitHub: https://vercel.com/signup
2. Choose the **Hobby** plan. Do not start a Pro trial or create a paid team.
3. Import this repository: https://github.com/fatawaimamalmuftin/podlab-platform
4. Use the repository root as the Vercel project root: `./`. Do not set the root directory to only `frontend/` or `backend/`; the top-level `vercel.json` needs to coordinate both services.
5. Keep the detected project configuration. The `vercel.json` file defines the frontend and backend service roots.
6. Before deploying, add the environment variables in section 2. If Vercel asks for a payment method or an upgrade, stop.

## 2. Configure Vercel environment variables

Add these variables to the Vercel project for the **Production** environment. Keep secret values marked as sensitive/encrypted in the dashboard. Use the Neon **pooled** endpoint hostname only, not a full connection URL.

| Variable | Value |
|---|---|
| `VITE_API_BASE_URL` | `same-origin` |
| `PODLAB_API_HOST` | `0.0.0.0` |
| `PODLAB_COOKIE_SECURE` | `true` |
| `PODLAB_ALLOWED_ORIGINS` | Exact production HTTPS origin assigned by Vercel |
| `PODLAB_TRUST_VERCEL_INGRESS` | `true` (trusts Vercel's overwritten single-IP `X-Forwarded-For` header) |
| `PODLAB_DB_HOST` | Neon pooled hostname |
| `PODLAB_DB_PORT` | `5432` |
| `PODLAB_DB_USER` | `podlab_runtime` |
| `PODLAB_DB_PASSWORD` | The existing `podlab_runtime` password (secret) |
| `PODLAB_DB_NAME` | `podlab` |
| `PODLAB_DB_SSLMODE` | `verify-full` |
| `PODLAB_DB_MAX_OPEN_CONNS` | `5` |
| `PODLAB_JWT_ISSUER` | `podlab` |
| `PODLAB_JWT_AUDIENCE` | `podlab-api` |
| `PODLAB_JWT_SECRET` | A newly generated secret of at least 32 bytes (secret) |
| `PODLAB_PAYMENT_PROVIDER` | `mock` |
| `PODLAB_ENABLE_MOCK_PAYMENT_COMPLETION` | `false` |
| `GIN_MODE` | `release` |

Important configuration details:

- Leave `PODLAB_API_PORT` unset. Vercel provides `PORT`, and the existing Go config already uses it as the fallback.
- Set `PODLAB_API_HOST=0.0.0.0` so the Go server listens on the platform interface.
- Set `PODLAB_COOKIE_SECURE=true` because the public site uses HTTPS.
- Use `VITE_API_BASE_URL=same-origin` so browser requests go to `/api/v1/...` on the same domain. This keeps the HttpOnly refresh cookie first-party.
- Set `PODLAB_ALLOWED_ORIGINS` to the exact HTTPS origin shown by Vercel after it assigns the project domain. Do not use a wildcard.
- Keep `PODLAB_TRUST_RENDER_INGRESS` unset or false. It is only for the previous Render-specific ingress behavior.
- Set `PODLAB_TRUST_VERCEL_INGRESS=true` only when the API is reached through Vercel ingress. Vercel documents in its [request-header reference](https://vercel.com/docs/headers/request-headers#x-forwarded-for) that it overwrites `X-Forwarded-For` with the public client IP to prevent IP spoofing; the application accepts only a single valid IP, not a comma-separated proxy chain. Disable this option when the API is exposed through another proxy or directly.
- Never use the Neon project-owner password in Vercel or GitHub Actions. The app and worker must use the restricted `podlab_runtime` role only.
- Migrations `0007`–`0010` are applied on the current Neon Production `main` branch. Migration `0010` creates the shared PostgreSQL counters and restricted cleanup function. The API refuses to start if this migration is missing.
- The API fails closed when PostgreSQL rate-limit storage is unavailable. Authentication and wallet-transfer requests return HTTP 503 instead of bypassing their shared limits.

If the final `.vercel.app` domain is not available before the first deployment, add the exact origin as soon as Vercel assigns it, then redeploy Production.

## 3. Set the backend region

In Vercel project settings, open the Functions/Compute region setting and select **Singapore (`sin1`)** for the Go backend if the service exposes a region selector. This places API execution near the existing Neon database. Static frontend files continue to use Vercel's global delivery network.

## 4. Deploy and verify

The 2026-12-11 Production maintenance applied migrations `0007`–`0010` to Neon `main` as `podlab_owner` in one transaction. The migration ledger now records versions 1–10; all 14 public tables are owned by `podlab_owner`, and the restricted `podlab_runtime` grants were verified. No wallet transfer, transfer-intent, or rate-limit rows existed at migration time. For future schema changes, inspect the target branch and migration ledger first, then run the checked-in migration files as the database owner in a transaction; do not assume the local `podlab_migrator` role exists on Neon. Re-run `scripts/postgres/verify_neon_runtime_role.psql` after permission changes. Vercel should build the frontend service from `frontend/` and the Go service from `backend/`.

Check these endpoints on the assigned project domain:

- `/` — React application.
- `/healthz` — API liveness.
- `/readyz` — API/database readiness.

Then test with synthetic demo data:

1. Register using an email under `example.invalid` and a unique password that is not used anywhere else.
2. Confirm the refresh cookie is HttpOnly, Secure, SameSite=Strict, and scoped to `/api/v1/auth`.
3. Reload and confirm the refresh session is restored; log out and confirm the cookie is cleared.
4. Check dashboard, wallet, mock payment, mock AI, and container-template screens.
5. Queue a FakeRuntime job and verify it reaches a terminal state after a GitHub Actions worker run.

## 5. Configure the GitHub Actions worker

In GitHub, open repository **Settings → Secrets and variables → Actions → New repository secret**. Add these five secrets:

- `PODLAB_DB_HOST` — Neon pooled hostname, host only.
- `PODLAB_DB_PORT` — `5432`.
- `PODLAB_DB_USER` — `podlab_runtime`.
- `PODLAB_DB_PASSWORD` — the same runtime-role password used by Vercel.
- `PODLAB_JWT_SECRET` — the same JWT secret used by Vercel.

The workflow is `.github/workflows/podlab-worker.yml`. It runs around every 30 minutes and can also be started manually from the Actions tab. Each run handles at most 10 jobs and exits. It skips successfully when secrets are not configured. The worker invokes the restricted expired-transfer-intent and rate-limit cleanup functions at startup; it needs no separate cache service.

The worker uses the stateless FakeRuntime adapter. Job lifecycle state is persisted in PostgreSQL, but no container process or runtime is created. It does not connect to Docker, pull images, execute user code, or isolate user workloads.

The worker workflow checks out the repository, installs the Go toolchain, runs backend tests, and runs govulncheck even when hosting secrets are absent. Only the bounded worker execution step is skipped until the Neon secrets are configured. Actions are pinned to verified full commit SHAs, and Dependabot checks workflow, Go, npm, and Docker dependencies weekly.

## Security and limitations

- This is a portfolio preview only, not production hosting. Vercel Hobby is restricted to personal/non-commercial use.
- Vercel Go runtime and Services are Beta. Vercel may change their behavior or quotas.
- Authentication rate limiting uses a PostgreSQL-backed fixed window shared across API instances (5 requests per client IP per minute across register, login, refresh, and logout); wallet-transfer requests use a separate 10-per-minute IP limit. Both fail closed if PostgreSQL is unavailable. Refresh/logout additionally require an exact configured `Origin`. Per-account/device controls and centralized abuse monitoring are not implemented.
- Vercel and Neon have monthly resource limits. Monitor both dashboards. On Hobby, exceeding included usage pauses resources instead of automatically billing overages; do not upgrade or attach a payment card.
- Neon Free has finite compute, storage, and egress allowances. If compute or transfer allowance is exhausted, the database compute may be suspended until the monthly reset. Keep synthetic demo data small.
- GitHub scheduled jobs are not guaranteed to run exactly on time. The worker schedule is not suitable for real-time jobs.
- Payments and AI remain deterministic mocks. FakeRuntime never runs actual containers. Do not accept real payments, connect real AI providers, or execute user-supplied code.

## Official references

- [Vercel Hobby plan](https://vercel.com/docs/plans/hobby)
- [Vercel plans and usage](https://vercel.com/docs/plans)
- [Vercel Services guide](https://vercel.com/docs/services)
- [Vercel Services configuration reference](https://vercel.com/docs/services/config-reference)
- [Vercel Go runtime and Go Framework Preset](https://vercel.com/docs/functions/runtimes/go)
- [Vercel function regions](https://vercel.com/docs/functions/configuring-functions/region)
- [Vercel free-plan payment method note](https://vercel.com/blog/improved-infrastructure-pricing)
- [Neon Free plan limits](https://neon.com/docs/introduction/pro-plan#free-plan)
- [GitHub Actions billing](https://docs.github.com/en/actions/concepts/billing-and-usage)
- [GitHub scheduled workflow behavior](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows)
