import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Fact, Provider, Task } from '@/api/client'
import type { Mode } from '@/api/types/modes'
import { mockApi, renderAt, stamp } from '@/test/render'
import BoardPage from './BoardPage'
import MemoryPage from './MemoryPage'
import ModesPage from './ModesPage'
import SourcesPage from './SourcesPage'

afterEach(() => vi.unstubAllGlobals())

const task = (over: Partial<Task>): Task => ({
  id: 1,
  title: 'Tarea',
  notes: '',
  status: 'todo',
  area: '',
  priority: '',
  position: 1,
  source_id: null,
  ...stamp,
  ...over,
})

describe('Probably done', () => {
  const rent = task({ id: 5, title: 'Pagar alquiler', status: 'likely_done' })
  const routes = { 'GET /api/tasks': { tasks: [rent] }, 'GET /api/sources': { sources: [] } }

  it('has its own column and the owner closes the task', async () => {
    const calls = mockApi({ ...routes, 'POST /api/tasks/5/move': { ...rent, status: 'done' } })
    renderAt('/board', '/board', <BoardPage />)
    const column = await screen.findByRole('region', { name: 'Probably done' })
    const card = within(column).getByRole('article', { name: 'Pagar alquiler' })
    await userEvent.click(within(card).getByRole('button', { name: /Done/ }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/tasks/5/move', body: { status: 'done' } }))
  })

  it('puts the task back when it is not finished', async () => {
    const calls = mockApi({ ...routes, 'POST /api/tasks/5/reopen': { ...rent, status: 'waiting' } })
    renderAt('/board', '/board', <BoardPage />)
    const card = await screen.findByRole('article', { name: 'Pagar alquiler' })
    await userEvent.click(within(card).getByRole('button', { name: /Not yet/ }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/tasks/5/reopen' }))
  })

  it('shows what the agents read about the task', async () => {
    mockApi({
      ...routes,
      'GET /api/tasks/5': {
        task: rent,
        context: [],
        updates: [
          {
            id: 3,
            at: '2026-12-11T13:14:00Z',
            kind: 'task_updated',
            subject: 'Pagar alquiler',
            detail: 'The landlord confirmed the payment',
            task_id: 5,
            fact_id: null,
            source_id: null,
          },
        ],
      },
    })
    renderAt('/board?task=5', '/board', <BoardPage />)
    const dialog = await screen.findByRole('dialog', { name: 'Pagar alquiler' })
    const updates = await within(dialog).findByRole('region', { name: 'Updates' })
    expect(within(updates).getByText('The landlord confirmed the payment')).toBeInTheDocument()
  })
})

describe('MemoryPage merges', () => {
  it('shows which facts a merge replaces', async () => {
    const facts: Fact[] = [
      { id: 1, text: 'Estoy en el grupo 1', area: 'uni', status: 'confirmed', source: '', source_id: null, replaces: [], ...stamp },
      { id: 2, text: 'El grupo 1 se reúne los martes', area: 'uni', status: 'confirmed', source: '', source_id: null, replaces: [], ...stamp },
      {
        id: 3,
        text: 'Estoy en el grupo 1, que se reúne los martes',
        area: 'uni',
        status: 'proposed',
        source: 'Merged from 2 facts',
        source_id: null,
        replaces: [1, 2],
        ...stamp,
      },
    ]
    mockApi({ 'GET /api/memory': { facts }, 'GET /api/sources': { sources: [] } })
    renderAt('/memory', '/memory', <MemoryPage />)
    const merge = await screen.findByRole('listitem', { name: 'Estoy en el grupo 1, que se reúne los martes' })
    expect(within(merge).getByText('Replaces 2 facts')).toBeInTheDocument()
    expect(within(merge).getByText('El grupo 1 se reúne los martes')).toBeInTheDocument()
  })
})

describe('ModesPage', () => {
  const claude: Provider = {
    id: 1,
    name: 'Claude',
    kind: 'claude_code',
    base_url: 'http://claude:8080',
    model: 'haiku',
    has_api_key: false,
    areas: [],
    ...stamp,
  }
  const support: Mode = { id: 1, name: 'Support rotation', instructions: 'HPC tickets come first.', active: false, provider_id: 1, ...stamp }

  it('switches a mode on', async () => {
    const calls = mockApi({
      'GET /api/modes': { modes: [support] },
      'GET /api/providers': { providers: [claude] },
      'PATCH /api/modes/1': { ...support, active: true },
    })
    renderAt('/modes', '/modes', <ModesPage />)
    const row = await screen.findByRole('listitem', { name: 'Support rotation' })
    expect(within(row).getByText('Only Claude')).toBeInTheDocument()
    await userEvent.click(within(row).getByRole('switch', { name: 'Support rotation on' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', path: '/api/modes/1', body: { active: true } }))
  })

  it('adds a mode for every agent', async () => {
    const calls = mockApi({
      'GET /api/modes': { modes: [] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/modes': { ...support, id: 2, name: 'Exams', provider_id: null },
    })
    renderAt('/modes', '/modes', <ModesPage />)
    await userEvent.click((await screen.findAllByRole('button', { name: 'Add mode' }))[0])
    const dialog = await screen.findByRole('dialog', { name: 'New mode' })
    await userEvent.type(within(dialog).getByLabelText('Name'), 'Exams')
    await userEvent.type(within(dialog).getByLabelText('What Fidus should know'), 'University comes first this week.')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(calls).toContainEqual(
        expect.objectContaining({ method: 'POST', path: '/api/modes', body: { name: 'Exams', instructions: 'University comes first this week.' } }),
      ),
    )
  })
})

describe('Channels', () => {
  it('lists Telegram channels as chats a source can read', async () => {
    const telegram = {
      id: 3,
      name: 'Telegram',
      kind: 'telegram' as const,
      enabled: true,
      provider_id: 1,
      area: '',
      sync_minutes: null,
      instructions: '',
      filter_mode: 'allow' as const,
      selected_chats: 0,
      status: 'connected' as const,
      account: '',
      last_error: '',
      ...stamp,
    }
    mockApi({
      'GET /api/sources': { sources: [telegram] },
      'GET /api/providers': { providers: [] },
      'GET /api/sources/3/chats': {
        chats: [
          { ref: 'channel:40', name: 'Uni news', kind: 'channel', selected: false },
          { ref: 'user:1', name: 'Ana', kind: 'person', selected: false },
        ],
      },
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Only 0' }))
    const dialog = await screen.findByRole('dialog', { name: 'Choose chats' })
    await userEvent.click(await within(dialog).findByRole('button', { name: 'Channels' }))
    const list = within(dialog).getByRole('list', { name: 'Chats' })
    expect(within(list).getByText('Uni news')).toBeInTheDocument()
    expect(within(list).getByText('Channel')).toBeInTheDocument()
    expect(within(list).queryByText('Ana')).not.toBeInTheDocument()
  })
})
