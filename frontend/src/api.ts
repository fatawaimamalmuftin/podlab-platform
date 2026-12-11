export type User = {
  id: string
  email: string
  display_name: string
  role: string
}

export type RegisterInput = {
  email: string
  display_name: string
  password: string
}

export type LoginInput = {
  email: string
  password: string
}

export type Wallet = {
  id: string
  user_id: string
  currency: string
  available_balance_minor: number
  reserved_balance_minor: number
}

export type Container = {
  id: string
  template_code: string
  template_version: number
  state: string
  created_at: string
  updated_at: string
}

export type AIModel = {
  code: string
  name: string
  provider: string
  description: string
  input_price_per_token_minor: number
  output_price_per_token_minor: number
  max_input_characters: number
  max_output_tokens: number
  currency: string
}

export type AIUsage = {
  id: string
  model_code: string
  provider: string
  input_tokens: number
  output_tokens: number
  total_tokens: number
  amount_minor: number
  currency: string
  response: string
  created_at: string
}

export type WalletTransaction = {
  id: string
  wallet_id: string
  operation: string
  amount_minor: number
  currency: string
  available_delta_minor: number
  reserved_delta_minor: number
  available_balance_after_minor: number
  reserved_balance_after_minor: number
  reference_type?: string
  reference_id?: string
  counterparty_name?: string
  counterparty_email?: string
  created_at: string
}

export type WalletTransferIntent = {
  id: string
  recipient_name: string
  recipient_email: string
  amount_minor: number
  currency: string
  note?: string
  status: string
  expires_at: string
  created_at: string
}

export type WalletTransfer = {
  id: string
  recipient_name: string
  recipient_email: string
  amount_minor: number
  currency: string
  note?: string
  status: string
  created_at: string
}

export type Payment = {
  id: string
  provider: string
  order_id: string
  provider_payment_id: string
  amount_minor: number
  currency: string
  payment_method: string
  status: string
  checkout_url?: string
  payment_code?: string
  created_at: string
  updated_at: string
  completed_at?: string
}

export type ContainerTemplate = {
  code: string
  name: string
  description: string
  cpu_quota_milli: number
  memory_limit_mb: number
  pids_limit: number
  max_runtime_seconds: number
}

export type ContainerJob = {
  id: string
  container_id: string
  action: string
  state: string
  attempt_count: number
  max_attempts: number
  error_code?: string
  created_at: string
  updated_at: string
  started_at?: string
  finished_at?: string
}

export type ContainerResult = {
  container: Container
  job: ContainerJob
}

type UserResponse = {
  user: User
}

type LoginResponse = UserResponse & {
  access_token: string
}

type AccessTokenResponse = {
  access_token: string
}

type ErrorResponse = {
  error?: string
  message?: string
}

const API_BASE_URL = import.meta.env.VITE_API_BASE_URL === 'same-origin'
  ? ''
  : import.meta.env.VITE_API_BASE_URL || 'http://127.0.0.1:8080'

export class ApiError extends Error {
  status: number

