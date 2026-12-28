import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent, { type UserEvent } from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Source } from '@/api/client'
import type { Integration, IntegrationBot, IntegrationLogEntry } from '@/api/types/api'
import { NewSourceDialog } from '@/components/sources/NewSourceDialog'
import { mockApi, renderAt, stamp, type Call } from '@/test/render'
import IntegrationsPage from './IntegrationsPage'

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

const home: Source = {
  id: 4,
  name: 'Home',
  kind: 'telegram',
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
  manifest: {
    description: 'Sends reports',
    commands: [{ name: '!report', help: 'The weekly report' }],
    capabilities: ['events.commands', 'send.reply', 'history.read'],
  },
  paused: false,
  pause_reason: '',
  limits: { per_minute: 20, per_day: 500, per_chat_minute: 10, new_chats_per_hour: 5 },
  grants: [],
  keys: [{ id: 7, created_at: stamp.created_at }],
  created_at: stamp.created_at,
}

const bot: IntegrationBot = { source_id: 9, username: '@helper_bot', owner_name: '', status: 'connected', last_error: '' }

const group: Integration['grants'][number] = {
  source_id: 9,
  all_chats: false,
  chats: ['chat:5'],
  capabilities: ['events.commands', 'send.reply'],
  commands_from: 'owner',
  people: [],
  ask_first: true,
}

const TOKEN = '555:secret'
const PRIVACY = /send @BotFather \/setprivacy, choose the bot, then Disable/
const link = () => ({ url: 'https://t.me/helper_bot?start=abc', expires_at: new Date(Date.now() + 3_600_000).toISOString() })

const needsCode = () => Response.json({ error: 'enter a code from your authenticator app to allow this', code_required: true }, { status: 403 })
const code = (body: unknown) => (body as { code?: string }).code

async function open(
  start: Integration,
  routes: (state: { current: Integration }) => Record<string, unknown> = () => ({}),
  options?: Parameters<typeof userEvent.setup>[0],
) {
  const state = { current: start }
  const calls = mockApi({
    'GET /api/integrations': () => Response.json({ enabled: true, paused: false, integrations: [state.current] }),
    'GET /api/sources': { sources: [home] },
    'GET /api/integrations/approvals': { approvals: [] },
    'GET /api/integrations/1/log': { entries: [] },
    ...routes(state),
  })
  const user = userEvent.setup(options)
  renderAt('/integrations', '/integrations', <IntegrationsPage />)
  await user.click(await screen.findByRole('button', { name: 'Report helper' }))
  const ui = within(await screen.findByRole('dialog', { name: 'Report helper' }))
  return { user, calls, ui }
}

type UI = Awaited<ReturnType<typeof open>>['ui']

const sent = (calls: Call[], method: string) => calls.filter((c) => c.method === method).map((c) => [c.path, c.body])

async function confirm(user: UserEvent, ui: UI) {
  await user.click(await ui.findByLabelText('Digit 1'))
  await user.paste('123456')
  await user.click(ui.getByRole('button', { name: 'Confirm' }))
}

