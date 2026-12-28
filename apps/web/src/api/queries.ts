import { useMutation, useQuery, useQueryClient, type QueryKey } from '@tanstack/react-query'
import { useMemo } from 'react'
import { api, ApiError, type StreamEvent, type Fact, type Mode, type Output, type Provider, type Source, type Task } from './client'
import type * as T from './types/api'
import type { Conversation } from './types/chat'

export const keys = {
  me: ['me'] as const,
  tasks: ['tasks'] as const,
  task: (id: number) => ['tasks', id] as const,
  facts: ['facts'] as const,
  modes: ['modes'] as const,
  providers: ['providers'] as const,
  sources: ['sources'] as const,
  chats: (id: number) => ['sources', id, 'chats'] as const,
  link: (id: number) => ['sources', id, 'link'] as const,
  defaultSync: ['default-sync'] as const,
  outputs: ['outputs'] as const,
  outputLink: (id: number) => ['outputs', id, 'link'] as const,
  accessTokens: ['access-tokens'] as const,
  activity: ['activity'] as const,
  health: ['health'] as const,
  stats: (days: number) => ['stats', days] as const,
  conversations: ['conversations'] as const,
  conversation: (id: number) => ['conversation', id] as const,
  conversationContext: (id: number) => ['conversation-context', id] as const,
  discards: (agent: number) => ['discards', agent] as const,
  reviewSettings: ['review-settings'] as const,
  integrations: ['integrations'] as const,
  integrationLog: (id: number) => ['integrations', id, 'log'] as const,
  // Under integrations, so that a pause or a narrowed grant, which drops requests, also reads them again.
  approvals: ['integrations', 'approvals'] as const,
}

export function useMe() {
  return useQuery({
    queryKey: keys.me,
    queryFn: async ({ signal }) => {
      try {
        return await api.me(signal)
      } catch (error) {
        if (error instanceof ApiError && error.status === 401) return null
        throw error
      }
    },
    staleTime: 60_000,
  })
}

export function useLogin() {
  const client = useQueryClient()
  return useMutation({ mutationFn: api.login, onSuccess: () => client.invalidateQueries({ queryKey: keys.me }) })
}

export function useLogout() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: api.logout,
    onSettled: () => {
      client.clear()
      client.setQueryData(keys.me, null)
    },
  })
}

// optimistic applies `update` to a cached list right away and rolls it back if the server refuses.
function optimistic<V, D>(key: QueryKey, update: (old: D, vars: V) => D, also: QueryKey[] = []) {
  return (client: ReturnType<typeof useQueryClient>) => ({
    onMutate: async (vars: V) => {
      await client.cancelQueries({ queryKey: key })
      const previous = client.getQueryData<D>(key)
      if (previous !== undefined) client.setQueryData<D>(key, update(previous, vars))
      return { previous }
    },
    onError: (_e: unknown, _v: V, ctx?: { previous?: D }) => {
      if (ctx?.previous !== undefined) client.setQueryData(key, ctx.previous)
    },
    onSettled: () => {
      for (const k of [key, ...also]) client.invalidateQueries({ queryKey: k })
    },
  })
}

const refresh =
  (client: ReturnType<typeof useQueryClient>, ...ks: QueryKey[]) =>
  () =>
    Promise.all(ks.map((queryKey) => client.invalidateQueries({ queryKey })))

const sideEffects = [keys.activity, ['stats']]

export function useTasks() {
  return useQuery({
    queryKey: keys.tasks,
    queryFn: async ({ signal }) => (await api.listTasks(signal)).tasks,
    refetchInterval: 60_000,
    refetchIntervalInBackground: true,
  })
}

export function useTaskDetail(id: number | null) {
  return useQuery({
    queryKey: keys.task(id ?? 0),
    queryFn: ({ signal }) => api.taskDetail(id!, signal),
    enabled: id !== null,
  })
}

export function useCreateTask() {
  const client = useQueryClient()
  return useMutation({ mutationFn: api.createTask, onSettled: refresh(client, keys.tasks, ...sideEffects) })
}

export function useUpdateTask() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: T.UpdateTaskRequest }) => api.updateTask(id, body),
    onSettled: (_d, _e, v) => refresh(client, keys.tasks, keys.task(v.id))(),
  })
}

