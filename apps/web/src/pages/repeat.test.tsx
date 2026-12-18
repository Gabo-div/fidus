import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Task } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import BoardPage from './BoardPage'

afterEach(() => vi.unstubAllGlobals())

const base: Task = { id: 7, title: 'Pay rent', notes: '', area: '', status: 'todo', priority: '', position: 1, source_id: null, ...stamp }

describe('Repeating tasks', () => {
  it('sets a task to repeat from its details and marks its card', async () => {
    const user = userEvent.setup()
    const dated = { ...base, due: '2027-01-01T13:00:00Z' }
    const calls = mockApi({
      'GET /api/tasks': { tasks: [dated, { ...base, id: 8, title: 'Gym', due: '2027-01-02T13:00:00Z', repeat: 'weekly' }] },
      'GET /api/sources': { sources: [] },
      'GET /api/tasks/7': { task: dated, context: [], updates: [] },
      'PATCH /api/tasks/7': { ...dated, repeat: 'monthly' },
    })
    renderAt('/board', '/board', <BoardPage />)
    const gym = await screen.findByRole('article', { name: 'Gym' })
    expect(within(gym).getByLabelText('Repeats every week')).toBeInTheDocument()
    const rent = screen.getByRole('article', { name: 'Pay rent' })
    expect(within(rent).queryByLabelText(/Repeats/)).not.toBeInTheDocument()

    await user.click(within(rent).getByRole('button', { name: 'Pay rent' }))
    const sheet = await screen.findByRole('dialog', { name: 'Pay rent' })
    await user.click(await within(sheet).findByRole('combobox', { name: 'Repeat' }))
    await user.click(screen.getByRole('option', { name: 'Every month' }))
    await user.click(within(sheet).getByRole('button', { name: 'Save' }))
    await vi.waitFor(() => expect(calls.find((c) => c.method === 'PATCH')?.body).toMatchObject({ repeat: 'monthly' }))
  })

  it('cannot repeat a task without a date', async () => {
    const user = userEvent.setup()
    const calls = mockApi({
      'GET /api/tasks': { tasks: [base] },
      'GET /api/sources': { sources: [] },
      'GET /api/tasks/7': { task: { ...base, repeat: 'weekly', due: '2027-01-01T13:00:00Z' }, context: [], updates: [] },
      'PATCH /api/tasks/7': base,
    })
    renderAt('/board', '/board', <BoardPage />)
    await user.click(within(await screen.findByRole('article', { name: 'Pay rent' })).getByRole('button', { name: 'Pay rent' }))
    const sheet = await screen.findByRole('dialog', { name: 'Pay rent' })
    await user.clear(await within(sheet).findByLabelText('Due'))
    expect(within(sheet).getByRole('combobox', { name: 'Repeat' })).toBeDisabled()
    await user.click(within(sheet).getByRole('button', { name: 'Save' }))
    await vi.waitFor(() => expect(calls.find((c) => c.method === 'PATCH')?.body).toMatchObject({ clear_due: true, repeat: 'none' }))
  })
})
