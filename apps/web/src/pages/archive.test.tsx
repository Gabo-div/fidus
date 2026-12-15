import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Provider, Source } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import SourcesPage from './SourcesPage'

afterEach(() => vi.unstubAllGlobals())

const claude: Provider = { id: 1, name: 'Claude', kind: 'claude_code', base_url: 'http://claude:8080', model: 'haiku', has_api_key: true, areas: [], ...stamp }
const whatsapp: Source = {
  id: 2,
  name: 'WhatsApp',
  kind: 'whatsapp',
  enabled: true,
  provider_id: 1,
  sync_minutes: null,
  archive_days: 30,
  instructions: '',
  filter_mode: 'all',
  selected_chats: 0,
  status: 'connected',
  account: '',
  last_error: '',
  ...stamp,
}

describe('Keeping messages for the chat', () => {
  it('lets the owner choose how long a source keeps what it reads, or keep nothing', async () => {
    const calls = mockApi({ 'GET /api/sources': { sources: [whatsapp] }, 'GET /api/providers': { providers: [claude] }, 'PATCH /api/sources/2': whatsapp })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Edit WhatsApp' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit WhatsApp' })
    const keep = within(dialog).getByRole('combobox', { name: 'Keep messages for the chat' })
    expect(keep).toHaveTextContent('30 days')
    await userEvent.click(keep)
    await userEvent.click(screen.getByRole('option', { name: 'Keep nothing' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', path: '/api/sources/2', body: { archive_days: 0 } })))
  })
})