export function useMoveTask() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: T.MoveTaskRequest; position: number }) => api.moveTask(id, body),
    ...optimistic<{ id: number; body: T.MoveTaskRequest; position: number }, Task[]>(
      keys.tasks,
      (old, v) => old.map((t) => (t.id === v.id ? { ...t, status: v.body.status, position: v.position } : t)),
      sideEffects,
    )(client),
  })
}

export function useAcceptTask() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api.acceptTask(id),
    ...optimistic<number, Task[]>(
      keys.tasks,
      (old, id) => {
        const top = Math.min(0, ...old.filter((t) => t.status === 'todo').map((t) => t.position)) - 1
        return old.map((t) => (t.id === id ? { ...t, status: 'todo', position: top } : t))
      },
      sideEffects,
    )(client),
  })
}

export function useDiscardTask() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api.discardTask(id),
    ...optimistic<number, Task[]>(keys.tasks, (old, id) => old.filter((t) => t.id !== id), sideEffects)(client),
  })
}

export function useSnoozeTask() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, until }: { id: number; until: string | null }) => api.snoozeTask(id, until),
    ...optimistic<{ id: number; until: string | null }, Task[]>(
      keys.tasks,
      (old, v) => old.map((t) => (t.id === v.id ? { ...t, snoozed_until: v.until ?? undefined } : t)),
      sideEffects,
    )(client),
  })
}

// useSettleDue takes or dismisses the date an agent proposed for a task.
export function useSettleDue() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, accept }: { id: number; accept: boolean }) => api.settleDue(id, accept),
    onSettled: (_d, _e, v) => refresh(client, keys.tasks, keys.task(v.id), ...sideEffects)(),
  })
}

// useReopenTask sends a task back to where it was before an agent marked it probably done; only the server knows where.
export function useReopenTask() {
  const client = useQueryClient()
  return useMutation({ mutationFn: (id: number) => api.reopenTask(id), onSettled: refresh(client, keys.tasks, ...sideEffects) })
}

export function useDeleteTask() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api.deleteTask(id),
    ...optimistic<number, Task[]>(keys.tasks, (old, id) => old.filter((t) => t.id !== id))(client),
  })
}

export function useFacts() {
  return useQuery({ queryKey: keys.facts, queryFn: async ({ signal }) => (await api.listFacts(signal)).facts })
}

export function useCreateFact() {
  const client = useQueryClient()
  return useMutation({ mutationFn: api.createFact, onSettled: refresh(client, keys.facts, ...sideEffects) })
}

export function useUpdateFact() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: T.UpdateFactRequest }) => api.updateFact(id, body),
    ...optimistic<{ id: number; body: T.UpdateFactRequest }, Fact[]>(keys.facts, (old, v) => old.map((f) => (f.id === v.id ? { ...f, ...v.body } : f)))(client),
  })
}

export function useConfirmFact() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api.confirmFact(id),
    ...optimistic<number, Fact[]>(keys.facts, (old, id) => old.map((f) => (f.id === id ? { ...f, status: 'confirmed' } : f)), sideEffects)(client),
  })
}

export function useDeleteFact() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api.deleteFact(id),
    ...optimistic<number, Fact[]>(keys.facts, (old, id) => old.filter((f) => f.id !== id))(client),
  })
}

export function useModes() {
  return useQuery({ queryKey: keys.modes, queryFn: async ({ signal }) => (await api.listModes(signal)).modes })
}

export function useCreateMode() {
  const client = useQueryClient()
  return useMutation({ mutationFn: api.createMode, onSettled: refresh(client, keys.modes) })
}

export function useUpdateMode() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: T.UpdateModeRequest }) => api.updateMode(id, body),
    ...optimistic<{ id: number; body: T.UpdateModeRequest }, Mode[]>(keys.modes, (old, v) => old.map((m) => (m.id === v.id ? { ...m, ...v.body } : m)))(client),
  })
}

export function useDeleteMode() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api.deleteMode(id),
    ...optimistic<number, Mode[]>(keys.modes, (old, id) => old.filter((m) => m.id !== id))(client),
  })
}

// useModels asks an agent's address which models it offers; null means there is nothing to ask yet.
export function useModels(req: T.ModelsRequest | null) {
  return useQuery({
    queryKey: ['models', req],
    queryFn: ({ signal }) => api.listModels(req!, signal),
    enabled: req !== null,
    staleTime: 5 * 60_000,
    retry: false,
  })
}

