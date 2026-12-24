import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Source } from '@/api/client'
import type { Integration } from '@/api/types/api'
import { PRESETS } from '@/lib/integrations'
import { mockApi, renderAt, stamp } from '@/test/render'
import IntegrationsPage from './IntegrationsPage'

afterEach(() => vi.unstubAllGlobals())

const work: Source = {
  id: 2,
  name: 'Work',
  kind: 'whatsapp',
  enabled: true,
  provider_id: 1,
  sync_minutes: null,
  instructions: '',
  filter_mode: 'all',
  selected_chats: 0,
  status: 'connected',
  account: '+5491100000000',
  last_error: '',
  ...stamp,
}

const helper: Integration = {
  id: 1,
  name: 'Report helper',
  manifest: { description: 'Sends reports', commands: [{ name: '!report', help: '' }], capabilities: ['events.commands', 'send.reply'] },
  paused: false,
  pause_reason: '',
  limits: { per_minute: 20, per_day: 500, per_chat_minute: 10, new_chats_per_hour: 5 },
  grants: [
    {
      source_id: 2,
      all_chats: false,
      chats: ['a'],
      capabilities: ['events.commands', 'send.reply'],
      commands_from: 'owner',
      people: [],
      ask_first: true,
    },
  ],
  keys: [],
  created_at: stamp.created_at,
}

const team: Integration = {
  ...helper,
  id: 3,
  name: 'Team assistant',
  // It asks for all it was granted; what a manifest does not ask for counts for nothing.
  manifest: { ...helper.manifest, capabilities: PRESETS[2].capabilities },
  pending: helper.manifest,
  paused: true,
  pause_reason: 'too many failed sends',
  grants: [{ ...helper.grants[0], all_chats: true, chats: [], capabilities: PRESETS[2].capabilities }],
  last_seen_at: new Date().toISOString(),
}

function routes(integrations: Integration[], extra: Record<string, unknown> = {}) {
  return {
    'GET /api/integrations': { enabled: true, paused: false, integrations },
    'GET /api/sources': { sources: [work], default_sync_minutes: 15 },
    ...extra,
  }
}

const open = () => renderAt('/integrations', '/integrations', <IntegrationsPage />)

describe('IntegrationsPage', () => {
  it('lists integrations with what each one may do', async () => {
    mockApi(routes([helper, team]))
    open()
    const first = await screen.findByRole('listitem', { name: 'Report helper' })
    expect(await within(first).findByText('Work · 1 chat · answers my commands')).toBeInTheDocument()
    expect(within(first).getByText('Last seen never')).toBeInTheDocument()
    expect(within(first).queryByText('Paused')).not.toBeInTheDocument()
    expect(within(first).queryByText('Asks for changes')).not.toBeInTheDocument()
    expect(within(first).queryByText('Full access')).not.toBeInTheDocument()

    const second = screen.getByRole('listitem', { name: 'Team assistant' })
    expect(within(second).getByText(/^Work · every chat ·/)).toBeInTheDocument()
    expect(within(second).getByText('Paused')).toBeInTheDocument()
    expect(within(second).getByText('too many failed sends')).toBeInTheDocument()
    expect(within(second).getByText('Asks for changes')).toBeInTheDocument()
    expect(within(second).getByText('Full access')).toBeInTheDocument()
    expect(within(second).getByText('Last seen just now')).toBeInTheDocument()
  })

  it('explains what an integration is while there is none', async () => {
    mockApi(routes([]))
    open()
    expect(await screen.findByText('No integrations yet')).toBeInTheDocument()
    expect(screen.getByText(/A program that you run/)).toBeInTheDocument()
    expect(screen.getByText(/docs\/integrations\.md/)).toBeInTheDocument()
  })

  it('says how to turn integrations on', async () => {
    mockApi(routes([], { 'GET /api/integrations': { enabled: false, paused: false, integrations: [] } }))
    open()
    expect(await screen.findByText('Integrations are off')).toBeInTheDocument()
    expect(screen.getByText(/ASSISTANT_INTEGRATIONS=true/)).toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it.each([
    {
      what: 'one integration',
      press: 'Pause Report helper',
      then: 'Resume Report helper',
      request: { method: 'POST', path: '/api/integrations/1/pause' },
      error: 'Could not pause the integration.',
    },
    {
      what: 'all of them',
      press: 'Pause all',
      then: 'Resume all',
      request: { method: 'PUT', path: '/api/settings/integrations', body: { paused: true } },
      error: 'Could not pause the integrations.',
    },
  ])('pauses $what at once and rolls back when the server refuses', async ({ press, then, request, error }) => {
    let lists = 0
    let refuse = () => {}
    const calls = mockApi(
      routes([helper], {
        // Only the first read answers, so what shows after the refusal comes from the rollback.
        'GET /api/integrations': () => (lists++ ? new Promise<Response>(() => {}) : Response.json({ enabled: true, paused: false, integrations: [helper] })),
        [`${request.method} ${request.path}`]: () =>
          new Promise<Response>((resolve) => {
            refuse = () => resolve(Response.json({ error: 'boom' }, { status: 500 }))
          }),
      }),
    )
    open()
    await userEvent.click(await screen.findByRole('button', { name: press }))
    // It keeps the focus while the request runs, and pressing it again does nothing.
    const button = await screen.findByRole('button', { name: then })
    expect(button).toBeEnabled()
    expect(button).toHaveFocus()
    await userEvent.click(button)
    expect(calls.filter((c) => c.method !== 'GET')).toEqual([expect.objectContaining(request)])
    refuse()
    expect(await screen.findByText(error)).toBeInTheDocument()
    expect(await screen.findByRole('button', { name: press })).toBeInTheDocument()
  })

  it('rolls back only the integration that was refused', async () => {
    const other = { ...helper, id: 4, name: 'Other' }
    let lists = 0
    let refuse = () => {}
    mockApi(
      routes([], {
        'GET /api/integrations': () =>
          lists++ ? new Promise<Response>(() => {}) : Response.json({ enabled: true, paused: false, integrations: [helper, other] }),
        'POST /api/integrations/1/pause': () =>
          new Promise<Response>((resolve) => {
            refuse = () => resolve(Response.json({ error: 'boom' }, { status: 500 }))
          }),
        'POST /api/integrations/4/pause': () => new Promise<Response>(() => {}),
      }),
    )
    open()
    await userEvent.click(await screen.findByRole('button', { name: 'Pause Report helper' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Pause Other' }))
    await screen.findByRole('button', { name: 'Resume Other' })
    refuse()
    expect(await screen.findByRole('button', { name: 'Pause Report helper' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Resume Other' })).toBeInTheDocument()
  })

  it('deletes an integration only after asking', async () => {
    let list = [helper, team]
    const calls = mockApi(
      routes(list, {
        'GET /api/integrations': () => Response.json({ enabled: true, paused: false, integrations: list }),
        'DELETE /api/integrations/1': () => {
          list = [team]
          return new Response(null, { status: 204 })
        },
      }),
    )
    open()
    await userEvent.click(await screen.findByRole('button', { name: 'Delete Report helper' }))
    const confirm = await screen.findByRole('dialog', { name: 'Delete Report helper?' })
    expect(calls.some((c) => c.method === 'DELETE')).toBe(false)
    await userEvent.click(within(confirm).getByRole('button', { name: 'Delete integration' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'DELETE', path: '/api/integrations/1' }))
    await waitFor(() => expect(screen.queryByRole('listitem', { name: 'Report helper' })).not.toBeInTheDocument())
  })
})
