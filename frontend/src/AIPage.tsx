import { useEffect, useRef, useState, type FormEvent } from 'react'
import {
  ApiError,
  completeAIRequest,
  getWallet,
  listAIModels,
  listAIUsage,
  type AIModel,
  type AIUsage,
  type User,
  type Wallet,
} from './api'
import './AIPage.css'

type AIPageProps = {
  user: User
  accessToken: string
  isLoggingOut: boolean
  onBack: () => void
  onLogout: () => void
}

type AIPageData = {
  models: AIModel[]
  usages: AIUsage[]
  wallet: Wallet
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

function estimateTokens(value: string): number {
  return value.trim() ? value.trim().split(/\s+/u).length : 0
}

function createIdempotencyKey(): string {
  if (window.crypto && typeof window.crypto.randomUUID === 'function') {
    return `podlab-ai-${window.crypto.randomUUID()}`
  }

  return `podlab-ai-${Date.now()}-${Math.random().toString(36).slice(2)}`
}

function getErrorMessage(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.status === 402) {
      return 'Saldo wallet tidak cukup untuk menjalankan permintaan AI ini.'
    }
    if (error.status === 409) {
      return 'Permintaan dengan kunci yang sama sedang diproses. Coba kirim ulang prompt yang sama.'
    }
    if (error.status === 503) {
      return 'Mock AI atau penyelesaian saldo sementara tidak tersedia. Coba ulangi permintaan yang sama.'
    }
    return error.message
  }

  return 'Tidak dapat terhubung ke API PodLab. Pastikan backend berjalan di 127.0.0.1:8080.'
}

