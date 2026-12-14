import type * as A from './types/activity'
import type * as T from './types/api'
import type { Report as HealthReport } from './types/health'
import type { Fact } from './types/memory'
import type { CheckResult, ModelList, Provider } from './types/providers'
import type { LinkStatus as OutputLink, Output } from './types/outputs'
import type { Mode } from './types/modes'
import type { Chat, Source } from './types/sources'
import type { Context, Task } from './types/tasks'

export type { Chat, CheckResult, Context, Fact, HealthReport, Mode, Output, OutputLink, Provider, Source, Task }
export type ActivityEntry = A.Entry
export type Proposals = A.Proposals

export class ApiError extends Error {
  readonly status: number
  // step is where a source's sign-in stands after a rejected answer.
  readonly step?: string

  constructor(status: number, message: string, step?: string) {
    super(message)
    this.status = status
    this.step = step
  }
}

const TIMEOUT_MS = 20_000

async function request<R = void>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<R> {
  const timeout = AbortSignal.timeout(TIMEOUT_MS)
  const response = await fetch(
    new Request(new URL(path, window.location.origin), {
      method,
      credentials: 'same-origin',
      headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
    }),
  )
  if (!response.ok) {
    const detail = (await response.json().catch(() => null)) as (T.ErrorResponse & Partial<T.LinkError>) | null
    throw new ApiError(response.status, detail?.error ?? response.statusText, detail?.step)
  }
  return (response.status === 204 ? undefined : await response.json()) as R
}

export const api = {
  me: (signal?: AbortSignal) => request<T.Me>('GET', '/api/auth/me', undefined, signal),
  login: (body: T.LoginRequest) => request('POST', '/api/auth/login', body),
  logout: () => request('POST', '/api/auth/logout'),

  listTasks: (signal?: AbortSignal) => request<T.TaskList>('GET', '/api/tasks', undefined, signal),
  taskDetail: (id: number, signal?: AbortSignal) => request<T.TaskDetail>('GET', `/api/tasks/${id}`, undefined, signal),
  createTask: (body: T.CreateTaskRequest) => request<Task>('POST', '/api/tasks', body),
  updateTask: (id: number, body: T.UpdateTaskRequest) => request<Task>('PATCH', `/api/tasks/${id}`, body),
  moveTask: (id: number, body: T.MoveTaskRequest) => request<Task>('POST', `/api/tasks/${id}/move`, body),
  acceptTask: (id: number) => request<Task>('POST', `/api/tasks/${id}/accept`),
  discardTask: (id: number) => request('POST', `/api/tasks/${id}/discard`),
  reopenTask: (id: number) => request<Task>('POST', `/api/tasks/${id}/reopen`),
  deleteTask: (id: number) => request('DELETE', `/api/tasks/${id}`),

  listFacts: (signal?: AbortSignal) => request<T.FactList>('GET', '/api/memory', undefined, signal),
  createFact: (body: T.CreateFactRequest) => request<Fact>('POST', '/api/memory', body),
  updateFact: (id: number, body: T.UpdateFactRequest) => request<Fact>('PATCH', `/api/memory/${id}`, body),
  confirmFact: (id: number) => request<Fact>('POST', `/api/memory/${id}/confirm`),
  deleteFact: (id: number) => request('DELETE', `/api/memory/${id}`),

  listModes: (signal?: AbortSignal) => request<T.ModeList>('GET', '/api/modes', undefined, signal),
  createMode: (body: T.CreateModeRequest) => request<Mode>('POST', '/api/modes', body),
  updateMode: (id: number, body: T.UpdateModeRequest) => request<Mode>('PATCH', `/api/modes/${id}`, body),
  deleteMode: (id: number) => request('DELETE', `/api/modes/${id}`),

  listProviders: (signal?: AbortSignal) => request<T.ProviderList>('GET', '/api/providers', undefined, signal),
  createProvider: (body: T.CreateProviderRequest) => request<Provider>('POST', '/api/providers', body),
  updateProvider: (id: number, body: T.UpdateProviderRequest) => request<Provider>('PATCH', `/api/providers/${id}`, body),
  deleteProvider: (id: number) => request('DELETE', `/api/providers/${id}`),
  checkProvider: (id: number) => request<CheckResult>('POST', `/api/providers/${id}/check`),
  promptDefaults: (signal?: AbortSignal) => request<T.PromptDefaults>('GET', '/api/providers/prompts', undefined, signal),
  listModels: (body: T.ModelsRequest, signal?: AbortSignal) => request<ModelList>('POST', '/api/providers/models', body, signal),

  listSources: (signal?: AbortSignal) => request<T.SourceList>('GET', '/api/sources', undefined, signal),
  createSource: (body: T.CreateSourceRequest) => request<Source>('POST', '/api/sources', body),
  updateSource: (id: number, body: T.UpdateSourceRequest) => request<Source>('PATCH', `/api/sources/${id}`, body),
  deleteSource: (id: number) => request('DELETE', `/api/sources/${id}`),
  sourceChats: (id: number, signal?: AbortSignal) => request<T.ChatList>('GET', `/api/sources/${id}/chats`, undefined, signal),
  setSourceFilter: (id: number, body: T.SetFilterRequest) => request<Source>('PUT', `/api/sources/${id}/filter`, body),
  sourceManifest: (id: number, signal?: AbortSignal) => request<T.ManifestResponse>('GET', `/api/sources/${id}/manifest`, undefined, signal),
  testSource: (id: number, body: T.TestRequest) => request<T.TestResponse>('POST', `/api/sources/${id}/test`, body),
  connectSource: (id: number, fields?: Record<string, string>) => request<T.ConnectResponse>('POST', `/api/sources/${id}/connect`, fields && { fields }),
  linkStatus: (id: number, signal?: AbortSignal) => request<T.LinkStatus>('GET', `/api/sources/${id}/link`, undefined, signal),
  submitLink: (id: number, body: T.LinkRequest) => request<T.LinkStatus>('POST', `/api/sources/${id}/link`, body),
  linkWithQR: (id: number) => request<T.LinkStatus>('POST', `/api/sources/${id}/link/qr`),
  disconnectSource: (id: number) => request<Source>('POST', `/api/sources/${id}/disconnect`),
  syncSource: (id: number) => request<T.SyncResponse>('POST', `/api/sources/${id}/sync`),

  listOutputs: (signal?: AbortSignal) => request<T.OutputList>('GET', '/api/outputs', undefined, signal),
  createOutput: (body: T.CreateOutputRequest) => request<Output>('POST', '/api/outputs', body),
  updateOutput: (id: number, body: T.UpdateOutputRequest) => request<Output>('PATCH', `/api/outputs/${id}`, body),
  deleteOutput: (id: number) => request('DELETE', `/api/outputs/${id}`),
  outputLink: (id: number, signal?: AbortSignal) => request<OutputLink>('GET', `/api/outputs/${id}/link`, undefined, signal),
  sendOutput: (id: number) => request('POST', `/api/outputs/${id}/send`),

  healthChecks: (signal?: AbortSignal) => request<HealthReport>('GET', '/api/health/checks', undefined, signal),
  activity: (limit: number, signal?: AbortSignal) => request<T.ActivityList>('GET', `/api/activity?limit=${limit}`, undefined, signal),
  stats: (days: number, signal?: AbortSignal) => request<Proposals>('GET', `/api/stats?days=${days}`, undefined, signal),
}
