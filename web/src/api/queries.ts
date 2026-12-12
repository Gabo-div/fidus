import { useMutation, useQuery, useQueryClient, type QueryKey } from '@tanstack/react-query'
import { useMemo } from 'react'
import { api, ApiError, type Fact, type Provider, type Source, type Task } from './client'
import type * as T from './types/api'

export const keys = {
  me: ['me'] as const,
  tasks: ['tasks'] as const,
  task: (id: number) => ['tasks', id] as const,
  facts: ['facts'] as const,
  providers: ['providers'] as const,
  sources: ['sources'] as const,
  chats: (id: number) => ['sources', id, 'chats'] as const,
  activity: ['activity'] as const,
  stats: (days: number) => ['stats', days] as const,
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

const refresh = (client: ReturnType<typeof useQueryClient>, ...ks: QueryKey[]) => () =>
  Promise.all(ks.map((queryKey) => client.invalidateQueries({ queryKey })))

const sideEffects = [keys.activity, ['stats']]

export function useTasks() {
  return useQuery({ queryKey: keys.tasks, queryFn: async ({ signal }) => (await api.listTasks(signal)).tasks })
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
    ...optimistic<{ id: number; body: T.UpdateFactRequest }, Fact[]>(keys.facts, (old, v) =>
      old.map((f) => (f.id === v.id ? { ...f, ...v.body } : f)),
    )(client),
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
  return useQuery({ queryKey: keys.sources, queryFn: async ({ signal }) => (await api.listSources(signal)).sources })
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
        const next = { ...s, ...v.body } as Source & { clear_provider?: boolean }
        if (v.body.clear_provider) next.provider_id = null
        delete next.clear_provider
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

export function useSourceChats(id: number | null) {
  return useQuery({
    queryKey: keys.chats(id ?? 0),
    queryFn: async ({ signal }) => (await api.sourceChats(id!, signal)).chats,
    enabled: id !== null,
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

export function useDisconnectSource() {
  const client = useQueryClient()
  return useMutation({ mutationFn: (id: number) => api.disconnectSource(id), onSettled: refresh(client, keys.sources) })
}

export function useSyncSource() {
  const client = useQueryClient()
  return useMutation({ mutationFn: (id: number) => api.syncSource(id), onSettled: refresh(client, keys.sources, keys.tasks, keys.facts, ...sideEffects) })
}

export function useActivity(limit = 8) {
  return useQuery({ queryKey: [...keys.activity, limit], queryFn: async ({ signal }) => (await api.activity(limit, signal)).activity })
}

export function useStats(days: number) {
  return useQuery({ queryKey: keys.stats(days), queryFn: ({ signal }) => api.stats(days, signal), placeholderData: (prev) => prev })
}

// useAreas gathers every area already used by tasks, facts and sources so they can be reused.
export function useAreas() {
  const tasks = useTasks()
  const facts = useFacts()
  const sources = useSources()
  return useMemo(
    () => [...new Set([...(tasks.data ?? []), ...(facts.data ?? []), ...(sources.data ?? [])].map((x) => x.area).filter(Boolean))],
    [tasks.data, facts.data, sources.data],
  )
}
