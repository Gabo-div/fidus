import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Provider, Source } from '@/api/client'
import type { AccessToken } from '@/api/types/api'
import { mockApi, renderAt, stamp } from '@/test/render'
import AccessPage from './AccessPage'

afterEach(() => vi.unstubAllGlobals())

const work: Provider = { id: 1, name: 'Work', kind: 'openai', base_url: 'https://api.example.com/v1', model: 'm', has_api_key: true, areas: ['Work'], ...stamp }
const waSource: Source = {
  id: 10,
  name: 'Personal WA',
  kind: 'whatsapp',
  enabled: true,
  status: 'connected',
  provider_id: 1,
  account: 'me',
  last_error: '',
  instructions: '',
  filter_mode: 'all',
  selected_chats: 1,
  archive_days: 30,
  ...stamp,
}
const claude: AccessToken = {
  id: 1,
  name: 'Claude Code',
  provider_id: null,
  allow_whatsapp_send: false,
  allow_telegram_send: false,
  write_chats: [],
  created_at: '2026-12-11T12:00:00Z',
  last_used_at: '2026-12-11T12:00:00Z',
}
const editor: AccessToken = {
  id: 2,
  name: 'Editor agent',
  provider_id: 1,
  allow_whatsapp_send: true,
  allow_telegram_send: false,
  write_chats: [{ source_id: 10, chat_ref: '584141234567@s.whatsapp.net' }],
  created_at: '2026-12-10T12:00:00Z',
  last_used_at: null,
}
const address = `${window.location.origin}/mcp`

function routes(tokens: AccessToken[], extra: Record<string, unknown> = {}) {
  return {
    'GET /api/access/tokens': { tokens },
    'GET /api/providers': { providers: [work] },
    'GET /api/sources': { sources: [waSource], default_sync_minutes: 15 },
    ...extra,
  }
}

