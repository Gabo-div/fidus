import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import type { Task } from '@/api/client'
import { ToastProvider } from '@/components/ui/Toast'
import { mockApi, stamp } from '@/test/render'
import { AppShell } from './AppShell'

const task = (id: number, title: string, status: Task['status']): Task =>
  ({ id, title, status, area: '', due_at: null, position: id, source_id: 1, ...stamp }) as unknown as Task

function Where() {
  const l = useLocation()
  return <p data-testid="where">{l.pathname + l.search}</p>
}

let shown: { title: string; options?: NotificationOptions }[] = []
function stubNotifications(permission: NotificationPermission) {
  shown = []
  class FakeNotification {
    static permission = permission
    static requestPermission = vi.fn(async () => {
      FakeNotification.permission = 'granted'
      return 'granted' as NotificationPermission
    })
    onclick: (() => void) | null = null
    constructor(title: string, options?: NotificationOptions) {
      shown.push({ title, options })
    }
  }
  vi.stubGlobal('Notification', FakeNotification)
  return FakeNotification
}

function hidden(value: boolean) {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => value })
}

function open(tasks: Task[]) {
  mockApi({
    'GET /api/me': { username: 'owner' },
    'GET /api/tasks': { tasks },
    'GET /api/facts': { facts: [] },
    'GET /api/health': { checks: [], errors: 0 },
  })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  render(
    <QueryClientProvider client={client}>
      <ToastProvider>
        <MemoryRouter initialEntries={['/']}>
          <Routes>
            <Route element={<AppShell />}>
              <Route path="/" element={<Where />} />
              <Route path="/board" element={<Where />} />
            </Route>
          </Routes>
        </MemoryRouter>
      </ToastProvider>
    </QueryClientProvider>,
  )
  return client
}

// React Query tells observers on the next tick, so each step waits for it to land.
const tick = () => act(() => new Promise((r) => setTimeout(r, 20)))
async function arrive(client: QueryClient, tasks: Task[]) {
  await tick()
  act(() => client.setQueryData(['tasks'], tasks))
  await tick()
}

beforeEach(() => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener: () => {}, removeEventListener: () => {} }))
  hidden(false)
  document.title = 'Fidus'
})
afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

describe('Alerts while the app stays open', () => {
  it('keeps reading tasks every minute, also in a background tab', async () => {
    stubNotifications('default')
    const client = open([])
    await screen.findByTestId('where')
    await vi.waitFor(() => expect(client.getQueryCache().find({ queryKey: ['tasks'] })).toBeDefined())
    const options = client.getQueryCache().find({ queryKey: ['tasks'] })!.options as { refetchInterval?: number; refetchIntervalInBackground?: boolean }
    expect(options.refetchInterval).toBe(60_000)
    expect(options.refetchIntervalInBackground).toBe(true)
  })

  it('counts what waits for the owner in the tab title', async () => {
    stubNotifications('default')
    const client = open([task(1, 'Revisar', 'review'), task(2, 'Pagado?', 'likely_done'), task(3, 'Mío', 'todo')])
    await vi.waitFor(() => expect(document.title).toBe('(2) Fidus'))
    await arrive(client, [task(3, 'Mío', 'todo')])
    expect(document.title).toBe('Fidus')
  })

  it('tells about a task an agent proposed after the page opened, and opens it', async () => {
    stubNotifications('default')
    const client = open([task(1, 'Ya estaba', 'review')])
    await vi.waitFor(() => expect(document.title).toBe('(1) Fidus'))
    expect(screen.queryByText(/New task to review/)).not.toBeInTheDocument()
    await arrive(client, [task(1, 'Ya estaba', 'review'), task(2, 'Llamar al contador', 'review'), task(3, 'Hecho a mano', 'todo')])
    expect(await screen.findByText('New task to review: Llamar al contador')).toBeInTheDocument()
    expect(screen.queryByText(/Hecho a mano/)).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Open' }))
    expect(screen.getByTestId('where')).toHaveTextContent('/board?task=2')
  })

  it('sums several at once and says when an agent thinks one is done', async () => {
    stubNotifications('default')
    const client = open([task(1, 'Pagar', 'todo')])
    await screen.findByTestId('where')
    await vi.waitFor(() => expect(client.getQueryData(['tasks'])).toBeDefined())
    await arrive(client, [task(1, 'Pagar', 'likely_done'), task(2, 'A', 'review'), task(3, 'B', 'review')])
    expect(await screen.findByText('2 new tasks to review')).toBeInTheDocument()
    expect(await screen.findByText('Probably done: Pagar')).toBeInTheDocument()
  })

  it('tells about a new date an agent proposed and counts it as waiting', async () => {
    stubNotifications('default')
    const client = open([task(1, 'Entregar informe', 'todo')])
    await vi.waitFor(() => expect(client.getQueryData(['tasks'])).toBeDefined())
    await arrive(client, [{ ...task(1, 'Entregar informe', 'todo'), proposed_due: '2026-12-23T17:00:00Z' } as Task])
    expect(await screen.findByText('New date proposed: Entregar informe')).toBeInTheDocument()
    expect(document.title).toBe('(1) Fidus')
  })

  it('sends a desktop notification only when the owner turned them on and the tab is hidden', async () => {
    const N = stubNotifications('default')
    const client = open([])
    await vi.waitFor(() => expect(client.getQueryData(['tasks'])).toBeDefined())
    const turnOn = await screen.findByRole('button', { name: 'Turn on desktop alerts' })
    await arrive(client, [task(1, 'Visible', 'review')])
    hidden(true)
    await arrive(client, [task(1, 'Visible', 'review'), task(2, 'Not allowed yet', 'review')])
    expect(shown).toHaveLength(0)

    await userEvent.click(turnOn)
    expect(N.requestPermission).toHaveBeenCalled()
    expect(screen.queryByRole('button', { name: 'Turn on desktop alerts' })).not.toBeInTheDocument()
    await arrive(client, [task(1, 'Visible', 'review'), task(2, 'Not allowed yet', 'review'), task(3, 'Llamar al contador', 'review')])
    expect(shown).toEqual([{ title: 'Fidus', options: expect.objectContaining({ body: 'New task to review: Llamar al contador', tag: 'fidus-tasks' }) }])

    hidden(false)
    await arrive(client, [
      task(1, 'Visible', 'review'),
      task(2, 'Not allowed yet', 'review'),
      task(3, 'Llamar al contador', 'review'),
      task(4, 'Seen in the tab', 'review'),
    ])
    expect(shown).toHaveLength(1)
  })

  it('offers nothing where the browser has no notifications', async () => {
    vi.stubGlobal('Notification', undefined)
    open([])
    await screen.findByTestId('where')
    expect(screen.queryByRole('button', { name: 'Turn on desktop alerts' })).not.toBeInTheDocument()
  })
})
