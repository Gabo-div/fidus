import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Task } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import BoardPage from './BoardPage'

afterEach(() => vi.unstubAllGlobals())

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
  task({ id: 1, title: 'Pay rent', status: 'todo', position: 1 }),
  task({ id: 2, title: 'Write the report', status: 'doing', position: 4 }),
  task({ id: 3, title: 'Call the bank', status: 'review', position: 1 }),
  task({ id: 4, title: 'Send the invoice', status: 'likely_done', position: 1 }),
]

function setup(routes: Record<string, unknown> = {}) {
  const calls = mockApi({
    'GET /api/tasks': { tasks },
    'GET /api/sources': { sources: [] },
    'GET /api/memory': { facts: [] },
    'GET /api/providers': { providers: [] },
    ...routes,
  })
  renderAt('/board', '/board', <BoardPage />)
  return calls
}

const card = async (title: string) => screen.findByRole('article', { name: title })
const items = (menu: HTMLElement) =>
  within(menu)
    .getAllByRole('menuitem')
    .map((i) => i.textContent)

describe('task context menu', () => {
  it('opens on right click with the moves a task can make', async () => {
    setup()
    fireEvent.contextMenu(await card('Pay rent'), { clientX: 40, clientY: 60 })
    const menu = screen.getByRole('menu', { name: 'Pay rent' })
    expect(items(menu)).toEqual(expect.arrayContaining(['Open', 'Move to In progress', 'Move to Waiting', 'Move to Done']))
    expect(items(menu)).not.toContain('Move to To do')
    expect(items(menu).some((i) => i?.includes('To review'))).toBe(false)
    expect(items(menu).some((i) => i?.includes('Probably done'))).toBe(false)
    expect(within(menu).getAllByRole('menuitem')[0]).toHaveFocus()
  })

  it('moves the task to the top of the column it picks', async () => {
    let list = tasks
    const moved = task({ id: 1, title: 'Pay rent', status: 'doing', position: 3 })
    const calls = setup({
      'GET /api/tasks': () => Response.json({ tasks: list }),
      'POST /api/tasks/1/move': () => {
        list = tasks.map((t) => (t.id === 1 ? moved : t))
        return Response.json(moved)
      },
    })
    fireEvent.contextMenu(await card('Pay rent'))
    await userEvent.click(screen.getByRole('menuitem', { name: 'Move to In progress' }))
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
    await waitFor(() => expect(calls.find((c) => c.path === '/api/tasks/1/move')?.body).toEqual({ status: 'doing' }))
    await waitFor(() => expect(within(screen.getByRole('region', { name: 'In progress' })).getAllByRole('article')[0]).toHaveAccessibleName('Pay rent'))
  })

  it('offers accept and dismiss for a suggestion instead of moves', async () => {
    const calls = setup({ 'POST /api/tasks/3/accept': task({ id: 3, title: 'Call the bank', status: 'todo' }) })
    fireEvent.contextMenu(await card('Call the bank'))
    const menu = screen.getByRole('menu', { name: 'Call the bank' })
    expect(items(menu)).toEqual(expect.arrayContaining(['Accept', 'Dismiss']))
    expect(items(menu).some((i) => i?.startsWith('Move to'))).toBe(false)
    await userEvent.click(within(menu).getByRole('menuitem', { name: 'Accept' }))
    await waitFor(() => expect(calls.some((c) => c.method === 'POST' && c.path === '/api/tasks/3/accept')).toBe(true))
  })

  it('settles a task the agent thinks is done', async () => {
    setup()
    fireEvent.contextMenu(await card('Send the invoice'))
    expect(items(screen.getByRole('menu', { name: 'Send the invoice' }))).toEqual(expect.arrayContaining(['Mark as done', 'Not done yet']))
  })

  it('snoozes the task from the menu', async () => {
    const calls = setup({ 'PUT /api/tasks/2/snooze': task({ id: 2, title: 'Write the report', status: 'doing' }) })
    fireEvent.contextMenu(await card('Write the report'))
    await userEvent.click(screen.getByRole('menuitem', { name: /^Snooze: Tomorrow/ }))
    await waitFor(() => expect(calls.find((c) => c.path === '/api/tasks/2/snooze')?.body).toEqual({ until: expect.any(String) }))
  })

  it('moves through the items with the arrow keys and closes on Escape', async () => {
    setup()
    const target = await card('Pay rent')
    fireEvent.contextMenu(target)
    const menu = screen.getByRole('menu')
    const all = within(menu).getAllByRole('menuitem')
    await userEvent.keyboard('{ArrowDown}')
    expect(all[1]).toHaveFocus()
    await userEvent.keyboard('{ArrowUp}{ArrowUp}')
    expect(all.at(-1)).toHaveFocus()
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
    expect(within(target).getByRole('button', { name: 'Pay rent' })).toHaveFocus()
  })

  it('closes when you click elsewhere', async () => {
    setup()
    fireEvent.contextMenu(await card('Pay rent'))
    await userEvent.click(screen.getByRole('heading', { name: 'Board' }))
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
  })

  it('opens the task from the menu', async () => {
    setup()
    fireEvent.contextMenu(await card('Pay rent'))
    await userEvent.click(screen.getByRole('menuitem', { name: 'Open' }))
    expect(await screen.findByRole('dialog')).toBeInTheDocument()
  })
})
