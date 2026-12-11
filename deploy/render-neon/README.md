# Free hosting guide — PodLab portfolio preview

PodLab's hosted preview uses free-tier services and does not require adding a payment method:

- Render Free Web Service: Go API and built React app, served from one HTTPS origin.
- Neon Free: PostgreSQL database in Singapore.
- GitHub Actions: short, scheduled runs of the Go FakeRuntime worker.
- No Redis service: the current source code does not use Redis, so an extra Redis account would add an unnecessary service and quota.

This is a hobby/portfolio preview, not production hosting. Provider quotas and policies can change. Do not add a payment method or upgrade a service as part of this guide. If a provider asks for a card before creating a free resource, stop.

## Free-tier limits

- Render Free Web Services use 512 MB RAM and receive 750 free instance-hours per workspace per calendar month. An idle service spins down after 15 minutes and takes about a minute to wake on the next request. Its filesystem is ephemeral, so durable data belongs in PostgreSQL. Without a payment method, exceeding included bandwidth suspends the service and exhausting build minutes pauses new builds rather than charging an overage.
- Neon Free includes 1 GB Postgres storage, 100 CU-hours, and 5 GB public network transfer per project each month. A 0.25 CU compute can run for about 400 hours within that allowance. Compute scales to zero after 5 minutes of inactivity and resumes when a connection arrives; stored data remains. With the 30-minute worker schedule, a 0.25 CU compute that remains awake for the full 5-minute idle window after each run would use about 30 CU-hours per month, before normal API traffic. If monthly compute or public-transfer allowances are exhausted, Neon suspends that project's compute until the next billing period; no Free-plan overage is charged. If storage exceeds 1 GB, writes that increase storage fail until space is freed or the project is upgraded. Neon does not delete the stored data. Monitor usage in the Neon dashboard.
- Standard GitHub-hosted runners are free for public repositories. This repository is public. Scheduled workflows can be delayed or dropped during high load and are not real-time jobs. GitHub automatically disables scheduled workflows in public repositories after 60 days without repository activity.

Official references:

