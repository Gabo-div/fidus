import { screen, waitFor, within } from '@testing-library/react'
import userEvent, { type UserEvent } from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Source } from '@/api/client'
import type { Integration, IntegrationLogEntry } from '@/api/types/api'
import type { Manifest } from '@/api/types/integrations'
import { mockApi, renderAt, stamp, type Call } from '@/test/render'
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
const home: Source = { ...work, id: 4, name: 'Home', kind: 'telegram' }

const manifest: Manifest = {
  description: 'Sends reports',
  commands: [{ name: '!report', help: 'The weekly report' }],
  capabilities: ['events.commands', 'events.mine', 'send.reply', 'react'],
}

const grant: Integration['grants'][number] = {
  source_id: 2,
  all_chats: false,
  chats: ['ana@s'],
  capabilities: ['events.commands', 'send.reply', 'react'],
  commands_from: 'owner',
  people: [],
  ask_first: true,
}

const helper: Integration = {
  id: 1,
  name: 'Report helper',
  manifest,
  paused: false,
  pause_reason: '',
  limits: { per_minute: 20, per_day: 500, per_chat_minute: 10, new_chats_per_hour: 5 },
  grants: [grant],
  keys: [{ id: 7, created_at: stamp.created_at }],
  created_at: stamp.created_at,
}

const needsCode = () => Response.json({ error: 'enter a code from your authenticator app to allow this', code_required: true }, { status: 403 })
const code = (body: unknown) => (body as { code?: string }).code

// server keeps what the owner reads, so that an answer is still there when the list is read again.
function server(start: Integration = helper) {
  const state: { current: Integration | null } = { current: start }
  const answer = (patch: Partial<Integration>) => {
    state.current = { ...state.current!, ...patch }
    return Response.json(state.current)
  }
  const routes = {
    'GET /api/integrations': () => Response.json({ enabled: true, paused: false, integrations: state.current ? [state.current] : [] }),
    'GET /api/integrations/1/log': { entries: [] },
    'GET /api/sources': { sources: [work, home], default_sync_minutes: 15 },
    'GET /api/sources/2/chats': { chats: [{ ref: 'ana@s', name: 'Ana', kind: 'person', selected: false }], syncing: false, progress: 0 },
    'GET /api/sources/4/chats': { chats: [{ ref: 'bruno', name: 'Bruno', kind: 'person', selected: false }], syncing: false, progress: 0 },
  }
  return { state, answer, routes }
}

async function open(routes: Record<string, unknown>) {
  const calls = mockApi(routes)
  const user = userEvent.setup()
  renderAt('/integrations', '/integrations', <IntegrationsPage />)
  await user.click(await screen.findByRole('button', { name: 'Report helper' }))
  const dialog = await screen.findByRole('dialog', { name: 'Report helper' })
  return { user, calls, ui: within(dialog) }
}

type UI = Awaited<ReturnType<typeof open>>['ui']

const sent = (calls: Call[], method: string) => calls.filter((c) => c.method === method).map((c) => [c.path, c.body])

async function confirm(user: UserEvent, ui: UI, digits = '123456') {
  await user.click(await ui.findByLabelText('Digit 1'))
  await user.paste(digits)
  await user.click(ui.getByRole('button', { name: 'Confirm' }))
}

const codeStep = (ui: UI) => ui.queryByRole('group', { name: 'Verification code' })