describe("An integration's own bot", () => {
  it('is set with a code, forgets the token and goes on to connecting', async () => {
    const { user, ui, calls } = await open(helper, (state) => ({
      'PUT /api/integrations/1/bot': (body: unknown) => {
        if (!code(body)) return needsCode()
        state.current = { ...state.current, bot }
        return Response.json({ ...state.current, start: link() })
      },
    }))
    const field = await ui.findByLabelText('Bot token')
    // Not a saved password, and not one to offer to save.
    expect(field).toHaveAttribute('autocomplete', 'new-password')
    expect(ui.getByText(PRIVACY)).toBeInTheDocument()
    await user.type(field, TOKEN)
    await user.click(ui.getByRole('button', { name: 'Add bot' }))
    await confirm(user, ui)

    const connect = await ui.findByRole('link', { name: 'Connect yourself' })
    expect(connect).toHaveAttribute('href', 'https://t.me/helper_bot?start=abc')
    expect(ui.getByText('Nobody is connected yet. Until then it answers no one.')).toBeInTheDocument()
    expect(sent(calls, 'PUT')).toEqual([{ token: TOKEN }, { token: TOKEN, code: '123456' }].map((b) => ['/api/integrations/1/bot', b]))

    await user.click(ui.getByRole('button', { name: 'Replace token' }))
    expect(ui.getByLabelText('Bot token')).toHaveValue('')
  })

  it.each([
    { what: 'an unknown token', status: 422, error: 'Telegram does not know this token' },
    { what: 'a bot in use', status: 409, error: 'Another integration or an output already uses this bot' },
  ])('says why $what is refused', async ({ status, error }) => {
    const { user, ui } = await open(helper, () => ({ 'PUT /api/integrations/1/bot': () => Response.json({ error }, { status }) }))
    await user.type(await ui.findByLabelText('Bot token'), TOKEN)
    await user.click(ui.getByRole('button', { name: 'Add bot' }))
    expect(await ui.findByRole('alert')).toHaveTextContent(error)
    expect(ui.getByLabelText('Bot token')).toHaveValue('')
    expect(ui.queryByRole('group', { name: 'Verification code' })).not.toBeInTheDocument()
  })

  it('waits for Start with a new link and then names the owner', { timeout: 15_000 }, async () => {
    const entry = (id: number, action: string): IntegrationLogEntry => ({
      id,
      at: stamp.created_at,
      action,
      result: 'ok',
      reason: '',
      source_id: 9,
      chat_ref: '',
      chat_name: '',
    })
    let server!: { current: Integration }
    const { user, ui, calls } = await open({ ...helper, bot, grants: [group] }, (state) => {
      server = state
      return {
        'POST /api/integrations/1/bot/start': (body: unknown) => (code(body) ? Response.json(link()) : needsCode()),
        'GET /api/integrations/1/log': { entries: ['bot_linked', 'bot_start_code', 'bot_removed', 'bot_set'].map((a, i) => entry(4 - i, a)) },
      }
    })
    const also = 'Your chat with it will get the permissions you already chose for this bot.'
    expect(await ui.findByText(also)).toBeInTheDocument()
    for (const said of ['You connected yourself to its bot', 'New link to connect to its bot', 'Its bot account was removed', 'Its bot account was set'])
      expect(await ui.findByText(said)).toBeInTheDocument()

    await user.click(ui.getByRole('button', { name: 'Connect yourself' }))
    await confirm(user, ui)
    expect(await ui.findByRole('link', { name: 'Connect yourself' })).toBeInTheDocument()
    expect(sent(calls, 'POST')).toEqual([{}, { code: '123456' }].map((b) => ['/api/integrations/1/bot/start', b]))

    server.current = { ...server.current, bot: { ...bot, owner_name: 'Ana' } }
    expect(await ui.findByText('Ana is connected as you.', {}, { timeout: 6000 })).toBeInTheDocument()
    expect(ui.queryByRole('link', { name: 'Connect yourself' })).not.toBeInTheDocument()
    expect(ui.queryByText(also)).not.toBeInTheDocument()
    expect(ui.getByText(/the one connected now loses the bot, and what waited for it is dropped/)).toBeInTheDocument()

    const reads = () => calls.filter((c) => c.method === 'GET' && c.path === '/api/integrations').length
    const before = reads()
    await new Promise((r) => setTimeout(r, 2500))
    expect(reads()).toBe(before)
  })

  it('says that a link has expired after an hour, whatever the browser clock says', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    // Past already by this clock, which is ahead of the server's.
    const past = { url: link().url, expires_at: stamp.created_at }
    const { user, ui } = await open(
      { ...helper, bot },
      () => ({ 'POST /api/integrations/1/bot/start': (body: unknown) => (code(body) ? Response.json(past) : needsCode()) }),
      { advanceTimers: vi.advanceTimersByTime },
    )
    await user.click(await ui.findByRole('button', { name: 'Connect yourself' }))
    await confirm(user, ui)
    expect(await ui.findByRole('link', { name: 'Connect yourself' })).toBeInTheDocument()
    act(() => void vi.advanceTimersByTime(59 * 60_000))
    expect(ui.getByRole('link', { name: 'Connect yourself' })).toBeInTheDocument()

    act(() => void vi.advanceTimersByTime(60_000))
    expect(ui.getByText('That link has expired.')).toBeInTheDocument()
    expect(ui.queryByRole('link', { name: 'Connect yourself' })).not.toBeInTheDocument()
    await user.click(ui.getByRole('button', { name: 'Connect yourself' }))
    await confirm(user, ui)
    expect(await ui.findByRole('link', { name: 'Connect yourself' })).toBeInTheDocument()
    expect(ui.queryByText('That link has expired.')).not.toBeInTheDocument()
  })

  it('asks before removing it, saying what is lost', async () => {
    const { user, ui, calls } = await open({ ...helper, bot: { ...bot, owner_name: 'Ana' }, grants: [group] }, (state) => ({
      'DELETE /api/integrations/1/bot': () => {
        state.current = { ...state.current, bot: null, grants: [] }
        return new Response(null, { status: 204 })
      },
    }))
    expect(await ui.findByText('@helper_bot · 1 chat · answers my commands')).toBeInTheDocument()
    await user.click(ui.getByRole('button', { name: 'Delete' }))
    expect(ui.getByText(/Its bot's token, who is connected to it and its chats are forgotten too\./)).toBeInTheDocument()
    await user.click(ui.getByRole('button', { name: 'Back' }))
    await user.click(ui.getByRole('button', { name: 'Remove' }))
    expect(ui.getByText(/forgets its token, who is connected to it, its chats and the access/)).toBeInTheDocument()
    expect(sent(calls, 'DELETE')).toEqual([])
    await user.click(ui.getByRole('button', { name: 'Remove bot' }))
    expect(await ui.findByLabelText('Bot token')).toBeInTheDocument()
    expect(ui.getByText('No access to any account.')).toBeInTheDocument()
    expect(sent(calls, 'DELETE')).toEqual([['/api/integrations/1/bot', undefined]])
  })

  it('is granted its own chats, without every chat or history', async () => {
    const chat = (ref: string, name: string) => ({ ref, name, kind: 'group', selected: false })
    const manifest = { ...helper.manifest, capabilities: [...helper.manifest.capabilities, 'send.start'] }
    const waits = /Messages to you never wait/
    const { user, ui, calls } = await open({ ...helper, manifest, bot }, (state) => ({
      'GET /api/sources/4/chats': { chats: [chat('chat:1', 'Family')], syncing: false, progress: 0 },
      'GET /api/integrations/1/bot/chats': { chats: [chat('chat:5', 'Reports')], syncing: false, progress: 0 },
      'PUT /api/integrations/1/grants/9': () => {
        state.current = { ...state.current, grants: [group] }
        return Response.json(state.current)
      },
    }))
    await user.click(await ui.findByRole('button', { name: 'Add account' }))
    await user.click(await ui.findByRole('combobox', { name: 'Account' }))
    await user.click(screen.getByRole('option', { name: 'Home (Telegram)' }))
    await user.click(ui.getByRole('radio', { name: 'Full access' }))
    expect(ui.queryByText(waits)).not.toBeInTheDocument()

    await user.click(ui.getByRole('combobox', { name: 'Account' }))
    await user.click(screen.getByRole('option', { name: '@helper_bot (Telegram bot)' }))
    expect(ui.getByText('People and groups that wrote to it appear here. They get nothing until you choose them.')).toBeInTheDocument()
    for (const name of ['Every chat', 'Full access']) expect(ui.queryByRole('radio', { name })).not.toBeInTheDocument()
    expect(ui.queryByRole('checkbox', { name: 'Read older messages' })).not.toBeInTheDocument()
    expect(ui.getByText(waits)).toBeInTheDocument()
    expect(ui.queryByText(PRIVACY)).not.toBeInTheDocument()
    await user.click(await ui.findByRole('checkbox', { name: /Reports/ }))
    expect(ui.getByText(PRIVACY)).toBeInTheDocument()
    await user.click(ui.getByRole('button', { name: 'Save access' }))

    await waitFor(() =>
      expect(sent(calls, 'PUT')).toEqual([
        [
          '/api/integrations/1/grants/9',
          {
            all_chats: false,
            chats: ['chat:5'],
            capabilities: ['events.commands', 'send.reply', 'send.start'],
            commands_from: 'owner',
            people: [],
            ask_first: true,
          },
        ],
      ]),
    )
  })
})

describe('Adding a source', () => {
  it('never offers an integration bot', () => {
    mockApi({})
    renderAt('/', '/', <NewSourceDialog providers={[]} onClose={() => {}} onLink={() => {}} />)
    const dialog = within(screen.getByRole('dialog'))
    expect(dialog.getByText('Chats and groups from your account')).toBeInTheDocument()
    expect(dialog.queryByText('Telegram bot')).not.toBeInTheDocument()
  })
})
