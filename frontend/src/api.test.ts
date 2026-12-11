import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  ApiError,
  createContainer,
  completeAIRequest,
  createPayment,
  confirmWalletTransfer,
  prepareWalletTransfer,
  getPayment,
  getCurrentUser,
  getWallet,
  listAIModels,
  listAIUsage,
  listContainerJobs,
  listContainerTemplates,
  listContainers,
  listWalletTransactions,
  loginAccount,
  logoutSession,
  refreshSession,
  registerAccount,
  removeContainer,
  startContainer,
  stopContainer,
  type User,
} from './api'

const testUser: User = {
  id: 'user-1',
  email: 'user@example.com',
  display_name: 'PodLab User',
  role: 'user',
}

const fetchMock = vi.fn<typeof fetch>()

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

beforeEach(() => {
  fetchMock.mockReset()
  vi.stubGlobal('fetch', fetchMock)
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('authentication API client', () => {
  it('registers with the backend field names and includes cookies', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ user: testUser }, 201))

    await registerAccount({
      email: testUser.email,
      display_name: testUser.display_name,
      password: 'a-strong-password-123',
    })

    const [url, options] = fetchMock.mock.calls[0]
    expect(url).toBe('http://127.0.0.1:8080/api/v1/auth/register')
    expect(options?.method).toBe('POST')
    expect(options?.credentials).toBe('include')
    expect(new Headers(options?.headers).get('Content-Type')).toBe('application/json')
    expect(options?.body).toBe(JSON.stringify({
      email: testUser.email,
      display_name: testUser.display_name,
      password: 'a-strong-password-123',
    }))
  })

  it('logs in and receives the access token response', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ access_token: 'access-token', user: testUser }))

    const result = await loginAccount({ email: testUser.email, password: 'a-strong-password-123' })

    expect(result.access_token).toBe('access-token')
    expect(result.user.id).toBe(testUser.id)
    expect(fetchMock.mock.calls[0][1]?.credentials).toBe('include')
  })

  it('refreshes the session using the HttpOnly cookie', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ access_token: 'new-access-token' }))

    const result = await refreshSession()

    expect(result.access_token).toBe('new-access-token')
    expect(fetchMock.mock.calls[0][0]).toBe('http://127.0.0.1:8080/api/v1/auth/refresh')
    expect(fetchMock.mock.calls[0][1]?.credentials).toBe('include')
  })

  it('reuses one in-flight refresh request', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ access_token: 'shared-access-token' }))

    const firstRequest = refreshSession()
    const secondRequest = refreshSession()

    expect(fetchMock).toHaveBeenCalledOnce()
    await expect(Promise.all([firstRequest, secondRequest])).resolves.toEqual([
      { access_token: 'shared-access-token' },
      { access_token: 'shared-access-token' },
    ])
  })

  it('logs out using the refresh cookie', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ status: 'logged out' }))

    const result = await logoutSession()

    expect(result.status).toBe('logged out')
    expect(fetchMock.mock.calls[0][0]).toBe('http://127.0.0.1:8080/api/v1/auth/logout')
    expect(fetchMock.mock.calls[0][1]?.credentials).toBe('include')
  })

  it('loads the profile with the Bearer access token', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ user: testUser }))

    const result = await getCurrentUser('access-token')

    expect(result.user).toEqual(testUser)
    const headers = new Headers(fetchMock.mock.calls[0][1]?.headers)
    expect(headers.get('Authorization')).toBe('Bearer access-token')
  })

  it('loads the authenticated wallet summary', async () => {
    const wallet = {
      id: 'wallet-1', user_id: 'user-1', currency: 'IDR',
      available_balance_minor: 100000, reserved_balance_minor: 5000,
    }
    fetchMock.mockResolvedValue(jsonResponse({ wallet }))

    const result = await getWallet('access-token')

    expect(result.wallet).toEqual(wallet)
    expect(fetchMock.mock.calls[0][0]).toBe('http://127.0.0.1:8080/api/v1/wallet')
    expect(new Headers(fetchMock.mock.calls[0][1]?.headers).get('Authorization')).toBe('Bearer access-token')
  })

  it('loads one page of authenticated wallet transactions', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ transactions: [], limit: 10, offset: 20 }))

    const result = await listWalletTransactions('access-token', 10, 20)

    expect(result).toEqual({ transactions: [], limit: 10, offset: 20 })
    expect(fetchMock.mock.calls[0][0]).toBe('http://127.0.0.1:8080/api/v1/wallet/transactions?limit=10&offset=20')
    expect(new Headers(fetchMock.mock.calls[0][1]?.headers).get('Authorization')).toBe('Bearer access-token')
  })

  it('prepares a wallet transfer preview and confirms it with the password', async () => {
    const intent = {
      id: 'intent-1', recipient_name: 'Recipient', recipient_email: 'to@example.com',
      amount_minor: 50000, currency: 'IDR', note: 'test', status: 'pending',
      expires_at: '2026-12-11T10:05:00Z', created_at: '2026-12-11T10:00:00Z',
    }
    const transfer = {
      id: 'transfer-1', recipient_name: 'Recipient', recipient_email: 'to@example.com',
      amount_minor: 50000, currency: 'IDR', note: 'test', status: 'completed',
      created_at: '2026-12-11T10:01:00Z',
    }
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ intent }, 201))
      .mockResolvedValueOnce(jsonResponse({ transfer }))

    const prepared = await prepareWalletTransfer('access-token', 'to@example.com', 50000, 'test', 'transfer-key-1')

    expect(prepared.intent).toEqual(intent)
    expect(fetchMock.mock.calls[0][0]).toBe('http://127.0.0.1:8080/api/v1/wallet/transfers/prepare')
    const prepareHeaders = new Headers(fetchMock.mock.calls[0][1]?.headers)
    expect(prepareHeaders.get('Authorization')).toBe('Bearer access-token')
    expect(prepareHeaders.get('Idempotency-Key')).toBe('transfer-key-1')
    expect(fetchMock.mock.calls[0][1]?.body).toBe(JSON.stringify({
      recipient_email: 'to@example.com', amount_minor: 50000, currency: 'IDR', note: 'test',
    }))

    const result = await confirmWalletTransfer('access-token', 'intent-1', 'sample-test-pass-12345')
    expect(result.transfer).toEqual(transfer)
    expect(fetchMock.mock.calls[1][0]).toBe('http://127.0.0.1:8080/api/v1/wallet/transfers/intent-1/confirm')
    expect(JSON.parse(String(fetchMock.mock.calls[1][1]?.body))).toEqual({
      confirm_password: 'sample-test-pass-12345',
    })
    expect(new Headers(fetchMock.mock.calls[1][1]?.headers).get('Authorization')).toBe('Bearer access-token')
  })

  it('loads the fixed container template catalog', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ templates: [{
      code: 'python-basic', name: 'Python Basic', description: 'Fake template',
      cpu_quota_milli: 500, memory_limit_mb: 256, pids_limit: 64, max_runtime_seconds: 900,
    }] }))

    const result = await listContainerTemplates('access-token')

    expect(result.templates[0].code).toBe('python-basic')
    expect(fetchMock.mock.calls[0][0]).toBe('http://127.0.0.1:8080/api/v1/container-templates')
    expect(new Headers(fetchMock.mock.calls[0][1]?.headers).get('Authorization')).toBe('Bearer access-token')
  })

  it('creates a container with the allowlisted template and idempotency key', async () => {
    const resultBody = {
      container: {
        id: '123e4567-e89b-12d3-a456-426614174000', template_code: 'python-basic',
        template_version: 1, state: 'provisioning', created_at: '2026-12-10T10:00:00Z', updated_at: '2026-12-10T10:00:00Z',
      },
      job: {
        id: 'job-1', container_id: '123e4567-e89b-12d3-a456-426614174000',
        action: 'create', state: 'queued', attempt_count: 0, max_attempts: 3,
        created_at: '2026-12-10T10:00:00Z', updated_at: '2026-12-10T10:00:00Z',
      },
    }
    fetchMock.mockResolvedValue(jsonResponse(resultBody, 202))

    const result = await createContainer('access-token', 'python-basic', 'create-key-1')

    expect(result.container.state).toBe('provisioning')
    expect(result.job.state).toBe('queued')
    const [url, options] = fetchMock.mock.calls[0]
    expect(url).toBe('http://127.0.0.1:8080/api/v1/containers')
    expect(options?.method).toBe('POST')
    expect(options?.credentials).toBe('include')
    expect(new Headers(options?.headers).get('Idempotency-Key')).toBe('create-key-1')
    expect(new Headers(options?.headers).get('Authorization')).toBe('Bearer access-token')
    expect(options?.body).toBe(JSON.stringify({ template_code: 'python-basic' }))
  })

  it('loads jobs for one container', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ jobs: [] }))

    const result = await listContainerJobs('access-token', 'container-1')

    expect(result.jobs).toEqual([])
    expect(fetchMock.mock.calls[0][0]).toBe('http://127.0.0.1:8080/api/v1/containers/container-1/jobs')
  })

  it('queues start, stop, and remove operations with idempotency keys', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ container: {}, job: {} }, 202))

    await startContainer('access-token', 'container-1', 'start-key')
    await stopContainer('access-token', 'container-1', 'stop-key')
    await removeContainer('access-token', 'container-1', 'remove-key')

    expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
      'http://127.0.0.1:8080/api/v1/containers/container-1/start',
      'http://127.0.0.1:8080/api/v1/containers/container-1/stop',
      'http://127.0.0.1:8080/api/v1/containers/container-1/remove',
    ])
    expect(fetchMock.mock.calls[0][1]?.method).toBe('POST')
    expect(new Headers(fetchMock.mock.calls[0][1]?.headers).get('Idempotency-Key')).toBe('start-key')
    expect(new Headers(fetchMock.mock.calls[1][1]?.headers).get('Idempotency-Key')).toBe('stop-key')
    expect(new Headers(fetchMock.mock.calls[2][1]?.headers).get('Idempotency-Key')).toBe('remove-key')
  })

  it('loads the authenticated container list', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ containers: [] }))

    const result = await listContainers('access-token')

    expect(result.containers).toEqual([])
    expect(fetchMock.mock.calls[0][0]).toBe('http://127.0.0.1:8080/api/v1/containers')
    expect(new Headers(fetchMock.mock.calls[0][1]?.headers).get('Authorization')).toBe('Bearer access-token')
  })

  it('loads the AI model catalog and usage history', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ models: [] }))
      .mockResolvedValueOnce(jsonResponse({ usages: [] }))

    const models = await listAIModels('access-token')
    const usages = await listAIUsage('access-token')

    expect(models.models).toEqual([])
    expect(usages.usages).toEqual([])
    expect(fetchMock.mock.calls[0][0]).toBe('http://127.0.0.1:8080/api/v1/ai/models')
    expect(fetchMock.mock.calls[1][0]).toBe('http://127.0.0.1:8080/api/v1/ai/usage')
    expect(new Headers(fetchMock.mock.calls[0][1]?.headers).get('Authorization')).toBe('Bearer access-token')
    expect(new Headers(fetchMock.mock.calls[1][1]?.headers).get('Authorization')).toBe('Bearer access-token')
  })

  it('submits an authenticated AI completion with idempotency', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ usage: { id: 'usage-1', response: 'Mock response' } }))

    const result = await completeAIRequest(
      'access-token',
      'podlab-text-basic',
      'Explain PodLab',
      32,
      'ai-key-1',
    )

    expect(result.usage.response).toBe('Mock response')
    const [url, options] = fetchMock.mock.calls[0]
    expect(url).toBe('http://127.0.0.1:8080/api/v1/ai/completions')
    expect(options?.method).toBe('POST')
    expect(options?.credentials).toBe('include')
    expect(new Headers(options?.headers).get('Authorization')).toBe('Bearer access-token')
    expect(new Headers(options?.headers).get('Idempotency-Key')).toBe('ai-key-1')
    expect(options?.body).toBe(JSON.stringify({
      model_code: 'podlab-text-basic',
      prompt: 'Explain PodLab',
      max_tokens: 32,
    }))
  })

  it('creates a mock QRIS payment intent with bearer auth and idempotency', async () => {
    const payment = {
      id: 'payment-1', provider: 'mock', order_id: 'ord-1', provider_payment_id: 'MOCK-ord-1',
      amount_minor: 25000, currency: 'IDR', payment_method: 'QRIS', status: 'pending',
      checkout_url: 'mock://pay/ord-1', payment_code: 'MOCK-CODE-ord-1',
      created_at: '2026-12-10T10:00:00Z', updated_at: '2026-12-10T10:00:00Z',
    }
    fetchMock.mockResolvedValue(jsonResponse({ payment }, 201))

    const result = await createPayment('access-token', 25000, 'payment-key-1')

    expect(result.payment).toEqual(payment)
    const [url, options] = fetchMock.mock.calls[0]
    expect(url).toBe('http://127.0.0.1:8080/api/v1/payments')
    expect(options?.method).toBe('POST')
    expect(options?.credentials).toBe('include')
    expect(new Headers(options?.headers).get('Authorization')).toBe('Bearer access-token')
    expect(new Headers(options?.headers).get('Idempotency-Key')).toBe('payment-key-1')
    expect(options?.body).toBe(JSON.stringify({ amount_minor: 25000, currency: 'IDR', payment_method: 'QRIS' }))
  })

  it('loads an owner-scoped payment status', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ payment: { id: 'payment-1', status: 'pending' } }))

    const result = await getPayment('access-token', 'payment-1')

    expect(result.payment.status).toBe('pending')
    expect(fetchMock.mock.calls[0][0]).toBe('http://127.0.0.1:8080/api/v1/payments/payment-1')
    expect(new Headers(fetchMock.mock.calls[0][1]?.headers).get('Authorization')).toBe('Bearer access-token')
    expect(fetchMock.mock.calls[0][1]?.credentials).toBe('include')
  })

  it('returns the backend error message and HTTP status', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ error: 'email already registered' }, 409))

    const result = registerAccount({
      email: testUser.email,
      display_name: testUser.display_name,
      password: 'a-strong-password-123',
    })

    await expect(result).rejects.toBeInstanceOf(ApiError)
    await expect(result).rejects.toMatchObject({
      status: 409,
      message: 'email already registered',
    })
  })
})