export function useProviders() {
  return useQuery({ queryKey: keys.providers, queryFn: async ({ signal }) => (await api.listProviders(signal)).providers })
}

export function useCreateProvider() {
  const client = useQueryClient()
  return useMutation({ mutationFn: api.createProvider, onSettled: refresh(client, keys.providers) })
}

export function useUpdateProvider() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: T.UpdateProviderRequest }) => api.updateProvider(id, body),
    onSettled: refresh(client, keys.providers),
  })
}

export function useDeleteProvider() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api.deleteProvider(id),
    ...optimistic<number, Provider[]>(keys.providers, (old, id) => old.filter((p) => p.id !== id))(client),
  })
}

export function useCheckProvider() {
  return useMutation({ mutationFn: (id: number) => api.checkProvider(id) })
}

export function useSources() {
  const client = useQueryClient()
  return useQuery({
    queryKey: keys.sources,
    queryFn: async ({ signal }) => {
      const r = await api.listSources(signal)
      client.setQueryData(keys.defaultSync, r.default_sync_minutes)
      return r.sources
    },
  })
}

// useDefaultSync is the server's interval for sources without their own; useSources fills it in.
export function useDefaultSync() {
  return useQuery<number>({ queryKey: keys.defaultSync, queryFn: () => Promise.reject(new Error('filled by useSources')), enabled: false }).data
}

export function useCreateSource() {
  const client = useQueryClient()
  return useMutation({ mutationFn: api.createSource, onSettled: refresh(client, keys.sources) })
}

export function useUpdateSource() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: T.UpdateSourceRequest }) => api.updateSource(id, body),
    ...optimistic<{ id: number; body: T.UpdateSourceRequest }, Source[]>(keys.sources, (old, v) =>
      old.map((s) => {
        if (s.id !== v.id) return s
        const next = { ...s, ...v.body } as Source & { clear_provider?: boolean; clear_sync_minutes?: boolean }
        if (v.body.clear_provider) next.provider_id = null
        if (v.body.clear_sync_minutes) next.sync_minutes = null
        delete next.clear_provider
        delete next.clear_sync_minutes
        return next
      }),
    )(client),
  })
}

export function useDeleteSource() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api.deleteSource(id),
    ...optimistic<number, Source[]>(keys.sources, (old, id) => old.filter((s) => s.id !== id))(client),
  })
}

// useSourceChats keeps asking while a newly linked account is still sending its chats, or while none has arrived yet.
// botOf is the integration whose bot the account is: a bot is not a source, so its integration answers for it.
export function useSourceChats(id: number | null, { poll = false, botOf }: { poll?: boolean; botOf?: number } = {}) {
  return useQuery({
    queryKey: keys.chats(id ?? 0),
    queryFn: ({ signal }) => (botOf === undefined ? api.sourceChats(id!, signal) : api.integrationBotChats(botOf, signal)),
    enabled: id !== null,
    // Anyone may have written to a bot since it was last asked.
    ...(botOf !== undefined && { staleTime: 0 }),
    refetchInterval: (q) => (poll && (q.state.data?.syncing || (q.state.data?.chats.length ?? 0) === 0) ? 2000 : false),
  })
}

export function useSetSourceFilter() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: T.SetFilterRequest }) => api.setSourceFilter(id, body),
    onSettled: (_d, _e, v) => refresh(client, keys.sources, keys.chats(v.id))(),
  })
}

export function useConnectSource() {
  return useMutation({ mutationFn: (id: number) => api.connectSource(id) })
}

export function useSourceManifest(id: number, enabled: boolean) {
  return useQuery({ queryKey: ['sources', id, 'manifest'], queryFn: ({ signal }) => api.sourceManifest(id, signal), enabled, staleTime: Infinity })
}

// useConnectWithFields sends what the owner pasted for a source that signs in with a token or key.
export function useConnectWithFields() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, fields }: { id: number; fields: Record<string, string> }) => api.connectSource(id, fields),
    onSettled: refresh(client, keys.sources),
  })
}

// useTestSource sends a source's request once without keeping it; nothing changes, so no cache is refreshed.
export function useTestSource() {
  return useMutation({ mutationFn: ({ id, fields }: { id: number; fields: Record<string, string> }) => api.testSource(id, { fields }) })
}