describe('AccessPage', () => {
  it('lists tokens with what they see and their permissions', async () => {
    mockApi(routes([claude, editor]))
    renderAt('/access', '/access', <AccessPage />)
    const first = await screen.findByRole('listitem', { name: 'Claude Code' })
    expect(within(first).getByText('Everything')).toBeInTheDocument()
    expect(within(first).getByText('Read-only')).toBeInTheDocument()
    const second = screen.getByRole('listitem', { name: 'Editor agent' })
    expect(within(second).getByText('Work (lane)')).toBeInTheDocument()
    expect(within(second).getByText('WhatsApp send (1)')).toBeInTheDocument()
    expect(within(second).getByText('never')).toBeInTheDocument()
    expect(screen.getByText(address)).toBeInTheDocument()
  })

  it('creates a token and shows its secret once', async () => {
    const created = { token: { ...claude, id: 3, last_used_at: null }, secret: 'fidus_mcp_abc' }
    const calls = mockApi(routes([], { 'POST /api/access/tokens': () => Response.json(created, { status: 201 }) }))
    renderAt('/access', '/access', <AccessPage />)
    await userEvent.click((await screen.findAllByRole('button', { name: 'New token' }))[0])
    const dialog = await screen.findByRole('dialog', { name: 'New token' })
    expect(within(dialog).getByText(/provider receives what it reads/)).toBeInTheDocument()
    await userEvent.type(within(dialog).getByLabelText('Name'), 'Claude Code')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create token' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/access/tokens', body: { name: 'Claude Code', provider_id: null } }))

    const shown = await screen.findByRole('dialog', { name: 'Copy the token now' })
    expect(within(shown).getByLabelText('Token')).toHaveValue('fidus_mcp_abc')
    expect(within(shown).getByLabelText('Claude Code')).toHaveValue(
      `claude mcp add --transport http fidus ${address} --header "Authorization: Bearer fidus_mcp_abc"`,
    )
    expect((within(shown).getByLabelText('Other clients (mcpServers)') as HTMLTextAreaElement).value).toContain('fidus_mcp_abc')
    await userEvent.click(within(shown).getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(document.body.innerHTML).not.toContain('fidus_mcp_abc')
  })

  it('creates a token for one lane', async () => {
    const created = { token: { ...editor, id: 3 }, secret: 'fidus_mcp_lane' }
    const calls = mockApi(routes([], { 'POST /api/access/tokens': () => Response.json(created, { status: 201 }) }))
    renderAt('/access', '/access', <AccessPage />)
    await userEvent.click((await screen.findAllByRole('button', { name: 'New token' }))[0])
    const dialog = await screen.findByRole('dialog', { name: 'New token' })
    await userEvent.type(within(dialog).getByLabelText('Name'), 'Editor agent')
    await userEvent.click(within(dialog).getByRole('combobox', { name: 'Sees' }))
    await userEvent.click(await screen.findByRole('option', { name: 'Work (lane)' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create token' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/access/tokens', body: { name: 'Editor agent', provider_id: 1 } }))
  })

  it('revokes a token after confirming', async () => {
    let tokens = [claude, editor]
    const calls = mockApi({
      'GET /api/access/tokens': () => Response.json({ tokens }),
      'GET /api/providers': { providers: [work] },
      'DELETE /api/access/tokens/1': () => {
        tokens = [editor]
        return new Response(null, { status: 204 })
      },
    })
    renderAt('/access', '/access', <AccessPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Revoke Claude Code' }))
    const confirm = await screen.findByRole('dialog', { name: 'Revoke Claude Code?' })
    await userEvent.click(within(confirm).getByRole('button', { name: 'Revoke token' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'DELETE', path: '/api/access/tokens/1' }))
    await waitFor(() => expect(screen.queryByRole('listitem', { name: 'Claude Code' })).not.toBeInTheDocument())
  })

  it('puts a revoked row back when the server refuses', async () => {
    mockApi(routes([claude, editor], { 'DELETE /api/access/tokens/1': () => Response.json({ error: 'boom' }, { status: 500 }) }))
    renderAt('/access', '/access', <AccessPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Revoke Claude Code' }))
    const confirm = await screen.findByRole('dialog', { name: 'Revoke Claude Code?' })
    await userEvent.click(within(confirm).getByRole('button', { name: 'Revoke token' }))
    expect(await screen.findByText('Could not revoke the token.')).toBeInTheDocument()
    expect(await screen.findByRole('listitem', { name: 'Claude Code' })).toBeInTheDocument()
  })

  it('requires selecting at least one allowlisted chat when WhatsApp send is enabled', async () => {
    const created = { token: { ...editor, id: 4 }, secret: 'fidus_mcp_write' }
    const calls = mockApi(
      routes([], {
        'GET /api/sources/10/chats': {
          chats: [
            { ref: '584141234567@s.whatsapp.net', name: 'Mom', kind: 'person', selected: true },
            { ref: '123@newsletter', name: 'News', kind: 'channel', selected: true },
          ],
          syncing: false,
          progress: 100,
        },
        'POST /api/access/tokens': () => Response.json(created, { status: 201 }),
      }),
    )
    renderAt('/access', '/access', <AccessPage />)
    await userEvent.click((await screen.findAllByRole('button', { name: 'New token' }))[0])
    const dialog = await screen.findByRole('dialog', { name: 'New token' })
    await userEvent.type(within(dialog).getByLabelText('Name'), 'WA Sender')
    await userEvent.click(within(dialog).getByRole('switch', { name: 'Allow sending on WhatsApp' }))

    // Create stays disabled until an allowlisted chat is checked; newsletters are filtered out.
    expect(within(dialog).getByRole('button', { name: 'Create token' })).toBeDisabled()
    expect(await within(dialog).findByText('Mom')).toBeInTheDocument()
    expect(within(dialog).queryByText('News')).not.toBeInTheDocument()

    await userEvent.click(within(dialog).getByRole('checkbox', { name: /Mom/ }))
    const submitBtn = within(dialog).getByRole('button', { name: 'Create token' })
    expect(submitBtn).not.toBeDisabled()
    await userEvent.click(submitBtn)
    expect(calls).toContainEqual(
      expect.objectContaining({
        method: 'POST',
        path: '/api/access/tokens',
        body: {
          name: 'WA Sender',
          provider_id: null,
          allow_whatsapp_send: true,
          allow_telegram_send: false,
          write_chats: [{ source_id: 10, chat_ref: '584141234567@s.whatsapp.net' }],
        },
      }),
    )
  })

  it('picks chats per source with the search, filters and order of the Sources dialog', async () => {
    const tgSource: Source = { ...waSource, id: 11, name: 'Work TG', kind: 'telegram' }
    const calls = mockApi(
      routes([], {
        'GET /api/sources': { sources: [waSource, tgSource], default_sync_minutes: 15 },
        'GET /api/sources/10/chats': {
          chats: [
            { ref: 'mom', name: 'Mom', kind: 'person', selected: true, last_message_at: '2026-12-01T10:00:00Z' },
            { ref: 'fam', name: 'Family', kind: 'group', selected: true, last_message_at: '2026-12-10T10:00:00Z' },
          ],
        },
        'GET /api/sources/11/chats': { chats: [{ ref: 'dev', name: 'Dev team', kind: 'group', selected: true }] },
        'POST /api/access/tokens': () => Response.json({ token: { ...editor, id: 5 }, secret: 'fidus_mcp_both' }, { status: 201 }),
      }),
    )
    renderAt('/access', '/access', <AccessPage />)
    await userEvent.click((await screen.findAllByRole('button', { name: 'New token' }))[0])
    const dialog = await screen.findByRole('dialog', { name: 'New token' })
    await userEvent.type(within(dialog).getByLabelText('Name'), 'Both')
    await userEvent.click(within(dialog).getByRole('switch', { name: 'Allow sending on WhatsApp' }))

    // Nothing starts chosen, even chats the source reads, and the most recent goes first.
    const boxes = await within(dialog).findAllByRole('checkbox')
    expect(boxes.map((b) => b.closest('label')!.textContent)).toEqual([expect.stringContaining('Family'), expect.stringContaining('Mom')])
    boxes.forEach((b) => expect(b).not.toBeChecked())
    await userEvent.click(within(dialog).getByRole('button', { name: 'People' }))
    expect(within(dialog).queryByRole('checkbox', { name: /Family/ })).not.toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('checkbox', { name: /Mom/ }))

    // Enter in the search box only searches; it must not create the token.
    await userEvent.type(within(dialog).getByRole('searchbox', { name: 'Search chats' }), 'mom{Enter}')
    expect(calls.some((c) => c.method === 'POST')).toBe(false)

    await userEvent.click(within(dialog).getByRole('switch', { name: 'Allow sending on Telegram' }))
    expect(within(dialog).getByRole('button', { name: 'Create token' })).toBeDisabled()
    await userEvent.click(await within(dialog).findByRole('checkbox', { name: /Dev team/ }))
    await userEvent.click(within(dialog).getByRole('radio', { name: /Personal WA/ }))
    expect(await within(dialog).findByRole('checkbox', { name: /Mom/ })).toBeChecked()

    await userEvent.click(within(dialog).getByRole('button', { name: 'Create token' }))
    expect(calls.find((c) => c.method === 'POST')?.body).toMatchObject({
      write_chats: [
        { source_id: 10, chat_ref: 'mom' },
        { source_id: 11, chat_ref: 'dev' },
      ],
    })
  })

  it('stops at 20 tokens', async () => {
    const many = Array.from({ length: 20 }, (_, i) => ({ ...claude, id: i + 1, name: `Agent ${i + 1}` }))
    mockApi(routes(many))
    renderAt('/access', '/access', <AccessPage />)
    await screen.findByRole('listitem', { name: 'Agent 1' })
    expect(screen.getByRole('button', { name: 'New token' })).toBeDisabled()
    expect(screen.getByText('20 tokens is the limit. Revoke one to add another.')).toBeInTheDocument()
  })
})
