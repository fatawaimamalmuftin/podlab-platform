// @vitest-environment jsdom

import { StrictMode } from 'react'
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from './App'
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

function mockWalletResponses() {
  fetchMock
    .mockResolvedValueOnce(jsonResponse({
      wallet: {
        id: 'wallet-1', user_id: testUser.id, currency: 'IDR',
        available_balance_minor: 100000, reserved_balance_minor: 0,
      },
    }))
    .mockResolvedValueOnce(jsonResponse({ transactions: [], limit: 10, offset: 0 }))
}

function mockContainerPageResponses() {
  fetchMock
    .mockResolvedValueOnce(jsonResponse({ templates: [{
      code: 'python-basic', name: 'Python Basic', description: 'Fake template',
      cpu_quota_milli: 500, memory_limit_mb: 256, pids_limit: 64, max_runtime_seconds: 900,
    }] }))
    .mockResolvedValueOnce(jsonResponse({ containers: [] }))
}

function mockAIPageResponses() {
  fetchMock
    .mockResolvedValueOnce(jsonResponse({ models: [{
      code: 'podlab-text-basic', name: 'PodLab Text Basic', provider: 'mock',
      description: 'Deterministic local mock model', input_price_per_token_minor: 1,
      output_price_per_token_minor: 2, max_input_characters: 4000,
      max_output_tokens: 128, currency: 'IDR',
    }] }))
    .mockResolvedValueOnce(jsonResponse({ usages: [] }))
    .mockResolvedValueOnce(jsonResponse({
      wallet: {
        id: 'wallet-1', user_id: testUser.id, currency: 'IDR',
        available_balance_minor: 100000, reserved_balance_minor: 0,
      },
    }))
}

function mockDashboardResponses() {
  fetchMock
    .mockResolvedValueOnce(jsonResponse({
      wallet: {
        id: 'wallet-1', user_id: testUser.id, currency: 'IDR',
        available_balance_minor: 100000, reserved_balance_minor: 0,
      },
    }))
    .mockResolvedValueOnce(jsonResponse({ containers: [] }))
    .mockResolvedValueOnce(jsonResponse({ models: [] }))
    .mockResolvedValueOnce(jsonResponse({ usages: [] }))
}

