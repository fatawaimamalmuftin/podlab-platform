import { useEffect, useState, type FormEvent } from 'react'
import {
  ApiError,
  getCurrentUser,
  loginAccount,
  logoutSession,
  refreshSession,
  registerAccount,
  type User,
} from './api'
import AIPage from './AIPage'
import ContainerPage from './ContainerPage'
import Dashboard from './Dashboard'
import PaymentPage from './PaymentPage'
import WalletPage from './WalletPage'
import './App.css'

type FormMode = 'login' | 'register'
type AppPage = 'dashboard' | 'wallet' | 'containers' | 'payments' | 'ai'
type FeedbackType = 'error' | 'success'

function getErrorMessage(error: unknown): string {
  if (error instanceof ApiError) {
    return error.message
  }

  return 'Tidak dapat terhubung ke API PodLab. Pastikan backend berjalan di 127.0.0.1:8080.'
}

function App() {
  const [mode, setMode] = useState<FormMode>('login')
  const [activePage, setActivePage] = useState<AppPage>('dashboard')
  const [email, setEmail] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [password, setPassword] = useState('')
  const [accessToken, setAccessToken] = useState<string | null>(null)
  const [user, setUser] = useState<User | null>(null)
  const [isRestoringSession, setIsRestoringSession] = useState(true)
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [feedback, setFeedback] = useState('')
  const [feedbackType, setFeedbackType] = useState<FeedbackType>('error')

  useEffect(() => {
    let isActive = true

    async function restoreSession() {
      try {
        const session = await refreshSession()
        const profile = await getCurrentUser(session.access_token)

        if (!isActive) {
          return
        }

        setAccessToken(session.access_token)
        setUser(profile.user)
      } catch (error) {
        if (!isActive) {
          return
        }

        if (!(error instanceof ApiError && error.status === 401)) {
          setFeedback(getErrorMessage(error))
          setFeedbackType('error')
        }
      } finally {
        if (isActive) {
          setIsRestoringSession(false)
        }
      }
    }

    void restoreSession()

    return () => {
      isActive = false
    }
  }, [])

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setIsSubmitting(true)
    setFeedback('')

    try {
      if (mode === 'register') {
        const passwordCharacters = [...password].length
        const passwordBytes = new TextEncoder().encode(password).length

        if (passwordCharacters < 12) {
          setFeedback('Password harus memiliki minimal 12 karakter.')
          setFeedbackType('error')
          return
        }

        if (passwordBytes > 128) {
          setFeedback('Password tidak boleh melebihi 128 byte.')
          setFeedbackType('error')
          return
        }

        await registerAccount({
          email: email.trim(),
          display_name: displayName.trim(),
          password,
        })

        setMode('login')
        setPassword('')
        setFeedback('Akun berhasil dibuat. Silakan masuk menggunakan akun baru kamu.')
        setFeedbackType('success')
        return
      }

      const result = await loginAccount({
        email: email.trim(),
        password,
      })

      setAccessToken(result.access_token)
      setUser(result.user)
      setActivePage('dashboard')
      setPassword('')
    } catch (error) {
      setFeedback(getErrorMessage(error))
      setFeedbackType('error')
    } finally {
      setIsSubmitting(false)
    }
  }

  async function handleLogout() {
    setIsSubmitting(true)
    setFeedback('')

    try {
      await logoutSession()
      setAccessToken(null)
      setUser(null)
      setPassword('')
      setMode('login')
      setActivePage('dashboard')
      setFeedback('Kamu berhasil keluar dari PodLab.')
      setFeedbackType('success')
    } catch (error) {
      setFeedback(getErrorMessage(error))
      setFeedbackType('error')
    } finally {
      setIsSubmitting(false)
    }
  }

  if (isRestoringSession) {
    return (
      <main className="app-shell">
        <section className="auth-card" aria-live="polite">
          <p className="brand-label">PODLAB</p>
          <h1>Memeriksa sesi...</h1>
          <p className="description">Kami sedang memulihkan sesi akun lokal kamu.</p>
        </section>
      </main>
    )
  }

  if (user && accessToken) {
    if (activePage === 'containers') {
      return (
        <ContainerPage
          user={user}
          accessToken={accessToken}
          isLoggingOut={isSubmitting}
          onBack={() => setActivePage('dashboard')}
          onLogout={handleLogout}
        />
      )
    }

    if (activePage === 'wallet') {
      return (
        <WalletPage
          user={user}
          accessToken={accessToken}
          isLoggingOut={isSubmitting}
          onBack={() => setActivePage('dashboard')}
          onTopUp={() => setActivePage('payments')}
          onLogout={handleLogout}
        />
      )
    }

    if (activePage === 'payments') {
      return (
        <PaymentPage
          user={user}
          accessToken={accessToken}
          isLoggingOut={isSubmitting}
          onBack={() => setActivePage('dashboard')}
          onLogout={handleLogout}
        />
      )
    }

    if (activePage === 'ai') {
      return (
        <AIPage
          user={user}
          accessToken={accessToken}
          isLoggingOut={isSubmitting}
          onBack={() => setActivePage('dashboard')}
          onLogout={handleLogout}
        />
      )
    }

    return (
      <Dashboard
        user={user}
        accessToken={accessToken}
        isLoggingOut={isSubmitting}
        onOpenWallet={() => setActivePage('wallet')}
        onOpenContainers={() => setActivePage('containers')}
        onOpenPayments={() => setActivePage('payments')}
        onOpenAI={() => setActivePage('ai')}
        onLogout={handleLogout}
      />
    )
  }

  return (
    <main className="app-shell">
      <section className="auth-card">
        <div className="brand-row">
          <div className="brand-mark" aria-hidden="true">P</div>
          <p className="brand-label">PODLAB</p>
        </div>

        <p className="section-label">LOCAL WORKSPACE</p>
        <h1>{mode === 'login' ? 'Selamat datang kembali' : 'Buat akun PodLab'}</h1>
        <p className="description">
          {mode === 'login'
            ? 'Masuk untuk melanjutkan ke workspace kamu.'
            : 'Daftarkan akun lokal untuk mulai menggunakan PodLab.'}
        </p>

        <div className="mode-switch" aria-label="Pilih mode autentikasi">
          <button
            className={mode === 'login' ? 'mode-button active' : 'mode-button'}
            type="button"
            aria-pressed={mode === 'login'}
            onClick={() => {
              setMode('login')
              setFeedback('')
            }}
          >
            Masuk
          </button>
          <button
            className={mode === 'register' ? 'mode-button active' : 'mode-button'}
            type="button"
            aria-pressed={mode === 'register'}
            onClick={() => {
              setMode('register')
              setFeedback('')
            }}
          >
            Daftar
          </button>
        </div>

        <form className="auth-form" onSubmit={handleSubmit}>
          {mode === 'register' && (
            <label className="form-field">
              <span>Nama lengkap</span>
              <input
                type="text"
                name="display_name"
                autoComplete="name"
                value={displayName}
                onChange={(event) => setDisplayName(event.target.value)}
                placeholder="Nama kamu"
                maxLength={100}
                required
              />
            </label>
          )}

          <label className="form-field">
            <span>Email</span>
            <input
              type="email"
              name="email"
              autoComplete="email"
              value={email}
              onChange={(event) => setEmail(event.target.value)}
              placeholder="nama@email.com"
              required
            />
          </label>

          <div className="form-field">
            <label htmlFor="password">Password</label>
            <input
              id="password"
              type="password"
              name="password"
              autoComplete={mode === 'login' ? 'current-password' : 'new-password'}
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              placeholder="Masukkan password"
              maxLength={128}
              required
            />
            {mode === 'register' && (
              <small id="password-help">Minimal 12 karakter dan maksimal 128 byte.</small>
            )}
          </div>

          {feedback && (
            <p className={`feedback ${feedbackType}`} role={feedbackType === 'error' ? 'alert' : 'status'}>
              {feedback}
            </p>
          )}

          <button className="primary-button" type="submit" disabled={isSubmitting}>
            {isSubmitting
              ? 'Memproses...'
              : mode === 'login' ? 'Masuk ke PodLab' : 'Buat akun'}
          </button>
        </form>
      </section>
    </main>
  )
}

export default App