describe('An integration', () => {
  it.each([
    // It still holds a permission the program stopped asking for, which saving drops.
    { what: 'a narrowing saves without a code', box: 'React to messages', capabilities: ['events.commands', 'send.reply'], asks: false, kept: ['send.start'] },
    {
      what: 'a widening opens the code step',
      box: 'Read what I write',
      capabilities: ['events.commands', 'send.reply', 'react', 'events.mine'],
      asks: true,
      kept: [],
    },
  ])('sends the whole grant when it is edited: $what', async ({ box, capabilities, asks, kept }) => {
    const { answer, routes } = server({ ...helper, grants: [{ ...grant, capabilities: [...grant.capabilities, ...kept] }] })
    const { user, ui, calls } = await open({
      ...routes,
      'PUT /api/integrations/1/grants/2': (body: unknown) => (asks && !code(body) ? needsCode() : answer({ grants: [{ ...grant, capabilities }] })),
    })
    await user.click(await ui.findByRole('button', { name: 'Edit access to Work' }))
    const drops = ui.queryByText('Saving also removes Start conversations, which the program no longer asks for.')
    if (kept.length) expect(drops).toBeInTheDocument()
    else expect(ui.queryByText(/Saving also removes/)).not.toBeInTheDocument()
    await user.click(ui.getByRole('checkbox', { name: box }))
    await user.click(ui.getByRole('button', { name: 'Save access' }))

    const body = { all_chats: false, chats: ['ana@s'], capabilities, commands_from: 'owner', people: [], ask_first: true }
    if (asks) await confirm(user, ui)
    expect(await ui.findByRole('button', { name: 'Edit access to Work' })).toBeInTheDocument()
    expect(codeStep(ui)).not.toBeInTheDocument()
    expect(sent(calls, 'PUT')).toEqual((asks ? [body, { ...body, code: '123456' }] : [body]).map((b) => ['/api/integrations/1/grants/2', b]))
  })

  it('does not offer a chat that no integration may be given', async () => {
    const { routes } = server({ ...helper, grants: [{ ...grant, source_id: 4, chats: ['bruno'] }] })
    const chat = (ref: string, name: string) => ({ ref, name, kind: 'person', selected: false })
    const { user, ui } = await open({
      ...routes,
      'GET /api/sources/4/chats': {
        chats: [chat('bruno', 'Bruno'), chat('user:777000', 'Login notices')],
        syncing: false,
        progress: 0,
        closed: ['user:777000'],
      },
    })
    await user.click(await ui.findByRole('button', { name: 'Edit access to Home' }))
    expect(await ui.findByRole('checkbox', { name: /Bruno/ })).toBeInTheDocument()
    expect(ui.queryByRole('checkbox', { name: /Login notices/ })).not.toBeInTheDocument()
  })

  it('adds a second account and removes one, after asking', async () => {
    const { answer, routes } = server()
    const second = { ...grant, source_id: 4, chats: ['bruno'] }
    const { user, ui, calls } = await open({
      ...routes,
      'PUT /api/integrations/1/grants/4': (body: unknown) => (code(body) ? answer({ grants: [grant, second] }) : needsCode()),
      'DELETE /api/integrations/1/grants/2': () => answer({ grants: [second] }),
    })
    await user.click(await ui.findByRole('button', { name: 'Add account' }))
    await user.click(await ui.findByRole('combobox', { name: 'Account' }))
    // The one it already has is changed with Edit, not chosen again.
    expect(screen.queryByRole('option', { name: 'Work (WhatsApp)' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('option', { name: 'Home (Telegram)' }))
    await user.click(await within(await ui.findByRole('group', { name: 'Chats' })).findByRole('checkbox', { name: /Bruno/ }))
    await user.click(ui.getByRole('radio', { name: 'Answers my commands' }))
    await user.click(ui.getByRole('button', { name: 'Save access' }))
    await confirm(user, ui)
    expect(await ui.findByText('Home · 1 chat · answers my commands')).toBeInTheDocument()
    expect(sent(calls, 'PUT').at(-1)).toEqual([
      '/api/integrations/1/grants/4',
      {
        all_chats: false,
        chats: ['bruno'],
        capabilities: ['events.commands', 'send.reply', 'react'],
        commands_from: 'owner',
        people: [],
        ask_first: true,
        code: '123456',
      },
    ])

    await user.click(ui.getByRole('button', { name: 'Remove access to Work' }))
    expect(sent(calls, 'DELETE')).toEqual([])
    await user.click(ui.getByRole('button', { name: 'Remove access' }))
    await waitFor(() => expect(ui.queryByText(/^Work ·/)).not.toBeInTheDocument())
    expect(sent(calls, 'DELETE')).toEqual([['/api/integrations/1/grants/2', undefined]])
  })

  it('says an account is gone, lets its grant be removed, and works otherwise', async () => {
    const { state, answer, routes } = server({ ...helper, grants: [{ ...grant, source_id: 99 }] })
    const { user, ui, calls } = await open({
      ...routes,
      'DELETE /api/integrations/1/grants/99': () => answer({ grants: [] }),
      'POST /api/integrations/1/pause': () => answer({ paused: true }),
      'DELETE /api/integrations/1': () => {
        state.current = null
        return new Response(null, { status: 204 })
      },
    })
    expect(await ui.findByText(/^Removed account ·/)).toBeInTheDocument()
    expect(ui.queryByRole('button', { name: /Edit access/ })).not.toBeInTheDocument()
    await user.click(ui.getByRole('button', { name: 'Remove access to Removed account' }))
    await user.click(ui.getByRole('button', { name: 'Remove access' }))
    expect(await ui.findByText('No access to any account.')).toBeInTheDocument()

    await user.click(ui.getByRole('button', { name: 'Pause' }))
    expect(await ui.findByRole('button', { name: 'Resume' })).toBeInTheDocument()

    await user.click(ui.getByRole('button', { name: 'Delete' }))
    expect(sent(calls, 'DELETE')).toHaveLength(1)
    await user.click(ui.getByRole('button', { name: 'Delete integration' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(sent(calls, 'DELETE').at(-1)).toEqual(['/api/integrations/1', undefined])
    expect(screen.queryByText(/deleted elsewhere/)).not.toBeInTheDocument()
  })

  const asked: Manifest = {
    description: 'Sends reports and reminders',
    commands: [
      { name: '!report', help: 'The daily report' },
      { name: '!remind', help: 'Sets a reminder' },
    ],
    capabilities: ['events.commands', 'send.reply', 'send.start', 'react'],
  }
  const askedLater: Manifest = { ...asked, capabilities: [...asked.capabilities, 'identity.read'] }

  it('shows what a change request adds, removes and rewords, and approves only what was on screen', async () => {
    // Work was granted this before the program stopped asking for it, so approving brings it back there.
    const before = { ...grant, capabilities: [...grant.capabilities, 'send.start'], ask_first: false }
    const { state, answer, routes } = server({ ...helper, grants: [before], pending: asked })
    let approvals = 0
    const { user, ui, calls } = await open({
      ...routes,
      'POST /api/integrations/1/change/approve': (body: unknown) => {
        if (approvals++ === 0) {
          state.current = { ...state.current!, pending: askedLater }
          return Response.json({ error: 'the request changed, look at it again' }, { status: 409 })
        }
        return code(body) ? answer({ manifest: askedLater, pending: null }) : needsCode()
      },
    })
    const added = within(await ui.findByRole('list', { name: 'Added' }))
    expect(added.getByText('Start conversations')).toBeInTheDocument()
    expect(added.getByText('!remind')).toBeInTheDocument()
    expect(added.getByText('Sets a reminder')).toBeInTheDocument()
    expect(added.queryByText('See phone numbers and usernames')).not.toBeInTheDocument()
    expect(within(ui.getByRole('list', { name: 'Removed' })).getByText('Read what I write')).toBeInTheDocument()
    const reworded = within(ui.getByRole('list', { name: 'Reworded' }))
    for (const text of ['Sends reports', 'Sends reports and reminders', 'The weekly report', 'The daily report'])
      expect(reworded.getByText(text)).toBeInTheDocument()
    expect(ui.getByText('Work gets Start conversations back, without asking first.')).toBeInTheDocument()
    expect(ui.getByText('New commands work at once on the accounts that receive commands.')).toBeInTheDocument()
    expect(ui.queryByText(/It changed while you were reading/)).not.toBeInTheDocument()
    expect(ui.queryByRole('button', { name: 'I have read it' })).not.toBeInTheDocument()

    await user.click(ui.getByRole('button', { name: 'Approve' }))
    expect(await ui.findByText('It changed while you were reading. This is the new request.')).toBeInTheDocument()
    expect(within(ui.getByRole('list', { name: 'Added' })).getByText('See phone numbers and usernames')).toBeInTheDocument()
    // The pointer is where Approve was, so it takes another press first.
    expect(ui.getByRole('button', { name: 'Approve' })).toBeDisabled()
    expect(ui.getByRole('button', { name: 'Reject' })).toBeDisabled()
    await user.click(ui.getByRole('button', { name: 'I have read it' }))
    expect(ui.getByRole('button', { name: 'Reject' })).toBeEnabled()

    await user.click(ui.getByRole('button', { name: 'Approve' }))
    await confirm(user, ui)
    const notice = await ui.findByText(/The accounts' permissions did not change by themselves/)
    expect(notice).toHaveTextContent('use Edit next to an account under Permissions')
    expect(notice).toHaveTextContent('Work got Start conversations back, without asking first.')
    expect(notice).toHaveTextContent('New commands work at once on the accounts that receive commands.')
    expect(ui.queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument()
    expect(sent(calls, 'POST').map(([, body]) => body)).toEqual([{ seen: asked }, { seen: askedLater }, { seen: askedLater, code: '123456' }])
  })

  it('rejects a change request without a code', async () => {
    const { answer, routes } = server({ ...helper, pending: asked })
    const { user, ui, calls } = await open({ ...routes, 'POST /api/integrations/1/change/reject': () => answer({ pending: null }) })
    const reject = await ui.findByRole('button', { name: 'Reject' })
    // Work holds nothing that this would bring back.
    expect(ui.queryByText(/ back\b/, { selector: 'p' })).not.toBeInTheDocument()
    await user.click(reject)
    expect(await ui.findByText('Rejected. Nothing changed.')).toBeInTheDocument()
    expect(ui.queryByText(/no longer waiting/)).not.toBeInTheDocument()
    expect(codeStep(ui)).not.toBeInTheDocument()
    expect(sent(calls, 'POST')).toEqual([['/api/integrations/1/change/reject', { seen: asked }]])
  })

  it('does not save a limit out of range, and asks for a code to raise one', async () => {
    const { answer, routes } = server()
    const limits = { per_minute: 30, per_day: 500, per_chat_minute: 10, new_chats_per_hour: 0 }
    const { user, ui, calls } = await open({
      ...routes,
      'PUT /api/integrations/1/limits': (body: unknown) => (code(body) ? answer({ limits }) : needsCode()),
    })
    await user.click(await ui.findByRole('button', { name: 'Edit limits' }))
    const save = ui.getByRole('button', { name: 'Save limits' })
    const type = async (label: string, value: string) => {
      await user.clear(ui.getByLabelText(label))
      if (value) await user.type(ui.getByLabelText(label), value)
    }
    for (const [label, good, bad] of [
      ['Messages a minute', '30', ['61', '0', '', '1.5']],
      ['Messages a day', '500', ['5001', '0']],
      ['Messages to one chat a minute', '10', ['31', '0']],
      ['New chats an hour', '0', ['21', '-1']],
    ] as const) {
      for (const value of bad) {
        await type(label, value)
        expect(save, `${label} ${value}`).toBeDisabled()
      }
      await type(label, good)
      expect(save).toBeEnabled()
    }
    await user.click(save)
    await confirm(user, ui)
    expect(await ui.findByRole('button', { name: 'Edit limits' })).toBeInTheDocument()
    expect(sent(calls, 'PUT').map(([, body]) => body)).toEqual([limits, { ...limits, code: '123456' }])
  })

  it.each([
    { what: 'ends the old one now', choose: 'End it now', hours: 0, keys: helper.keys },
    { what: 'keeps it 1 hour', choose: 'Keep it for 1 hour', hours: 1, keys: helper.keys },
    { what: 'keeps it 24 hours', choose: 'Keep it for 24 hours', hours: 24, keys: helper.keys },
    { what: 'has no old one to ask about', choose: undefined, hours: 0, keys: [] },
  ])('issues a new key that $what, and shows it once', async ({ choose, hours, keys }) => {
    const { state, routes } = server({ ...helper, keys })
    const { user, ui, calls } = await open({
      ...routes,
      'POST /api/integrations/1/keys': (body: unknown) =>
        code(body) ? Response.json({ integration: state.current, secret: 'fidus_int_new' }, { status: 201 }) : needsCode(),
    })
    if (!keys.length) expect(await ui.findByText('It has no key, so it cannot connect.')).toBeInTheDocument()
    await user.click(await ui.findByRole('button', { name: 'New key' }))
    if (choose) await user.click(ui.getByRole('radio', { name: choose }))
    else expect(ui.queryByRole('radio')).not.toBeInTheDocument()
    await user.click(ui.getByRole('button', { name: 'Create key' }))
    await confirm(user, ui)

    expect(await ui.findByLabelText('Key')).toHaveValue('fidus_int_new')
    expect(ui.queryByRole('button', { name: 'Close' })).not.toBeInTheDocument()
    expect(ui.queryByRole('button', { name: 'Back' })).not.toBeInTheDocument()
    await user.keyboard('{Escape}')
    expect(ui.getByLabelText('Key')).toBeInTheDocument()
    await user.click(ui.getByRole('button', { name: 'Done' }))
    expect(ui.queryByLabelText('Key')).not.toBeInTheDocument()
    expect(ui.getByRole('button', { name: 'Close' })).toBeInTheDocument()
    expect(sent(calls, 'POST').map(([, body]) => body)).toEqual([{ keep_old_hours: hours }, { keep_old_hours: hours, code: '123456' }])
  })

  it('asks before revoking all keys', async () => {
    const { answer, routes } = server({
      ...helper,
      keys: [{ id: 7, created_at: stamp.created_at, expires_at: '2027-01-02T12:00:00Z', last_used_at: stamp.created_at }],
    })
    const { user, ui, calls } = await open({ ...routes, 'DELETE /api/integrations/1/keys': () => answer({ keys: [] }) })
    expect(await ui.findByText(/Stops working Jan 2/)).toBeInTheDocument()
    await user.click(ui.getByRole('button', { name: 'Revoke all keys' }))
    expect(sent(calls, 'DELETE')).toEqual([])
    await user.click(ui.getByRole('button', { name: 'Revoke keys' }))
    expect(await ui.findByText('It has no key, so it cannot connect.')).toBeInTheDocument()
    expect(sent(calls, 'DELETE')).toEqual([['/api/integrations/1/keys', undefined]])
  })

  it('tells what it did in plain sentences', async () => {
    const said: [Partial<IntegrationLogEntry>, string][] = [
      [{ action: 'created' }, 'Created'],
      [{ action: 'deleted' }, 'Deleted'],
      [{ action: 'paused' }, 'Paused'],
      [{ action: 'paused', reason: 'too many failed sends' }, 'Paused: too many failed sends'],
      [{ action: 'resumed' }, 'Resumed'],
      [{ action: 'all_paused' }, 'All integrations paused'],
      [{ action: 'all_resumed' }, 'All integrations resumed'],
      [{ action: 'limits_changed' }, 'Limits changed'],
      [{ action: 'change_requested' }, 'It asked for changes'],
      [{ action: 'change_withdrawn' }, 'It stopped asking for changes'],
      [{ action: 'change_approved' }, 'Changes approved'],
      [{ action: 'change_rejected' }, 'Changes rejected'],
      [{ action: 'key_issued' }, 'New key issued'],
      [{ action: 'keys_revoked' }, 'All keys revoked'],
      [{ action: 'granted', source_id: 2 }, 'Access to an account saved'],
      [{ action: 'grant_removed', reason: 'the source was deleted' }, 'Access to an account removed: the source was deleted'],
      [{ action: 'send', source_id: 2, chat_ref: 'ana@s', chat_name: 'Ana Gomez' }, 'Sent a message'],
      [{ action: 'send', result: 'ok', reason: 'first' }, 'Sent a message, starting a conversation'],
      [{ action: 'send', result: 'reserved' }, 'A send has not finished'],
      [{ action: 'send', result: 'unknown' }, 'Fidus cannot tell whether a message was sent'],
      [{ action: 'send', result: 'failed' }, 'A message could not be sent'],
      [{ action: 'send', result: 'refused', reason: 'paused' }, 'Not allowed to send a message: it was paused'],
      [{ action: 'send', result: 'refused', reason: 'source_off' }, 'Not allowed to send a message: the account was paused or not connected'],
      [{ action: 'send', result: 'refused', reason: 'chat_not_granted' }, 'Not allowed to send a message: it has no access to that chat'],
      [{ action: 'send', result: 'refused', reason: 'capability' }, 'Not allowed to send a message: it does not have that permission'],
      [{ action: 'send', result: 'refused', reason: 'expired' }, 'Not allowed to send a message: the 10 minutes to reply had passed'],
      [{ action: 'send', result: 'refused', reason: 'rate' }, 'Not allowed to send a message: it reached a limit per minute'],
      [{ action: 'send', result: 'refused', reason: 'daily' }, 'Not allowed to send a message: it reached its limit per day'],
      [
        { action: 'send', result: 'refused', reason: 'source_rate' },
        'Not allowed to send a message: the account reached its limit per minute for all integrations together',
      ],
      [{ action: 'send', result: 'refused', reason: 'new_chats' }, 'Not allowed to send a message: it reached its limit of new chats per hour'],
      [{ action: 'react' }, 'Reacted to a message'],
      [{ action: 'react', result: 'refused', reason: 'capability' }, 'Not allowed to react to a message: it does not have that permission'],
      [{ action: 'edit_own' }, 'Edited or deleted one of its messages'],
      [{ action: 'edit_own', result: 'refused', reason: 'paused' }, 'Not allowed to edit or delete one of its messages: it was paused'],
      [{ action: 'read_history' }, 'Allowed to read older messages'],
      [{ action: 'read_history', result: 'refused', reason: 'paused' }, 'Not allowed to read older messages: it was paused'],
      [{ action: 'read_file' }, 'Allowed to download a file'],
      [{ action: 'read_file', result: 'refused', reason: 'solar_flare' }, 'Not allowed to download a file: solar_flare'],
      [{ action: 'teleported' }, 'teleported'],
      [{ action: 'send', result: 'failed', reason: 'first' }, 'A message could not be sent'],
      [{ action: 'send', result: 'reserved', reason: 'first' }, 'A send has not finished'],
      [{ action: 'delivered' }, 'Received a message'],
      [{ action: 'list_chats', result: 'refused', reason: 'paused' }, 'Not allowed to list its chats: it was paused'],
      [{ action: 'send', result: 'refused', reason: 'approval' }, 'Not allowed to send a message: it needed your approval first'],
      [{ action: 'react', result: 'reserved' }, 'A reaction has not finished'],
      [{ action: 'react', result: 'unknown' }, 'Fidus cannot tell whether a reaction was made'],
      [{ action: 'react', result: 'failed' }, 'A reaction could not be made'],
      [{ action: 'edit_own', result: 'reserved' }, 'An edit or deletion has not finished'],
      [{ action: 'edit_own', result: 'unknown' }, 'Fidus cannot tell whether a message was edited or deleted'],
      [{ action: 'edit_own', result: 'failed' }, 'A message could not be edited or deleted'],
      [{ action: 'upload', result: 'refused', reason: 'capability' }, 'Not allowed to upload a file: it does not have that permission'],
    ]
    const entries = said.map(([entry], i) => ({ id: i + 1, at: stamp.created_at, result: 'ok', reason: '', chat_ref: '', chat_name: '', ...entry }))
    const { routes } = server()
    const { ui } = await open({
      ...routes,
      'GET /api/integrations/1/log': {
        entries: [...entries, { id: 99, at: stamp.created_at, action: 'send', result: 'ok', reason: '', source_id: 2, chat_ref: 'gone@s', chat_name: '' }],
      },
    })
    const list = within(await ui.findByRole('list', { name: 'Activity' }))
    const rows = list.getAllByRole('listitem')
    said.forEach(([, sentence], i) => expect(within(rows[i]).getByText(sentence)).toBeInTheDocument())
    // An upload is not yet about any account.
    expect(within(rows[said.length - 1]).queryByText(/Removed account/)).not.toBeInTheDocument()
    expect(within(rows[16]).getByText(/^Work · Ana Gomez · /)).toBeInTheDocument()
    expect(within(rows[15]).getByText(/^Removed account · /)).toBeInTheDocument()
    // A chat nobody can name is left out, not shown as its ref.
    expect(list.queryByText(/gone@s/)).not.toBeInTheDocument()
  })

  it('drops the code step of a request that a newer one replaced', async () => {
    const { answer, routes } = server({ ...helper, pending: asked })
    const { user, ui, calls } = await open({
      ...routes,
      'POST /api/integrations/1/change/approve': needsCode,
      // Any answer brings the integration as it is now.
      'POST /api/integrations/1/pause': () => answer({ paused: true, pending: askedLater }),
    })
    await user.click(await ui.findByRole('button', { name: 'Approve' }))
    await user.click(await ui.findByLabelText('Digit 1'))
    await user.paste('12345')
    await user.click(ui.getByRole('button', { name: 'Pause' }))

    expect(await ui.findByText('It changed while you were reading. This is the new request.')).toBeInTheDocument()
    expect(codeStep(ui)).not.toBeInTheDocument()
    expect(ui.getByRole('button', { name: 'Approve' })).toBeDisabled()
    expect(sent(calls, 'POST').filter(([path]) => String(path).endsWith('approve'))).toHaveLength(1)
  })

  it('says when a change request is gone without the owner answering it', async () => {
    const { answer, routes } = server({ ...helper, pending: asked })
    const { user, ui } = await open({ ...routes, 'POST /api/integrations/1/pause': () => answer({ paused: true, pending: null }) })
    await ui.findByRole('button', { name: 'Approve' })
    await user.click(ui.getByRole('button', { name: 'Pause' }))
    expect(await ui.findByText('The request is no longer waiting: it was withdrawn, or already answered.')).toBeInTheDocument()
    expect(ui.queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument()
  })

  it('says when the integration was deleted elsewhere', async () => {
    const { state, routes } = server()
    const { user, ui } = await open({
      ...routes,
      'POST /api/integrations/1/pause': () => {
        state.current = null
        return Response.json({ error: 'not found' }, { status: 404 })
      },
    })
    await user.click(ui.getByRole('button', { name: 'Pause' }))
    expect(await screen.findByText('That integration was deleted elsewhere.')).toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('leaves the editor when the grant it edits is gone', async () => {
    const { state, routes } = server()
    const { user, ui } = await open({
      ...routes,
      'PUT /api/integrations/1/grants/2': () => {
        state.current = { ...state.current!, grants: [] }
        return Response.json({ error: 'The account has no chat "ana@s"' }, { status: 422 })
      },
    })
    await user.click(await ui.findByRole('button', { name: 'Edit access to Work' }))
    await user.click(ui.getByRole('button', { name: 'Save access' }))
    expect(await ui.findByText('Its access to that account was removed, so there is nothing left to edit.')).toBeInTheDocument()
    expect(ui.queryByRole('button', { name: 'Save access' })).not.toBeInTheDocument()
    expect(ui.getByText('No access to any account.')).toBeInTheDocument()
  })

  it.each([
    {
      what: 'removing access',
      start: 'Remove access to Work',
      go: 'Remove access',
      path: '/api/integrations/1/grants/2',
      said: 'Could not remove the access: boom',
    },
    { what: 'revoking the keys', start: 'Revoke all keys', go: 'Revoke keys', path: '/api/integrations/1/keys', said: 'Could not revoke the keys: boom' },
  ])('still says that $what failed after going back', async ({ start, go, path, said }) => {
    let refuse = () => {}
    const { routes } = server()
    const { user, ui } = await open({
      ...routes,
      [`DELETE ${path}`]: () =>
        new Promise<Response>((resolve) => {
          refuse = () => resolve(Response.json({ error: 'boom' }, { status: 500 }))
        }),
    })
    await user.click(await ui.findByRole('button', { name: start }))
    await user.click(ui.getByRole('button', { name: go }))
    await user.click(ui.getByRole('button', { name: 'Back' }))
    refuse()
    expect(await screen.findByText(said)).toBeInTheDocument()
  })

  it('follows the saved limits in the fields the owner has not touched', async () => {
    const { state, routes } = server()
    let saves = 0
    const { user, ui, calls } = await open({
      ...routes,
      'PUT /api/integrations/1/limits': () => {
        // Changed elsewhere while this form was open.
        if (saves++ === 0) state.current = { ...state.current!, limits: { ...helper.limits, per_minute: 5, per_day: 100 } }
        return Response.json({ error: 'boom' }, { status: 500 })
      },
    })
    await user.click(await ui.findByRole('button', { name: 'Edit limits' }))
    await user.clear(ui.getByLabelText('Messages a minute'))
    await user.type(ui.getByLabelText('Messages a minute'), '15')
    await user.click(ui.getByRole('button', { name: 'Save limits' }))
    await waitFor(() => expect(ui.getByLabelText('Messages a day')).toHaveValue(100))
    expect(ui.getByLabelText('Messages a minute')).toHaveValue(15)
    await user.click(ui.getByRole('button', { name: 'Save limits' }))
    await waitFor(() => expect(sent(calls, 'PUT')).toHaveLength(2))
    expect(sent(calls, 'PUT')[1][1]).toEqual({ ...helper.limits, per_minute: 15, per_day: 100 })
  })

  it('cannot be closed or left while a new key is on its way', async () => {
    const { routes } = server()
    const { user, ui } = await open({
      ...routes,
      'POST /api/integrations/1/keys': (body: unknown) => (code(body) ? new Promise<Response>(() => {}) : needsCode()),
    })
    await user.click(await ui.findByRole('button', { name: 'New key' }))
    await user.click(ui.getByRole('button', { name: 'Create key' }))
    await confirm(user, ui)
    expect(ui.queryByRole('button', { name: 'Close' })).not.toBeInTheDocument()
    expect(ui.queryByRole('button', { name: 'Back' })).not.toBeInTheDocument()
    await user.keyboard('{Escape}')
    expect(ui.getByRole('group', { name: 'Verification code' })).toBeInTheDocument()
  })

  it.each([
    {
      what: 'no answer comes back',
      answer: () => {
        throw new TypeError('offline')
      },
    },
    { what: 'the server fails', answer: () => Response.json({ error: 'Bad Gateway' }, { status: 502 }) },
  ])('warns that a key may have been issued when $what after the code', async ({ answer }) => {
    const { routes } = server()
    const { user, ui } = await open({ ...routes, 'POST /api/integrations/1/keys': (body: unknown) => (code(body) ? answer() : needsCode()) })
    await user.click(await ui.findByRole('button', { name: 'New key' }))
    await user.click(ui.getByRole('button', { name: 'Create key' }))
    await confirm(user, ui)
    expect(await ui.findByText(/A new key may have been issued all the same, and any old one may have stopped working/)).toBeInTheDocument()
  })

  it('starts the editor again when the saved access changes underneath', async () => {
    const { state, answer, routes } = server()
    const narrowed = { ...grant, capabilities: ['events.commands', 'send.reply'] }
    const { user, ui, calls } = await open({
      ...routes,
      'PUT /api/integrations/1/grants/2': (body: unknown) => {
        if (!(body as { capabilities: string[] }).capabilities.includes('events.mine')) return answer({ grants: [narrowed] })
        // Another tab took reactions away meanwhile.
        state.current = { ...state.current!, grants: [narrowed] }
        return needsCode()
      },
    })
    await user.click(await ui.findByRole('button', { name: 'Edit access to Work' }))
    await user.click(ui.getByRole('checkbox', { name: 'Read what I write' }))
    await user.click(ui.getByRole('button', { name: 'Save access' }))

    expect(await ui.findByText('Its access was changed elsewhere, so this starts again from what is saved now.')).toBeInTheDocument()
    expect(codeStep(ui)).not.toBeInTheDocument()
    expect(ui.getByRole('checkbox', { name: 'React to messages' })).not.toBeChecked()
    expect(ui.getByRole('checkbox', { name: 'Read what I write' })).not.toBeChecked()
    await user.click(ui.getByRole('button', { name: 'Save access' }))
    expect(await ui.findByRole('button', { name: 'Edit access to Work' })).toBeInTheDocument()
    expect(sent(calls, 'PUT').at(-1)?.[1]).toMatchObject({ capabilities: ['events.commands', 'send.reply'] })
  })

  it('names what goes with a permission the program stopped asking for', async () => {
    const { routes } = server({
      ...helper,
      manifest: { ...manifest, capabilities: ['events.commands', 'events.mine', 'react', 'send.media'] },
      grants: [{ ...grant, capabilities: [...grant.capabilities, 'send.media'] }],
    })
    const { user, ui } = await open(routes)
    await user.click(await ui.findByRole('button', { name: 'Edit access to Work' }))
    expect(
      ui.getByText(
        'Saving also removes Reply, within 10 minutes, which the program no longer asks for. ' +
          'Send files and media goes too, with nothing left to send it with.',
      ),
    ).toBeInTheDocument()
  })

  it.each([
    { from: 'anyone' as const, adds: 'commands', says: 'Anyone in the chats of Work can use them.' },
    { from: 'people' as const, adds: 'commands', says: 'You and the people chosen on Work can use them.' },
    { from: 'anyone' as const, adds: 'receiving commands', says: 'Anyone in the chats of Work can use them.' },
    { from: 'owner' as const, adds: 'commands', says: undefined },
  ])('says who may use the commands when a request adds $adds and they are for $from', async ({ from, adds, says }) => {
    const restores = adds === 'receiving commands'
    const before = restores ? { ...manifest, commands: [], capabilities: ['send.reply'] } : manifest
    const pending = restores ? manifest : { ...manifest, commands: [...manifest.commands, { name: '!remind', help: '' }] }
    const people = from === 'people' ? ['ana@s'] : []
    const { routes } = server({ ...helper, manifest: before, pending, grants: [{ ...grant, commands_from: from, people }] })
    const { ui } = await open(routes)
    await ui.findByRole('button', { name: 'Approve' })
    if (says) expect(await ui.findByText(says)).toBeInTheDocument()
    else expect(ui.queryByText(/can use them/)).not.toBeInTheDocument()
  })

  it.each(['arrives while it is on its way', 'comes with the answer'])(
    'holds the buttons for a request that replaces the one being approved: it %s',
    async (how) => {
      const { answer, routes } = server({ ...helper, pending: asked })
      const inFlight = how === 'arrives while it is on its way'
      const { user, ui } = await open({
        ...routes,
        'POST /api/integrations/1/change/approve': () => (inFlight ? new Promise<Response>(() => {}) : answer({ manifest: asked, pending: askedLater })),
        'POST /api/integrations/1/pause': () => answer({ paused: true, pending: askedLater }),
      })
      await user.click(await ui.findByRole('button', { name: 'Approve' }))
      if (inFlight) await user.click(ui.getByRole('button', { name: 'Pause' }))
      expect(await ui.findByText('It changed while you were reading. This is the new request.')).toBeInTheDocument()
      expect(ui.getByRole('button', { name: 'Approve' })).toBeDisabled()
      expect(ui.getByRole('button', { name: 'Reject' })).toBeDisabled()
    },
  )

  it('leaves the removal when the access is already gone', async () => {
    const { state, routes } = server()
    const { user, ui } = await open({
      ...routes,
      'DELETE /api/integrations/1/grants/2': () => {
        state.current = { ...state.current!, grants: [] }
        return Response.json({ error: 'not found' }, { status: 404 })
      },
    })
    await user.click(await ui.findByRole('button', { name: 'Remove access to Work' }))
    await user.click(ui.getByRole('button', { name: 'Remove access' }))
    expect(await ui.findByText('Its access to that account was removed, so there is nothing left to remove.')).toBeInTheDocument()
    expect(ui.queryByRole('button', { name: 'Remove access' })).not.toBeInTheDocument()
  })
})
