import { useEffect, useState } from 'react'
import {
  ApiError,
  getWallet,
  listWalletTransactions,
  type Wallet,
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

function operationLabel(operation: string): string {
  const labels: Record<string, string> = {
    credit: 'Dana masuk',
    debit: 'Dana keluar',
    reserve: 'Dana ditahan',
    capture: 'Pemakaian dana',
    release: 'Dana dilepas',
    refund: 'Pengembalian dana',
  }

  return labels[operation] ?? operation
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

function WalletPage({ user, accessToken, isLoggingOut, onBack, onLogout }: WalletPageProps) {
  const [data, setData] = useState<WalletData | null>(null)
  const [offset, setOffset] = useState(0)
  const [isLoading, setIsLoading] = useState(true)
  const [errorMessage, setErrorMessage] = useState('')
  const [reloadCount, setReloadCount] = useState(0)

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
                      <strong>{operationLabel(transaction.operation)}</strong>
                      <small>{formatDate(transaction.created_at)}</small>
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
