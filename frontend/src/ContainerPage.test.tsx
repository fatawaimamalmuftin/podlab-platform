// @vitest-environment jsdom

import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ContainerPage from './ContainerPage'
import type { Container, ContainerJob, User } from './api'

const testUser: User = {
  id: 'user-1',
  email: 'user@example.com',
  display_name: 'PodLab User',
  role: 'user',
}

const stoppedContainer: Container = {
  id: '123e4567-e89b-12d3-a456-426614174000',
  template_code: 'python-basic',
  template_version: 1,
  state: 'stopped',
  created_at: '2026-12-10T10:00:00Z',
  updated_at: '2026-12-10T10:00:00Z',
}

const runningContainer: Container = {
  ...stoppedContainer,
  id: '223e4567-e89b-12d3-a456-426614174000',
  state: 'running',
}

const testJob: ContainerJob = {
  id: 'job-1',
  container_id: stoppedContainer.id,
  action: 'create',
  state: 'queued',
  attempt_count: 0,
  max_attempts: 3,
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

function mockInitialData(containers: Container[], jobs: ContainerJob[] = []) {
  fetchMock
    .mockResolvedValueOnce(jsonResponse({ templates: [{
      code: 'python-basic', name: 'Python Basic', description: 'Fake Python template',
      cpu_quota_milli: 500, memory_limit_mb: 256, pids_limit: 64, max_runtime_seconds: 900,
    }] }))
    .mockResolvedValueOnce(jsonResponse({ containers }))
  if (containers.length > 0) {
    fetchMock.mockResolvedValueOnce(jsonResponse({ jobs }))
  }
}

function renderContainerPage() {
  return render(
    <ContainerPage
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

describe('PodLab container page', () => {
  it('shows FakeRuntime boundary and only valid actions for a stopped container', async () => {
    mockInitialData([stoppedContainer], [testJob])
    renderContainerPage()

    expect(await screen.findByRole('heading', { name: 'Container kamu' })).toBeTruthy()
    expect(screen.getByText(/FakeRuntime lokal saja/)).toBeTruthy()
    expect(screen.getAllByText('python-basic').length).toBeGreaterThan(0)
    expect(screen.getByRole('button', { name: 'Start' })).toBeTruthy()
    expect(screen.getByRole('button', { name: /Remove \(logis\)/ })).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull()
    expect(await screen.findByText('queued')).toBeTruthy()
    expect(screen.getByText('create')).toBeTruthy()
  })

  it('queues container creation with an Idempotency-Key and explains the worker step', async () => {
    mockInitialData([])
    const createdContainer: Container = { ...stoppedContainer, state: 'provisioning' }
    const createdJob: ContainerJob = { ...testJob, action: 'create' }
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ container: createdContainer, job: createdJob }, 202))
      .mockResolvedValueOnce(jsonResponse({ templates: [{
        code: 'python-basic', name: 'Python Basic', description: 'Fake Python template',
        cpu_quota_milli: 500, memory_limit_mb: 256, pids_limit: 64, max_runtime_seconds: 900,
      }] }))
      .mockResolvedValueOnce(jsonResponse({ containers: [createdContainer] }))
      .mockResolvedValueOnce(jsonResponse({ jobs: [createdJob] }))
    renderContainerPage()
    const user = userEvent.setup()

    await screen.findByRole('heading', { name: 'Buat container' })
    await user.click(screen.getByRole('button', { name: 'Buat container' }))

    expect(await screen.findByText(/Job pembuatan berhasil masuk antrean/)).toBeTruthy()
    expect(screen.getAllByText('provisioning').length).toBeGreaterThan(0)
    const createCall = fetchMock.mock.calls[2]
    expect(createCall[0]).toBe('http://127.0.0.1:8080/api/v1/containers')
    expect(createCall[1]?.method).toBe('POST')
    expect(new Headers(createCall[1]?.headers).get('Authorization')).toBe('Bearer access-token')
    expect(new Headers(createCall[1]?.headers).get('Idempotency-Key')).toBeTruthy()
    expect(createCall[1]?.body).toBe(JSON.stringify({ template_code: 'python-basic' }))
  })

  it('queues a start action and waits for the worker to update the state', async () => {
    mockInitialData([stoppedContainer], [])
    const startingContainer: Container = { ...stoppedContainer, state: 'starting' }
    const startJob: ContainerJob = { ...testJob, action: 'start', state: 'queued' }
    fetchMock
      .mockResolvedValueOnce(jsonResponse({ container: startingContainer, job: startJob }, 202))
      .mockResolvedValueOnce(jsonResponse({ templates: [{
        code: 'python-basic', name: 'Python Basic', description: 'Fake Python template',
        cpu_quota_milli: 500, memory_limit_mb: 256, pids_limit: 64, max_runtime_seconds: 900,
      }] }))
      .mockResolvedValueOnce(jsonResponse({ containers: [startingContainer] }))
      .mockResolvedValueOnce(jsonResponse({ jobs: [startJob] }))
    renderContainerPage()
    const user = userEvent.setup()

    await screen.findByRole('button', { name: 'Start' })
    await user.click(screen.getByRole('button', { name: 'Start' }))

    expect(await screen.findByText(/Job start berhasil masuk antrean/)).toBeTruthy()
    expect(screen.getAllByText('starting').length).toBeGreaterThan(0)
    expect(screen.getByText('queued')).toBeTruthy()
    expect(fetchMock.mock.calls[3][0]).toBe(`http://127.0.0.1:8080/api/v1/containers/${stoppedContainer.id}/start`)
    expect(new Headers(fetchMock.mock.calls[3][1]?.headers).get('Idempotency-Key')).toBeTruthy()
  })

  it('shows Stop instead of Start or Remove for a running container', async () => {
    mockInitialData([runningContainer], [])
    renderContainerPage()

    expect(await screen.findByRole('button', { name: 'Stop' })).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Start' })).toBeNull()
    expect(screen.queryByRole('button', { name: /Remove/ })).toBeNull()
  })
})
