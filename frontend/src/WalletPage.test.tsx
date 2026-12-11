// @vitest-environment jsdom

import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import WalletPage from './WalletPage'
import type { User, WalletTransaction } from './api'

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

const testWallet = {
  id: 'wallet-1',
  user_id: testUser.id,
  currency: 'IDR',
  available_balance_minor: 100000,
  reserved_balance_minor: 5000,
}

function makeTransactions(count: number): WalletTransaction[] {
  return Array.from({ length: count }, (_, index) => ({
    id: `transaction-${index + 1}`,
    wallet_id: 'wallet-1',
    operation: 'credit',
    amount_minor: 20000,
    currency: 'IDR',
    available_delta_minor: 20000,
    reserved_delta_minor: 0,
    available_balance_after_minor: 100000,
    reserved_balance_after_minor: 5000,
    created_at: '2026-12-10T10:00:00Z',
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

describe('PodLab wallet page', () => {
  it('shows the wallet balance and transaction history', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ wallet: testWallet }))
      .mockResolvedValueOnce(jsonResponse({ transactions: makeTransactions(1), limit: 10, offset: 0 }))
    render(
      <WalletPage
        user={testUser}
        accessToken="access-token"
        isLoggingOut={false}
        onBack={vi.fn()}
        onLogout={vi.fn()}
      />,
    )

    expect(await screen.findByRole('heading', { name: 'Wallet kamu' })).toBeTruthy()
    expect(screen.getAllByText((content) => content.includes('100.000'))).toHaveLength(2)
    expect(screen.getByText(/5\.000/)).toBeTruthy()
    expect(screen.getByText('Dana masuk')).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Sebelumnya' }) as HTMLButtonElement).disabled).toBe(true)
    expect(screen.queryByRole('button', { name: /top up/i })).toBeNull()
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it('moves between transaction pages using the server offset', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ wallet: testWallet }))
      .mockResolvedValueOnce(jsonResponse({ transactions: makeTransactions(10), limit: 10, offset: 0 }))
      .mockResolvedValueOnce(jsonResponse({ wallet: testWallet }))
      .mockResolvedValueOnce(jsonResponse({ transactions: [], limit: 10, offset: 10 }))
      .mockResolvedValueOnce(jsonResponse({ wallet: testWallet }))
      .mockResolvedValueOnce(jsonResponse({ transactions: makeTransactions(10), limit: 10, offset: 0 }))
    render(
      <WalletPage
        user={testUser}
        accessToken="access-token"
        isLoggingOut={false}
        onBack={vi.fn()}
        onLogout={vi.fn()}
      />,
    )
    const user = userEvent.setup()

    expect(await screen.findByText('Halaman 1')).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Berikutnya' }) as HTMLButtonElement).disabled).toBe(false)
    await user.click(screen.getByRole('button', { name: 'Berikutnya' }))

    expect(await screen.findByText('Halaman 2')).toBeTruthy()
    expect(screen.getByText('Belum ada transaksi pada halaman ini.')).toBeTruthy()
    expect(fetchMock.mock.calls[3][0]).toContain('offset=10')

    await user.click(screen.getByRole('button', { name: 'Sebelumnya' }))
    expect(await screen.findByText('Halaman 1')).toBeTruthy()
    expect(fetchMock.mock.calls[5][0]).toContain('offset=0')
  })

  it('calls the dashboard back action and logout action', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ wallet: testWallet }))
      .mockResolvedValueOnce(jsonResponse({ transactions: [], limit: 10, offset: 0 }))
    const onBack = vi.fn()
    const onLogout = vi.fn()
    render(
      <WalletPage
        user={testUser}
        accessToken="access-token"
        isLoggingOut={false}
        onBack={onBack}
        onLogout={onLogout}
      />,
    )
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Wallet kamu' })
    await user.click(screen.getByRole('button', { name: 'Kembali ke dashboard' }))
    await user.click(screen.getByRole('button', { name: 'Keluar' }))

    expect(onBack).toHaveBeenCalledOnce()
    expect(onLogout).toHaveBeenCalledOnce()
  })
})
