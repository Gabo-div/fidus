import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { onlineManager } from '@tanstack/react-query'
import userEvent, { type UserEvent } from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Source } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import IntegrationsPage from './IntegrationsPage'

afterEach(() => {
  vi.unstubAllGlobals()
  onlineManager.setOnline(true)
})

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

const chats = [
  { ref: 'ana@s', name: 'Ana', kind: 'person', selected: false },
  { ref: 'team@g', name: 'Team', kind: 'group', selected: false },
  { ref: 'news@n', name: 'News', kind: 'channel', selected: false },
]

const helper = {
  name: 'Report helper',
  description: 'Sends reports',
  commands: [{ name: '!report', help: 'The weekly report' }],
  capabilities: ['events.commands', 'send.reply', 'react'],
}

const made = {
  integration: {
    id: 9,
    name: 'Report helper',
    manifest: { description: helper.description, commands: helper.commands, capabilities: helper.capabilities },
    paused: false,
    pause_reason: '',
    limits: { per_minute: 20, per_day: 500, per_chat_minute: 10, new_chats_per_hour: 5 },
    grants: [],
    keys: [],
    created_at: stamp.created_at,
  },
  secret: 'fidus_int_abc',
}

const refusal = (status: number, error: string, code_required?: boolean) => Response.json({ error, code_required }, { status })
const needsCode = () => refusal(403, 'enter a code from your authenticator app to allow this', true)
const created = (body: unknown) => ((body as { code?: string }).code ? Response.json(made, { status: 201 }) : needsCode())

function routes(extra: Record<string, unknown> = {}) {
  return {
    'GET /api/integrations': { enabled: true, paused: false, integrations: [] },
    'GET /api/sources': { sources: [work], default_sync_minutes: 15 },
    'GET /api/sources/2/chats': { chats, syncing: false, progress: 0 },
    'POST /api/integrations': created,
    ...extra,
  }
}

async function start(extra?: Record<string, unknown>) {
  const calls = mockApi(routes(extra))
  const user = userEvent.setup()
  renderAt('/integrations', '/integrations', <IntegrationsPage />)
  await user.click((await screen.findAllByRole('button', { name: 'New integration' }))[0])
  const dialog = await screen.findByRole('dialog', { name: 'New integration' })
  const posts = () => calls.filter((c) => c.method === 'POST').map((c) => c.body)
  return { user, dialog, posts, ui: within(dialog) }
}

type Setup = Awaited<ReturnType<typeof start>>

async function paste(user: UserEvent, ui: Setup['ui'], text: string) {
  await user.clear(ui.getByLabelText('Manifest'))
  await user.paste(text)
}

const next = (user: UserEvent, ui: Setup['ui']) => user.click(ui.getByRole('button', { name: 'Next' }))

// where pastes a manifest and goes on to the step that chooses what it gets.
async function where({ user, ui }: Setup, manifest: object = helper) {
  await paste(user, ui, JSON.stringify(manifest))
  await next(user, ui)
}

async function chooseWork(user: UserEvent, ui: Setup['ui']) {
  await user.click(await ui.findByRole('combobox', { name: 'Account' }))
  await user.click(await screen.findByRole('option', { name: 'Work (WhatsApp)' }))
}

const inChats = async (ui: Setup['ui']) => within(await ui.findByRole('group', { name: 'Chats' }))

// review goes all the way to the last step with one chat and the first preset.
async function review(setup: Setup) {
  const { user, ui } = setup
  await where(setup)
  await chooseWork(user, ui)
  await user.click(await (await inChats(ui)).findByRole('checkbox', { name: /Ana/ }))
  await user.click(ui.getByRole('radio', { name: 'Answers my commands' }))
  await next(user, ui)
}

async function confirm(user: UserEvent, ui: Setup['ui'], code: string) {
  await user.click(ui.getByLabelText('Digit 1'))
  await user.paste(code)
  await user.click(ui.getByRole('button', { name: 'Confirm' }))
}

const sent = {
  name: 'Report helper',
  manifest: { description: helper.description, commands: helper.commands, capabilities: helper.capabilities },
  grants: [
    {
      source_id: 2,
      all_chats: false,
      chats: ['ana@s'],
      capabilities: helper.capabilities,
      commands_from: 'owner',
      people: [],
      ask_first: true,
    },
  ],
}

