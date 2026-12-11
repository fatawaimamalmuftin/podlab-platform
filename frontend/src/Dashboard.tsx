import { useEffect, useState } from 'react'
import {
  ApiError,
  getWallet,
  listAIModels,
  listAIUsage,
  listContainers,
  type AIModel,
  type AIUsage,
  type Container,
  type User,
  type Wallet,
} from './api'
import './Dashboard.css'

type DashboardData = {
  wallet: Wallet
  containers: Container[]
  models: AIModel[]
  usages: AIUsage[]
}

type DashboardProps = {
  user: User
  accessToken: string
  isLoggingOut: boolean
  onOpenWallet: () => void
  onOpenContainers: () => void
  onOpenPayments: () => void
  onOpenAI: () => void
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

function getErrorMessage(error: unknown): string {
  if (error instanceof ApiError) {
    return error.message
  }

  return 'Tidak dapat memuat dashboard. Pastikan API PodLab berjalan di 127.0.0.1:8080.'
}

function Dashboard({ user, accessToken, isLoggingOut, onOpenWallet, onOpenContainers, onOpenPayments, onOpenAI, onLogout }: DashboardProps) {
  const [data, setData] = useState<DashboardData | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const [errorMessage, setErrorMessage] = useState('')
  const [reloadCount, setReloadCount] = useState(0)

  useEffect(() => {
    let isActive = true

    async function loadDashboard() {
      setIsLoading(true)
      setErrorMessage('')

      try {
        const [walletResult, containerResult, modelResult, usageResult] = await Promise.all([
          getWallet(accessToken),
          listContainers(accessToken),
          listAIModels(accessToken),
          listAIUsage(accessToken),
        ])

        if (!isActive) {
          return
        }

        setData({
          wallet: walletResult.wallet,
          containers: containerResult.containers,
          models: modelResult.models,
          usages: usageResult.usages,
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

    void loadDashboard()

    return () => {
      isActive = false
    }
  }, [accessToken, reloadCount])

  return (
    <main className="dashboard-shell">
      <header className="dashboard-header">
        <div>
          <div className="brand-row">
            <div className="brand-mark" aria-hidden="true">P</div>
            <p className="brand-label">PODLAB</p>
          </div>
          <p className="section-label">WORKSPACE</p>
          <h1>Halo, {user.display_name}</h1>
          <p className="description">Ringkasan akun dan layanan PodLab kamu.</p>
        </div>
        <div className="dashboard-actions">
          <button className="secondary-button" type="button" onClick={onOpenWallet}>
            Wallet & transaksi
          </button>
          <button className="secondary-button" type="button" onClick={onOpenContainers}>
            Container
          </button>
          <button className="secondary-button" type="button" onClick={onOpenPayments}>
            Pembayaran (mock)
          </button>
          <button className="secondary-button" type="button" onClick={onOpenAI}>
            AI Marketplace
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
        <p className="dashboard-message" role="status">Memuat ringkasan dashboard...</p>
      )}

      {!isLoading && errorMessage && (
        <section className="dashboard-error" role="alert">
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
          <section className="summary-grid" aria-label="Ringkasan akun">
            <article className="summary-card">
              <p className="summary-label">Saldo tersedia</p>
              <h2>{formatRupiah(data.wallet.available_balance_minor, data.wallet.currency)}</h2>
            </article>
            <article className="summary-card">
              <p className="summary-label">Saldo tertahan</p>
              <h2>{formatRupiah(data.wallet.reserved_balance_minor, data.wallet.currency)}</h2>
            </article>
            <article className="summary-card">
              <p className="summary-label">Container</p>
              <h2>{data.containers.length}</h2>
              <p className="summary-note">Catatan container milik akun</p>
            </article>
            <article className="summary-card">
              <p className="summary-label">Pemakaian AI</p>
              <h2>{data.usages.length}</h2>
              <p className="summary-note">Riwayat pemakaian terbaru</p>
            </article>
          </section>

          <div className="dashboard-columns">
            <section className="dashboard-panel">
              <div className="panel-heading">
                <div>
                  <p className="section-label">CONTAINER</p>
                  <h2>Container kamu</h2>
                </div>
                <span className="panel-count">{data.containers.length}</span>
              </div>
              {data.containers.length === 0 ? (
                <p className="empty-state">Belum ada container.</p>
              ) : (
                <ul className="dashboard-list">
                  {data.containers.slice(0, 4).map((container) => (
                    <li className="dashboard-list-item" key={container.id}>
                      <div>
                        <strong>{container.template_code}</strong>
                        <small>{formatDate(container.created_at)}</small>
                      </div>
                      <span className="state-label">{container.state}</span>
                    </li>
                  ))}
                </ul>
              )}
            </section>

            <section className="dashboard-panel">
              <div className="panel-heading">
                <div>
                  <p className="section-label">AI MARKETPLACE</p>
                  <h2>Model tersedia</h2>
                </div>
                <span className="panel-count">{data.models.length}</span>
              </div>
              {data.models.length === 0 ? (
                <p className="empty-state">Belum ada model AI yang tersedia.</p>
              ) : (
                <ul className="dashboard-list">
                  {data.models.map((model) => (
                    <li className="dashboard-list-item model-item" key={model.code}>
                      <div>
                        <strong>{model.name}</strong>
                        <small>{model.description}</small>
                      </div>
                      <span className="state-label">{model.provider}</span>
                    </li>
                  ))}
                </ul>
              )}
            </section>
          </div>

          <section className="dashboard-panel usage-panel">
            <div className="panel-heading">
              <div>
                <p className="section-label">AI USAGE</p>
                <h2>Riwayat penggunaan terbaru</h2>
              </div>
            </div>
            {data.usages.length === 0 ? (
              <p className="empty-state">Belum ada riwayat pemakaian AI.</p>
            ) : (
              <ul className="dashboard-list">
                {data.usages.slice(0, 4).map((usage) => (
                  <li className="dashboard-list-item" key={usage.id}>
                    <div>
                      <strong>{usage.model_code}</strong>
                      <small>{formatDate(usage.created_at)} · {usage.total_tokens} token</small>
                    </div>
                    <span className="usage-amount">{formatRupiah(usage.amount_minor, usage.currency)}</span>
                  </li>
                ))}
              </ul>
            )}
          </section>
        </>
      )}
    </main>
  )
}

export default Dashboard
