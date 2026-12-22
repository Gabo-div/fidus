import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Provider } from '@/api/client'
import type { AccessToken } from '@/api/types/api'
import { mockApi, renderAt, stamp } from '@/test/render'
import AccessPage from './AccessPage'

afterEach(() => vi.unstubAllGlobals())

const work: Provider = { id: 1, name: 'Work', kind: 'openai', base_url: 'https://api.example.com/v1', model: 'm', has_api_key: true, areas: ['Work'], ...stamp }
const claude: AccessToken = { id: 1, name: 'Claude Code', provider_id: null, created_at: '2026-12-11T12:00:00Z', last_used_at: '2026-12-11T12:00:00Z' }
const editor: AccessToken = { id: 2, name: 'Editor agent', provider_id: 1, created_at: '2026-12-10T12:00:00Z', last_used_at: null }
const address = `${window.location.origin}/mcp`

function routes(tokens: AccessToken[], extra: Record<string, unknown> = {}) {
  return { 'GET /api/access/tokens': { tokens }, 'GET /api/providers': { providers: [work] }, ...extra }
}

describe('AccessPage', () => {
  it('lists tokens with what they see', async () => {
    mockApi(routes([claude, editor]))
    renderAt('/access', '/access', <AccessPage />)
    const first = await screen.findByRole('listitem', { name: 'Claude Code' })
    expect(within(first).getByText('Everything')).toBeInTheDocument()
    const second = screen.getByRole('listitem', { name: 'Editor agent' })
    expect(within(second).getByText('Work (lane)')).toBeInTheDocument()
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

  it('stops at 20 tokens', async () => {
    const many = Array.from({ length: 20 }, (_, i) => ({ ...claude, id: i + 1, name: `Agent ${i + 1}` }))
    mockApi(routes(many))
    renderAt('/access', '/access', <AccessPage />)
    await screen.findByRole('listitem', { name: 'Agent 1' })
    expect(screen.getByRole('button', { name: 'New token' })).toBeDisabled()
    expect(screen.getByText('20 tokens is the limit. Revoke one to add another.')).toBeInTheDocument()
  })
})
