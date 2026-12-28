import type * as A from './types/activity'
import type * as T from './types/api'
import type * as C from './types/chat'
import type { Report as HealthReport } from './types/health'
import type { Fact } from './types/memory'
import type { CheckResult, ModelList, Provider } from './types/providers'
import type { LinkStatus as OutputLink, Output } from './types/outputs'
import type { Mode } from './types/modes'
import type { Chat, Source } from './types/sources'
import type { Context, Discarded, Reason, Task } from './types/tasks'

export type { Chat, CheckResult, Context, Discarded, Fact, HealthReport, Mode, Output, OutputLink, Provider, Reason, Source, Task }
export type ActivityEntry = A.Entry
export type Proposals = A.Proposals

export class ApiError extends Error {
  readonly status: number
  // step is where a source's sign-in stands after a rejected answer.
  readonly step?: string
  // codeRequired asks for the same request again with a fresh authenticator code.
  readonly codeRequired: boolean

  constructor(status: number, message: string, step?: string, codeRequired = false) {
    super(message)
    this.status = status
    this.step = step
    this.codeRequired = codeRequired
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
    throw new ApiError(response.status, detail?.error ?? response.statusText, detail?.step, detail?.code_required)
  }
  return (response.status === 204 ? undefined : await response.json()) as R
}

// StreamEvent is one step of a chat turn as the server sends it.
export type StreamEvent = { type: 'message'; message: C.Message } | { type: 'delta'; text: string } | { type: 'reading'; tools: string[] } | { type: 'reset' }

const TURN_MS = 6 * 60_000

// streamChat sends one message and reads the turn as server-sent events; an older server that answers JSON is read the
// same way, all at once.
async function streamChat(id: number, text: string, onEvent: (e: StreamEvent) => void, images: string[] = []): Promise<void> {
  const response = await fetch(
    new Request(new URL(`/api/chats/${id}/messages`, window.location.origin), {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
      body: JSON.stringify(images.length ? { text, images } : { text }),
      signal: AbortSignal.timeout(TURN_MS),
    }),
  )
  if (!response.ok) {
    const detail = (await response.json().catch(() => null)) as T.ErrorResponse | null
    throw new ApiError(response.status, detail?.error ?? response.statusText)
  }
  if (!response.headers.get('Content-Type')?.includes('text/event-stream') || !response.body) {
    const res = (await response.json()) as T.SendChatResponse
    for (const message of res.messages) onEvent({ type: 'message', message })
    return
  }
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader()
  let buffer = ''
  for (;;) {
    const { value, done } = await reader.read()
    if (done) return
    buffer += value
    const blocks = buffer.split('\n\n')
    buffer = blocks.pop() ?? ''
    for (const block of blocks) {
      let event = 'message'
      let data = ''
      for (const line of block.split('\n')) {
        if (line.startsWith('event:')) event = line.slice(6).trim()
        else if (line.startsWith('data:')) data += line.slice(5).trim()
      }
      const payload = data ? JSON.parse(data) : {}
      if (event === 'done') return
      if (event === 'error') throw new ApiError(502, payload.error ?? 'The agent did not answer.')
      onEvent(payload as StreamEvent)
    }
  }
}