  constructor(status: number, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

async function request<T>(path: string, options: RequestInit = {}): Promise<T> {
  const headers = new Headers(options.headers)

  if (options.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }

  const response = await fetch(`${API_BASE_URL}${path}`, {
    ...options,
    headers,
    credentials: 'include',
  })

  const data = await response.json().catch(() => null) as T & ErrorResponse | null

  if (!response.ok) {
    const message = data?.message || data?.error || `Request failed with status ${response.status}`
    throw new ApiError(response.status, message)
  }

  return data as T
}

export function registerAccount(input: RegisterInput): Promise<UserResponse> {
  return request<UserResponse>('/api/v1/auth/register', {
    method: 'POST',
    body: JSON.stringify(input),
  })
}

export function loginAccount(input: LoginInput): Promise<LoginResponse> {
  return request<LoginResponse>('/api/v1/auth/login', {
    method: 'POST',
    body: JSON.stringify(input),
  })
}

let refreshRequest: Promise<AccessTokenResponse> | null = null

export function refreshSession(): Promise<AccessTokenResponse> {
  if (!refreshRequest) {
    refreshRequest = request<AccessTokenResponse>('/api/v1/auth/refresh', {
      method: 'POST',
    }).finally(() => {
      refreshRequest = null
    })
  }

  return refreshRequest
}

export function logoutSession(): Promise<{ status: string }> {
  return request<{ status: string }>('/api/v1/auth/logout', {
    method: 'POST',
  })
}

export function getCurrentUser(accessToken: string): Promise<UserResponse> {
  return request<UserResponse>('/api/v1/auth/me', {
    method: 'GET',
    headers: {
      Authorization: `Bearer ${accessToken}`,
    },
  })
}

export function getWallet(accessToken: string): Promise<{ wallet: Wallet }> {
  return request<{ wallet: Wallet }>('/api/v1/wallet', {
    headers: { Authorization: `Bearer ${accessToken}` },
  })
}

export function listWalletTransactions(
  accessToken: string,
  limit = 10,
  offset = 0,
): Promise<{ transactions: WalletTransaction[]; limit: number; offset: number }> {
  const query = new URLSearchParams({ limit: String(limit), offset: String(offset) })

  return request<{ transactions: WalletTransaction[]; limit: number; offset: number }>(
    `/api/v1/wallet/transactions?${query.toString()}`,
    {
      headers: { Authorization: `Bearer ${accessToken}` },
    },
  )
}

export function prepareWalletTransfer(
  accessToken: string,
  recipientEmail: string,
  amountMinor: number,
  note: string,
  idempotencyKey: string,
): Promise<{ intent: WalletTransferIntent }> {
  return request<{ intent: WalletTransferIntent }>('/api/v1/wallet/transfers/prepare', {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${accessToken}`,
      'Idempotency-Key': idempotencyKey,
    },
    body: JSON.stringify({
      recipient_email: recipientEmail,
      amount_minor: amountMinor,
      currency: 'IDR',
      note,
    }),
  })
}

export function confirmWalletTransfer(
  accessToken: string,
  intentId: string,
  secretValue: string,
): Promise<{ transfer: WalletTransfer }> {
  return request<{ transfer: WalletTransfer }>(
    `/api/v1/wallet/transfers/${encodeURIComponent(intentId)}/confirm`,
    {
      method: 'POST',
      headers: { Authorization: `Bearer ${accessToken}` },
      body: JSON.stringify({ confirm_password: secretValue }),
    },
  )
}

export function createPayment(
  accessToken: string,
  amountMinor: number,
  idempotencyKey: string,
): Promise<{ payment: Payment }> {
  return request<{ payment: Payment }>('/api/v1/payments', {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${accessToken}`,
      'Idempotency-Key': idempotencyKey,
    },
    body: JSON.stringify({
      amount_minor: amountMinor,
      currency: 'IDR',
      payment_method: 'QRIS',
    }),
  })
}

export function getPayment(accessToken: string, paymentId: string): Promise<{ payment: Payment }> {
  return request<{ payment: Payment }>(`/api/v1/payments/${encodeURIComponent(paymentId)}`, {
    headers: { Authorization: `Bearer ${accessToken}` },
  })
}

export function listContainers(accessToken: string): Promise<{ containers: Container[] }> {
  return request<{ containers: Container[] }>('/api/v1/containers', {
    headers: { Authorization: `Bearer ${accessToken}` },
  })
}

export function listContainerTemplates(accessToken: string): Promise<{ templates: ContainerTemplate[] }> {
  return request<{ templates: ContainerTemplate[] }>('/api/v1/container-templates', {
    headers: { Authorization: `Bearer ${accessToken}` },
  })
}

export function createContainer(
  accessToken: string,
  templateCode: string,
  idempotencyKey: string,
): Promise<ContainerResult> {
  return request<ContainerResult>('/api/v1/containers', {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${accessToken}`,
      'Idempotency-Key': idempotencyKey,
    },
    body: JSON.stringify({ template_code: templateCode }),
  })
}

export function listContainerJobs(
  accessToken: string,
  containerId: string,
): Promise<{ jobs: ContainerJob[] }> {
  return request<{ jobs: ContainerJob[] }>(`/api/v1/containers/${encodeURIComponent(containerId)}/jobs`, {
    headers: { Authorization: `Bearer ${accessToken}` },
  })
}

async function queueContainerAction(
  accessToken: string,
  containerId: string,
  action: 'start' | 'stop' | 'remove',
  idempotencyKey: string,
): Promise<ContainerResult> {
  return request<ContainerResult>(`/api/v1/containers/${encodeURIComponent(containerId)}/${action}`, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${accessToken}`,
      'Idempotency-Key': idempotencyKey,
    },
  })
}

export function startContainer(accessToken: string, containerId: string, idempotencyKey: string): Promise<ContainerResult> {
  return queueContainerAction(accessToken, containerId, 'start', idempotencyKey)
}

export function stopContainer(accessToken: string, containerId: string, idempotencyKey: string): Promise<ContainerResult> {
  return queueContainerAction(accessToken, containerId, 'stop', idempotencyKey)
}

export function removeContainer(accessToken: string, containerId: string, idempotencyKey: string): Promise<ContainerResult> {
  return queueContainerAction(accessToken, containerId, 'remove', idempotencyKey)
}

export function listAIModels(accessToken: string): Promise<{ models: AIModel[] }> {
  return request<{ models: AIModel[] }>('/api/v1/ai/models', {
    headers: { Authorization: `Bearer ${accessToken}` },
  })
}

export function listAIUsage(accessToken: string): Promise<{ usages: AIUsage[] }> {
  return request<{ usages: AIUsage[] }>('/api/v1/ai/usage', {
    headers: { Authorization: `Bearer ${accessToken}` },
  })
}

export function completeAIRequest(
  accessToken: string,
  modelCode: string,
  prompt: string,
  maxTokens: number,
  idempotencyKey: string,
): Promise<{ usage: AIUsage }> {
  return request<{ usage: AIUsage }>('/api/v1/ai/completions', {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${accessToken}`,
      'Idempotency-Key': idempotencyKey,
    },
    body: JSON.stringify({
      model_code: modelCode,
      prompt,
      max_tokens: maxTokens,
    }),
  })
}