// useLinkStatus polls while a WhatsApp or Telegram QR code is waiting to be scanned; codes rotate every 20 to 30 seconds.
export function useLinkStatus(id: number, enabled: boolean) {
  return useQuery({
    queryKey: keys.link(id),
    queryFn: ({ signal }) => api.linkStatus(id, signal),
    enabled,
    staleTime: 0,
    gcTime: 0,
    refetchInterval: (q) => (q.state.data?.step === 'qr' ? 2000 : false),
  })
}

export function useSubmitLink() {
  return useMutation({ mutationFn: ({ id, value }: { id: number; value: string }) => api.submitLink(id, { value }) })
}

export function useLinkWithQR() {
  return useMutation({ mutationFn: (id: number) => api.linkWithQR(id) })
}

export function useDisconnectSource() {
  const client = useQueryClient()
  return useMutation({ mutationFn: (id: number) => api.disconnectSource(id), onSettled: refresh(client, keys.sources) })
}

export function useSyncSource() {
  const client = useQueryClient()
  return useMutation({ mutationFn: (id: number) => api.syncSource(id), onSettled: refresh(client, keys.sources, keys.tasks, keys.facts, ...sideEffects) })
}

// useHealth checks agents over the network, so it is kept for a minute unless asked again.
export function useHealth() {
  return useQuery({ queryKey: keys.health, queryFn: ({ signal }) => api.healthChecks(signal), staleTime: 60_000 })
}

export function useActivity(limit = 8) {
  return useQuery({ queryKey: [...keys.activity, limit], queryFn: async ({ signal }) => (await api.activity(limit, signal)).activity })
}

export function useStats(days: number) {
  return useQuery({ queryKey: keys.stats(days), queryFn: ({ signal }) => api.stats(days, signal), placeholderData: (prev) => prev })
}

// useAreas gathers every area agents own or tasks and facts already use, so they can be reused.
export function useAreas() {
  const tasks = useTasks()
  const facts = useFacts()
  const providers = useProviders()
  return useMemo(
    () => [
      ...new Set([...(providers.data ?? []).flatMap((p) => p.areas), ...[...(tasks.data ?? []), ...(facts.data ?? [])].map((x) => x.area)].filter(Boolean)),
    ],
    [tasks.data, facts.data, providers.data],
  )
}

export function useOutputs() {
  return useQuery({ queryKey: keys.outputs, queryFn: async ({ signal }) => (await api.listOutputs(signal)).outputs })
}

export function useCreateOutput() {
  const client = useQueryClient()
  return useMutation({ mutationFn: api.createOutput, onSettled: refresh(client, keys.outputs) })
}

export function useUpdateOutput() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: T.UpdateOutputRequest }) => api.updateOutput(id, body),
    ...optimistic<{ id: number; body: T.UpdateOutputRequest }, Output[]>(keys.outputs, (old, v) => old.map((o) => (o.id === v.id ? { ...o, ...v.body } : o)))(
      client,
    ),
  })
}

export function useDeleteOutput() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api.deleteOutput(id),
    ...optimistic<number, Output[]>(keys.outputs, (old, id) => old.filter((o) => o.id !== id))(client),
  })
}

export function useSendOutput() {
  const client = useQueryClient()
  return useMutation({ mutationFn: (id: number) => api.sendOutput(id), onSettled: refresh(client, keys.outputs) })
}

export function useAccessTokens() {
  return useQuery({ queryKey: keys.accessTokens, queryFn: async ({ signal }) => (await api.listAccessTokens(signal)).tokens })
}

export function useCreateAccessToken() {
  const client = useQueryClient()
  return useMutation({ mutationFn: api.createAccessToken, onSettled: refresh(client, keys.accessTokens) })
}

export function useRevokeAccessToken() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api.revokeAccessToken(id),
    ...optimistic<number, T.AccessToken[]>(keys.accessTokens, (old, id) => old.filter((t) => t.id !== id))(client),
  })
}

// useOutputLink polls until the owner presses Start in the bot chat.
export function useOutputLink(id: number) {
  return useQuery({
    queryKey: keys.outputLink(id),
    queryFn: ({ signal }) => api.outputLink(id, signal),
    staleTime: 0,
    gcTime: 0,
    refetchInterval: (q) => (q.state.data?.status === 'pending' ? 2000 : false),
  })
}