export const api = {
  streamChat,
  conversationContext: (id: number, signal?: AbortSignal) => request<C.Context>('GET', `/api/chats/${id}/context`, undefined, signal),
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
  explainDiscard: (id: number, body: T.ExplainDiscardRequest) => request('PUT', `/api/tasks/${id}/discard`, body),
  listDiscards: (agent: number, signal?: AbortSignal) => request<T.DiscardList>('GET', `/api/providers/${agent}/discards`, undefined, signal),
  forgetDiscard: (id: number) => request('DELETE', `/api/discards/${id}`),
  reviewSettings: (signal?: AbortSignal) => request<T.ReviewSettings>('GET', '/api/settings/review', undefined, signal),
  setReviewSettings: (body: T.ReviewSettings) => request<T.ReviewSettings>('PUT', '/api/settings/review', body),
  listConversations: (signal?: AbortSignal) => request<T.ConversationList>('GET', '/api/chats', undefined, signal),
  conversation: (id: number, signal?: AbortSignal) => request<T.ConversationDetail>('GET', `/api/chats/${id}`, undefined, signal),
  createConversation: (providerID: number) => request<C.Conversation>('POST', '/api/chats', { provider_id: providerID }),
  renameConversation: (id: number, title: string) => request<C.Conversation>('PATCH', `/api/chats/${id}`, { title }),
  deleteConversation: (id: number) => request<void>('DELETE', `/api/chats/${id}`),
  settleConversation: (id: number, settled: boolean) => request<C.Conversation>('PUT', `/api/chats/${id}/settled`, { settled }),
  seenConversation: (id: number) => request<void>('PUT', `/api/chats/${id}/seen`),
  sendChat: (id: number, text: string) => request<T.SendChatResponse>('POST', `/api/chats/${id}/messages`, { text }),
  settleChatAction: (id: number, action: number, apply: boolean) =>
    request<C.Action>('POST', `/api/chats/${id}/actions/${action}/${apply ? 'apply' : 'dismiss'}`),
  reopenTask: (id: number) => request<Task>('POST', `/api/tasks/${id}/reopen`),
  snoozeTask: (id: number, until: string | null) => request<Task>('PUT', `/api/tasks/${id}/snooze`, { until } satisfies T.SnoozeTaskRequest),
  settleDue: (id: number, accept: boolean) => request<Task>('POST', `/api/tasks/${id}/due/${accept ? 'accept' : 'dismiss'}`),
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

  listAccessTokens: (signal?: AbortSignal) => request<T.AccessTokenList>('GET', '/api/access/tokens', undefined, signal),
  createAccessToken: (body: T.CreateAccessTokenRequest) => request<T.CreatedAccessToken>('POST', '/api/access/tokens', body),
  revokeAccessToken: (id: number) => request('DELETE', `/api/access/tokens/${id}`),

  listIntegrations: (signal?: AbortSignal) => request<T.IntegrationList>('GET', '/api/integrations', undefined, signal),
  createIntegration: (body: T.CreateIntegrationRequest) => request<T.IntegrationSecret>('POST', '/api/integrations', body),
  deleteIntegration: (id: number) => request('DELETE', `/api/integrations/${id}`),
  pauseIntegration: (id: number, paused: boolean) => request<T.Integration>('POST', `/api/integrations/${id}/${paused ? 'pause' : 'resume'}`),
  pauseIntegrations: (body: T.PauseIntegrationsRequest) => request('PUT', '/api/settings/integrations', body),
  setIntegrationLimits: (id: number, body: T.SetLimitsRequest) => request<T.Integration>('PUT', `/api/integrations/${id}/limits`, body),
  setIntegrationGrant: (id: number, source: number, body: T.GrantRequest) => request<T.Integration>('PUT', `/api/integrations/${id}/grants/${source}`, body),
  removeIntegrationGrant: (id: number, source: number) => request<T.Integration>('DELETE', `/api/integrations/${id}/grants/${source}`),
  issueIntegrationKey: (id: number, body: T.IssueKeyRequest) => request<T.IntegrationSecret>('POST', `/api/integrations/${id}/keys`, body),
  revokeIntegrationKeys: (id: number) => request<T.Integration>('DELETE', `/api/integrations/${id}/keys`),
  decideIntegrationChange: (id: number, approve: boolean, body: T.DecideChangeRequest) =>
    request<T.Integration>('POST', `/api/integrations/${id}/change/${approve ? 'approve' : 'reject'}`, body),
  listApprovals: (signal?: AbortSignal) => request<T.ApprovalList>('GET', '/api/integrations/approvals', undefined, signal),
  decideApproval: (id: number, approve: boolean) => request('POST', `/api/integrations/approvals/${id}/${approve ? 'approve' : 'reject'}`),
  integrationLog: (id: number, signal?: AbortSignal) => request<T.IntegrationLog>('GET', `/api/integrations/${id}/log`, undefined, signal),
  setIntegrationBot: (id: number, body: T.SetBotRequest) => request<T.SetBotAnswer>('PUT', `/api/integrations/${id}/bot`, body),
  startIntegrationBot: (id: number, body: T.BotStartRequest) => request<T.BotStartLink>('POST', `/api/integrations/${id}/bot/start`, body),
  removeIntegrationBot: (id: number) => request('DELETE', `/api/integrations/${id}/bot`),
  integrationBotChats: (id: number, signal?: AbortSignal) => request<T.ChatList>('GET', `/api/integrations/${id}/bot/chats`, undefined, signal),

  healthChecks: (signal?: AbortSignal) => request<HealthReport>('GET', '/api/health/checks', undefined, signal),
  activity: (limit: number, signal?: AbortSignal) => request<T.ActivityList>('GET', `/api/activity?limit=${limit}`, undefined, signal),
  stats: (days: number, signal?: AbortSignal) => request<Proposals>('GET', `/api/stats?days=${days}`, undefined, signal),
}
