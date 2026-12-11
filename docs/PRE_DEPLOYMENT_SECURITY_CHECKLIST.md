# PodLab pre-deployment security checklist

Status: local security hardening and test verification completed; deployment is **not approved yet**.
Last reviewed: 2026-12-11.

This checklist is specific to the current PodLab portfolio preview. It is not a production-readiness certification. Do not deploy, upgrade paid plans, or process real customer data as part of this checklist.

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
- [x] Refresh/logout require an exact configured Origin.
- [ ] On the deployed domain, inspect the actual response headers for /, /assets/*, and /api/*.
- [ ] Run browser tests against the hosted build and confirm there are no CSP violation messages.
- [ ] Confirm HTTPS and Secure, HttpOnly, SameSite=Strict refresh cookies on the hosted domain.
- [ ] Confirm all frontend/API traffic remains same-origin and no external resource was added.
- [ ] Add a tailored CSP exception only after reviewing a real product requirement; do not add unsafe-inline or unsafe-eval as a workaround.

## 3. Authentication and abuse controls

- [x] Password hashes use Argon2id with 19 MiB memory, two iterations, one lane, random salt.
- [x] Access JWT uses HS256 with issuer, audience, expiry, subject, and JTI validation.
- [x] Refresh tokens are stored as SHA-256 hashes and rotate on use.
- [x] Register/login/refresh/logout use Redis-backed shared IP limits (5/minute); transfers use a separate 10/minute limit.
- [x] Forwarded client IP headers are trusted only behind explicitly enabled provider ingress.
- [ ] Before public exposure, design per-account and per-device abuse controls plus centralized monitoring/alerting.
- [ ] Review account enumeration through recipient-not-found responses.
- [ ] Consider step-up verification (PIN/OTP or equivalent) and risk checks before any real-money transfer feature.

## 4. Hosted Redis and secrets

- [ ] Provision a managed Redis service with TLS and authentication, then restrict its network access to the API service. Read-only Vercel audit on 2026-12-11 found PODLAB_REDIS_URL absent from both Preview and Production; because PODLAB_API_HOST is 0.0.0.0, the current loopback Redis default fails config validation and the API cannot start until a remote authenticated rediss:// URL is configured.
- [ ] Store PODLAB_REDIS_URL as a protected Vercel secret for every environment that will run this API; never commit it. Confirmed missing from Vercel Preview and Production on 2026-12-11.
- [ ] Verify the API fails closed with HTTP 503 when Redis is unavailable.
- [ ] Generate a new, unique hosted PODLAB_JWT_SECRET of at least 32 bytes; do not reuse local secrets.
- [ ] Store the restricted Neon runtime password and hosted JWT secret in the required hosting secret stores only.
- [ ] Verify local .env files and private secret files remain ignored and permission-restricted.
- [ ] Define rotation and recovery steps for JWT, database, and Redis credentials.

## 5. Neon database

- [ ] Take and verify a recoverable Neon backup/restore point before applying migrations.
- [ ] Confirm the hosted database is the intended podlab database in Singapore.
- [ ] Apply migrations 0001–0009 using the documented migration identity, never with podlab_runtime.
- [ ] Verify runtime role is NOINHERIT, non-superuser, non-owner, has connection limit 10, and no database/schema CREATE privileges.
- [ ] Run scripts/postgres/verify_neon_runtime_role.psql against the actual Neon database and inspect the result.
- [ ] Confirm runtime cannot directly DELETE, TRUNCATE, modify the wallet ledger, or update immutable transfer intent fields.
- [ ] Confirm the cleanup function is owned by the non-login owner role, has a locked search path, revokes PUBLIC execution, and is callable only by runtime as intended.
- [ ] Use a restricted pooled endpoint and PODLAB_DB_SSLMODE=verify-full.
- [ ] Use synthetic demo accounts only; never load real customer, payment, or personal data.

## 6. Vercel and GitHub Actions

- [ ] Confirm Vercel project uses the intended Hobby personal/non-commercial plan and does not request a payment method or upgrade.
- [x] Read-only Vercel audit on 2026-12-11 confirmed API bind 0.0.0.0, PODLAB_COOKIE_SECURE=true, PODLAB_DB_SSLMODE=verify-full, one HTTPS non-wildcard allowed origin, payment provider mock, and mock payment completion disabled. Vercel CLI did not expose two protected secret values; values were not printed.
- [ ] Set PODLAB_TRUST_VERCEL_INGRESS=true in Vercel Preview and Production only for the API hosted behind Vercel. It was absent/false in both environments during the 2026-12-11 audit.
- [ ] Keep PODLAB_TRUST_RENDER_INGRESS=false unless the API is actually behind Render ingress.
- [ ] Keep payment provider mock and mock completion disabled.
- [x] Confirmed GitHub Actions repository secret names exist for the Neon DB login and JWT secret (values not inspected); no GitHub Environments are configured. The API Redis URL is not a worker secret and must be configured in Vercel.
- [ ] Review workflow permissions, concurrency, timeout, and maximum 10 jobs per worker run.
- [ ] Confirm scheduled Actions delay is acceptable; the schedule is not real-time processing.
- [ ] Run the worker only after reviewing queued jobs and confirming the FakeRuntime boundary. Read-only run-history review on 2026-12-11 found two earlier manual dispatches (one succeeded through the processing step and one failed backend tests); no worker was triggered during this review.

## 7. Product safety boundaries

- [x] Payment and AI providers are deterministic mocks.
- [x] Container lifecycle uses FakeRuntime; no Docker socket, arbitrary code execution, or container isolation is provided.
- [ ] Do not enable real payments, external AI billing, or untrusted code execution until those integrations and their dedicated threat models are implemented and independently reviewed.
- [ ] Keep this hosted deployment labelled as a portfolio preview, not a production service.

## 8. Final release gate

Deployment remains blocked until all unchecked items that apply to the intended hosting environment are either completed or explicitly documented as accepted risks. Minimum blockers for the current hosted API are:

1. An external authenticated TLS Redis endpoint configured as a secret.
2. Actual Neon migration and runtime-role verification.
3. Vercel environment variables and exact origin/ingress validation.
4. Browser verification of CSP, cookies, and security headers on the assigned domain.
5. A verified backup/restore path and synthetic-data smoke test.

This checklist does not authorize merging PR #1, public/production deployment, or Neon migration. Branch commits and pushes for PR #1 are limited to the dedicated security branch.
