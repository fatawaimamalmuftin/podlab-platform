# PodLab — AI Marketplace Design (Phase 6)

Status: local deterministic mock slice. No external AI provider is configured or called.

## Scope

Phase 6 adds an authenticated model catalog, mock completion endpoint, wallet-based usage billing, idempotency, and owner-scoped usage history.

The only available model is `podlab-text-basic`, served by the in-process `MockAIProvider`. It always returns a deterministic canned response; it does not understand or process prompt meaning. The prompt is passed through the provider interface for a future adapter, but the current mock ignores it.

## API

- `GET /api/v1/ai/models` — list the fixed server-side model catalog.
- `POST /api/v1/ai/completions` — generate one deterministic mock completion.
- `GET /api/v1/ai/usage` — list only the authenticated user's completed usage records.

All routes require an access JWT. Completion requests also require an `Idempotency-Key`. The JSON decoder rejects unknown properties, so user, wallet, provider, price, and billing values cannot be supplied by clients.

Completion request fields:
- `model_code`: currently `podlab-text-basic`.
- `prompt`: 1–4,000 Unicode characters.
- `max_tokens`: 1–128; omitted or zero uses the server default of 64.

## Simulated token and price policy

This POC does not use a model tokenizer. It estimates tokens by counting whitespace-separated words. The model catalog exposes fixed illustrative prices:

| Meter | Simulated price |
|---|---:|
| Input word | IDR 1 |
| Output word | IDR 2 |

The existing wallet stores integer IDR rupiah values in fields named `*_minor`; no fractional rupiah is used.

Before generation, the service reserves the maximum possible charge:

`input_words × input_price + max_tokens × output_price`

After the mock returns, the service captures the actual charge:

`input_words × input_price + output_words × output_price`

Any unused reservation amount is released. If the wallet cannot cover the maximum reservation, the request fails with HTTP 402 and does not create a usage record.

## Idempotency and persistence

- The request hash covers the authenticated user, model, prompt, and normalized output-token limit.
- Internal wallet reservation/capture/release keys and reference IDs are derived from the user and client idempotency key using SHA-256; the original client key is not used directly as a wallet key.
- The wallet reference type carries the request hash. This lets the service reject a changed payload even when the first attempt failed before an ai_usage_records row could be written.
- The wallet ledger remains the source of truth for money movements.
- Usage history is stored in `ai_usage_records`, unique by `(user_id, idempotency_key)`.
- Repeating the same key and payload returns the saved usage response without a second charge. Reusing the key with a different payload returns a conflict.
- The raw prompt is not stored. The stored response is the same fixed canned mock text, along with token estimates, amount, model/provider label, and timestamp.

## Security boundaries and limitations

- Only the compiled-in model and mock provider are enabled. There is no external network call, API key, model download, or real AI inference.
- Prices and word-count token estimates are demonstration values, not provider pricing or real token counts.
- Input size and output count are bounded; request bodies are capped at 16 KiB.
- Every usage query is scoped by the authenticated user ID.
- Wallet reservation, capture, and release are separate wallet service transactions. Idempotency keys make retries of each settlement stage safe.
- If the provider fails after reservation, the full reservation is released and no usage record is created. The same idempotency key and identical payload can be retried: a new wallet attempt suffix is selected from the wallet ledger. A different payload with that key remains a conflict, even after a failed attempt.
- If reservation cleanup itself fails, the API returns 503 and asks the caller to retry with the same key; an active reservation is reused rather than reserved or charged twice.
- There is no reservation reaper/expiry worker for requests abandoned by a process crash. A production adapter must add explicit provider timeouts, durable attempt/lease state, expiry/reconciliation, and retry policy before being enabled. A production provider integration must add explicit timeout, retry, reservation expiry/reconciliation, provider error handling, and a documented privacy/retention policy before use.
- No user-facing credit or wallet mutation endpoint was added. Wallet credits remain server-side mock-payment/test operations.

## Verification

Phase 6 verification includes unit tests for deterministic provider behavior, bounded output, request hashing, and validation; handler/router tests for authentication, strict request decoding, idempotency, and owner derivation; and PostgreSQL integration tests for billing, insufficient funds, replay, usage history, wallet reconciliation, and concurrent duplicate requests.
