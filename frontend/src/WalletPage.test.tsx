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
      .mockResolvedValueOnce(jsonResponse({
        transactions: [
          ...makeTransactions(1),
          {
            id: 'transfer-out', wallet_id: 'wallet-1', operation: 'debit',
            amount_minor: 50000, currency: 'IDR', available_delta_minor: -50000,
            reserved_delta_minor: 0, available_balance_after_minor: 50000,
            reserved_balance_after_minor: 5000, reference_type: 'transfer',
            reference_id: 'transfer-1', counterparty_name: 'Recipient One',
            counterparty_email: 'recipient1@example.com', created_at: '2026-12-10T10:00:00Z',
          },
          {
            id: 'transfer-in', wallet_id: 'wallet-1', operation: 'credit',
            amount_minor: 25000, currency: 'IDR', available_delta_minor: 25000,
            reserved_delta_minor: 0, available_balance_after_minor: 75000,
            reserved_balance_after_minor: 5000, reference_type: 'transfer',
            reference_id: 'transfer-2', counterparty_name: 'Sender Two',
            counterparty_email: 'sender2@example.com', created_at: '2026-12-10T10:00:00Z',
          },
        ],
        limit: 10,
        offset: 0,
      }))
    render(
      <WalletPage
        user={testUser}
        accessToken="access-token"
        isLoggingOut={false}
        onBack={vi.fn()}
        onTopUp={vi.fn()}
        onLogout={vi.fn()}
      />,
    )

    expect(await screen.findByRole('heading', { name: 'Wallet kamu' })).toBeTruthy()
    expect(screen.getAllByText((content) => content.includes('100.000'))).toHaveLength(2)
    expect(screen.getByRole('heading', { name: /5\.000/ })).toBeTruthy()
    expect(screen.getByText('Dana masuk')).toBeTruthy()
    expect(screen.getByText('Transfer saldo keluar')).toBeTruthy()
    expect(screen.getByText('Transfer saldo masuk')).toBeTruthy()
    expect(screen.getByText(/Kepada Recipient One/)).toBeTruthy()
    expect(screen.getByText(/Dari Sender Two/)).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Sebelumnya' }) as HTMLButtonElement).disabled).toBe(true)
    expect(screen.getByRole('button', { name: 'Top up saldo' })).toBeTruthy()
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
        onTopUp={vi.fn()}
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

  it('previews recipient details before confirming the transfer and reloads the wallet', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ wallet: testWallet }))
      .mockResolvedValueOnce(jsonResponse({ transactions: [], limit: 10, offset: 0 }))
      .mockResolvedValueOnce(jsonResponse({
        intent: {
          id: 'intent-1', recipient_name: 'Recipient', recipient_email: 'recipient@example.com',
          amount_minor: 50000, currency: 'IDR', note: 'Test transfer', status: 'pending',
          expires_at: '2026-12-11T10:05:00Z', created_at: '2026-12-11T10:00:00Z',
        },
      }, 201))
      .mockResolvedValueOnce(jsonResponse({
        transfer: {
          id: 'transfer-1', recipient_name: 'Recipient', recipient_email: 'recipient@example.com',
          amount_minor: 50000, currency: 'IDR', status: 'completed', created_at: '2026-12-11T10:01:00Z',
        },
      }))
      .mockResolvedValueOnce(jsonResponse({
        wallet: { ...testWallet, available_balance_minor: 50000 },
      }))
      .mockResolvedValueOnce(jsonResponse({ transactions: [], limit: 10, offset: 0 }))

    render(
      <WalletPage
        user={testUser}
        accessToken="access-token"
        isLoggingOut={false}
        onBack={vi.fn()}
        onTopUp={vi.fn()}
        onLogout={vi.fn()}
      />,
    )
    const user = userEvent.setup()

    await user.type(await screen.findByLabelText('Email penerima'), 'recipient@example.com')
    await user.type(screen.getByLabelText('Nominal (IDR)'), '50000')
    await user.type(screen.getByLabelText('Catatan (opsional)'), 'Test transfer')
    await user.click(screen.getByRole('button', { name: 'Periksa transfer' }))

    expect(await screen.findByText('Recipient')).toBeTruthy()
    expect(screen.getByText('recipient@example.com')).toBeTruthy()
    expect(screen.getByText('Test transfer')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Konfirmasi dan kirim saldo' })).toBeTruthy()
    expect(fetchMock).toHaveBeenCalledTimes(3)
    expect(fetchMock.mock.calls[2][0]).toBe('http://127.0.0.1:8080/api/v1/wallet/transfers/prepare')
    expect(JSON.parse(String(fetchMock.mock.calls[2][1]?.body))).toEqual({
      recipient_email: 'recipient@example.com',
      amount_minor: 50000,
      currency: 'IDR',
      note: 'Test transfer',
    })
    expect(new Headers(fetchMock.mock.calls[2][1]?.headers).get('Idempotency-Key')).toContain('wallet-transfer-')

    await user.type(screen.getByLabelText('Masukkan password untuk mengonfirmasi'), 'sample-test-pass-12345')
    await user.click(screen.getByRole('button', { name: 'Konfirmasi dan kirim saldo' }))

    expect((await screen.findByRole('status')).textContent?.replace(/\s+/g, ' ')).toContain('Transfer Rp 50.000 ke Recipient berhasil.')
    expect(fetchMock.mock.calls[3][0]).toBe('http://127.0.0.1:8080/api/v1/wallet/transfers/intent-1/confirm')
    expect(JSON.parse(String(fetchMock.mock.calls[3][1]?.body))).toEqual({
      confirm_password: 'sample-test-pass-12345',
    })
    expect(fetchMock).toHaveBeenCalledTimes(6)
  })

  it('calls the dashboard back action and logout action', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ wallet: testWallet }))
      .mockResolvedValueOnce(jsonResponse({ transactions: [], limit: 10, offset: 0 }))
    const onBack = vi.fn()
    const onTopUp = vi.fn()
    const onLogout = vi.fn()
    render(
      <WalletPage
        user={testUser}
        accessToken="access-token"
        isLoggingOut={false}
        onBack={onBack}
        onTopUp={onTopUp}
        onLogout={onLogout}
      />,
    )
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Wallet kamu' })
    await user.click(screen.getByRole('button', { name: 'Top up saldo' }))
    await user.click(screen.getByRole('button', { name: 'Kembali ke dashboard' }))
    await user.click(screen.getByRole('button', { name: 'Keluar' }))

    expect(onTopUp).toHaveBeenCalledOnce()
    expect(onBack).toHaveBeenCalledOnce()
    expect(onLogout).toHaveBeenCalledOnce()
  })
})
