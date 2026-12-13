import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Provider, Source } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import SourcesPage from './SourcesPage'

afterEach(() => vi.unstubAllGlobals())

const whatsapp: Source = {
  id: 2,
  name: 'WhatsApp',
  kind: 'whatsapp',
  enabled: true,
  provider_id: 1,
  sync_minutes: null,
  instructions: '',
  filter_mode: 'all',
  selected_chats: 0,
  status: 'connected',
  account: '',
  last_error: '',
  ...stamp,
}
const deepseek: Provider = {
  id: 1,
  name: 'DeepSeek',
  kind: 'openai',
  base_url: 'https://openrouter.ai/api/v1',
  model: 'x/y',
  has_api_key: true,
  areas: [],
  ...stamp,
}

function setup() {
  let current = whatsapp
  return mockApi({
    'GET /api/sources': () => Response.json({ sources: [current] }),
    'GET /api/providers': { providers: [deepseek] },
    'GET /api/tasks': { tasks: [] },
    'GET /api/facts': { facts: [] },
    'PATCH /api/sources/2': (body: unknown) => {
      current = { ...current, ...(body as Partial<Source>) }
      return Response.json(current)
    },
  })
}

async function edit() {
  renderAt('/sources', '/sources', <SourcesPage />)
  await userEvent.click(await screen.findByRole('button', { name: 'Edit WhatsApp' }))
  return screen.findByRole('dialog', { name: 'Edit WhatsApp' })
}

describe('Editing a source', () => {
  it('saves only what changed, all at once', async () => {
    const calls = setup()
    const dialog = await edit()
    const name = within(dialog).getByRole('textbox', { name: 'Name' })
    await userEvent.clear(name)
    await userEvent.type(name, 'Personal WhatsApp')
    expect(within(dialog).queryByRole('combobox', { name: 'Area' })).not.toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await vi.waitFor(() =>
      expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', path: '/api/sources/2', body: { name: 'Personal WhatsApp' } })),
    )
    expect(await screen.findByRole('listitem', { name: 'Personal WhatsApp' })).toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('never saves an empty or unchanged form', async () => {
    const calls = setup()
    const dialog = await edit()
    const save = within(dialog).getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()
    await userEvent.clear(within(dialog).getByRole('textbox', { name: 'Name' }))
    expect(save).toBeDisabled()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    expect(calls.filter((c) => c.method === 'PATCH')).toHaveLength(0)
  })

  it('turns the source off when its agent is removed', async () => {
    const calls = setup()
    const dialog = await edit()
    await userEvent.click(within(dialog).getByRole('combobox', { name: 'Agent' }))
    await userEvent.click(screen.getByRole('option', { name: 'No agent' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await vi.waitFor(() =>
      expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', path: '/api/sources/2', body: { clear_provider: true, enabled: false } })),
    )
  })
})
