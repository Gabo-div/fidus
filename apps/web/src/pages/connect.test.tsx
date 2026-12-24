import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Provider, Source } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import SourcesPage from './SourcesPage'

afterEach(() => vi.unstubAllGlobals())

const off = (id: number, name: string, kind: Source['kind']): Source => ({
  id,
  name,
  kind,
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
})
const claude: Provider = { id: 1, name: 'Claude', kind: 'claude_code', base_url: 'http://claude:8080', model: 'haiku', has_api_key: false, areas: [], ...stamp }

describe('Sources that sign in with a token', () => {
  it('connects GitHub with a pasted token and confirms it', async () => {
    const github = off(5, 'GitHub work', 'github')
    const calls = mockApi({
      'GET /api/sources': { sources: [github] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/5/connect': { step: 'connected' },
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect GitHub work' }))
    const dialog = await screen.findByRole('dialog', { name: 'Connect GitHub' })
    expect(within(dialog).getByRole('link', { name: /github.com\/settings\/tokens\/new/ })).toHaveAttribute('target', '_blank')
    await userEvent.type(within(dialog).getByLabelText('Token'), 'ghp_secret')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Connect' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/sources/5/connect', body: { fields: { token: 'ghp_secret' } } }))
    expect(await screen.findByText('GitHub work is connected')).toBeInTheDocument()
  })

  it('shows why the service refused what was pasted, and keeps the dialog open', async () => {
    mockApi({
      'GET /api/sources': { sources: [off(5, 'GitHub work', 'github')] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/5/connect': () => Response.json({ error: 'GitHub refused the token' }, { status: 422 }),
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect GitHub work' }))
    const dialog = await screen.findByRole('dialog', { name: 'Connect GitHub' })
    await userEvent.type(within(dialog).getByLabelText('Token'), 'bad')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Connect' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('GitHub refused the token')
  })

  it('asks Jira for its site, email and token', async () => {
    const calls = mockApi({
      'GET /api/sources': { sources: [off(6, 'Jira', 'jira')] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/6/connect': { step: 'connected' },
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect Jira' }))
    const dialog = await screen.findByRole('dialog', { name: 'Connect Jira' })
    await userEvent.type(within(dialog).getByLabelText('Site'), 'https://team.atlassian.net')
    await userEvent.type(within(dialog).getByLabelText('Email'), 'me@example.com')
    await userEvent.type(within(dialog).getByLabelText('API token'), 'tok')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Connect' }))
    expect(calls).toContainEqual(
      expect.objectContaining({
        path: '/api/sources/6/connect',
        body: { fields: { site: 'https://team.atlassian.net', email: 'me@example.com', token: 'tok' } },
      }),
    )
  })

  it('gives Slack the app manifest to copy', async () => {
    mockApi({
      'GET /api/sources': { sources: [off(7, 'Slack', 'slack')] },
      'GET /api/providers': { providers: [claude] },
      'GET /api/sources/7/manifest': { manifest: 'oauth_config:\n  scopes:\n    user:\n      - im:history\n' },
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect Slack' }))
    const dialog = await screen.findByRole('dialog', { name: 'Connect Slack' })
    await waitFor(() => expect((within(dialog).getByLabelText('App manifest') as HTMLTextAreaElement).value).toContain('im:history'))
    expect(within(dialog).getByLabelText('User OAuth Token')).toBeInTheDocument()
  })

  it('takes a Jira address without https://', async () => {
    const calls = mockApi({
      'GET /api/sources': { sources: [off(6, 'Jira', 'jira')] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/6/connect': { step: 'connected' },
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect Jira' }))
    const dialog = await screen.findByRole('dialog', { name: 'Connect Jira' })
    await userEvent.type(within(dialog).getByLabelText('Site'), 'team.atlassian.net')
    await userEvent.type(within(dialog).getByLabelText('Email'), 'me@example.com')
    await userEvent.type(within(dialog).getByLabelText('API token'), 'tok')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Connect' }))
    expect(calls).toContainEqual(
      expect.objectContaining({ path: '/api/sources/6/connect', body: { fields: { site: 'team.atlassian.net', email: 'me@example.com', token: 'tok' } } }),
    )
  })

  it('offers every kind of source when adding one', async () => {
    mockApi({ 'GET /api/sources': { sources: [] }, 'GET /api/providers': { providers: [claude] } })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click((await screen.findAllByRole('button', { name: 'Add source' }))[0])
    const dialog = await screen.findByRole('dialog', { name: 'New source' })
    for (const label of ['Gmail', 'Telegram', 'WhatsApp', 'GitHub', 'Jira', 'Bitbucket', 'Slack', 'Discord']) {
      expect(within(dialog).getByRole('radio', { name: new RegExp(label) })).toBeInTheDocument()
    }
  })

  it.each(['WhatsApp', 'Telegram'])('says who can send from %s while adding it', async (kind) => {
    mockApi({ 'GET /api/sources': { sources: [] }, 'GET /api/providers': { providers: [claude] } })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click((await screen.findAllByRole('button', { name: 'Add source' }))[0])
    const dialog = await screen.findByRole('dialog', { name: 'New source' })
    await userEvent.click(within(dialog).getByRole('radio', { name: new RegExp(kind) }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Continue' }))
    expect(within(dialog).getByText('Fidus and its agents only read; only an integration you create can send, within what you allow.')).toBeInTheDocument()
    expect(dialog).not.toHaveTextContent('never sends')
  })

  it('offers a source that reads any address', async () => {
    mockApi({ 'GET /api/sources': { sources: [] }, 'GET /api/providers': { providers: [claude] } })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click((await screen.findAllByRole('button', { name: 'Add source' }))[0])
    const dialog = await screen.findByRole('dialog', { name: 'New source' })
    expect(within(dialog).getByRole('radio', { name: /API or feed/ })).toBeInTheDocument()
  })
})
