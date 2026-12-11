// @vitest-environment jsdom

import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import PaymentPage from './PaymentPage'
import type { Payment, User } from './api'

const testUser: User = {
  id: 'user-1',
  email: 'user@example.com',
  display_name: 'PodLab User',
  role: 'user',
}

const pendingPayment: Payment = {
  id: '123e4567-e89b-12d3-a456-426614174000',
  provider: 'mock',
  order_id: 'ord-123',
  provider_payment_id: 'MOCK-ord-123',
  amount_minor: 25000,
  currency: 'IDR',
  payment_method: 'QRIS',
  status: 'pending',
  checkout_url: 'mock://pay/ord-123',
  payment_code: 'MOCK-CODE-ord-123',
  created_at: '2026-12-10T10:00:00Z',
  updated_at: '2026-12-10T10:00:00Z',
}

const fetchMock = vi.fn<typeof fetch>()

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

function renderPaymentPage() {
  return render(
    <PaymentPage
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

describe('PodLab payment page', () => {
  it('creates a mock QRIS payment intent with an idempotency key', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ payment: pendingPayment }, 201))
    renderPaymentPage()
    const user = userEvent.setup()

    expect(screen.getByText(/tidak ada transaksi uang nyata/i)).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Buat payment intent' })).toBeTruthy()
    await user.click(screen.getByRole('button', { name: 'Buat payment intent' }))

    expect(await screen.findByText('MOCK-CODE-ord-123')).toBeTruthy()
    expect(screen.getByText('Menunggu pembayaran')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /simulasikan pembayaran berhasil/i })).toBeNull()

    const [url, options] = fetchMock.mock.calls[0]
    expect(url).toBe('http://127.0.0.1:8080/api/v1/payments')
    expect(options?.method).toBe('POST')
    expect(options?.credentials).toBe('include')
    expect(new Headers(options?.headers).get('Authorization')).toBe('Bearer access-token')
    expect(new Headers(options?.headers).get('Idempotency-Key')).toMatch(/^podlab-payment-/)
    expect(options?.body).toBe(JSON.stringify({
      amount_minor: 25000,
      currency: 'IDR',
      payment_method: 'QRIS',
    }))
  })

  it('refreshes payment status using the owner-scoped payment endpoint', async () => {
    const completedPayment: Payment = { ...pendingPayment, status: 'completed' }
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ payment: pendingPayment }, 201))
      .mockResolvedValueOnce(jsonResponse({ payment: completedPayment }))
    renderPaymentPage()
    const user = userEvent.setup()

    await user.click(screen.getByRole('button', { name: 'Buat payment intent' }))
    expect(await screen.findByText('Menunggu pembayaran')).toBeTruthy()
    await user.click(screen.getByRole('button', { name: 'Perbarui status' }))

    expect(await screen.findByText('Selesai')).toBeTruthy()
    expect(fetchMock.mock.calls[1][0]).toBe(
      'http://127.0.0.1:8080/api/v1/payments/123e4567-e89b-12d3-a456-426614174000',
    )
    expect(new Headers(fetchMock.mock.calls[1][1]?.headers).get('Authorization')).toBe('Bearer access-token')
  })

  it('keeps the same idempotency key when a create request must be retried', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ error: 'temporary error' }, 500))
      .mockResolvedValueOnce(jsonResponse({ payment: pendingPayment }, 201))
    renderPaymentPage()
    const user = userEvent.setup()

    await user.click(screen.getByRole('button', { name: 'Buat payment intent' }))
    expect(await screen.findByRole('alert')).toBeTruthy()
    await user.click(screen.getByRole('button', { name: 'Buat payment intent' }))
    expect(await screen.findByText('MOCK-CODE-ord-123')).toBeTruthy()

    const firstKey = new Headers(fetchMock.mock.calls[0][1]?.headers).get('Idempotency-Key')
    const secondKey = new Headers(fetchMock.mock.calls[1][1]?.headers).get('Idempotency-Key')
    expect(firstKey).toBeTruthy()
    expect(secondKey).toBe(firstKey)
  })

  it('rejects a non-integer nominal before calling the API', async () => {
    renderPaymentPage()
    const user = userEvent.setup()
    const amount = screen.getByLabelText('Nominal (IDR)')

    await user.clear(amount)
    await user.type(amount, '1000.5')
    await user.click(screen.getByRole('button', { name: 'Buat payment intent' }))

    expect(await screen.findByRole('alert')).toBeTruthy()
    expect(fetchMock).not.toHaveBeenCalled()
  })
})
