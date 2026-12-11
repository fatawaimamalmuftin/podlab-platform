# PodLab pre-deployment security checklist

Status (2026-12-11): a hosted portfolio preview is deployed to the Vercel Production target. Real production use remains **not approved**.
Last reviewed: 2026-12-11.

This checklist is specific to the current PodLab portfolio preview. It is not a production-readiness certification. Do not enable real payment/AI providers, execute user workloads, upgrade paid plans, or process real customer data.

## 1. Build and supply chain

- [x] Backend Go module requires the patched Go 1.27.5 toolchain.
- [x] Go Docker build stage uses the Go 1.27.5 Alpine 3.25 tag.
- [x] GitHub Actions references checkout and setup-go by full commit SHA.
- [x] Checkout no longer persists the GitHub token in the local Git configuration.
- [x] Worker workflow has read-only contents permission and a ten-minute job timeout.
- [x] govulncheck is pinned to v1.10.0 in the worker workflow.
- [x] Added weekly Dependabot version-update configuration for GitHub Actions, Go modules, npm, and Docker on PR #1; it becomes active on the default branch after merge.
- [x] go mod verify, govulncheck ./..., and npm audit --audit-level=moderate passed locally.
- [ ] Review Dependabot PRs and rerun tests before merging updates.
- [x] Pin all Dockerfile and Compose base images to verified multi-platform OCI index digests (inspected locally on 2026-12-11).
- [x] Trivy v0.77.0 scanned the rebuilt API and worker images from the pinned Debian 13 base: 0 vulnerabilities and 0 secret findings in either image.
- [x] GitHub Secret Scanning and Push Protection were verified enabled; there were 0 open secret-scanning alerts on 2026-12-11.
- [x] Gitleaks v8.30.1 scanned the non-ignored source snapshot and all 55 local commits with 0 remaining findings after exact historical fingerprints for synthetic JWT test fixtures were allowlisted.
- [x] Added a dedicated pull_request CI workflow with stable required-check names backend, frontend, and container-security. It runs Go tests/vet/build/govulncheck, frontend lint/tests/build/npm audit, Gitleaks source scanning, and Trivy API/worker image scanning; actionlint v1.7.12 and YAML validation pass locally. First GitHub Actions run 48759690604 passed all three jobs on 2026-12-11.
- [x] Protected main with GitHub branch protection on 2026-12-11: PR required, strict backend/frontend/container-security checks required, admins included, force-push and branch deletion blocked; approval count remains 0 for this single-maintainer repository.
- [x] Enabled GitHub Dependabot vulnerability alerts and automated security-update PRs on 2026-12-11; zero open Dependabot alerts were returned in the initial post-enable check.
- [x] Restricted GitHub Actions to GitHub-owned actions only, disallowed Marketplace-verified third-party actions, and required full-length commit SHA pinning on 2026-12-11. Manual CI run 48762909060 passed all three jobs under the new policy.

## 2. Browser policy and HTTP

- [x] Vercel edge and local static frontend use a restrictive same-origin CSP.
- [x] CSP does not allow unsafe-inline, unsafe-eval, wildcard hosts, or third-party origins.
- [x] Local API/static server returns the same CSP on the SPA, static assets, API, and health routes.
- [x] Headless Chrome rendered the production-built login screen without logged CSP violations.
- [x] API responses use Cache-Control: no-store.
- [x] Baseline nosniff, frame, referrer, and permissions headers are configured.
- [x] Register/login/refresh/logout require an exact configured Origin; cross-origin and missing-Origin requests are rejected.
- [x] On `https://podlab-platform.vercel.app`, inspected /, /healthz, /readyz, /api/v1/auth/me, and /api/v1/wallet on 2026-12-11; CSP, HSTS, nosniff, frame, referrer, and permissions headers were present.
- [ ] Run browser tests against the hosted build and confirm there are no CSP violation messages.
- [x] Login handler tests verify HttpOnly and SameSite=Strict; hosted `PODLAB_COOKIE_SECURE=true`. A new authenticated browser session was not created solely for this audit.
- [ ] Confirm all frontend/API traffic remains same-origin and no external resource was added.
- [ ] Add a tailored CSP exception only after reviewing a real product requirement; do not add unsafe-inline or unsafe-eval as a workaround.

## 3. Authentication and abuse controls

- [x] Password hashes use Argon2id with 19 MiB memory, two iterations, one lane, random salt.
- [x] Access JWT uses HS256 with issuer, audience, expiry, subject, and JTI validation.
- [x] Refresh tokens are stored as SHA-256 hashes and rotate on use.
- [x] Register/login/refresh/logout use PostgreSQL-backed shared IP limits (5/minute); transfers use a separate 10/minute limit.
- [x] Forwarded client IP headers are trusted only behind explicitly enabled provider ingress.
- [ ] Before public exposure, design per-account and per-device abuse controls plus centralized monitoring/alerting.
- [ ] Review account enumeration through recipient-not-found responses.
- [ ] Consider step-up verification (PIN/OTP or equivalent) and risk checks before any real-money transfer feature.

## 4. Shared rate-limit storage and secrets

