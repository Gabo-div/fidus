import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Provider, Source, Task } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import AgentsPage from './AgentsPage'
import BoardPage from './BoardPage'

afterEach(() => vi.unstubAllGlobals())

const slack: Source = {
  id: 1,
  name: 'Work Slack',
  kind: 'slack',
  enabled: true,
  provider_id: 4,
  sync_minutes: null,
  instructions: '',
  filter_mode: 'all',
  selected_chats: 0,
  status: 'connected',
  account: '',
  last_error: '',
  ...stamp,
}
const promo: Task = { id: 9, title: 'Weekly promo', notes: '', area: '', status: 'review', priority: '', position: 1, source_id: 1, ...stamp }
const agent: Provider = { id: 4, name: 'Work', kind: 'openai', base_url: 'https://api.example.com/v1', model: 'm', has_api_key: true, areas: [], ...stamp }

describe('Learning from discards', () => {
  it('asks why after a dismiss and tells the agent', async () => {
    let list = [promo]
    const calls = mockApi({
      'GET /api/tasks': () => Response.json({ tasks: list }),
      'GET /api/sources': { sources: [slack] },
      'POST /api/tasks/9/discard': () => {
        list = []
        return new Response(null, { status: 204 })
      },
      'PUT /api/tasks/9/discard': () => new Response(null, { status: 204 }),
    })
    renderAt('/board', '/board', <BoardPage />)
    const card = await screen.findByRole('article', { name: 'Weekly promo' })
    await userEvent.click(within(card).getByRole('button', { name: /Dismiss/ }))
    await userEvent.click(await screen.findByRole('button', { name: 'Say why' }))

    const dialog = await screen.findByRole('dialog', { name: 'Why dismiss it?' })
    await userEvent.click(within(dialog).getByRole('radio', { name: 'Not worth a task' }))
    await userEvent.type(within(dialog).getByLabelText('Anything else (optional)'), 'Newsletters are never tasks')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(calls).toContainEqual(
        expect.objectContaining({ method: 'PUT', path: '/api/tasks/9/discard', body: { reason: 'noise', note: 'Newsletters are never tasks' } }),
      ),
    )
    expect(await screen.findByText('The agent will keep it in mind')).toBeInTheDocument()
  })

  it('lists what an agent learned and forgets one', async () => {
    let discards = [
      { id: 7, agent_id: 4, title: 'Weekly promo', reason: 'noise', note: 'Newsletters are never tasks', created_at: stamp.created_at },
      { id: 8, agent_id: 4, title: 'Deploy the API', reason: '', note: '', created_at: stamp.created_at },
    ]
    const calls = mockApi({
      'GET /api/providers': { providers: [agent] },
      'GET /api/sources': { sources: [slack] },
      'GET /api/providers/4/discards': () => Response.json({ discards }),
      'DELETE /api/discards/7': () => {
        discards = discards.filter((d) => d.id !== 7)
        return new Response(null, { status: 204 })
      },
    })
    renderAt('/agents', '/agents', <AgentsPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Edit Work' }))
    const sheet = await screen.findByRole('dialog', { name: 'Work' })
    const learned = await within(sheet).findByRole('region', { name: 'What it learned from your dismissals' })
    expect(within(learned).getByText('Weekly promo')).toBeInTheDocument()
    expect(within(learned).getByText('Not worth a task · Newsletters are never tasks')).toBeInTheDocument()
    expect(within(learned).getByText('Deploy the API')).toBeInTheDocument()

    await userEvent.click(within(learned).getByRole('button', { name: 'Forget Weekly promo' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'DELETE', path: '/api/discards/7' }))
    await waitFor(() => expect(within(learned).queryByText('Weekly promo')).not.toBeInTheDocument())
  })
})
