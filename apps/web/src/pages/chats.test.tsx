import { fireEvent, screen, within } from '@testing-library/react'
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
  enabled: true,
  provider_id: 1,
  sync_minutes: null,
  instructions: '',
  filter_mode: 'allow',
  selected_chats: 0,
  status: 'connected',
  account: '+5491100000000',
  last_error: '',
  ...stamp,
}

async function openChats(source: Source, chats: () => unknown[], sync: { syncing?: boolean; progress?: number } = {}) {
  const calls = mockApi({
    'GET /api/sources': { sources: [source] },
    'GET /api/providers': { providers: [] },
    'GET /api/sources/2/chats': () => Response.json({ chats: chats(), ...sync }),
  })
  renderAt('/sources', '/sources', <SourcesPage />)
  await userEvent.click(await screen.findByRole('button', { name: 'Only 0' }))
  return { calls, dialog: await screen.findByRole('dialog', { name: 'Choose chats' }) }
}

describe('Choosing chats', () => {
  it('says the chats are on their way right after linking and shows them when they arrive', async () => {
    let list: unknown[] = []
    const { calls, dialog } = await openChats(whatsapp, () => list)
    expect(await within(dialog).findByRole('status')).toHaveTextContent(/Reading your chats from WhatsApp/)
    list = [{ ref: 'ana@s.whatsapp.net', name: 'Ana', kind: 'person', selected: false }]
    expect(await within(dialog).findByText('Ana', undefined, { timeout: 4000 })).toBeInTheDocument()
    expect(calls.filter((c) => c.path === '/api/sources/2/chats').length).toBeGreaterThan(1)
  })

  it('asks to connect a source that is not linked', async () => {
    const { dialog } = await openChats({ ...whatsapp, status: 'disconnected' }, () => [])
    expect(await within(dialog).findByText('No chats yet')).toBeInTheDocument()
    expect(within(dialog).queryByRole('status')).not.toBeInTheDocument()
  })

  it('shows each chat picture and falls back to its initial', async () => {
    const { dialog } = await openChats(whatsapp, () => [
      { ref: 'ana@s.whatsapp.net', name: 'Ana', kind: 'person', selected: false },
      { ref: '120363@newsletter', name: 'Uni news', kind: 'channel', selected: false },
    ])
    const picture = await within(dialog).findByRole('img', { name: 'Ana' })
    expect(picture).toHaveAttribute('src', '/api/sources/2/chats/picture?ref=ana%40s.whatsapp.net')
    fireEvent.error(picture)
    expect(within(dialog).queryByRole('img', { name: 'Ana' })).not.toBeInTheDocument()
    expect(within(dialog).getByText('A')).toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Channels' }))
    expect(within(dialog).getByText('Uni news')).toBeInTheDocument()
    expect(within(dialog).queryByText('Ana')).not.toBeInTheDocument()
  })
})

describe('Switching what a source reads', () => {
  it('keeps the search, order and type filter', async () => {
    const { dialog } = await openChats(whatsapp, () => [{ ref: 'ana@s.whatsapp.net', name: 'Ana', kind: 'person', selected: false }])
    await within(dialog).findByText('Ana')
    await userEvent.type(within(dialog).getByRole('searchbox', { name: 'Search chats' }), 'an')
    await userEvent.click(within(dialog).getByRole('button', { name: 'A–Z' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'People' }))
    await userEvent.click(within(dialog).getByRole('radio', { name: /^All ?Every/ }))
    expect(within(dialog).queryByRole('searchbox')).not.toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('radio', { name: /^Only these/ }))
    expect(within(dialog).getByRole('searchbox', { name: 'Search chats' })).toHaveValue('an')
    expect(within(dialog).getByRole('button', { name: 'A–Z' })).toHaveAttribute('aria-pressed', 'true')
    expect(within(dialog).getByRole('button', { name: 'People' })).toHaveAttribute('aria-pressed', 'true')
  })
})