- [x] Applied migrations 0007–0010 to Neon `main`; live SQL checks verified the rate-limit table grants and the bounded cleanup function.
- [x] Unit and database integration tests verify rate limiting fails closed with HTTP 503 when PostgreSQL storage is unavailable.
- [ ] Generate a new, unique hosted PODLAB_JWT_SECRET of at least 32 bytes; do not reuse local secrets.
- [x] Vercel Production and Preview contain `PODLAB_DB_PASSWORD` and `PODLAB_JWT_SECRET` as protected variables; the application uses `PODLAB_DB_USER=podlab_runtime`. Secret values were not emitted.
- [x] `.env` and `.env.local` are ignored by Git; private local test-secret files are permission-restricted.
- [ ] Define rotation and recovery steps for JWT and database credentials.

## 5. Neon database

- [ ] Take and verify a recoverable Neon backup/restore point before applying migrations.
- [x] Confirmed the hosted database is `podlab` in the Neon Singapore project.
- [x] Migrations 0001–0010 are applied on Neon `main` using the database-owner migration identity, not `podlab_runtime`.
- [x] Live SQL confirmed `podlab_runtime` is NOINHERIT, non-superuser, not database owner/member of the owner role, has connection limit 10, and no database/schema CREATE privileges.
- [x] Equivalent live Neon SQL checks verified runtime privileges, column-level transfer-intent updates, cleanup-function grants, and role attributes; the psql verifier remains available for direct CLI use.
- [x] Live SQL confirmed runtime cannot DELETE/TRUNCATE; ledger rows are not updateable; transfer intents permit updates only to status, transfer_id, and confirmed_at (not amount or sender).
- [ ] Confirm the cleanup function is owned by the non-login owner role, has a locked search path, revokes PUBLIC execution, and is callable only by runtime as intended.
  - Current Neon state: both functions have a locked `pg_catalog, public` search path, revoke PUBLIC execution, and are executable by `podlab_runtime`; their owner is the login-enabled Neon `podlab_owner` role. The API does not use this owner credential. A dedicated non-login maintenance owner remains a hardening item before real workloads.
- [x] Vercel uses a pooled Neon endpoint and `PODLAB_DB_SSLMODE=verify-full`.
- [ ] Use synthetic demo accounts only; never load real customer, payment, or personal data.

## 6. Vercel and GitHub Actions

- [ ] Confirm Vercel project uses the intended Hobby personal/non-commercial plan and does not request a payment method or upgrade.
- [x] Read-only Vercel audit confirmed API bind 0.0.0.0, DB user `podlab_runtime`, pooled Neon + `verify-full`, `PODLAB_COOKIE_SECURE=true`, same-origin frontend, exact allowed origin `https://podlab-platform.vercel.app`, Vercel ingress trust enabled, payment provider `mock`, and mock completion disabled. DB/JWT secret values were not emitted.
- [x] `PODLAB_TRUST_VERCEL_INGRESS=true` is set in Vercel Preview and Production. Vercel documents that it overwrites `X-Forwarded-For` with the client public IP.
- [x] `PODLAB_TRUST_RENDER_INGRESS` is not configured in Vercel and defaults to false.
- [x] Hosted payment provider is `mock`; `PODLAB_ENABLE_MOCK_PAYMENT_COMPLETION=false`.
- [x] Confirmed GitHub Actions repository secret names exist for the Neon DB login and JWT secret (values not inspected); no GitHub Environments are configured. The API uses the existing Neon PostgreSQL database for rate limiting.
- [x] Reviewed worker workflow limits: read-only repository permission, concurrency guard, ten-minute timeout, and a maximum of ten jobs per run.
- [ ] Confirm scheduled Actions delay is acceptable; the schedule is not real-time processing.
- [ ] Run the worker only after reviewing queued jobs and confirming the FakeRuntime boundary. Read-only run-history review on 2026-12-11 found two earlier manual dispatches (one succeeded through the processing step and one failed backend tests); no worker was triggered during this review.

## 7. Product safety boundaries

- [x] Payment and AI providers are deterministic mocks.
- [x] Container lifecycle uses FakeRuntime; no Docker socket, arbitrary code execution, or container isolation is provided.
- [ ] Do not enable real payments, external AI billing, or untrusted code execution until those integrations and their dedicated threat models are implemented and independently reviewed.
- [x] README and deployment documentation label the hosted app as a portfolio preview, not a production service.

## 8. Final release gate

The hosted portfolio preview is operational, but real production use remains blocked until applicable unchecked items are completed or explicitly accepted. Remaining hardening before real customer data or real-money workloads:

1. Verify a recoverable backup/restore path and confirm the dataset contains synthetic demo accounts only.
2. Complete an authenticated browser session test on the hosted domain, including refresh-cookie behavior and CSP console checks.
3. Move the two SECURITY DEFINER cleanup functions from the login-enabled Neon database-owner role to a dedicated non-login maintenance role; the application itself uses only `podlab_runtime`, and PUBLIC execution is revoked.
4. Add per-account/per-device abuse controls, centralized monitoring/alerting, and review recipient account-enumeration behavior.
5. Document JWT/database-secret rotation and recovery.

The existing Vercel Production-target deployment is a portfolio preview only. It does not authorize production business use, real-money traffic, real customer data, external AI/payment providers, paid-plan upgrades, or arbitrary workload execution.