// usePromptDefaults are the prompts every agent starts from; they only change with a new version of Fidus.
export function usePromptDefaults() {
  return useQuery({ queryKey: ['prompt-defaults'], queryFn: ({ signal }) => api.promptDefaults(signal), staleTime: Infinity })
}

// A turn runs on the server, so while one does the list and its conversation are read again until it ends.
const WORKING_POLL_MS = 2000

export function useConversations() {
  return useQuery({
    queryKey: keys.conversations,
    queryFn: async ({ signal }) => (await api.listConversations(signal)).conversations,
    refetchInterval: (q) => (q.state.data?.some((c) => c.working_since) ? WORKING_POLL_MS : false),
  })
}

// useConversation polls while the agent answers a turn this page is not streaming.
export function useConversation(id: number | null, poll = false) {
  return useQuery({
    queryKey: keys.conversation(id ?? 0),
    queryFn: ({ signal }) => api.conversation(id!, signal),
    enabled: id != null,
    refetchInterval: (q) => (poll && q.state.data?.conversation.working_since ? WORKING_POLL_MS : false),
  })
}

export function useSettleConversation() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, settled }: { id: number; settled: boolean }) => api.settleConversation(id, settled),
    onSettled: (_d, _e, v) => refresh(client, keys.conversations, keys.conversation(v.id))(),
  })
}

export function useSeenConversation() {
  const client = useQueryClient()
  return useMutation({ mutationFn: (id: number) => api.seenConversation(id), onSettled: refresh(client, keys.conversations) })
}

export function useCreateConversation() {
  const client = useQueryClient()
  return useMutation({ mutationFn: (providerID: number) => api.createConversation(providerID), onSettled: refresh(client, keys.conversations) })
}

export function useRenameConversation() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, title }: { id: number; title: string }) => api.renameConversation(id, title),
    onSettled: (_d, _e, v) => refresh(client, keys.conversations, keys.conversation(v.id))(),
  })
}

export function useDeleteConversation() {
  const client = useQueryClient()
  return useMutation({ mutationFn: (id: number) => api.deleteConversation(id), onSettled: refresh(client, keys.conversations) })
}

// useSendChat streams a turn: each kept message lands in the cache as it comes, and onEvent sees the rest (the reply
// being written, what the agent reads).
export function useSendChat() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, text, images, onEvent }: { id: number; text: string; images?: string[]; onEvent: (e: StreamEvent) => void }) =>
      api.streamChat(
        id,
        text,
        (e) => {
          if (e.type === 'message')
            client.setQueryData<T.ConversationDetail>(
              keys.conversation(id),
              (old) => old && (old.messages.some((m) => m.id === e.message.id) ? old : { ...old, messages: [...old.messages, e.message] }),
            )
          onEvent(e)
        },
        images,
      ),
    // The turn shows as working at once, here and in the list, without waiting for the server to be read again.
    onMutate: ({ id }) => markWorking(client, id, new Date().toISOString()),
    onSettled: (_d, _e, v) => {
      markWorking(client, v.id, undefined)
      return refresh(client, keys.conversations, keys.conversationContext(v.id))()
    },
  })
}

function markWorking(client: ReturnType<typeof useQueryClient>, id: number, since: string | undefined) {
  const mark = (c: Conversation) => (c.id === id ? { ...c, working_since: since, settled: since ? false : c.settled } : c)
  client.setQueryData<Conversation[]>(keys.conversations, (old) => old?.map(mark))
  client.setQueryData<T.ConversationDetail>(keys.conversation(id), (old) => old && { ...old, conversation: mark(old.conversation) })
}

export function useConversationContext(id: number) {
  return useQuery({ queryKey: keys.conversationContext(id), queryFn: ({ signal }) => api.conversationContext(id, signal) })
}

// useSettleChatAction applies or dismisses what an agent proposed; an applied one changes tasks or memory.
export function useSettleChatAction() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, action, apply }: { id: number; action: number; apply: boolean }) => api.settleChatAction(id, action, apply),
    onSuccess: (done, v) =>
      client.setQueryData<T.ConversationDetail>(
        keys.conversation(v.id),
        (old) => old && { ...old, messages: old.messages.map((m) => ({ ...m, actions: m.actions?.map((a) => (a.id === done.id ? done : a)) })) },
      ),
    onSettled: (_d, _e, v) => refresh(client, keys.tasks, keys.facts, keys.conversationContext(v.id), ...sideEffects)(),
  })
}

