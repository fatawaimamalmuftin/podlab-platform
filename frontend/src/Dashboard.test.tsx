// @vitest-environment jsdom

import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import Dashboard from './Dashboard'
import type { User } from './api'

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

function mockDashboardResponses() {
  fetchMock
    .mockResolvedValueOnce(jsonResponse({
      wallet: {
        id: 'wallet-1', user_id: testUser.id, currency: 'IDR',
        available_balance_minor: 100000, reserved_balance_minor: 5000,
      },
    }))
    .mockResolvedValueOnce(jsonResponse({
      containers: [{
        id: 'container-1', template_code: 'python-basic', template_version: 1,
        state: 'running', created_at: '2026-12-10T10:00:00Z', updated_at: '2026-12-10T10:00:00Z',
      }],
    }))
    .mockResolvedValueOnce(jsonResponse({
      models: [{
        code: 'podlab-text-basic', name: 'PodLab Text Basic', provider: 'mock',
        description: 'Deterministic mock model', input_price_per_token_minor: 1,
        output_price_per_token_minor: 2, max_input_characters: 4000,
        max_output_tokens: 128, currency: 'IDR',
      }],
    }))
    .mockResolvedValueOnce(jsonResponse({
      usages: [{
        id: 'usage-1', model_code: 'podlab-text-basic', provider: 'mock',
        input_tokens: 4, output_tokens: 6, total_tokens: 10, amount_minor: 16,
        currency: 'IDR', response: 'Mock response', created_at: '2026-12-10T10:05:00Z',
      }],
    }))
}

beforeEach(() => {
  fetchMock.mockReset()
  vi.stubGlobal('fetch', fetchMock)
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('PodLab dashboard', () => {
  it('renders wallet, containers, AI models, and recent usage from the API', async () => {
    mockDashboardResponses()
    render(
      <Dashboard
        user={testUser}
        accessToken="access-token"
        isLoggingOut={false}
        onOpenContainers={vi.fn()}
        onOpenWallet={vi.fn()}
        onOpenPayments={vi.fn()}
        onOpenAI={vi.fn()}
        onLogout={vi.fn()}
      />,
    )

    expect(await screen.findByRole('heading', { name: 'Halo, PodLab User' })).toBeTruthy()
    expect(screen.getByText(/100\.000/)).toBeTruthy()
    expect(screen.getByText(/5\.000/)).toBeTruthy()
    expect(screen.getByText('python-basic')).toBeTruthy()
    expect(screen.getByText('PodLab Text Basic')).toBeTruthy()
    expect(screen.getByText('podlab-text-basic')).toBeTruthy()
    expect(fetchMock).toHaveBeenCalledTimes(4)

    for (const [, options] of fetchMock.mock.calls) {
      expect(options?.credentials).toBe('include')
      expect(new Headers(options?.headers).get('Authorization')).toBe('Bearer access-token')
    }
  })

  it('shows an error and reloads the dashboard when retry is selected', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ error: 'internal error' }, 500))
    fetchMock.mockResolvedValueOnce(jsonResponse({ containers: [] }))
    fetchMock.mockResolvedValueOnce(jsonResponse({ models: [] }))
    fetchMock.mockResolvedValueOnce(jsonResponse({ usages: [] }))
    mockDashboardResponses()
    render(
      <Dashboard
        user={testUser}
        accessToken="access-token"
        isLoggingOut={false}
        onOpenContainers={vi.fn()}
        onOpenWallet={vi.fn()}
        onOpenPayments={vi.fn()}
        onOpenAI={vi.fn()}
        onLogout={vi.fn()}
      />,
    )
    const user = userEvent.setup()

    expect(await screen.findByRole('alert')).toBeTruthy()
    await user.click(screen.getByRole('button', { name: 'Coba lagi' }))

    expect(await screen.findByText('python-basic')).toBeTruthy()
    expect(fetchMock).toHaveBeenCalledTimes(8)
  })

  it('opens the wallet page from the dashboard header', async () => {
    mockDashboardResponses()
    const onOpenWallet = vi.fn()
    render(
      <Dashboard
        user={testUser}
        accessToken="access-token"
        isLoggingOut={false}
        onOpenContainers={vi.fn()}
        onOpenWallet={onOpenWallet}
        onOpenPayments={vi.fn()}
        onOpenAI={vi.fn()}
        onLogout={vi.fn()}
      />,
    )
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Halo, PodLab User' })
    await user.click(screen.getByRole('button', { name: 'Wallet & transaksi' }))

    expect(onOpenWallet).toHaveBeenCalledOnce()
  })

  it('opens the container page from the dashboard header', async () => {
    mockDashboardResponses()
    const onOpenContainers = vi.fn()
    render(
      <Dashboard
        user={testUser}
        accessToken="access-token"
        isLoggingOut={false}
        onOpenContainers={onOpenContainers}
        onOpenWallet={vi.fn()}
        onOpenPayments={vi.fn()}
        onOpenAI={vi.fn()}
        onLogout={vi.fn()}
      />,
    )
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Halo, PodLab User' })
    await user.click(screen.getByRole('button', { name: 'Container' }))

    expect(onOpenContainers).toHaveBeenCalledOnce()
  })

  it('opens the mock payment page from the dashboard header', async () => {
    mockDashboardResponses()
    const onOpenPayments = vi.fn()
    render(
      <Dashboard
        user={testUser}
        accessToken="access-token"
        isLoggingOut={false}
        onOpenContainers={vi.fn()}
        onOpenWallet={vi.fn()}
        onOpenPayments={onOpenPayments}
        onOpenAI={vi.fn()}
        onLogout={vi.fn()}
      />,
    )
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Halo, PodLab User' })
    await user.click(screen.getByRole('button', { name: 'Pembayaran (mock)' }))

    expect(onOpenPayments).toHaveBeenCalledOnce()
  })

  it('opens AI Marketplace from the dashboard header', async () => {
    mockDashboardResponses()
    const onOpenAI = vi.fn()
    render(
      <Dashboard
        user={testUser}
        accessToken="access-token"
        isLoggingOut={false}
        onOpenContainers={vi.fn()}
        onOpenWallet={vi.fn()}
        onOpenPayments={vi.fn()}
        onOpenAI={onOpenAI}
        onLogout={vi.fn()}
      />,
    )
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Halo, PodLab User' })
    await user.click(screen.getByRole('button', { name: 'AI Marketplace' }))

    expect(onOpenAI).toHaveBeenCalledOnce()
  })

  it('calls the logout action from the dashboard header', async () => {
    mockDashboardResponses()
    const onLogout = vi.fn()
    render(
      <Dashboard
        user={testUser}
        accessToken="access-token"
        isLoggingOut={false}
        onOpenContainers={vi.fn()}
        onOpenWallet={vi.fn()}
        onOpenPayments={vi.fn()}
        onOpenAI={vi.fn()}
        onLogout={onLogout}
      />,
    )
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Halo, PodLab User' })
    await user.click(screen.getByRole('button', { name: 'Keluar' }))

    expect(onLogout).toHaveBeenCalledOnce()
  })
})
