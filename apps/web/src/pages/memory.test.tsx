import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Fact, Provider, Source } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import MemoryPage from './MemoryPage'

afterEach(() => vi.unstubAllGlobals())

const source = (id: number, name: string, provider_id: number): Source => ({
  id,
  name,
  kind: 'gmail',
  enabled: true,
  provider_id,
  sync_minutes: null,
  instructions: '',
  filter_mode: 'all',
  selected_chats: 0,
  status: 'connected',
  account: '',
  last_error: '',
  ...stamp,
})
const sources = [source(1, 'Hyros Gmail', 1), source(2, 'Personal Gmail', 2)]
const providers: Provider[] = [
  { id: 1, name: 'Claude', kind: 'claude_code', base_url: 'http://claude:8080', model: 'haiku', has_api_key: true, areas: ['Hyros/Ensolvers'], ...stamp },
  {
    id: 2,
    name: 'DeepSeek',
    kind: 'openai',
    base_url: 'https://openrouter.ai/api/v1',
    model: 'x/y',
    has_api_key: true,
    areas: ['Courses', 'University'],
    ...stamp,
  },
]
const fact = (id: number, text: string, area: string, day: number, source_id: number | null = null): Fact => ({
  id,
  text,
  area,
  status: 'confirmed',
  source: '',
  source_id,
  replaces: [],
  created_at: `2026-12-${String(day).padStart(2, '0')}T12:00:00Z`,
  updated_at: `2026-12-${String(day).padStart(2, '0')}T12:00:00Z`,
})
const facts = [
  fact(1, 'Standup is at 10 every day', 'Work', 1),
  fact(2, 'My thesis group meets on Tuesdays', 'University', 3),
  fact(3, 'Laura runs finance at Hyros', 'Hyros/Ensolvers', 2, 1),
  fact(4, 'I study English on Duolingo', 'Courses', 4, 2),
]

function setup() {
  let current = facts
  return mockApi({
    'GET /api/memory': () => Response.json({ facts: current }),
    'GET /api/sources': { sources },
    'GET /api/providers': { providers },
    'GET /api/tasks': { tasks: [] },
    'PATCH /api/memory/1': (body: unknown) => {
      current = current.map((f) => (f.id === 1 ? { ...f, ...(body as Partial<Fact>) } : f))
      return Response.json(current[0])
    },
  })
}

const texts = () =>
  within(screen.getByRole('list', { name: 'Confirmed facts' }))
    .getAllByRole('listitem')
    .map((li) => li.getAttribute('aria-label'))

describe('Editing a fact', () => {
  it('changes its area in a modal that says which agents will see it', async () => {
    const calls = setup()
    renderAt('/memory', '/memory', <MemoryPage />)
    const row = await screen.findByRole('listitem', { name: 'Standup is at 10 every day' })
    await userEvent.click(within(row).getByRole('button', { name: 'Edit the fact' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit fact' })
    expect(within(dialog).getByText('Seen by no agent')).toBeInTheDocument()
    const area = within(dialog).getByRole('combobox', { name: 'Area' })
    await userEvent.clear(area)
    await userEvent.type(area, 'Hyros{Enter}')
    expect(within(dialog).getByText(/Seen by Claude$/)).toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', path: '/api/memory/1', body: { area: 'Hyros/Ensolvers' } })))
    await vi.waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('cannot save an empty or unchanged fact', async () => {
    setup()
    renderAt('/memory', '/memory', <MemoryPage />)
    const row = await screen.findByRole('listitem', { name: 'Standup is at 10 every day' })
    await userEvent.click(within(row).getByRole('button', { name: 'Edit the fact' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit fact' })
    const save = within(dialog).getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()
    await userEvent.clear(within(dialog).getByRole('textbox', { name: 'Fact' }))
    expect(save).toBeDisabled()
  })
})

describe('Finding facts', () => {
  it('sorts newest first by default, and by oldest or area on demand', async () => {
    setup()
    renderAt('/memory', '/memory', <MemoryPage />)
    await screen.findByRole('list', { name: 'Confirmed facts' })
    expect(texts()).toEqual(['I study English on Duolingo', 'My thesis group meets on Tuesdays', 'Laura runs finance at Hyros', 'Standup is at 10 every day'])
    await userEvent.click(screen.getByRole('combobox', { name: 'Sort' }))
    await userEvent.click(screen.getByRole('option', { name: 'Oldest first' }))
    expect(texts()[0]).toBe('Standup is at 10 every day')
    await userEvent.click(screen.getByRole('combobox', { name: 'Sort' }))
    await userEvent.click(screen.getByRole('option', { name: 'Area' }))
    expect(texts()).toEqual(['I study English on Duolingo', 'Laura runs finance at Hyros', 'My thesis group meets on Tuesdays', 'Standup is at 10 every day'])
  })

  it('filters by text, area, source and the agent that sees them', async () => {
    setup()
    renderAt('/memory', '/memory', <MemoryPage />)
    await screen.findByRole('list', { name: 'Confirmed facts' })

    await userEvent.type(screen.getByRole('searchbox', { name: 'Search facts' }), 'hyros')
    expect(texts()).toEqual(['Laura runs finance at Hyros'])
    await userEvent.clear(screen.getByRole('searchbox', { name: 'Search facts' }))

    await userEvent.click(screen.getByRole('combobox', { name: 'Area' }))
    await userEvent.click(screen.getByRole('option', { name: /University/ }))
    expect(texts()).toEqual(['My thesis group meets on Tuesdays'])
    await userEvent.click(screen.getByRole('combobox', { name: 'Area' }))
    await userEvent.click(screen.getByRole('option', { name: /All areas/ }))

    await userEvent.click(screen.getByRole('combobox', { name: 'Source' }))
    await userEvent.click(screen.getByRole('option', { name: /Added by hand/ }))
    expect(texts()).toEqual(['My thesis group meets on Tuesdays', 'Standup is at 10 every day'])
    await userEvent.click(screen.getByRole('combobox', { name: 'Source' }))
    await userEvent.click(screen.getByRole('option', { name: /All sources/ }))

    await userEvent.click(screen.getByRole('combobox', { name: 'Seen by' }))
    await userEvent.click(screen.getByRole('option', { name: /DeepSeek/ }))
    expect(texts()).toEqual(['I study English on Duolingo', 'My thesis group meets on Tuesdays'])
    expect(screen.getByText('2 of 4')).toBeInTheDocument()
  })
})
