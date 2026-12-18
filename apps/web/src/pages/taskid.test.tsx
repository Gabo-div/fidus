import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Task } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import BoardPage from './BoardPage'

afterEach(() => vi.unstubAllGlobals())

const task: Task = { id: 42, title: 'Send the report', notes: '', area: '', status: 'todo', priority: '', position: 1, source_id: null, ...stamp }

describe('Task ids', () => {
  it('shows each task id on its card and copies it from the details', async () => {
    const user = userEvent.setup()
    mockApi({
      'GET /api/tasks': { tasks: [task] },
      'GET /api/sources': { sources: [] },
      'GET /api/tasks/42': { task, context: [], updates: [] },
    })
    renderAt('/board', '/board', <BoardPage />)
    const card = await screen.findByRole('article', { name: 'Send the report' })
    expect(within(card).getByText('#42')).toBeInTheDocument()

    await user.click(within(card).getByRole('button', { name: 'Send the report' }))
    const sheet = await screen.findByRole('dialog', { name: 'Send the report' })
    await user.click(await within(sheet).findByRole('button', { name: 'Copy task id 42' }))
    expect(await navigator.clipboard.readText()).toBe('42')
    expect(await screen.findByText('Task id copied')).toBeInTheDocument()
  })
})
