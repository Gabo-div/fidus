import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Provider, Source, Task } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import BoardPage from './BoardPage'
import FlowPage from './FlowPage'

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
const agent: Provider = { id: 4, name: 'Work', kind: 'openai', base_url: 'https://api.example.com/v1', model: 'm', has_api_key: true, areas: [], ...stamp }
const base = { notes: '', area: '', priority: '', position: 1, source_id: 1, ...stamp }

describe('Skipping review for sure tasks', () => {
  it('is set from the Review card in Flow', async () => {
    let auto: number | null = null
    const calls = mockApi({
      'GET /api/sources': { sources: [slack] },
      'GET /api/providers': { providers: [agent] },
      'GET /api/stats': { days: [], sources: [] },
      'GET /api/settings/review': () => Response.json({ auto_accept: auto }),
      'PUT /api/settings/review': (body: unknown) => {
        auto = (body as { auto_accept: number | null }).auto_accept
        return Response.json({ auto_accept: auto })
      },
    })
    renderAt('/flow', '/flow', <FlowPage />)
    const card = await screen.findByRole('button', { name: /Review/ })
    expect(within(card).getByText('Nothing changes without you')).toBeInTheDocument()
    await userEvent.click(card)

    const panel = screen.getByRole('complementary', { name: 'Review' })
    const toggle = await within(panel).findByRole('switch', { name: 'Send sure tasks straight to To do' })
    expect(toggle).toHaveAttribute('aria-checked', 'false')
    await userEvent.click(toggle)
    const slider = within(panel).getByRole('slider', { name: 'Minimum confidence' })
    expect(slider).toHaveValue('85')
    fireEvent.change(slider, { target: { value: '90' } })
    expect(within(panel).getByText('90%')).toBeInTheDocument()
    expect(within(panel).getByText(/anyone who writes to you/i)).toBeInTheDocument()
    await userEvent.click(within(panel).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'PUT', path: '/api/settings/review', body: { auto_accept: 90 } })))
    expect(await within(card).findByText('To do from 90% sure')).toBeInTheDocument()

    await userEvent.click(within(panel).getByRole('switch', { name: 'Send sure tasks straight to To do' }))
    await userEvent.click(within(panel).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'PUT', path: '/api/settings/review', body: { auto_accept: null } })))
  })

  it('marks tasks that skipped review and lets the owner dismiss them', async () => {
    let list: Task[] = [
      { ...base, id: 1, title: 'Send the report', status: 'todo', confidence: 92, auto_accepted: true },
      { ...base, id: 2, title: 'Maybe call Ana', status: 'review', confidence: 64 },
    ]
    const calls = mockApi({
      'GET /api/tasks': () => Response.json({ tasks: list }),
      'GET /api/sources': { sources: [slack] },
      'POST /api/tasks/1/discard': () => {
        list = list.filter((t) => t.id !== 1)
        return new Response(null, { status: 204 })
      },
    })
    renderAt('/board', '/board', <BoardPage />)
    const auto = await screen.findByRole('article', { name: 'Send the report' })
    expect(within(auto).getByText(/Added automatically · 92% sure/)).toBeInTheDocument()
    const review = screen.getByRole('article', { name: 'Maybe call Ana' })
    expect(within(review).getByText(/suggestion · 64% sure/)).toBeInTheDocument()

    await userEvent.click(within(auto).getByRole('button', { name: /Dismiss/ }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/tasks/1/discard' }))
    await waitFor(() => expect(screen.queryByRole('article', { name: 'Send the report' })).not.toBeInTheDocument())
  })
})
