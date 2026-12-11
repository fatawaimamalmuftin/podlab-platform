# PodLab — Local Demo Guide

This guide is for a zero-cost, local-only demonstration. Use synthetic account details and never enter real payment information.

## What the demo proves

1. Register and sign in with an Argon2id-backed account.
2. Open the wallet and inspect the IDR balance and transaction ledger.
3. Create a QRIS-labelled **mock** payment intent. It creates a pending local record; it does not contact a payment provider or credit the wallet.
4. Optionally enable the local mock-completion switch to demonstrate an atomic mock wallet credit. This is simulated data, not money.
5. Create a container from the fixed template catalog and submit lifecycle actions. The separate worker processes jobs through FakeRuntime only.
6. Open AI Marketplace and submit a prompt to the deterministic mock model. The prompt is not sent to an external AI service. AI usage billing uses the demo wallet.

## Start the local application

Follow the complete first-time database and secret setup in the root README. For an already initialized development environment:

- Start PostgreSQL and Redis if they are not already running: `make db-up`.
- Start the API: `make run`.
- Start the frontend in another terminal: `cd frontend && npm run dev`.
- Open `http://127.0.0.1:5173`.

Health checks:

- API liveness: `http://127.0.0.1:8080/healthz`
- API readiness: `http://127.0.0.1:8080/readyz`

Register a fresh synthetic account in the UI. Do not reuse a real password.

## Optional: simulate a local top-up

Mock completion is disabled by default. To demonstrate a wallet credit without spending money:

1. Stop the local API process.
2. Add `PODLAB_ENABLE_MOCK_PAYMENT_COMPLETION=true` to the ignored local `.env` file.
3. Restart the API with `make run`.
4. In the app, open **Pembayaran (mock)**, create a payment intent, then use the UI's mock-completion action if it is displayed.
5. Return to **Wallet & transaksi** and verify the new ledger entry.

This switch is for local development only. Never enable it in Vercel, production, or any public environment. A mock completion is not proof of a real payment.

## Container demonstration

Open **Container**, create the fixed `python-basic` template, and inspect its queued job. Start exactly one local worker with `make run-worker` after checking the queue. FakeRuntime changes simulated lifecycle state only; it does not pull images, start Docker containers, or execute user code. Run only one FakeRuntime worker process because its runtime state is process-local.

## AI demonstration

Open **AI Marketplace**, choose `podlab-text-basic`, enter a short prompt, and select **Jalankan AI**. The response is deterministic canned text. The displayed word-count/token estimate and IDR price are illustrative POC values, not real provider usage or pricing. The wallet must have enough demo balance for the reservation.

## Evidence and honest limitations

- Screenshot: [Login screen](screenshots/login-desktop.png).
- API contract: [OpenAPI specification](../backend/api/openapi.yaml).
- Architecture and security: [Wallet](WALLET_DESIGN.md), [Payment](PAYMENT_DESIGN.md), [Container](CONTAINER_DESIGN.md), [AI Marketplace](AI_DESIGN.md), and [Pre-deployment Security Checklist](PRE_DEPLOYMENT_SECURITY_CHECKLIST.md).
- Current provider integrations are intentionally mocks. No paid account, API key, real payment, external AI request, or Docker workload is needed for this demo.
- The hosted preview API is not ready until its authenticated TLS Redis configuration and the other release-gate items in the security checklist are addressed. This guide describes the local demo, not a production deployment.

## Verification commands

From the repository root:

```bash
make test
make vet
make build
```

From `frontend/`:

```bash
npm test -- --run
npx tsc -b --pretty false
npm run lint
npm run build
```