function AIPage({ user, accessToken, isLoggingOut, onBack, onLogout }: AIPageProps) {
  const [data, setData] = useState<AIPageData | null>(null)
  const [selectedModelCode, setSelectedModelCode] = useState('')
  const [prompt, setPrompt] = useState('')
  const [maxTokens, setMaxTokens] = useState('32')
  const [latestUsage, setLatestUsage] = useState<AIUsage | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [errorMessage, setErrorMessage] = useState('')
  const [feedback, setFeedback] = useState('')
  const [reloadCount, setReloadCount] = useState(0)
  const idempotencyKey = useRef<{ signature: string; key: string } | null>(null)

  useEffect(() => {
    let isActive = true

    async function loadAIPage() {
      setIsLoading(true)
      setErrorMessage('')

      try {
        const [modelResult, usageResult, walletResult] = await Promise.all([
          listAIModels(accessToken),
          listAIUsage(accessToken),
          getWallet(accessToken),
        ])

        if (!isActive) {
          return
        }

        setData({
          models: modelResult.models,
          usages: usageResult.usages,
          wallet: walletResult.wallet,
        })
        setSelectedModelCode((current) => (
          modelResult.models.some((model) => model.code === current)
            ? current
            : modelResult.models[0]?.code ?? ''
        ))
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

    void loadAIPage()

    return () => {
      isActive = false
    }
  }, [accessToken, reloadCount])

  const selectedModel = data?.models.find((model) => model.code === selectedModelCode) ?? null
  const inputTokens = estimateTokens(prompt)
  const requestedTokens = Number(maxTokens)
  const estimatedMaximumCost = selectedModel
    ? inputTokens * selectedModel.input_price_per_token_minor
      + requestedTokens * selectedModel.output_price_per_token_minor
    : 0
  const promptCharacters = Array.from(prompt).length
  const isPromptTooLong = Boolean(selectedModel && promptCharacters > selectedModel.max_input_characters)

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setErrorMessage('')
    setFeedback('')

    if (!selectedModel || !prompt.trim() || isPromptTooLong) {
      setErrorMessage('Pilih model dan isi prompt yang valid sesuai batas karakter.')
      return
    }

    if (!Number.isSafeInteger(requestedTokens) || requestedTokens < 1 || requestedTokens > selectedModel.max_output_tokens) {
      setErrorMessage(`Output token harus antara 1 dan ${selectedModel.max_output_tokens}.`)
      return
    }

    const signature = JSON.stringify([selectedModel.code, prompt, requestedTokens])
    if (!idempotencyKey.current || idempotencyKey.current.signature !== signature) {
      idempotencyKey.current = {
        signature,
        key: createIdempotencyKey(),
      }
    }

    setIsSubmitting(true)
    try {
      const result = await completeAIRequest(
        accessToken,
        selectedModel.code,
        prompt,
        requestedTokens,
        idempotencyKey.current.key,
      )

      setLatestUsage(result.usage)
      setData((current) => current ? {
        ...current,
        usages: [result.usage, ...current.usages.filter((usage) => usage.id !== result.usage.id)].slice(0, 50),
      } : current)
      idempotencyKey.current = null
      setFeedback('Respons mock berhasil dibuat dan pemakaian wallet dicatat.')

      try {
        const walletResult = await getWallet(accessToken)
        setData((current) => current ? { ...current, wallet: walletResult.wallet } : current)
      } catch {
        setFeedback('Respons berhasil dibuat. Segarkan halaman untuk memperbarui saldo wallet.')
      }
    } catch (error) {
      setErrorMessage(getErrorMessage(error))
    } finally {
      setIsSubmitting(false)
    }
  }

  return (
    <main className="ai-shell">
      <header className="ai-header">
        <div>
          <p className="brand-label">PODLAB</p>
          <p className="section-label">AI MARKETPLACE</p>
          <h1>AI workspace</h1>
          <p className="description">Jalankan model lokal mock dan pantau biaya pemakaian akun {user.display_name}.</p>
        </div>
        <div className="ai-actions">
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

      <p className="ai-demo-notice">
        Mode demo lokal: PodLab menggunakan MockAIProvider deterministik. Tidak ada API AI eksternal.
        Prompt tidak disimpan; riwayat hanya mencatat model, token, biaya, respons mock, dan waktu.
        Pemakaian tetap memotong saldo wallet lokal.
      </p>

      {isLoading && <p className="ai-message" role="status">Memuat katalog dan riwayat AI...</p>}

      {!isLoading && errorMessage && !data && (
        <section className="ai-error" role="alert">
          <p>{errorMessage}</p>
          <button className="secondary-button" type="button" onClick={() => setReloadCount((count) => count + 1)}>
            Coba lagi
          </button>
        </section>
      )}

      {!isLoading && data && (
        <>
          <section className="ai-overview" aria-label="Ringkasan AI dan wallet">
            <article className="ai-summary-card">
              <p>Saldo tersedia</p>
              <strong>{formatRupiah(data.wallet.available_balance_minor, data.wallet.currency)}</strong>
            </article>
            <article className="ai-summary-card">
              <p>Saldo tertahan</p>
              <strong>{formatRupiah(data.wallet.reserved_balance_minor, data.wallet.currency)}</strong>
            </article>
            <article className="ai-summary-card">
              <p>Riwayat penggunaan</p>
              <strong>{data.usages.length}</strong>
            </article>
          </section>

          <div className="ai-layout">
            <section className="ai-panel">
              <div className="ai-panel-heading">
                <p className="section-label">KATALOG MODEL</p>
                <h2>Model tersedia</h2>
              </div>

              {data.models.length === 0 ? (
                <p className="ai-empty">Belum ada model AI yang tersedia.</p>
              ) : (
                <div className="ai-model-list">
                  {data.models.map((model) => (
                    <button
                      className={selectedModelCode === model.code ? 'ai-model-card selected' : 'ai-model-card'}
                      type="button"
                      key={model.code}
                      onClick={() => setSelectedModelCode(model.code)}
                    >
                      <span className="ai-model-heading">
                        <strong>{model.name}</strong>
                        <span>{model.provider}</span>
                      </span>
                      <small>{model.description}</small>
                      <small>
                        Input {formatRupiah(model.input_price_per_token_minor, model.currency)}/token
                        {' · '}
                        Output {formatRupiah(model.output_price_per_token_minor, model.currency)}/token
                      </small>
                      <small>
                        Maks. {model.max_input_characters.toLocaleString('id-ID')} karakter
                        {' · '}
                        {model.max_output_tokens} output token
                      </small>
                    </button>
                  ))}
                </div>
              )}

              <form className="ai-form" onSubmit={handleSubmit}>
                <label className="ai-field" htmlFor="ai-prompt">
                  Prompt
                  <textarea
                    id="ai-prompt"
                    name="prompt"
                    rows={6}
                    value={prompt}
                    onChange={(event) => setPrompt(event.target.value)}
                    placeholder="Tulis prompt untuk model AI..."
                    required
                  />
                </label>
                <div className={isPromptTooLong ? 'ai-character-count invalid' : 'ai-character-count'}>
                  {promptCharacters.toLocaleString('id-ID')} / {(selectedModel?.max_input_characters ?? 0).toLocaleString('id-ID')} karakter
                </div>
                <label className="ai-field" htmlFor="ai-max-tokens">
                  Maksimum output token
                  <select
                    id="ai-max-tokens"
                    value={maxTokens}
                    onChange={(event) => setMaxTokens(event.target.value)}
                    disabled={!selectedModel}
                  >
                    {[16, 32, 64, 128]
                      .filter((value) => value <= (selectedModel?.max_output_tokens ?? 0))
                      .map((value) => (
                        <option key={value} value={value}>{value} token</option>
                      ))}
                  </select>
                </label>

                {selectedModel && (
                  <div className="ai-estimate">
                    <div>
                      <span>Estimasi input</span>
                      <strong>{inputTokens} token</strong>
                    </div>
                    <div>
                      <span>Estimasi maksimum / reservasi</span>
                      <strong>{formatRupiah(estimatedMaximumCost, selectedModel.currency)}</strong>
                    </div>
                    <small>
                      Perhitungan estimasi memakai jumlah kata. Biaya akhir mengikuti token aktual dari provider.
                    </small>
                  </div>
                )}

                <button
                  className="primary-button"
                  type="submit"
                  disabled={isSubmitting || !selectedModel || !prompt.trim() || isPromptTooLong}
                >
                  {isSubmitting ? 'Menjalankan model...' : 'Jalankan AI'}
                </button>
              </form>

              {errorMessage && <p className="ai-feedback error" role="alert">{errorMessage}</p>}
              {feedback && <p className="ai-feedback success" role="status">{feedback}</p>}
            </section>

            <section className="ai-panel">
              <div className="ai-panel-heading">
                <p className="section-label">HASIL GENERASI</p>
                <h2>Respons model</h2>
              </div>

              {!latestUsage && (
                <p className="ai-empty">Belum ada respons. Kirim prompt untuk mencoba model mock.</p>
              )}

              {latestUsage && (
                <div className="ai-result">
                  <div className="ai-result-badges">
                    <span>{latestUsage.provider}</span>
                    <span>{latestUsage.total_tokens} total token</span>
                  </div>
                  <p>{latestUsage.response}</p>
                  <div className="ai-result-cost">
                    <span>Biaya aktual</span>
                    <strong>{formatRupiah(latestUsage.amount_minor, latestUsage.currency)}</strong>
                  </div>
                </div>
              )}
            </section>
          </div>

          <section className="ai-panel ai-history-panel">
            <div className="ai-panel-heading">
              <div>
                <p className="section-label">AI USAGE</p>
                <h2>Riwayat penggunaan</h2>
              </div>
              <button className="secondary-button" type="button" onClick={() => setReloadCount((count) => count + 1)}>
                Segarkan riwayat
              </button>
            </div>

            {data.usages.length === 0 ? (
              <p className="ai-empty">Belum ada riwayat penggunaan AI.</p>
            ) : (
              <ul className="ai-usage-list">
                {data.usages.map((usage) => (
                  <li className="ai-usage-item" key={usage.id}>
                    <div>
                      <strong>{usage.model_code}</strong>
                      <small>{formatDate(usage.created_at)} · {usage.input_tokens} input + {usage.output_tokens} output token</small>
                      <p>{usage.response}</p>
                    </div>
                    <strong className="ai-usage-cost">{formatRupiah(usage.amount_minor, usage.currency)}</strong>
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

export default AIPage