- [Render free instances and quotas](https://render.com/docs/free)
- [Render first deployment — no payment required](https://render.com/docs/your-first-deploy)
- [Render regions](https://render.com/docs/regions)
- [Render client IP and rate limiting guidance](https://render.com/articles/how-render-handles-ddos-attacks)
- [Neon Free plan limits and quotas](https://github.com/neondatabase/website/blob/main/content/faqs/free-plan-limits-and-quotas.md)
- [Neon Free plan announcement](https://neon.com/blog/neon-free-plan-1-gb-per-project)
- [Neon Free plan — no credit card required](https://neon.com/faster)
- [Neon roles and privileges](https://neon.com/docs/manage/roles)
- [GitHub Actions billing for public repositories](https://docs.github.com/en/actions/concepts/billing-and-usage)
- [GitHub scheduled workflow behavior](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows)

## 1. Create the Neon database

1. Sign up for Neon on its Free plan and create a project in Singapore. Neon states that its Free plan does not require a credit card. Choose the region carefully because it cannot be changed after project creation.
2. In compute settings, keep the minimum and maximum compute size at 0.25 CU for this lightweight demo. A larger compute size consumes the monthly CU-hour allowance faster.
3. Create a database named exactly **podlab** on the project's default branch. Make the project's default role the database owner.
4. In the connection dialog, select the pooled connection option. Keep the hostname, port, database name, and default role details private.
5. Do not create an administrator/runtime role using the Neon Console or API for the app. Those roles receive Neon's elevated **neon_superuser** membership by default. We create the restricted application role using SQL instead.

Important Neon compatibility note: Neon does not provide a full PostgreSQL SUPERUSER role. The existing local bootstrap and role-handover scripts intentionally require a true superuser and must not be used against Neon. Use only the Neon-specific scripts below. They keep the Neon project owner as the migration owner and create a separate runtime login with explicit table permissions.

## 2. Apply the schema to the fresh Neon database

Only do this on the newly created, empty **podlab** database.

Connect using the Neon project's default database-owner role and the pooled or direct connection host. Run from the repository root:

    psql "host=YOUR_NEON_HOST port=5432 dbname=podlab user=YOUR_NEON_OWNER sslmode=verify-full" -W -X -f scripts/postgres/migrate_all_for_neon.psql

Replace the host and username placeholders locally. Do not paste a real connection string or password into Git, chat, screenshots, or logs. The script checks that the database is named **podlab**, the current role owns it, and the public schema has no tables before applying migrations 0001–0006. The script is transactional and stops on the first error.

## 3. Create the restricted runtime database role

After migrations complete, run:

    psql "host=YOUR_NEON_HOST port=5432 dbname=podlab user=YOUR_NEON_OWNER sslmode=verify-full" -W -X -f scripts/postgres/create_runtime_role_for_neon.psql

Set the new role password interactively so it does not appear in shell history:

    psql "host=YOUR_NEON_HOST port=5432 dbname=podlab user=YOUR_NEON_OWNER sslmode=verify-full" -W

At the psql prompt:

    \password podlab_runtime
    \q

The script checks migrations and table ownership, creates **podlab_runtime** as a non-superuser login with a connection limit, and grants only the application table permissions required by the API and worker. It runs in a transaction so partial role setup is rolled back if a statement fails.

Verify the permissions:

    psql "host=YOUR_NEON_HOST port=5432 dbname=podlab user=YOUR_NEON_OWNER sslmode=verify-full" -W -X -f scripts/postgres/verify_neon_runtime_role.psql

The API and worker must use **podlab_runtime** only. Never put the Neon project-owner credentials into Render or GitHub Actions. Reserve the owner role for deliberate schema maintenance. For future migrations, explicitly grant the required permissions on any new table to **podlab_runtime** and rerun the verification script.

## 4. Deploy the API and React app to Render

1. Sign up at Render. Its first-deploy guide states that no payment is required for a free service.
2. Choose New > Web Service and connect the public repository:

   https://github.com/fatawaimamalmuftin/podlab-platform

3. Select branch **main**, runtime **Docker**, Dockerfile path **Dockerfile**, and instance type **Free**. The Dockerfile's final build stage is the API target, so leave any optional build-target override empty.
4. Choose **Singapore** for the Render region, matching Neon.
5. Set the health check path to **/readyz**.
6. Leave **PODLAB_API_PORT** unset so the app uses Render's **PORT** environment variable. The API must bind to **0.0.0.0**.

Set these environment variables in the Render service. Use the Neon pooled endpoint host for **PODLAB_DB_HOST**.

| Variable | Value |
|---|---|
| PODLAB_API_HOST | 0.0.0.0 |
| PODLAB_COOKIE_SECURE | true |
| PODLAB_ALLOWED_ORIGINS | https://YOUR-RENDER-SERVICE.onrender.com |
| PODLAB_TRUST_RENDER_INGRESS | true |
| PODLAB_DB_HOST | Neon pooled hostname |
| PODLAB_DB_PORT | 5432 |
| PODLAB_DB_USER | podlab_runtime |
| PODLAB_DB_PASSWORD | runtime role password (secret) |
| PODLAB_DB_NAME | podlab |
| PODLAB_DB_SSLMODE | verify-full |
| PODLAB_DB_MAX_OPEN_CONNS | 5 |
| PODLAB_JWT_ISSUER | podlab |
| PODLAB_JWT_AUDIENCE | podlab-api |
| PODLAB_JWT_SECRET | newly generated secret, at least 32 bytes |
| PODLAB_PAYMENT_PROVIDER | mock |
| PODLAB_ENABLE_MOCK_PAYMENT_COMPLETION | false |
| GIN_MODE | release |

Set **PODLAB_DB_PASSWORD** and **PODLAB_JWT_SECRET** through Render's environment-variable form and mark them secret. Do not commit them. Generate a new JWT secret specifically for this hosted preview; do not reuse a local development secret.

Render documents **X-Forwarded-For** as the client-IP source because public traffic passes through Cloudflare and Render load balancers. When **PODLAB_TRUST_RENDER_INGRESS=true**, the API rate limiter uses the final address in that header chain if it is a valid IP. Keep this setting false outside Render's public ingress; do not enable it behind an unrelated proxy or on a directly exposed deployment.

The Docker image serves the Vite frontend and Go API from the same origin. This preserves the first-party HttpOnly refresh-cookie flow. Confirm the cookie is HttpOnly, Secure, SameSite=Strict, and scoped to /api/v1/auth.

## 5. Configure the GitHub Actions worker

The worker is not a Render Background Worker because that service type is not included in Render's Free tier. Instead, the repository includes a GitHub Actions workflow that runs the FakeRuntime worker briefly on a schedule and exits after processing up to 10 jobs.

In GitHub, open the repository **Settings > Secrets and variables > Actions > New repository secret**. Add:

- **PODLAB_DB_HOST** — Neon pooled hostname (host only, not a full URL).
- **PODLAB_DB_PORT** — normally 5432.
- **PODLAB_DB_USER** — podlab_runtime.
- **PODLAB_DB_PASSWORD** — the podlab_runtime password.
- **PODLAB_JWT_SECRET** — the same hosted JWT secret used by Render; the worker's shared config loader currently requires it.

The database password and JWT secret are sensitive. Do not put them in repository variables, source files, workflow YAML, screenshots, or chat messages. The workflow never prints their values.

The workflow is defined at **.github/workflows/podlab-worker.yml**. It runs around every 30 minutes and can also be started manually from the Actions tab. Each run processes at most 10 queued jobs, then exits. If the required secrets are not configured yet, the workflow skips the run successfully instead of failing. This is suitable for a demo queue, not real-time workload processing. Scheduled runs can be delayed or dropped by GitHub during high load.

The worker uses a stateless FakeRuntime adapter. Lifecycle state is persisted in PostgreSQL, but no real container process or runtime is created. It does not connect to Docker, pull images, execute user code, or provide real container isolation. Do not point this hosted preview at the local development database or at a database containing old queued jobs. Use only fresh synthetic demo data.

## 6. Verify the hosted preview

After Render deploys:

1. Open the Render HTTPS URL and confirm the React app loads.
2. Check **/healthz** and **/readyz**.
3. Register with a synthetic email under **example.invalid**. Do not use a real password you use elsewhere.
4. Verify the refresh cookie is HttpOnly, Secure, SameSite=Strict, and scoped to **/api/v1/auth**.
5. Reload and verify that the refresh-cookie session is restored; then log out and confirm the cookie is cleared.
6. Check the dashboard, wallet, mock payment, mock AI, and container-template screens.
7. Queue a FakeRuntime container job. Start the GitHub Actions workflow manually for a quick test, or wait for its next scheduled run. Confirm the job reaches a terminal state.
8. Confirm Render and GitHub Actions use only the **podlab_runtime** database login. Keep the Neon project-owner password out of both services.

## Limits and safety boundaries

- The API uses a process-local rate limiter. Keep one Render instance; adding more instances would not share rate-limit state.
- Render Free services sleep after 15 minutes idle and have ephemeral filesystems. The service may cold-start, restart, or become unavailable when monthly included quotas are exhausted.
- Neon Free has finite compute, storage, and egress allowances. The 30-minute worker cadence is intentionally less frequent than the 5-minute idle-suspend window. Check actual usage instead of assuming unlimited capacity.
- GitHub scheduled jobs are not guaranteed to run exactly on time. Keep the worker idempotent and bounded.
- Redis is not deployed because the current implementation does not use it. Revisit Redis only when a real feature needs it.
- Payments and AI remain deterministic mocks. FakeRuntime does not run actual containers. This project is a portfolio preview, not a production service; do not process real money, onboard real customers, or execute user-supplied code.
- No payment method is required by this setup. If a provider asks for one to create a selected resource, stop instead of adding it or selecting a paid tier.