describe('Setting up an integration', () => {
  it('fills the first step from a pasted manifest and says what is wrong with a bad one', async () => {
    const { user, ui } = await start()
    await paste(user, ui, '{"name": ')
    expect(ui.getByText('This is not valid JSON.')).toBeInTheDocument()
    expect(ui.getByRole('button', { name: 'Next' })).toBeDisabled()

    await paste(user, ui, JSON.stringify(helper))
    expect(ui.queryByText('This is not valid JSON.')).not.toBeInTheDocument()
    expect(ui.getByLabelText('Name')).toHaveValue('Report helper')
    expect(ui.getByLabelText('Description')).toHaveValue('Sends reports')
    expect(ui.getByLabelText('Command 1')).toHaveValue('!report')
    expect(ui.getByLabelText('Help for command 1')).toHaveValue('The weekly report')
    expect(ui.getByRole('checkbox', { name: 'Receive its commands' })).toBeChecked()
    expect(ui.getByRole('checkbox', { name: 'Start conversations' })).not.toBeChecked()
    expect(ui.getByRole('button', { name: 'Next' })).toBeEnabled()

    // The next program does not inherit the name, unless the owner wrote it.
    await paste(user, ui, JSON.stringify({ capabilities: ['history.read'] }))
    expect(ui.getByLabelText('Name')).toHaveValue('')
    await user.type(ui.getByLabelText('Name'), 'Mine')
    await paste(user, ui, JSON.stringify(helper))
    expect(ui.getByLabelText('Name')).toHaveValue('Mine')
  })

  it('creates with a code and shows the key once', async () => {
    const setup = await start()
    const { user, ui, posts } = setup
    await review(setup)
    expect(ui.getByText('Only you can use its commands.')).toBeInTheDocument()
    expect(ui.getByText(/Ana/)).toBeInTheDocument()
    await user.click(ui.getByRole('button', { name: 'Create integration' }))

    await ui.findByRole('group', { name: 'Verification code' })
    expect(posts()).toEqual([sent])
    await confirm(user, ui, '123456')

    const shown = await screen.findByRole('dialog', { name: 'Copy the key now' })
    expect(posts()).toEqual([sent, { ...sent, code: '123456' }])
    expect(within(shown).getByLabelText('Key')).toHaveValue('fidus_int_abc')
    expect(within(shown).getByRole('button', { name: 'Copy Key' })).toBeInTheDocument()
    expect(within(shown).getByText(/not be shown again/)).toBeInTheDocument()
    // Only Done closes it, so the key is not lost by accident.
    await user.keyboard('{Escape}')
    expect(within(shown).queryByRole('button', { name: 'Close' })).not.toBeInTheDocument()
    expect(screen.getByRole('dialog', { name: 'Copy the key now' })).toBeInTheDocument()

    await user.click(within(shown).getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(document.body.innerHTML).not.toContain('fidus_int_abc')
  })

  it.each([
    { what: 'a wrong code', status: 403, error: 'that code is wrong or was already used' },
    { what: 'too many attempts', status: 429, error: 'too many attempts, try again later' },
  ])('stays on the code step after $what', async ({ status, error }) => {
    const setup = await start({
      'POST /api/integrations': (body: unknown) => ((body as { code?: string }).code ? refusal(status, error, status === 403) : needsCode()),
    })
    const { user, ui, posts } = setup
    await review(setup)
    await user.click(ui.getByRole('button', { name: 'Create integration' }))
    await ui.findByRole('group', { name: 'Verification code' })
    await confirm(user, ui, '000000')
    expect(await ui.findByText(error)).toBeInTheDocument()
    expect(ui.getByLabelText('Digit 1')).toHaveValue('')
    expect(ui.getByLabelText('Digit 6')).toHaveValue('')
    expect(posts()).toHaveLength(2)
  })

  it.each([
    {
      what: 'the server refuses it',
      answer: () => refusal(422, 'The account has no chat "ana@s"'),
      shown: 'The account has no chat "ana@s"',
      coded: false,
    },
    {
      what: 'no answer comes back after the code',
      answer: (body: unknown) => {
        if ((body as { code?: string }).code) throw new TypeError('offline')
        return needsCode()
      },
      shown: /may already exist/,
      coded: true,
    },
    {
      what: 'the server fails after the code',
      answer: (body: unknown) => ((body as { code?: string }).code ? refusal(502, 'Bad Gateway') : needsCode()),
      shown: /may already exist/,
      coded: true,
    },
    {
      what: 'the browser is offline with the code',
      answer: (body: unknown) => {
        if ((body as { code?: string }).code) throw new TypeError('offline')
        return needsCode()
      },
      shown: /Could not reach the server/,
      coded: true,
      offline: true,
    },
  ])('returns to the review when $what', async ({ answer, shown, coded, offline }) => {
    const setup = await start({ 'POST /api/integrations': answer })
    const { user, ui } = setup
    await review(setup)
    await user.click(ui.getByRole('button', { name: 'Create integration' }))
    if (coded) {
      await ui.findByRole('group', { name: 'Verification code' })
      // A request that waits for the network would be sent with a code that has run out.
      if (offline) onlineManager.setOnline(false)
      await confirm(user, ui, '123456')
    }
    expect(await ui.findByText(shown)).toBeInTheDocument()
    expect(ui.getByRole('button', { name: 'Create integration' })).toBeEnabled()
    expect(ui.queryByRole('group', { name: 'Verification code' })).not.toBeInTheDocument()
  })

  it('warns about full access, chooses every chat and goes back to the careful choices', async () => {
    const setup = await start()
    const { user, ui } = setup
    await where(setup, { ...helper, capabilities: ['events.commands', 'events.messages', 'send.reply', 'send.start'] })
    await chooseWork(user, ui)
    for (const preset of ui.getAllByRole('radio', { name: /Answers my commands|Works in chosen chats|Full access/ })) expect(preset).not.toBeChecked()
    const warning = /read and answer in every chat of this account, new ones included/
    expect(ui.queryByText(warning)).not.toBeInTheDocument()

    const who = () => within(ui.getByRole('group', { name: 'People who may use its commands' }))
    const ask = () => ui.getByRole('switch', { name: 'Ask me before it starts a conversation' })
    await user.click(ui.getByRole('checkbox', { name: 'Receive its commands' }))
    await user.click(ui.getByRole('checkbox', { name: 'Start conversations' }))
    await user.click(ui.getByRole('radio', { name: 'Me and people I choose' }))
    await user.click(await who().findByRole('checkbox', { name: /Ana/ }))
    await user.click(ask())
    expect(ask()).not.toBeChecked()

    await user.click(ui.getByRole('radio', { name: 'Full access' }))
    expect(ui.getByText(warning)).toBeInTheDocument()
    expect(ui.getByRole('radio', { name: 'Every chat' })).toBeChecked()
    expect(ui.getByRole('radio', { name: 'Only me' })).toBeChecked()
    expect(ask()).toBeChecked()
    await user.click(ui.getByRole('radio', { name: 'Me and people I choose' }))
    expect(who().getByRole('checkbox', { name: /Ana/ })).not.toBeChecked()
  })

  // 3: the manifest does not read everyone's messages, so only the preset says this is full access.
  it('keeps the full access warning while what it asks for is the same', async () => {
    const setup = await start()
    const { user, ui } = setup
    await where(setup)
    await chooseWork(user, ui)
    await user.click(ui.getByRole('radio', { name: 'Full access' }))
    await user.click(ui.getByRole('button', { name: 'Back' }))
    await user.type(ui.getByLabelText('Name'), ' two')
    await next(user, ui)
    expect(ui.getByRole('radio', { name: 'Full access' })).toBeChecked()
    expect(ui.getByText(/read and answer in every chat/)).toBeInTheDocument()
  })

  it('opens each step at its top', async () => {
    const setup = await start()
    const { user, dialog, ui } = setup
    // What scrolls is the box around the step.
    const scroller = () => ui.getByRole('button', { name: 'Close' }).parentElement!.nextElementSibling!
    expect(dialog).toContainElement(scroller() as HTMLElement)
    await paste(user, ui, JSON.stringify(helper))
    scroller().scrollTop = 300
    await next(user, ui)
    expect(scroller().scrollTop).toBe(0)
    await chooseWork(user, ui)
    await user.click(await (await inChats(ui)).findByRole('checkbox', { name: /Ana/ }))
    await user.click(ui.getByRole('radio', { name: 'Answers my commands' }))
    scroller().scrollTop = 300
    await next(user, ui)
    expect(scroller().scrollTop).toBe(0)
  })

  it('drops the chats and people when the account changes', async () => {
    const home: Source = { ...work, id: 3, name: 'Home', kind: 'telegram' }
    const setup = await start({
      'GET /api/sources': { sources: [work, home], default_sync_minutes: 15 },
      'GET /api/sources/3/chats': { chats, syncing: false, progress: 0 },
    })
    const { user, ui } = setup
    const ana = async (group: string) => within(await ui.findByRole('group', { name: group })).findByRole('checkbox', { name: /Ana/ })
    await where(setup)
    await chooseWork(user, ui)
    await user.click(ui.getByRole('radio', { name: 'Answers my commands' }))
    await user.click(ui.getByRole('radio', { name: 'Me and people I choose' }))
    await user.click(await ana('Chats'))
    await user.click(await ana('People who may use its commands'))

    await user.click(ui.getByRole('combobox', { name: 'Account' }))
    await user.click(await screen.findByRole('option', { name: 'Home (Telegram)' }))
    expect(await ana('Chats')).not.toBeChecked()
    expect(await ana('People who may use its commands')).not.toBeChecked()
  })

  it('sends only what the manifest still asks for', async () => {
    const setup = await start()
    const { user, ui, posts } = setup
    await review(setup)
    await user.click(ui.getByRole('button', { name: 'Back' }))
    await user.click(ui.getByRole('button', { name: 'Back' }))
    await user.click(ui.getByRole('checkbox', { name: 'React to messages' }))
    await next(user, ui)
    await next(user, ui)
    await user.click(ui.getByRole('button', { name: 'Create integration' }))
    await ui.findByRole('group', { name: 'Verification code' })
    const kept = ['events.commands', 'send.reply']
    expect(posts()).toEqual([{ ...sent, manifest: { ...sent.manifest, capabilities: kept }, grants: [{ ...sent.grants[0], capabilities: kept }] }])
  })

  it('sends once on a double click', async () => {
    const setup = await start()
    const { ui, posts } = setup
    await review(setup)
    const create = ui.getByRole('button', { name: 'Create integration' })
    // Both clicks land before React can disable the button.
    act(() => {
      fireEvent.click(create)
      fireEvent.click(create)
    })
    await ui.findByRole('group', { name: 'Verification code' })
    expect(posts()).toHaveLength(1)
  })

  it.each([
    { what: 'chosen people', choose: 'Me and people I choose', says: 'You and Ana can use its commands.' },
    { what: 'anyone', choose: 'Anyone in the chats where it works', says: 'Anyone in those chats can use its commands.' },
    { what: 'not asking first', choose: 'Ask me before it starts a conversation', says: 'It starts conversations without asking you.' },
    { what: 'every chat', choose: 'Every chat', says: 'On Work, in every chat, new ones included.' },
  ])('reads back $what', async ({ choose, says }) => {
    const setup = await start()
    const { user, ui } = setup
    await where(setup, { ...helper, capabilities: ['events.commands', 'send.reply', 'send.start'] })
    await chooseWork(user, ui)
    await user.click(await (await inChats(ui)).findByRole('checkbox', { name: /Ana/ }))
    await user.click(ui.getByRole('checkbox', { name: 'Receive its commands' }))
    await user.click(ui.getByRole('checkbox', { name: 'Start conversations' }))
    await user.click(ui.queryByRole('radio', { name: choose }) ?? ui.getByRole('switch', { name: choose }))
    if (choose === 'Me and people I choose') {
      await user.click(within(ui.getByRole('group', { name: 'People who may use its commands' })).getByRole('checkbox', { name: /Ana/ }))
    }
    await next(user, ui)
    expect(ui.getByText(says)).toBeInTheDocument()
  })

  it('offers only what the manifest asks for', async () => {
    const setup = await start()
    const { user, ui } = setup
    await where(setup, { ...helper, capabilities: ['events.commands', 'send.reply', 'send.media'] })
    await chooseWork(user, ui)
    expect(ui.queryByRole('checkbox', { name: 'React to messages' })).not.toBeInTheDocument()
    expect(ui.queryByRole('checkbox', { name: 'Start conversations' })).not.toBeInTheDocument()
    expect(ui.queryByRole('switch')).not.toBeInTheDocument()

    const media = ui.getByRole('checkbox', { name: 'Send files and media' })
    expect(media).toBeDisabled()
    await user.click(ui.getByRole('checkbox', { name: 'Reply, within 10 minutes' }))
    expect(media).toBeEnabled()
    await user.click(media)
    await user.click(ui.getByRole('checkbox', { name: 'Reply, within 10 minutes' }))
    expect(media).toBeDisabled()
    expect(media).not.toBeChecked()

    const listed = await inChats(ui)
    expect(await listed.findByRole('checkbox', { name: /Team/ })).toBeInTheDocument()
    expect(listed.queryByRole('checkbox', { name: /News/ })).not.toBeInTheDocument()

    const who = 'People who may use its commands'
    expect(ui.queryByRole('group', { name: who })).not.toBeInTheDocument()
    await user.click(ui.getByRole('checkbox', { name: 'Receive its commands' }))
    await user.click(ui.getByRole('radio', { name: 'Me and people I choose' }))
    const people = within(ui.getByRole('group', { name: who }))
    expect(people.getByRole('checkbox', { name: /Ana/ })).toBeInTheDocument()
    expect(people.queryByRole('checkbox', { name: /Team/ })).not.toBeInTheDocument()
    expect(people.queryByRole('button', { name: 'Groups' })).not.toBeInTheDocument()
  })

  it('turns off a preset that would add nothing', async () => {
    const setup = await start()
    await where(setup, { capabilities: ['history.read'], name: 'Archiver' })
    await chooseWork(setup.user, setup.ui)
    expect(setup.ui.getByRole('radio', { name: 'Answers my commands' })).toBeDisabled()
    expect(setup.ui.getByRole('radio', { name: 'Answers my commands' })).toHaveAccessibleDescription(/asks for nothing in it/)
    expect(setup.ui.getByRole('radio', { name: 'Full access' })).toBeEnabled()
  })

  it('links to Sources without an account and still creates', async () => {
    const setup = await start({ 'GET /api/sources': { sources: [], default_sync_minutes: 15 } })
    const { user, ui, posts } = setup
    await where(setup)
    expect(await ui.findByRole('link', { name: 'Sources' })).toHaveAttribute('href', '/sources')
    await next(user, ui)
    expect(ui.getByText('It gets no access to any account yet.')).toBeInTheDocument()
    await user.click(ui.getByRole('button', { name: 'Create integration' }))
    await ui.findByRole('group', { name: 'Verification code' })
    expect(posts()).toEqual([{ ...sent, grants: [] }])
  })

  it.each([
    { what: 'accounts', path: 'GET /api/sources', body: { sources: [work], default_sync_minutes: 15 } },
    { what: 'chats', path: 'GET /api/sources/2/chats', body: { chats, syncing: false, progress: 0 } },
  ])('says the $what could not be loaded and tries again', async ({ what, path, body }) => {
    let down = true
    const setup = await start({ [path]: () => (down ? refusal(500, 'boom') : Response.json(body)) })
    const { user, ui } = setup
    await where(setup)
    if (what === 'chats') await chooseWork(user, ui)
    expect(await ui.findByText(`Could not load the ${what}.`)).toBeInTheDocument()
    expect(ui.getByRole('button', { name: 'Next' })).toBeDisabled()
    down = false
    await user.click(ui.getByRole('button', { name: 'Retry' }))
    if (what === 'accounts') await chooseWork(user, ui)
    expect(await (await inChats(ui)).findByRole('checkbox', { name: /Ana/ })).toBeInTheDocument()
  })
})
