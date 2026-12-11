import { useRef, useState, type FormEvent } from 'react'
import { ApiError, createPayment, getPayment, type Payment, type User } from './api'
import './PaymentPage.css'

type PaymentPageProps = {
  user: User
  accessToken: string
  isLoggingOut: boolean
  onBack: () => void
  onLogout: () => void
}

function formatRupiah(amount: number, currency: string): string {
  return new Intl.NumberFormat('id-ID', {
    style: 'currency',
    currency,
    maximumFractionDigits: 0,
  }).format(amount)
}

function formatDate(value: string): string {
  return new Date(value).toLocaleString('id-ID', {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
}

function createIdempotencyKey(): string {
  if (window.crypto && typeof window.crypto.randomUUID === 'function') {
    return `podlab-payment-${window.crypto.randomUUID()}`
  }

  return `podlab-payment-${Date.now()}-${Math.random().toString(36).slice(2)}`
}

function paymentStatusLabel(status: string): string {
  const labels: Record<string, string> = {
    creating: 'Sedang dibuat',
    pending: 'Menunggu pembayaran',
    completed: 'Selesai',
    failed: 'Gagal',
    expired: 'Kedaluwarsa',
    creation_unknown: 'Status pembuatan belum diketahui',
  }

  return labels[status] ?? status
}

function getErrorMessage(error: unknown): string {
  if (error instanceof ApiError) {
    return error.message
  }

  return 'Tidak dapat terhubung ke API PodLab. Pastikan backend berjalan di 127.0.0.1:8080.'
}

function PaymentPage({ user, accessToken, isLoggingOut, onBack, onLogout }: PaymentPageProps) {
  const [amount, setAmount] = useState('25000')
  const [payment, setPayment] = useState<Payment | null>(null)
  const [isCreating, setIsCreating] = useState(false)
  const [isRefreshing, setIsRefreshing] = useState(false)
  const [errorMessage, setErrorMessage] = useState('')
  const [feedback, setFeedback] = useState('')
  const idempotencyKey = useRef<{ amount: number; key: string } | null>(null)

  async function handleCreatePayment(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setErrorMessage('')
    setFeedback('')

    const amountMinor = Number(amount)
    if (!Number.isSafeInteger(amountMinor) || amountMinor <= 0) {
      setErrorMessage('Nominal harus berupa bilangan rupiah positif.')
      return
    }

    if (!idempotencyKey.current || idempotencyKey.current.amount !== amountMinor) {
      idempotencyKey.current = {
        amount: amountMinor,
        key: createIdempotencyKey(),
      }
    }

    setIsCreating(true)
    try {
      const result = await createPayment(accessToken, amountMinor, idempotencyKey.current.key)
      setPayment(result.payment)
      idempotencyKey.current = null
      setFeedback('Payment intent mock berhasil dibuat.')
    } catch (error) {
      setErrorMessage(getErrorMessage(error))
    } finally {
      setIsCreating(false)
    }
  }

  async function handleRefreshStatus() {
    if (!payment) {
      return
    }

    setIsRefreshing(true)
    setErrorMessage('')
    setFeedback('')
    try {
      const result = await getPayment(accessToken, payment.id)
      setPayment(result.payment)
      setFeedback('Status pembayaran berhasil diperbarui.')
    } catch (error) {
      setErrorMessage(getErrorMessage(error))
    } finally {
      setIsRefreshing(false)
    }
  }

  return (
    <main className="payment-shell">
      <header className="payment-header">
        <div>
          <p className="brand-label">PODLAB</p>
          <p className="section-label">PAYMENT</p>
          <h1>Pembayaran kamu</h1>
          <p className="description">Buat dan pantau payment intent untuk akun {user.display_name}.</p>
        </div>
        <div className="payment-actions">
          <button className="secondary-button" type="button" onClick={onBack}>
            Kembali ke dashboard
          </button>
          <button
            className="secondary-button"
            type="button"
            onClick={onLogout}
            disabled={isLoggingOut}
          >
            {isLoggingOut ? 'Memproses...' : 'Keluar'}
          </button>
        </div>
      </header>

      <p className="payment-demo-notice">
        Mode demo lokal: provider menggunakan MockPaymentProvider. Tidak ada transaksi uang nyata,
        QRIS yang dapat dipindai, atau pembayaran eksternal. Penyelesaian otomatis mock dinonaktifkan.
      </p>

      <div className="payment-layout">
        <section className="payment-panel">
          <div className="payment-panel-heading">
            <p className="section-label">BUAT PAYMENT INTENT</p>
            <h2>Isi nominal pembayaran</h2>
            <p>Nominal menggunakan rupiah utuh (IDR), bukan pecahan sen.</p>
          </div>

          <form className="payment-form" onSubmit={handleCreatePayment}>
            <label className="payment-field" htmlFor="payment-amount">
              Nominal (IDR)
              <input
                id="payment-amount"
                name="amount"
                type="number"
                min="1"
                step="any"
                inputMode="numeric"
                value={amount}
                onChange={(event) => setAmount(event.target.value)}
                required
              />
            </label>
            <div className="payment-method-row">
              <span>Metode pembayaran</span>
              <strong>QRIS (mock)</strong>
            </div>
            <button className="primary-button" type="submit" disabled={isCreating || isRefreshing}>
              {isCreating ? 'Membuat payment intent...' : 'Buat payment intent'}
            </button>
          </form>
        </section>

        <section className="payment-panel">
          <div className="payment-panel-heading">
            <p className="section-label">STATUS</p>
            <h2>Detail pembayaran</h2>
          </div>

          {!payment && (
            <p className="payment-empty">Belum ada payment intent. Isi nominal lalu buat pembayaran demo.</p>
          )}

          {payment && (
            <div className="payment-detail">
              <div className="payment-status-row">
                <span>Status</span>
                <strong className={`payment-status ${payment.status}`}>
                  {paymentStatusLabel(payment.status)}
                </strong>
              </div>
              <div className="payment-amount">
                {formatRupiah(payment.amount_minor, payment.currency)}
              </div>
              <div className="payment-meta">
                <div>
                  <span>Order ID</span>
                  <strong>{payment.order_id}</strong>
                </div>
                <div>
                  <span>Payment ID</span>
                  <strong>{payment.id}</strong>
                </div>
                <div>
                  <span>Provider</span>
                  <strong>{payment.provider}</strong>
                </div>
                <div>
                  <span>Metode</span>
                  <strong>{payment.payment_method}</strong>
                </div>
                {payment.payment_code && (
                  <div className="payment-code-row">
                    <span>Kode pembayaran mock</span>
                    <strong>{payment.payment_code}</strong>
                  </div>
                )}
                {payment.checkout_url && (
                  <div>
                    <span>Checkout mock</span>
                    <strong>{payment.checkout_url}</strong>
                  </div>
                )}
                <div>
                  <span>Dibuat</span>
                  <strong>{formatDate(payment.created_at)}</strong>
                </div>
              </div>
              <button
                className="secondary-button payment-refresh"
                type="button"
                onClick={handleRefreshStatus}
                disabled={isRefreshing || isCreating}
              >
                {isRefreshing ? 'Memeriksa...' : 'Perbarui status'}
              </button>
            </div>
          )}

          {errorMessage && <p className="payment-feedback error" role="alert">{errorMessage}</p>}
          {feedback && <p className="payment-feedback success" role="status">{feedback}</p>}
        </section>
      </div>
    </main>
  )
}

export default PaymentPage
