import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Source } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import SourcesPage from './SourcesPage'

afterEach(() => vi.unstubAllGlobals())

const whatsapp: Source = {
  id: 2,
  name: 'WhatsApp',
  kind: 'whatsapp',
  enabled: false,
  provider_id: null,
  area: '',
  sync_minutes: null,
  instructions: '',
  filter_mode: 'all',
  selected_chats: 0,
  status: 'connected',
  account: '',
  last_error: '',
  ...stamp,
}

function setup() {
  let current = whatsapp
  return mockApi({
    'GET /api/sources': () => Response.json({ sources: [current] }),
    'GET /api/providers': { providers: [] },
    'PATCH /api/sources/2': (body: unknown) => {
      current = { ...current, ...(body as Partial<Source>) }
      return Response.json(current)
    },
  })
}

describe('Renaming a source', () => {
  it('saves the new name with Enter', async () => {
    const calls = setup()
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Rename WhatsApp' }))
    const field = screen.getByRole('textbox', { name: 'Name of WhatsApp' })
    expect(field).toHaveFocus()
    await userEvent.clear(field)
    await userEvent.type(field, 'Personal WhatsApp{Enter}')
    expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', path: '/api/sources/2', body: { name: 'Personal WhatsApp' } }))
    expect(await screen.findByRole('listitem', { name: 'Personal WhatsApp' })).toBeInTheDocument()
  })

  it('cancels with Escape and never saves an empty or unchanged name', async () => {
    const calls = setup()
    renderAt('/sources', '/sources', <SourcesPage />)
    const row = await screen.findByRole('listitem', { name: 'WhatsApp' })
    await userEvent.click(within(row).getByRole('button', { name: 'Rename WhatsApp' }))
    await userEvent.type(screen.getByRole('textbox', { name: 'Name of WhatsApp' }), ' 2{Escape}')
    expect(screen.queryByRole('textbox', { name: 'Name of WhatsApp' })).not.toBeInTheDocument()
    await userEvent.click(within(row).getByRole('button', { name: 'Rename WhatsApp' }))
    await userEvent.clear(screen.getByRole('textbox', { name: 'Name of WhatsApp' }))
    await userEvent.keyboard('{Enter}')
    await userEvent.click(within(row).getByRole('button', { name: 'Rename WhatsApp' }))
    await userEvent.keyboard('{Enter}')
    expect(calls.filter((c) => c.method === 'PATCH')).toHaveLength(0)
  })
})