// useExplainDiscard tells the agent why the owner discarded a proposal, which it keeps in mind from the next read.
export function useExplainDiscard() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: T.ExplainDiscardRequest }) => api.explainDiscard(id, body),
    onSettled: () => client.invalidateQueries({ queryKey: ['discards'] }),
  })
}

export function useDiscards(agent: number) {
  return useQuery({ queryKey: keys.discards(agent), queryFn: ({ signal }) => api.listDiscards(agent, signal).then((r) => r.discards) })
}

export function useForgetDiscard(agent: number) {
  const client = useQueryClient()
  return useMutation({ mutationFn: (id: number) => api.forgetDiscard(id), onSettled: refresh(client, keys.discards(agent)) })
}

export function useReviewSettings() {
  return useQuery({ queryKey: keys.reviewSettings, queryFn: ({ signal }) => api.reviewSettings(signal) })
}

export function useSetReviewSettings() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (body: T.ReviewSettings) => api.setReviewSettings(body),
    onSuccess: (saved) => client.setQueryData(keys.reviewSettings, saved),
  })
}

// every asks again while something is expected to change on its own.
export function useIntegrations({ every = false }: { every?: number | false } = {}) {
  return useQuery({ queryKey: keys.integrations, queryFn: ({ signal }) => api.listIntegrations(signal), refetchInterval: every })
}

// putIntegration shows an answer in the list before it is read again. Only the integration goes in, never a secret.
function putIntegration(client: ReturnType<typeof useQueryClient>, next: T.Integration) {
  client.setQueryData<T.IntegrationList>(keys.integrations, (old) => {
    if (!old) return old
    const known = old.integrations.some((i) => i.id === next.id)
    return { ...old, integrations: known ? old.integrations.map((i) => (i.id === next.id ? next : i)) : [...old.integrations, next] }
  })
}

// Not awaited, so that a dialog waiting for the answer does not also wait for the list.
const staleIntegrations = (client: ReturnType<typeof useQueryClient>) => () => void client.invalidateQueries({ queryKey: keys.integrations })

const integrationAnswer = (client: ReturnType<typeof useQueryClient>) => ({
  onSuccess: (next: T.Integration) => putIntegration(client, next),
  onSettled: staleIntegrations(client),
})

// The answer with a key's secret is dropped as soon as whoever asked for it is gone.
const secretAnswer = (client: ReturnType<typeof useQueryClient>) => ({
  gcTime: 0,
  // Waiting for the network would send it later, with a code that has run out.
  networkMode: 'always' as const,
  onSuccess: (r: T.IntegrationSecret) => putIntegration(client, r.integration),
  onSettled: staleIntegrations(client),
})

export function useCreateIntegration() {
  const client = useQueryClient()
  return useMutation({ mutationFn: api.createIntegration, ...secretAnswer(client) })
}

export function useDeleteIntegration() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api.deleteIntegration(id),
    ...optimistic<number, T.IntegrationList>(keys.integrations, (old, id) => ({ ...old, integrations: old.integrations.filter((i) => i.id !== id) }))(client),
  })
}

export function usePauseIntegration() {
  const client = useQueryClient()
  // Only this integration's pause is changed and put back, so one refusal does not undo another row's change.
  const set = (id: number, pause: Pick<T.Integration, 'paused' | 'pause_reason'>) =>
    client.setQueryData<T.IntegrationList>(
      keys.integrations,
      (old) => old && { ...old, integrations: old.integrations.map((i) => (i.id === id ? { ...i, ...pause } : i)) },
    )
  return useMutation({
    mutationFn: ({ id, paused }: { id: number; paused: boolean }) => api.pauseIntegration(id, paused),
    onMutate: async ({ id, paused }) => {
      await client.cancelQueries({ queryKey: keys.integrations })
      const before = client.getQueryData<T.IntegrationList>(keys.integrations)?.integrations.find((i) => i.id === id)
      set(id, { paused, pause_reason: '' })
      return { before }
    },
    onSuccess: (next) => putIntegration(client, next),
    onError: (_e, { id }, ctx) => {
      if (ctx?.before) set(id, { paused: ctx.before.paused, pause_reason: ctx.before.pause_reason })
    },
    onSettled: staleIntegrations(client),
  })
}

