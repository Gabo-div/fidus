import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Source, Task } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import BoardPage from './BoardPage'

afterEach(() => vi.unstubAllGlobals())

const gmail: Source = {
  id: 1,
  name: 'Work mail',
  kind: 'gmail',
  enabled: true,
  provider_id: null,
  sync_minutes: null,
  instructions: '',
  filter_mode: 'all',
  selected_chats: 0,
  status: 'connected',
  account: '',
  last_error: '',
  ...stamp,
}
const task = (over: Partial<Task>): Task => ({
  id: 1,
  title: 'Task',
  notes: '',
  area: '',
  status: 'todo',
  priority: '',
  position: 1,
  source_id: null,
  ...stamp,
  ...over,
})
const tasks = [
  task({ id: 1, title: 'Ship the release', area: 'Work', priority: 'low', position: 1, source_id: 1, created_at: '2026-12-01T10:00:00Z' }),
  task({ id: 2, title: 'Pay rent', area: 'Personal', priority: 'high', position: 2, due: '2026-12-20T10:00:00Z', created_at: '2026-12-03T10:00:00Z' }),
  task({
    id: 3,
    title: 'Read chapter 3',
    area: 'University',
    priority: 'medium',
    position: 3,
    due: '2026-12-15T10:00:00Z',
    created_at: '2026-12-02T10:00:00Z',
  }),
]

function setup() {
  mockApi({ 'GET /api/tasks': { tasks }, 'GET /api/sources': { sources: [gmail] }, 'GET /api/memory': { facts: [] }, 'GET /api/providers': { providers: [] } })
  renderAt('/board', '/board', <BoardPage />)
}

const todo = () =>
  within(screen.getByRole('region', { name: 'To do' }))
    .getAllByRole('article')
    .map((a) => a.getAttribute('aria-label'))

async function pick(filter: string, option: RegExp) {
  await userEvent.click(screen.getByRole('button', { name: new RegExp(`^${filter}`) }))
  await userEvent.click(await screen.findByRole('checkbox', { name: option }))
  await userEvent.keyboard('{Escape}')
}

describe('Board filters', () => {
  it('are always in view and narrow the board by area, priority and source', async () => {
    setup()
    await screen.findByRole('article', { name: 'Pay rent' })

    await pick('Area', /Personal/)
    expect(todo()).toEqual(['Pay rent'])
    expect(screen.getByRole('button', { name: /^Area: Personal/ })).toBeInTheDocument()
    await pick('Area', /University/)
    expect(todo()).toEqual(['Pay rent', 'Read chapter 3'])
    await userEvent.click(screen.getByRole('button', { name: 'Clear filters' }))
    expect(todo()).toHaveLength(3)

    await pick('Priority', /High/)
    expect(todo()).toEqual(['Pay rent'])
    await userEvent.click(screen.getByRole('button', { name: 'Clear filters' }))

    await pick('Source', /Work mail/)
    expect(todo()).toEqual(['Ship the release'])
    await pick('Source', /Added by hand/)
    expect(todo()).toHaveLength(3)
  })

  it('sorts each column, and only the manual order can be dragged', async () => {
    setup()
    await screen.findByRole('article', { name: 'Pay rent' })
    expect(todo()).toEqual(['Ship the release', 'Pay rent', 'Read chapter 3'])

    const sort = screen.getByRole('combobox', { name: 'Sort' })
    await userEvent.click(sort)
    await userEvent.click(screen.getByRole('option', { name: 'Priority' }))
    expect(todo()).toEqual(['Pay rent', 'Read chapter 3', 'Ship the release'])
    expect(screen.getByText(/switch to Manual to drag/)).toBeInTheDocument()

    await userEvent.click(sort)
    await userEvent.click(screen.getByRole('option', { name: 'Due date' }))
    expect(todo()).toEqual(['Read chapter 3', 'Pay rent', 'Ship the release'])

    await userEvent.click(sort)
    await userEvent.click(screen.getByRole('option', { name: 'Newest' }))
    expect(todo()).toEqual(['Pay rent', 'Read chapter 3', 'Ship the release'])

    await userEvent.click(sort)
    await userEvent.click(screen.getByRole('option', { name: 'Manual' }))
    await waitFor(() => expect(screen.queryByText(/switch to Manual to drag/)).not.toBeInTheDocument())
  })
})

describe('Board filters for missing values', () => {
  it('keep only the tasks with no area or no priority', async () => {
    mockApi({
      'GET /api/tasks': { tasks: [...tasks, task({ id: 4, title: 'Call mom', position: 4 })] },
      'GET /api/sources': { sources: [gmail] },
      'GET /api/memory': { facts: [] },
      'GET /api/providers': { providers: [] },
    })
    renderAt('/board', '/board', <BoardPage />)
    await screen.findByRole('article', { name: 'Call mom' })

    await pick('Area', /No area/)
    expect(todo()).toEqual(['Call mom'])
    await userEvent.click(screen.getByRole('button', { name: 'Clear filters' }))

    await pick('Priority', /No priority/)
    expect(todo()).toEqual(['Call mom'])
  })
})