beforeEach(() => {
  fetchMock.mockReset()
  fetchMock.mockResolvedValue(jsonResponse({ error: 'unauthorized' }, 401))
  vi.stubGlobal('fetch', fetchMock)
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('PodLab authentication screen', () => {
  it('shows the login form when there is no saved session', async () => {
    render(<App />)

    expect(await screen.findByRole('heading', { name: 'Selamat datang kembali' })).toBeTruthy()
    expect(screen.getByLabelText('Email')).toBeTruthy()
    expect(screen.getByLabelText('Password')).toBeTruthy()
    expect(fetchMock).toHaveBeenCalledOnce()
  })

  it('does not rotate the refresh cookie twice in React StrictMode', async () => {
    render(
      <StrictMode>
        <App />
      </StrictMode>,
    )

    expect(await screen.findByRole('heading', { name: 'Selamat datang kembali' })).toBeTruthy()
    expect(fetchMock).toHaveBeenCalledOnce()
  })

  it('registers an account and returns to the login form', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ error: 'unauthorized' }, 401))
      .mockResolvedValueOnce(jsonResponse({ user: testUser }, 201))
    render(<App />)
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Selamat datang kembali' })
    await user.click(screen.getByRole('button', { name: 'Daftar' }))
    await user.type(screen.getByLabelText('Nama lengkap'), testUser.display_name)
    await user.type(screen.getByLabelText('Email'), testUser.email)
    await user.type(screen.getByLabelText('Password'), 'a-strong-password-123')
    await user.click(screen.getByRole('button', { name: 'Buat akun' }))

    const status = await screen.findByRole('status')
    expect(status.textContent).toContain('Akun berhasil dibuat')
    expect(screen.getByRole('heading', { name: 'Selamat datang kembali' })).toBeTruthy()
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it('logs in and displays the dashboard', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ error: 'unauthorized' }, 401))
      .mockResolvedValueOnce(jsonResponse({ access_token: 'access-token', user: testUser }))
    mockDashboardResponses()
    render(<App />)
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Selamat datang kembali' })
    await user.type(screen.getByLabelText('Email'), testUser.email)
    await user.type(screen.getByLabelText('Password'), 'a-strong-password-123')
    await user.click(screen.getByRole('button', { name: 'Masuk ke PodLab' }))

    expect(await screen.findByRole('heading', { name: 'Halo, PodLab User' })).toBeTruthy()
    expect(await screen.findByText((content) => content.includes('100.000'))).toBeTruthy()
    expect(fetchMock).toHaveBeenCalledTimes(6)
  })

  it('opens the wallet page and returns to the dashboard', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ error: 'unauthorized' }, 401))
      .mockResolvedValueOnce(jsonResponse({ access_token: 'access-token', user: testUser }))
    mockDashboardResponses()
    mockWalletResponses()
    mockDashboardResponses()
    render(<App />)
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Selamat datang kembali' })
    await user.type(screen.getByLabelText('Email'), testUser.email)
    await user.type(screen.getByLabelText('Password'), 'a-strong-password-123')
    await user.click(screen.getByRole('button', { name: 'Masuk ke PodLab' }))
    await screen.findByRole('heading', { name: 'Halo, PodLab User' })
    await user.click(screen.getByRole('button', { name: 'Wallet & transaksi' }))
    expect(await screen.findByRole('heading', { name: 'Wallet kamu' })).toBeTruthy()

    await user.click(screen.getByRole('button', { name: 'Kembali ke dashboard' }))
    expect(await screen.findByRole('heading', { name: 'Halo, PodLab User' })).toBeTruthy()
  })

  it('opens the container page and returns to the dashboard', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ error: 'unauthorized' }, 401))
      .mockResolvedValueOnce(jsonResponse({ access_token: 'access-token', user: testUser }))
    mockDashboardResponses()
    mockContainerPageResponses()
    mockDashboardResponses()
    render(<App />)
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Selamat datang kembali' })
    await user.type(screen.getByLabelText('Email'), testUser.email)
    await user.type(screen.getByLabelText('Password'), 'a-strong-password-123')
    await user.click(screen.getByRole('button', { name: 'Masuk ke PodLab' }))
    await screen.findByRole('heading', { name: 'Halo, PodLab User' })
    await user.click(screen.getByRole('button', { name: 'Container' }))

    expect(await screen.findByRole('heading', { name: 'Container kamu' })).toBeTruthy()
    await user.click(screen.getByRole('button', { name: 'Kembali ke dashboard' }))
    expect(await screen.findByRole('heading', { name: 'Halo, PodLab User' })).toBeTruthy()
  })

  it('opens the mock payment page and returns to the dashboard', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ error: 'unauthorized' }, 401))
      .mockResolvedValueOnce(jsonResponse({ access_token: 'access-token', user: testUser }))
    mockDashboardResponses()
    mockDashboardResponses()
    render(<App />)
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Selamat datang kembali' })
    await user.type(screen.getByLabelText('Email'), testUser.email)
    await user.type(screen.getByLabelText('Password'), 'a-strong-password-123')
    await user.click(screen.getByRole('button', { name: 'Masuk ke PodLab' }))
    await screen.findByRole('heading', { name: 'Halo, PodLab User' })
    await user.click(screen.getByRole('button', { name: 'Pembayaran (mock)' }))

    expect(await screen.findByRole('heading', { name: 'Pembayaran kamu' })).toBeTruthy()
    await user.click(screen.getByRole('button', { name: 'Kembali ke dashboard' }))
    expect(await screen.findByRole('heading', { name: 'Halo, PodLab User' })).toBeTruthy()
  })

  it('opens AI Marketplace and returns to the dashboard', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ error: 'unauthorized' }, 401))
      .mockResolvedValueOnce(jsonResponse({ access_token: 'access-token', user: testUser }))
    mockDashboardResponses()
    mockAIPageResponses()
    mockDashboardResponses()
    render(<App />)
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Selamat datang kembali' })
    await user.type(screen.getByLabelText('Email'), testUser.email)
    await user.type(screen.getByLabelText('Password'), 'a-strong-password-123')
    await user.click(screen.getByRole('button', { name: 'Masuk ke PodLab' }))
    await screen.findByRole('heading', { name: 'Halo, PodLab User' })
    await user.click(screen.getByRole('button', { name: 'AI Marketplace' }))

    expect(await screen.findByRole('heading', { name: 'AI workspace' })).toBeTruthy()
    expect(await screen.findByText('PodLab Text Basic')).toBeTruthy()
    await user.click(screen.getByRole('button', { name: 'Kembali ke dashboard' }))
    expect(await screen.findByRole('heading', { name: 'Halo, PodLab User' })).toBeTruthy()
  })

  it('restores a session and logs the user out', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ access_token: 'access-token' }))
      .mockResolvedValueOnce(jsonResponse({ user: testUser }))
    mockDashboardResponses()
    fetchMock.mockResolvedValueOnce(jsonResponse({ status: 'logged out' }))
    render(<App />)
    const user = userEvent.setup()

    expect(await screen.findByRole('heading', { name: 'Halo, PodLab User' })).toBeTruthy()
    await user.click(screen.getByRole('button', { name: 'Keluar' }))

    expect(await screen.findByRole('heading', { name: 'Selamat datang kembali' })).toBeTruthy()
    expect(fetchMock).toHaveBeenCalledTimes(7)
    expect(fetchMock.mock.calls[6][1]?.credentials).toBe('include')
  })
})