export function usePauseAll() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (paused: boolean) => api.pauseIntegrations({ paused }),
    ...optimistic<boolean, T.IntegrationList>(keys.integrations, (old, paused) => ({ ...old, paused }))(client),
  })
}

export function useSetIntegrationLimits() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: T.SetLimitsRequest }) => api.setIntegrationLimits(id, body),
    ...integrationAnswer(client),
  })
}

export function useSetGrant() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, source, body }: { id: number; source: number; body: T.GrantRequest }) => api.setIntegrationGrant(id, source, body),
    ...integrationAnswer(client),
  })
}

export function useRemoveGrant() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, source }: { id: number; source: number }) => api.removeIntegrationGrant(id, source),
    ...integrationAnswer(client),
  })
}

export function useIssueKey() {
  const client = useQueryClient()
  return useMutation({ mutationFn: ({ id, body }: { id: number; body: T.IssueKeyRequest }) => api.issueIntegrationKey(id, body), ...secretAnswer(client) })
}

export function useRevokeKeys() {
  const client = useQueryClient()
  return useMutation({ mutationFn: (id: number) => api.revokeIntegrationKeys(id), ...integrationAnswer(client) })
}

export function useDecideChange() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, approve, body }: { id: number; approve: boolean; body: T.DecideChangeRequest }) => api.decideIntegrationChange(id, approve, body),
    ...integrationAnswer(client),
  })
}

export function useSetBot() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: T.SetBotRequest }) => api.setIntegrationBot(id, body),
    // The token goes with the request: it is neither kept here nor sent later.
    gcTime: 0,
    networkMode: 'always',
    // The link to press Start with decides who is "me", so only the integration goes into the list.
    onSuccess: ({ start: _start, ...next }) => putIntegration(client, next),
    onSettled: staleIntegrations(client),
  })
}

export function useStartBot() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: T.BotStartRequest }) => api.startIntegrationBot(id, body),
    gcTime: 0,
    networkMode: 'always',
    onSettled: staleIntegrations(client),
  })
}

export function useRemoveBot() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api.removeIntegrationBot(id),
    ...optimistic<number, T.IntegrationList>(keys.integrations, (old, id) => ({
      ...old,
      integrations: old.integrations.map((i) => (i.id === id ? { ...i, bot: null, grants: i.grants.filter((g) => g.source_id !== i.bot?.source_id) } : i)),
    }))(client),
  })
}

export function useIntegrationLog(id: number | null) {
  return useQuery({
    queryKey: keys.integrationLog(id ?? 0),
    queryFn: async ({ signal }) => (await api.integrationLog(id!, signal)).entries,
    enabled: id !== null,
  })
}

// What waits for the owner: read often while they look at the Integrations page (watching), and once a minute
// otherwise, also in a hidden tab. While integrations are off nothing can wait, so it is not asked again.
export function useApprovals({ watching = false } = {}) {
  const off = useIntegrations().data?.enabled === false
  return useQuery({
    queryKey: keys.approvals,
    queryFn: async ({ signal }) => (await api.listApprovals(signal)).approvals,
    refetchInterval: off ? false : watching ? 10_000 : 60_000,
    refetchIntervalInBackground: !watching,
  })
}

export function useDecideApproval() {
  const client = useQueryClient()
  const drop = (id: number) => client.setQueryData<T.Approval[]>(keys.approvals, (old) => old?.filter((a) => a.id !== id))
  return useMutation({
    // Waiting for the network would send the answer later, when the owner no longer means it.
    networkMode: 'always',
    // Answers whether a refusal left the integration paused, as a third one in a row does.
    mutationFn: async ({ id, approve, integrationId }: { id: number; approve: boolean; integrationId: number }) => {
      await api.decideApproval(id, approve)
      if (approve) return false
      const list = await api.listIntegrations().catch(() => undefined)
      return !!list?.integrations.find((i) => i.id === integrationId)?.paused
    },
    // A read on its way would bring the request back.
    onMutate: () => client.cancelQueries({ queryKey: keys.approvals }),
    onSuccess: (_d, v) => void drop(v.id),
    // Decided, expired, gone or no longer allowed: it waits no more.
    onError: (e, v) => {
      if (e instanceof ApiError && [403, 404, 409].includes(e.status)) drop(v.id)
    },
    // A third refusal pauses the integration, and a decision adds to its log.
    onSettled: staleIntegrations(client),
  })
}
