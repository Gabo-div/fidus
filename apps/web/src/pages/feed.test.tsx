import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Provider, Source } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import SourcesPage from './SourcesPage'

afterEach(() => vi.unstubAllGlobals())

const feed: Source = {
  id: 8,
  name: 'Billing',
  kind: 'feed',
  enabled: false,
  provider_id: null,
  sync_minutes: null,
  instructions: '',
  filter_mode: 'all',
  selected_chats: 0,
  status: 'disconnected',
  account: '',
  last_error: '',
  ...stamp,
}
const claude: Provider = { id: 1, name: 'Claude', kind: 'claude_code', base_url: 'http://claude:8080', model: 'haiku', has_api_key: false, areas: [], ...stamp }

const probe = {
  status: 200,
  duration_ms: 34.5,
  content_type: 'application/json',
  size: 2048,
  headers: { 'X-Request-Id': 'r-1' },
  body: '{"data":{"items":[]}}',
  clipped: false,
  messages: [
    {
      id: 'inv-1',
      chat: 'billing',
      chat_name: 'Billing',
      from: 'Billing bot',
      subject: 'Invoice #1',
      text: 'Due Friday',
      link: '',
      at: '2026-12-14T10:00:00Z',
    },
  ],
  cursor: 'c2',
  logs: ['got 200'],
  error: '',
}

async function open(routes: Record<string, unknown>) {
  const calls = mockApi({ 'GET /api/sources': { sources: [feed] }, 'GET /api/providers': { providers: [claude] }, ...routes })
  renderAt('/sources', '/sources', <SourcesPage />)
  await userEvent.click(await screen.findByRole('button', { name: 'Connect Billing' }))
  return { calls, dialog: await screen.findByRole('dialog', { name: 'Connect API or feed' }) }
}

async function fill(field: HTMLElement, text: string) {
  await userEvent.clear(field)
  await userEvent.click(field)
  await userEvent.paste(text)
}

describe('A source that reads any request', () => {
  it('sends exactly the request the owner wrote, and warns when it is not a GET', async () => {
    const { calls, dialog } = await open({ 'POST /api/sources/8/connect': { step: 'connected' } })
    expect(within(dialog).queryByText(/may change data/)).not.toBeInTheDocument()
    await fill(within(dialog).getByLabelText('Method'), 'put')
    expect(within(dialog).getByText(/may change data/)).toBeInTheDocument()
    await fill(within(dialog).getByLabelText('Address'), 'https://api.example.com/items?after={{cursor}}')
    await fill(within(dialog).getByLabelText('Headers'), 'Authorization: Bearer abc\nX-Team: ops')
    await fill(within(dialog).getByLabelText('Body'), '{"since":"{{since}}"}')
    await fill(within(dialog).getByLabelText('Script'), 'function transform(r) { return r.json }')
    expect(within(dialog).getByRole('button', { name: 'Connect' })).toBeDisabled()
    expect(within(dialog).getByRole('button', { name: 'Test request' })).toBeDisabled()
    await userEvent.click(within(dialog).getByRole('checkbox', { name: /only reads/ }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Connect' }))
    expect(calls).toContainEqual(
      expect.objectContaining({
        path: '/api/sources/8/connect',
        body: {
          fields: {
            url: 'https://api.example.com/items?after={{cursor}}',
            method: 'PUT',
            headers: 'Authorization: Bearer abc\nX-Team: ops',
            body: '{"since":"{{since}}"}',
            script: 'function transform(r) { return r.json }',
            unsafe: 'allow',
          },
        },
      }),
    )
    expect(await screen.findByText('Billing is connected')).toBeInTheDocument()
  })

  it('sends only what was filled in', async () => {
    const { calls, dialog } = await open({ 'POST /api/sources/8/connect': { step: 'connected' } })
    await fill(within(dialog).getByLabelText('Address'), 'https://status.example.com/rss')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Connect' }))
    expect(calls).toContainEqual(
      expect.objectContaining({ path: '/api/sources/8/connect', body: { fields: { url: 'https://status.example.com/rss', method: 'GET' } } }),
    )
  })

  it('tests the request and shows the time, the answer and what Fidus would read', async () => {
    const { calls, dialog } = await open({ 'POST /api/sources/8/test': probe })
    expect(within(dialog).getByRole('button', { name: 'Test request' })).toBeDisabled()
    await fill(within(dialog).getByLabelText('Address'), 'https://api.example.com/items')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Test request' }))
    const answer = await within(dialog).findByRole('region', { name: 'Test output' })
    expect(within(answer).getByText('200')).toBeInTheDocument()
    expect(within(answer).getByText('34.5 ms')).toBeInTheDocument()
    expect(within(answer).getByText('2.0 KB')).toBeInTheDocument()
    expect(within(answer).getByText('{"data":{"items":[]}}')).toBeInTheDocument()
    const read = within(dialog).getByRole('region', { name: 'Script output' })
    expect(within(read).getByText('Due Friday')).toBeInTheDocument()
    expect(within(read).getByText(/1 message/)).toBeInTheDocument()
    expect(within(read).getByText('c2')).toBeInTheDocument()
    expect(within(read).getByText('got 200')).toBeInTheDocument()
    expect(calls).toContainEqual(
      expect.objectContaining({ method: 'POST', path: '/api/sources/8/test', body: { fields: { url: 'https://api.example.com/items', method: 'GET' } } }),
    )
  })

  it('still shows the answer when reading it failed', async () => {
    const { dialog } = await open({
      'POST /api/sources/8/test': {
        ...probe,
        status: 500,
        body: 'boom',
        messages: [],
        cursor: '',
        logs: [],
        error: 'feed: the address answered 500',
        clipped: true,
      },
    })
    await fill(within(dialog).getByLabelText('Address'), 'https://api.example.com/items')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Test request' }))
    const answer = await within(dialog).findByRole('region', { name: 'Test output' })
    expect(within(answer).getByText('500')).toBeInTheDocument()
    expect(within(answer).getByText('boom')).toBeInTheDocument()
    expect(within(answer).getByText(/only the start is shown/i)).toBeInTheDocument()
    expect(within(dialog).getByRole('region', { name: 'Script output' })).toHaveTextContent('feed: the address answered 500')
  })

  it('shows a request that got no answer next to the request, with nothing to read below', async () => {
    const { dialog } = await open({
      'POST /api/sources/8/test': {
        ...probe,
        status: 0,
        size: 0,
        body: '',
        content_type: '',
        messages: [],
        cursor: '',
        logs: [],
        error: 'feed: connection refused',
      },
    })
    expect(within(dialog).getByRole('region', { name: 'Test output' })).toHaveTextContent(/Press Test request/)
    await fill(within(dialog).getByLabelText('Address'), 'https://api.example.com/items')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Test request' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('feed: connection refused')
    expect(within(dialog).getByRole('region', { name: 'Test output' })).toContainElement(within(dialog).getByRole('alert'))
    expect(within(dialog).queryByRole('region', { name: 'Script output' })).not.toBeInTheDocument()
  })

  it('says why a request could not even be sent', async () => {
    const { dialog } = await open({
      'POST /api/sources/8/test': () => Response.json({ error: 'The method must be one word, like GET or POST' }, { status: 422 }),
    })
    await fill(within(dialog).getByLabelText('Address'), 'https://api.example.com/items')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Test request' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('The method must be one word, like GET or POST')
  })
})