describe('Chat order and sync', () => {
  const chats = [
    { ref: 'a', name: 'Zoe', kind: 'person', selected: false, last_message_at: '2026-12-12T10:00:00Z' },
    { ref: 'b', name: 'Ana', kind: 'person', selected: false, last_message_at: '2026-12-01T10:00:00Z' },
    { ref: 'c', name: 'Bruno', kind: 'person', selected: false },
    { ref: 'd', name: 'Carla', kind: 'person', selected: false, last_message_at: '2026-12-11T10:00:00Z' },
  ]
  const names = (dialog: HTMLElement) =>
    within(within(dialog).getByRole('list', { name: 'Chats' }))
      .getAllByRole('checkbox')
      .map((box) => box.closest('label')!.textContent!.match(/Zoe|Ana|Bruno|Carla/)![0])

  it('shows the most recent chats first and can sort by name', async () => {
    const { dialog } = await openChats(whatsapp, () => chats)
    await within(dialog).findByText('Zoe')
    expect(names(dialog)).toEqual(['Zoe', 'Carla', 'Ana', 'Bruno'])
    await userEvent.click(within(dialog).getByRole('button', { name: 'A–Z' }))
    expect(names(dialog)).toEqual(['Ana', 'Bruno', 'Carla', 'Zoe'])
    await userEvent.click(within(dialog).getByRole('button', { name: 'Recent' }))
    expect(names(dialog)).toEqual(['Zoe', 'Carla', 'Ana', 'Bruno'])
  })

  it('says the chats are still syncing, with how far along', async () => {
    const { dialog } = await openChats(whatsapp, () => chats, { syncing: true, progress: 40 })
    expect(await within(dialog).findByRole('status')).toHaveTextContent(/Syncing chats from WhatsApp.*40%/)
    expect(within(dialog).getByText('Zoe')).toBeInTheDocument()
  })
})

describe('Chat list details', () => {
  it('explains why recent order looks alphabetical while no chat has activity yet', async () => {
    const { dialog } = await openChats(whatsapp, () => [
      { ref: 'a', name: 'Ana', kind: 'person', selected: false },
      { ref: 'b', name: 'Bruno', kind: 'person', selected: false },
    ])
    expect(await within(dialog).findByText(/No chat has recent activity yet/)).toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('button', { name: 'A–Z' }))
    expect(within(dialog).queryByText(/No chat has recent activity yet/)).not.toBeInTheDocument()
  })

  it('shows a placeholder until each picture loads', async () => {
    const { dialog } = await openChats(whatsapp, () => [{ ref: 'ana@s.whatsapp.net', name: 'Ana', kind: 'person', selected: false }])
    const picture = await within(dialog).findByRole('img', { name: 'Ana' })
    const avatar = picture.parentElement!
    expect(avatar).toHaveAttribute('aria-busy', 'true')
    fireEvent.load(picture)
    expect(avatar).toHaveAttribute('aria-busy', 'false')
  })
})

describe('Choosing what a work source reads', () => {
  it('calls Jira projects by their name, not chats', async () => {
    const jira: Source = { ...whatsapp, id: 2, name: 'Jira', kind: 'jira', filter_mode: 'all', account: 'Owner' }
    const calls = mockApi({
      'GET /api/sources': { sources: [jira] },
      'GET /api/providers': { providers: [] },
      'GET /api/sources/2/chats': { chats: [{ ref: 'OPS', name: 'Operations', kind: 'group', selected: false }] },
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'All projects' }))
    const dialog = await screen.findByRole('dialog', { name: 'Choose projects' })
    expect(within(dialog).getByText('Which projects does Fidus read?')).toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('radio', { name: /Only these/ }))
    const list = await within(dialog).findByRole('list', { name: 'Projects' })
    expect(within(list).getByText('Operations')).toBeInTheDocument()
    expect(within(list).queryByText('Group')).not.toBeInTheDocument()
    expect(within(dialog).getByRole('searchbox', { name: 'Search projects' })).toBeInTheDocument()
    expect(within(dialog).queryByRole('combobox', { name: 'Chat type' })).not.toBeInTheDocument()
    expect(within(dialog).queryByText(/chat/i)).not.toBeInTheDocument()
    expect(calls.length).toBeGreaterThan(0)
  })
})
