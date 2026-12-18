import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Task } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import { snoozeOptions } from '@/lib/snooze'
import BoardPage from './BoardPage'

afterEach(() => vi.unstubAllGlobals())

const later = () => new Date(Date.now() + 3 * 86_400_000).toISOString()
const awake: Task = { id: 1, title: 'Call the bank', notes: '', area: '', status: 'todo', priority: '', position: 1, source_id: null, ...stamp }

describe('Snooze', () => {
  it('hides a snoozed task from the board and shows it under Snoozed', async () => {
    const user = userEvent.setup()
    const passed = new Date(Date.now() - 60_000).toISOString()
    mockApi({
      'GET /api/tasks': {
        tasks: [awake, { ...awake, id: 2, title: 'Renew passport', snoozed_until: later() }, { ...awake, id: 3, title: 'Back again', snoozed_until: passed }],
      },
      'GET /api/sources': { sources: [] },
    })
    renderAt('/board', '/board', <BoardPage />)
    expect(await screen.findByRole('article', { name: 'Call the bank' })).toBeInTheDocument()
    expect(screen.getByRole('article', { name: 'Back again' })).toBeInTheDocument()
    expect(screen.queryByRole('article', { name: 'Renew passport' })).not.toBeInTheDocument()

    const tab = screen.getByRole('button', { name: /Snoozed/ })
    expect(tab).toHaveTextContent('1')
    await user.click(tab)
    const card = await screen.findByRole('article', { name: 'Renew passport' })
    expect(within(card).getByText(/^Until /)).toBeInTheDocument()
    expect(screen.queryByRole('article', { name: 'Call the bank' })).not.toBeInTheDocument()
  })

  it('snoozes a task from its details', async () => {
    const user = userEvent.setup()
    const calls = mockApi({
      'GET /api/tasks': { tasks: [awake] },
      'GET /api/sources': { sources: [] },
      'GET /api/tasks/1': { task: awake, context: [], updates: [] },
      'PUT /api/tasks/1/snooze': { ...awake, snoozed_until: later() },
    })
    renderAt('/board?task=1', '/board', <BoardPage />)
    const sheet = await screen.findByRole('dialog', { name: 'Call the bank' })
    await user.click(await within(sheet).findByRole('button', { name: 'Snooze' }))
    await user.click(screen.getByRole('button', { name: /^Tomorrow/ }))
    const body = calls.find((c) => c.method === 'PUT')?.body as { until: string }
    expect(new Date(body.until).getTime()).toBe(
      snoozeOptions(new Date())
        .find((o) => o.label === 'Tomorrow')!
        .at.getTime(),
    )
    expect(await screen.findByText(/^Snoozed until /)).toBeInTheDocument()
  })

  it('wakes a snoozed task early', async () => {
    const user = userEvent.setup()
    const sleeping = { ...awake, snoozed_until: later() }
    const calls = mockApi({
      'GET /api/tasks': { tasks: [sleeping] },
      'GET /api/sources': { sources: [] },
      'GET /api/tasks/1': { task: sleeping, context: [], updates: [] },
      'PUT /api/tasks/1/snooze': awake,
    })
    renderAt('/board?task=1', '/board', <BoardPage />)
    const sheet = await screen.findByRole('dialog', { name: 'Call the bank' })
    expect(await within(sheet).findByText(/^Snoozed until /)).toBeInTheDocument()
    await user.click(within(sheet).getByRole('button', { name: 'Wake now' }))
    await vi.waitFor(() => expect(calls.find((c) => c.method === 'PUT')?.body).toEqual({ until: null }))
  })

  it('offers later today, tomorrow and next week at sensible times', () => {
    const friday = new Date(2026, 11, 18, 10, 30)
    const at = Object.fromEntries(snoozeOptions(friday).map((o) => [o.label, o.at]))
    expect(at['Later today']).toEqual(new Date(2026, 11, 18, 13, 30))
    expect(at['Tomorrow']).toEqual(new Date(2026, 11, 19, 9, 0))
    expect(at['Next week']).toEqual(new Date(2026, 11, 21, 9, 0))
    const night = Object.fromEntries(snoozeOptions(new Date(2026, 11, 18, 22, 0)).map((o) => [o.label, o.at]))
    expect(night['Later today']).toBeUndefined()
  })
})
