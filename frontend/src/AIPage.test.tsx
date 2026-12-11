// @vitest-environment jsdom

import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import AIPage from './AIPage'
import type { AIModel, AIUsage, User, Wallet } from './api'

const testUser: User = {
  id: 'user-1',
  email: 'user@example.com',
  display_name: 'PodLab User',
  role: 'user',
}

const testModel: AIModel = {
  code: 'podlab-text-basic',
  name: 'PodLab Text Basic',
  provider: 'mock',
  description: 'Deterministic local mock model. It does not call an external AI provider.',
  input_price_per_token_minor: 1,
  output_price_per_token_minor: 2,
  max_input_characters: 4000,
  max_output_tokens: 128,
  currency: 'IDR',
}

const testWallet: Wallet = {
  id: 'wallet-1',
  user_id: testUser.id,
  currency: 'IDR',
  available_balance_minor: 100000,
  reserved_balance_minor: 0,
}

const testUsage: AIUsage = {
  id: 'usage-1',
  model_code: testModel.code,
  provider: 'mock',
  input_tokens: 3,
  output_tokens: 8,
  total_tokens: 11,
  amount_minor: 19,
  currency: 'IDR',
  response: 'This is a deterministic mock response from PodLab.',
  created_at: '2026-12-10T10:00:00Z',
}

const fetchMock = vi.fn<typeof fetch>()

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

function mockPageLoad(usage: AIUsage[] = []) {
  fetchMock
    .mockResolvedValueOnce(jsonResponse({ models: [testModel] }))
    .mockResolvedValueOnce(jsonResponse({ usages: usage }))
    .mockResolvedValueOnce(jsonResponse({ wallet: testWallet }))
}

function renderAIPage() {
  return render(
    <AIPage
      user={testUser}
      accessToken="access-token"
      isLoggingOut={false}
      onBack={vi.fn()}
      onLogout={vi.fn()}
    />,
  )
}

beforeEach(() => {
  fetchMock.mockReset()
  vi.stubGlobal('fetch', fetchMock)
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('PodLab AI page', () => {
  it('loads the model catalog, wallet balance, and usage history', async () => {
    mockPageLoad([testUsage])
    renderAIPage()

    expect(await screen.findByText('PodLab Text Basic')).toBeTruthy()
    expect(screen.getByText(/100\.000/)).toBeTruthy()
    expect(screen.getByText(/Rp\s*19/)).toBeTruthy()
    expect(screen.getByText(/This is a deterministic mock response/)).toBeTruthy()
    expect(screen.getByText(/Maks\. 4\.000 karakter/)).toBeTruthy()
    expect(fetchMock).toHaveBeenCalledTimes(3)
  })

  it('submits a mock completion with bearer auth and an idempotency key', async () => {
    mockPageLoad()
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ usage: testUsage }))
      .mockResolvedValueOnce(jsonResponse({ wallet: { ...testWallet, available_balance_minor: 99981 } }))
    renderAIPage()
    const user = userEvent.setup()

    await screen.findByText('PodLab Text Basic')
    await user.type(screen.getByLabelText('Prompt'), 'Tolong jelaskan PodLab')
    await user.click(screen.getByRole('button', { name: 'Jalankan AI' }))

    expect((await screen.findAllByText(testUsage.response)).length).toBeGreaterThan(0)
    expect(screen.getByText(/Biaya aktual/)).toBeTruthy()
    expect(screen.getByText(/99\.981/)).toBeTruthy()
    const [url, options] = fetchMock.mock.calls[3]
    expect(url).toBe('http://127.0.0.1:8080/api/v1/ai/completions')
    expect(options?.method).toBe('POST')
    expect(options?.credentials).toBe('include')
    expect(new Headers(options?.headers).get('Authorization')).toBe('Bearer access-token')
    expect(new Headers(options?.headers).get('Idempotency-Key')).toMatch(/^podlab-ai-/)
    expect(options?.body).toBe(JSON.stringify({
      model_code: testModel.code,
      prompt: 'Tolong jelaskan PodLab',
      max_tokens: 32,
    }))
  })

  it('reuses the same idempotency key when the same request is retried', async () => {
    mockPageLoad()
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ error: 'mock AI provider unavailable' }, 503))
      .mockResolvedValueOnce(jsonResponse({ usage: testUsage }))
      .mockResolvedValueOnce(jsonResponse({ wallet: { ...testWallet, available_balance_minor: 99981 } }))
    renderAIPage()
    const user = userEvent.setup()

    await screen.findByText('PodLab Text Basic')
    await user.type(screen.getByLabelText('Prompt'), 'Tolong jelaskan PodLab')
    await user.click(screen.getByRole('button', { name: 'Jalankan AI' }))
    expect(await screen.findByRole('alert')).toBeTruthy()
    await user.click(screen.getByRole('button', { name: 'Jalankan AI' }))
    expect((await screen.findAllByText(testUsage.response)).length).toBeGreaterThan(0)

    const firstKey = new Headers(fetchMock.mock.calls[3][1]?.headers).get('Idempotency-Key')
    const secondKey = new Headers(fetchMock.mock.calls[4][1]?.headers).get('Idempotency-Key')
    expect(secondKey).toBe(firstKey)
  })

  it('shows insufficient wallet balance from the API', async () => {
    mockPageLoad()
    fetchMock.mockResolvedValueOnce(jsonResponse({ error: 'insufficient wallet balance' }, 402))
    renderAIPage()
    const user = userEvent.setup()

    await screen.findByText('PodLab Text Basic')
    await user.type(screen.getByLabelText('Prompt'), 'Test saldo')
    await user.click(screen.getByRole('button', { name: 'Jalankan AI' }))

    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('Saldo wallet tidak cukup')
  })

  it('does not submit an empty prompt', async () => {
    mockPageLoad()
    renderAIPage()

    await screen.findByText('PodLab Text Basic')
    const submitButton = screen.getByRole('button', { name: 'Jalankan AI' }) as HTMLButtonElement
    expect(submitButton.disabled).toBe(true)
    expect(fetchMock).toHaveBeenCalledTimes(3)
  })
})
