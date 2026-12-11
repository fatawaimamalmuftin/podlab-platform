import { useEffect, useRef, useState } from 'react'
import {
  ApiError,
  createContainer,
  listContainerJobs,
  listContainerTemplates,
  listContainers,
  removeContainer,
  startContainer,
  stopContainer,
  type Container,
  type ContainerJob,
  type ContainerTemplate,
  type User,
} from './api'
import './ContainerPage.css'

type ContainerAction = 'start' | 'stop' | 'remove'
type FeedbackType = 'success' | 'error'

type ContainerPageProps = {
  user: User
  accessToken: string
  isLoggingOut: boolean
  onBack: () => void
  onLogout: () => void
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

  return 'Tidak dapat terhubung ke API PodLab. Pastikan backend berjalan di 127.0.0.1:8080.'
}

function createIdempotencyKey(): string {
  if (typeof window.crypto.randomUUID === 'function') {
    return window.crypto.randomUUID()
  }

  const bytes = window.crypto.getRandomValues(new Uint8Array(16))
  return Array.from(bytes, (value) => value.toString(16).padStart(2, '0')).join('')
}

function ContainerPage({ user, accessToken, isLoggingOut, onBack, onLogout }: ContainerPageProps) {
  const [templates, setTemplates] = useState<ContainerTemplate[]>([])
  const [containers, setContainers] = useState<Container[]>([])
  const [jobs, setJobs] = useState<ContainerJob[]>([])
  const [selectedTemplateCode, setSelectedTemplateCode] = useState('python-basic')
  const [selectedContainerId, setSelectedContainerId] = useState('')
  const [isLoading, setIsLoading] = useState(true)
  const [jobsLoadedKey, setJobsLoadedKey] = useState('')
  const [isActionPending, setIsActionPending] = useState(false)
  const [errorMessage, setErrorMessage] = useState('')
  const [jobsError, setJobsError] = useState('')
  const [feedback, setFeedback] = useState('')
  const [feedbackType, setFeedbackType] = useState<FeedbackType>('success')
  const [reloadCount, setReloadCount] = useState(0)
  const [reloadJobs, setReloadJobs] = useState(0)
  const idempotencyKeys = useRef(new Map<string, string>())

  useEffect(() => {
    let isActive = true

    async function loadContainers() {
      setIsLoading(true)
      setErrorMessage('')

      try {
        const [templateResult, containerResult] = await Promise.all([
          listContainerTemplates(accessToken),
          listContainers(accessToken),
        ])

        if (!isActive) {
          return
        }

        setTemplates(templateResult.templates)
        setContainers(containerResult.containers)
        setSelectedContainerId((current) => {
          if (current && containerResult.containers.some((item) => item.id === current)) {
            return current
          }
          return containerResult.containers[0]?.id ?? ''
        })
        setSelectedTemplateCode((current) => {
          if (templateResult.templates.some((item) => item.code === current)) {
            return current
          }
          return templateResult.templates[0]?.code ?? ''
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

    void loadContainers()

    return () => {
      isActive = false
    }
  }, [accessToken, reloadCount])

  const jobsRequestKey = `${selectedContainerId}:${reloadJobs}:${accessToken}`
  const isJobsLoading = Boolean(selectedContainerId) && jobsLoadedKey !== jobsRequestKey
  const visibleJobsError = jobsLoadedKey === jobsRequestKey ? jobsError : ''

  useEffect(() => {
    if (!selectedContainerId) {
      return
    }

    let isActive = true
    const requestKey = jobsRequestKey

    listContainerJobs(accessToken, selectedContainerId)
      .then((result) => {
        if (isActive) {
          setJobs(result.jobs)
          setJobsError('')
          setJobsLoadedKey(requestKey)
        }
      })
      .catch((error: unknown) => {
        if (isActive) {
          setJobsError(getErrorMessage(error))
          setJobsLoadedKey(requestKey)
        }
      })

    return () => {
      isActive = false
    }
  }, [accessToken, selectedContainerId, reloadJobs, jobsRequestKey])

  function getActionKey(scope: string): string {
    const existing = idempotencyKeys.current.get(scope)
    if (existing) {
      return existing
    }

    const key = createIdempotencyKey()
    idempotencyKeys.current.set(scope, key)
    return key
  }

  async function handleCreateContainer() {
    if (!selectedTemplateCode) {
      return
    }

    const scope = `create:${selectedTemplateCode}`
    setIsActionPending(true)
    setFeedback('')

    try {
      const result = await createContainer(
        accessToken,
        selectedTemplateCode,
        getActionKey(scope),
      )

      idempotencyKeys.current.delete(scope)
      setSelectedContainerId(result.container.id)
      setFeedback('Job pembuatan berhasil masuk antrean. Worker akan memprosesnya pada siklus berikutnya.')
      setFeedbackType('success')
      setReloadCount((count) => count + 1)
      setReloadJobs((count) => count + 1)
    } catch (error) {
      setFeedback(getErrorMessage(error))
      setFeedbackType('error')
    } finally {
      setIsActionPending(false)
    }
  }

  async function handleContainerAction(action: ContainerAction) {
    if (!selectedContainerId) {
      return
    }

    const scope = `${selectedContainerId}:${action}`
    setIsActionPending(true)
    setFeedback('')

    try {
      const key = getActionKey(scope)
      if (action === 'start') {
        await startContainer(accessToken, selectedContainerId, key)
      } else if (action === 'stop') {
        await stopContainer(accessToken, selectedContainerId, key)
      } else {
        await removeContainer(accessToken, selectedContainerId, key)
      }

      idempotencyKeys.current.delete(scope)
      setFeedback(`Job ${action} berhasil masuk antrean. Worker akan memprosesnya pada siklus berikutnya.`)
      setFeedbackType('success')
      setReloadCount((count) => count + 1)
      setReloadJobs((count) => count + 1)
    } catch (error) {
      setFeedback(getErrorMessage(error))
      setFeedbackType('error')
    } finally {
      setIsActionPending(false)
    }
  }

  const selectedContainer = containers.find((item) => item.id === selectedContainerId)
  const canStart = selectedContainer?.state === 'stopped'
  const canStop = selectedContainer?.state === 'running'
  const canRemove = selectedContainer?.state === 'stopped'

  return (
    <main className="container-shell">
      <header className="container-header">
        <div>
          <p className="brand-label">PODLAB</p>
          <p className="section-label">CONTAINER MANAGEMENT</p>
          <h1>Container kamu</h1>
          <p className="description">Kelola container untuk {user.display_name} melalui template yang sudah ditentukan.</p>
        </div>
        <div className="container-header-actions">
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

      <p className="runtime-notice">
        FakeRuntime demo saja. Tidak ada Docker, image pull, shell, port publik, atau eksekusi kode pengguna.
        Worker demo berjalan terpisah. Pada preview gratis, antrean diproses berkala dan tidak realtime.
      </p>

      {feedback && (
        <p className={`container-feedback ${feedbackType}`} role={feedbackType === 'error' ? 'alert' : 'status'}>
          {feedback}
        </p>
      )}

      {isLoading && <p className="container-message" role="status">Memuat template dan container...</p>}

      {!isLoading && errorMessage && (
        <section className="container-error" role="alert">
          <p>{errorMessage}</p>
          <button className="secondary-button" type="button" onClick={() => setReloadCount((count) => count + 1)}>
            Coba lagi
          </button>
        </section>
      )}

      {!isLoading && !errorMessage && (
        <>
          <section className="container-panel create-panel">
            <div>
              <p className="section-label">TEMPLATE ALLOWLIST</p>
              <h2>Buat container</h2>
              <p className="panel-description">Pilih salah satu template yang sudah disiapkan server.</p>
            </div>
            <label className="container-template-select">
              <span>Template</span>
              <select
                value={selectedTemplateCode}
                onChange={(event) => setSelectedTemplateCode(event.target.value)}
                disabled={isActionPending || templates.length === 0}
              >
                {templates.map((template) => (
                  <option value={template.code} key={template.code}>{template.name}</option>
                ))}
              </select>
            </label>
            {templates.filter((item) => item.code === selectedTemplateCode).map((template) => (
              <div className="template-details" key={template.code}>
                <p>{template.description}</p>
                <small>
                  CPU {template.cpu_quota_milli} mCPU · RAM {template.memory_limit_mb} MB ·
                  PIDs {template.pids_limit} · Maks. {Math.round(template.max_runtime_seconds / 60)} menit
                </small>
              </div>
            ))}
            <button
              className="primary-button"
              type="button"
              onClick={handleCreateContainer}
              disabled={isActionPending || templates.length === 0}
            >
              {isActionPending ? 'Memproses...' : 'Buat container'}
            </button>
          </section>

          <div className="container-columns">
            <section className="container-panel">
              <div className="container-panel-heading">
                <div>
                  <p className="section-label">RESOURCE</p>
                  <h2>Daftar container</h2>
                </div>
                <button
                  className="text-button"
                  type="button"
                  onClick={() => setReloadCount((count) => count + 1)}
                  disabled={isLoading}
                >
                  Perbarui
                </button>
              </div>

              {containers.length === 0 ? (
                <p className="empty-state">Belum ada container. Buat dari template di atas.</p>
              ) : (
                <ul className="container-list">
                  {containers.map((container) => (
                    <li key={container.id}>
                      <button
                        className={container.id === selectedContainerId ? 'container-list-button selected' : 'container-list-button'}
                        type="button"
                        aria-pressed={container.id === selectedContainerId}
                        onClick={() => setSelectedContainerId(container.id)}
                      >
                        <span>
                          <strong>{container.template_code}</strong>
                          <small>{formatDate(container.created_at)}</small>
                        </span>
                        <span className="container-state">{container.state}</span>
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </section>

            <section className="container-panel">
              <div className="container-panel-heading">
                <div>
                  <p className="section-label">LIFECYCLE</p>
                  <h2>Aksi container</h2>
                </div>
                {selectedContainer && <span className="container-state">{selectedContainer.state}</span>}
              </div>

              {!selectedContainer ? (
                <p className="empty-state">Pilih container untuk melihat aksi dan job.</p>
              ) : (
                <>
                  <p className="panel-description">{selectedContainer.template_code}</p>
                  <div className="container-actions">
                    {canStart && (
                      <button className="primary-button" type="button" onClick={() => handleContainerAction('start')} disabled={isActionPending}>
                        Start
                      </button>
                    )}
                    {canStop && (
                      <button className="primary-button" type="button" onClick={() => handleContainerAction('stop')} disabled={isActionPending}>
                        Stop
                      </button>
                    )}
                    {canRemove && (
                      <button className="danger-button" type="button" onClick={() => handleContainerAction('remove')} disabled={isActionPending}>
                        Remove (logis)
                      </button>
                    )}
                    {!canStart && !canStop && !canRemove && (
                      <p className="panel-description">Tidak ada aksi lifecycle yang tersedia untuk status ini.</p>
                    )}
                    {canRemove && (
                      <p className="panel-description">Remove hanya menandai container sebagai deleted; riwayat job tetap disimpan.</p>
                    )}
                  </div>
                  <div className="job-list-heading">
                    <strong>Riwayat job</strong>
                    <button className="text-button" type="button" onClick={() => setReloadJobs((count) => count + 1)}>
                      Perbarui job
                    </button>
                  </div>
                  {visibleJobsError ? (
                    <p className="inline-error" role="alert">{visibleJobsError}</p>
                  ) : isJobsLoading ? (
                    <p className="empty-state" role="status">Memuat job...</p>
                  ) : jobs.length === 0 ? (
                    <p className="empty-state">Belum ada job untuk container ini.</p>
                  ) : (
                    <ul className="job-list">
                      {jobs.map((job) => (
                        <li key={job.id}>
                          <span>
                            <strong>{job.action}</strong>
                            <small>Percobaan {job.attempt_count}/{job.max_attempts}</small>
                          </span>
                          <span className="container-state">{job.state}</span>
                        </li>
                      ))}
                    </ul>
                  )}
                </>
              )}
            </section>
          </div>
        </>
      )}
    </main>
  )
}

export default ContainerPage
