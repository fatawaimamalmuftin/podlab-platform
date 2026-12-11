import { useEffect, useState, type FormEvent } from 'react'
import {
  ApiError,
  confirmWalletTransfer,
  prepareWalletTransfer,
  getWallet,
  listWalletTransactions,
  type Wallet,
  type WalletTransferIntent,
  type WalletTransaction,
  type User,
} from './api'
import './WalletPage.css'

const pageSize = 10

type WalletPageProps = {
  user: User
  accessToken: string
  isLoggingOut: boolean
  onBack: () => void
  onTopUp: () => void
  onLogout: () => void
}

type WalletData = {
  wallet: Wallet
  transactions: WalletTransaction[]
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

function transactionLabel(transaction: WalletTransaction): string {
  if (transaction.reference_type === 'transfer') {
    return transaction.available_delta_minor < 0 ? 'Transfer saldo keluar' : 'Transfer saldo masuk'
  }

  const labels: Record<string, string> = {
    credit: 'Dana masuk',
    debit: 'Dana keluar',
    reserve: 'Dana ditahan',
    capture: 'Pemakaian dana',
    release: 'Dana dilepas',
    refund: 'Pengembalian dana',
  }

  return labels[transaction.operation] ?? transaction.operation
}

function operationPrefix(operation: string): string {
  if (operation === 'credit' || operation === 'release' || operation === 'refund') {
    return '+'
  }
  if (operation === 'debit' || operation === 'capture') {
    return '−'
  }
  return ''
}

function getErrorMessage(error: unknown): string {
  if (error instanceof ApiError) {
    return error.message
  }

  return 'Tidak dapat memuat wallet. Pastikan API PodLab berjalan di 127.0.0.1:8080.'
}

function WalletPage({ user, accessToken, isLoggingOut, onBack, onTopUp, onLogout }: WalletPageProps) {
  const [data, setData] = useState<WalletData | null>(null)
  const [offset, setOffset] = useState(0)
  const [isLoading, setIsLoading] = useState(true)
  const [errorMessage, setErrorMessage] = useState('')
  const [reloadCount, setReloadCount] = useState(0)
  const [recipientEmail, setRecipientEmail] = useState('')
  const [transferAmount, setTransferAmount] = useState('')
  const [transferNote, setTransferNote] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [isPreparingTransfer, setIsPreparingTransfer] = useState(false)
  const [isConfirmingTransfer, setIsConfirmingTransfer] = useState(false)
  const [preparedTransfer, setPreparedTransfer] = useState<WalletTransferIntent | null>(null)
  const [transferMessage, setTransferMessage] = useState('')
  const [transferError, setTransferError] = useState('')
  const [transferAttempt, setTransferAttempt] = useState<{ signature: string; key: string } | null>(null)

  useEffect(() => {
    let isActive = true

    async function loadWallet() {
      setIsLoading(true)
      setErrorMessage('')

      try {
        const [walletResult, transactionResult] = await Promise.all([
          getWallet(accessToken),
          listWalletTransactions(accessToken, pageSize, offset),
        ])

        if (!isActive) {
          return
        }

        setData({
          wallet: walletResult.wallet,
          transactions: transactionResult.transactions,
        })
      } catch (error) {
        if (isActive) {
          setErrorMessage(getErrorMessage(error))
        }
      } finally {
        if (isActive) {
          setIsLoading(false)
        }
      }
    }

    void loadWallet()

    return () => {
      isActive = false
    }
  }, [accessToken, offset, reloadCount])

  const hasPreviousPage = offset > 0
  const hasNextPage = (data?.transactions.length ?? 0) === pageSize

  async function handlePrepareTransfer(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const amountMinor = Number(transferAmount)

    setTransferMessage('')
    setTransferError('')

    if (!Number.isSafeInteger(amountMinor) || amountMinor <= 0) {
      setTransferError('Masukkan nominal transfer dalam rupiah yang valid.')
      return
    }

    setIsPreparingTransfer(true)
    try {
      const signature = `${recipientEmail.trim().toLowerCase()}|${amountMinor}|${transferNote.trim()}`
      const idempotencyKey = transferAttempt?.signature === signature
        ? transferAttempt.key
        : `wallet-transfer-${window.crypto?.randomUUID?.() ?? `${Date.now()}-${Math.random().toString(36).slice(2)}`}`
      setTransferAttempt({ signature, key: idempotencyKey })

      const result = await prepareWalletTransfer(
        accessToken,
        recipientEmail,
        amountMinor,
        transferNote,
        idempotencyKey,
      )

      if (result.intent.status === 'completed') {
        setTransferMessage(
          `Transfer ${formatRupiah(result.intent.amount_minor, result.intent.currency)} ke ${result.intent.recipient_name} sebelumnya sudah berhasil.`,
        )
        setTransferAttempt(null)
        setOffset(0)
        setReloadCount((count) => count + 1)
        return
      }

      setPreparedTransfer(result.intent)
    } catch (error) {
      setTransferError(getErrorMessage(error))
      if (error instanceof ApiError && error.status === 410) {
        setTransferAttempt(null)
      }
    } finally {
      setIsPreparingTransfer(false)
    }
  }

  async function handleConfirmTransfer(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!preparedTransfer) {
      return
    }

    setTransferMessage('')
    setTransferError('')
    setIsConfirmingTransfer(true)

    try {
      const result = await confirmWalletTransfer(
        accessToken,
        preparedTransfer.id,
        confirmPassword,
      )

      setTransferMessage(
        `Transfer ${formatRupiah(result.transfer.amount_minor, result.transfer.currency)} ke ${result.transfer.recipient_name} berhasil.`,
      )
      setRecipientEmail('')
      setTransferAmount('')
      setTransferNote('')
      setConfirmPassword('')
      setPreparedTransfer(null)
      setTransferAttempt(null)
      setOffset(0)
      setReloadCount((count) => count + 1)
    } catch (error) {
      setTransferError(getErrorMessage(error))
      if (error instanceof ApiError && error.status === 410) {
        setPreparedTransfer(null)
        setTransferAttempt(null)
      }
    } finally {
      setConfirmPassword('')
      setIsConfirmingTransfer(false)
    }
  }

  return (
    <main className="wallet-shell">
      <header className="wallet-header">
        <div>
          <p className="brand-label">PODLAB</p>
          <p className="section-label">WALLET</p>
          <h1>Wallet kamu</h1>
          <p className="description">Saldo dan riwayat transaksi milik {user.display_name}.</p>
        </div>
        <div className="wallet-actions">
          <button className="primary-button" type="button" onClick={onTopUp}>
            Top up saldo
          </button>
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

      {isLoading && (
        <p className="wallet-message" role="status">Memuat data wallet...</p>
      )}

      {!isLoading && errorMessage && (
        <section className="wallet-error" role="alert">
          <p>{errorMessage}</p>
          <button
            className="secondary-button"
            type="button"
            onClick={() => setReloadCount((count) => count + 1)}
          >
            Coba lagi
          </button>
        </section>
      )}

      {!isLoading && data && (
        <>
          <section className="wallet-summary" aria-label="Saldo wallet">
            <article className="wallet-balance-card">
              <p className="section-label">SALDO TERSEDIA</p>
              <h2>{formatRupiah(data.wallet.available_balance_minor, data.wallet.currency)}</h2>
            </article>
            <article className="wallet-balance-card reserved">
              <p className="section-label">SALDO TERTAHAN</p>
              <h2>{formatRupiah(data.wallet.reserved_balance_minor, data.wallet.currency)}</h2>
            </article>
          </section>

          <section className="wallet-panel wallet-transfer-panel">
            <div className="wallet-panel-heading">
              <div>
                <p className="section-label">KIRIM SALDO</p>
                <h2>Transfer ke pengguna PodLab</h2>
              </div>
            </div>
            <form className="wallet-transfer-form" onSubmit={handlePrepareTransfer}>
              <label>
                Email penerima
                <input
                  type="email"
                  value={recipientEmail}
                  onChange={(event) => setRecipientEmail(event.target.value)}
                  placeholder="nama@email.com"
                  autoComplete="email"
                  required
                  maxLength={254}
                  disabled={Boolean(preparedTransfer)}
                />
              </label>
              <label>
                Nominal (IDR)
                <input
                  type="number"
                  min="1"
                  max="5000000"
                  step="1"
                  value={transferAmount}
                  onChange={(event) => setTransferAmount(event.target.value)}
                  placeholder="Contoh: 50000"
                  required
                  disabled={Boolean(preparedTransfer)}
                />
              </label>
              <label>
                Catatan (opsional)
                <input
                  type="text"
                  value={transferNote}
                  onChange={(event) => setTransferNote(event.target.value)}
                  placeholder="Tambahkan catatan"
                  maxLength={140}
                  disabled={Boolean(preparedTransfer)}
                />
              </label>
              {transferError && <p className="wallet-transfer-error" role="alert">{transferError}</p>}
              {transferMessage && <p className="wallet-transfer-success" role="status">{transferMessage}</p>}
              <div className="wallet-transfer-footer">
                <small>Periksa identitas penerima sebelum mengirim. Batas Rp5.000.000 per transaksi dan Rp20.000.000 per hari (WIB).</small>
                <button className="primary-button" type="submit" disabled={isPreparingTransfer || Boolean(preparedTransfer)}>
                  {isPreparingTransfer ? 'Memeriksa penerima...' : 'Periksa transfer'}
                </button>
              </div>
            </form>

            {preparedTransfer && (
              <section className="wallet-transfer-preview" aria-label="Konfirmasi detail transfer">
                <div>
                  <p className="section-label">PERIKSA SEBELUM KIRIM</p>
                  <h3>Konfirmasi transfer</h3>
                  <p>Pastikan nama dan email penerima serta nominal transfer sudah benar.</p>
                </div>
                <dl>
                  <div>
                    <dt>Penerima</dt>
                    <dd>{preparedTransfer.recipient_name}</dd>
                  </div>
                  <div>
                    <dt>Email</dt>
                    <dd>{preparedTransfer.recipient_email}</dd>
                  </div>
                  <div>
                    <dt>Nominal</dt>
                    <dd>{formatRupiah(preparedTransfer.amount_minor, preparedTransfer.currency)}</dd>
                  </div>
                  {preparedTransfer.note && (
                    <div>
                      <dt>Catatan</dt>
                      <dd>{preparedTransfer.note}</dd>
                    </div>
                  )}
                  <div>
                    <dt>Batas konfirmasi</dt>
                    <dd>{formatDate(preparedTransfer.expires_at)}</dd>
                  </div>
                </dl>
                <form className="wallet-transfer-confirm-form" onSubmit={handleConfirmTransfer}>
                  <label>
                    Masukkan password untuk mengonfirmasi
                    <input
                      type="password"
                      value={confirmPassword}
                      onChange={(event) => setConfirmPassword(event.target.value)}
                      placeholder="Password akun saat ini"
                      autoComplete="current-password"
                      minLength={12}
                      required
                    />
                  </label>
                  <div className="wallet-transfer-footer">
                    <button
                      className="secondary-button"
                      type="button"
                      disabled={isConfirmingTransfer}
                      onClick={() => {
                        setPreparedTransfer(null)
                        setConfirmPassword('')
                        setTransferAttempt(null)
                        setTransferError('')
                      }}
                    >
                      Ubah detail
                    </button>
                    <button className="primary-button" type="submit" disabled={isConfirmingTransfer}>
                      {isConfirmingTransfer ? 'Memproses transfer...' : 'Konfirmasi dan kirim saldo'}
                    </button>
                  </div>
                </form>
              </section>
            )}
          </section>

          <section className="wallet-panel">
            <div className="wallet-panel-heading">
              <div>
                <p className="section-label">LEDGER</p>
                <h2>Riwayat transaksi</h2>
              </div>
              <span className="wallet-page-label">Halaman {offset / pageSize + 1}</span>
            </div>

            {data.transactions.length === 0 ? (
              <p className="wallet-empty">Belum ada transaksi pada halaman ini.</p>
            ) : (
              <ul className="wallet-transaction-list">
                {data.transactions.map((transaction) => (
                  <li className="wallet-transaction" key={transaction.id}>
                    <div className="transaction-description">
                      <strong>{transactionLabel(transaction)}</strong>
                      <small>{formatDate(transaction.created_at)}</small>
                      {transaction.counterparty_name && (
                        <small>
                          {transaction.available_delta_minor < 0 ? 'Kepada' : 'Dari'} {transaction.counterparty_name}
                          {transaction.counterparty_email ? ` · ${transaction.counterparty_email}` : ''}
                        </small>
                      )}
                    </div>
                    <div className="transaction-amount">
                      <strong className={operationPrefix(transaction.operation) === '+' ? 'positive' : ''}>
                        {operationPrefix(transaction.operation)}{formatRupiah(transaction.amount_minor, transaction.currency)}
                      </strong>
                      <small>
                        Saldo tersedia: {formatRupiah(transaction.available_balance_after_minor, transaction.currency)}
                      </small>
                    </div>
                  </li>
                ))}
              </ul>
            )}

            <div className="wallet-pagination">
              <button
                className="secondary-button"
                type="button"
                onClick={() => setOffset((current) => Math.max(0, current - pageSize))}
                disabled={!hasPreviousPage || isLoading}
              >
                Sebelumnya
              </button>
              <button
                className="secondary-button"
                type="button"
                onClick={() => setOffset((current) => current + pageSize)}
                disabled={!hasNextPage || isLoading}
              >
                Berikutnya
              </button>
            </div>
          </section>
        </>
      )}
    </main>
  )
}

export default WalletPage
