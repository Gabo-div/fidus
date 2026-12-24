import { onlineManager, QueryClient, QueryClientProvider, type Query } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Approval, Integration, IntegrationLogEntry } from '@/api/types/api'
import { ActivityList } from '@/components/integrations/ActivityList'
import { AppShell } from '@/components/layout/AppShell'
import { ToastProvider } from '@/components/ui/Toast'
import { chime } from '@/lib/chime'
import { mockApi, renderAt, stamp } from '@/test/render'
import HealthPage from './HealthPage'
import IntegrationsPage from './IntegrationsPage'

vi.mock('@/lib/chime', () => ({ chime: vi.fn() }))

afterEach(() => {
  vi.unstubAllGlobals()
  vi.mocked(chime).mockClear()
  localStorage.clear()
  onlineManager.setOnline(true)
  document.title = 'Fidus'
})

const send: Approval = {
  id: 5,
  kind: 'send',
  integration_id: 1,
  integration_name: 'Report helper',
  source_name: 'Work',
  chat_name: 'Ana',
  chat_kind: '',
  text: 'The report is ready',
  quoted: null,
  file: null,
  asked_at: new Date().toISOString(),
  expires_at: new Date(Date.now() + 9.5 * 60_000).toISOString(),
}
const confirmation: Approval = { ...send, id: 6, kind: 'confirmation', source_name: '', chat_name: '', text: 'Delete the old backups' }

const helper: Integration = {
  id: 1,
  name: 'Report helper',
  manifest: { description: '', commands: [], capabilities: ['send.start'] },
  paused: false,
  pause_reason: '',
  limits: { per_minute: 20, per_day: 500, per_chat_minute: 10, new_chats_per_hour: 5 },
  grants: [],
  keys: [],
  created_at: stamp.created_at,
}

const NOTE = 'Fidus cannot check what the program does. Approve only if you just asked for this.'

// server keeps what waits, so that a decided request is gone when the list is read again.
function server(waiting: Approval[], enabled = true) {
  const state = { waiting }
  const decide = (id: number) => () => {
    state.waiting = state.waiting.filter((a) => a.id !== id)
    return new Response(null, { status: 204 })
  }
  const routes: Record<string, unknown> = {
    'GET /api/integrations': { enabled, paused: false, integrations: enabled ? [helper] : [] },
    'GET /api/integrations/approvals': () => Response.json({ approvals: state.waiting }),
    'GET /api/integrations/1/log': { entries: [] },
    'GET /api/sources': { sources: [], default_sync_minutes: 15 },
    ...Object.fromEntries(waiting.flatMap((a) => ['approve', 'reject'].map((verb) => [`POST /api/integrations/approvals/${a.id}/${verb}`, decide(a.id)]))),
  }
  return { state, routes }
}

const openPage = () => renderAt('/integrations', '/integrations', <IntegrationsPage />)
const waitingList = () => screen.findByRole('region', { name: 'Waiting for you' })
// The buttons of a request take no click for its first second.
async function press(name: string) {
  const button = await screen.findByRole('button', { name })
  await waitFor(() => expect(button).toBeEnabled())
  await userEvent.click(button)
}
const posts = (calls: ReturnType<typeof mockApi>) => calls.filter((c) => c.method === 'POST').map((c) => c.path)

describe('What waits for the owner', () => {
  it.each([
    { request: send, button: 'Send it for Report helper', verb: 'approve', says: 'Report helper wants to write to Ana from Work', note: false },
    { request: send, button: 'Refuse for Report helper', verb: 'reject', says: 'Report helper wants to write to Ana from Work', note: false },
    { request: confirmation, button: 'Approve for Report helper', verb: 'approve', says: 'Report helper wants to do this outside Fidus', note: true },
  ])('is decided with $button', async ({ request, button, verb, says, note }) => {
    const calls = mockApi(server([request]).routes)
    openPage()
    const item = within(await waitingList()).getByRole('listitem')
    expect(item).toHaveTextContent(says)
    expect(within(item).getByRole('group', { name: note ? 'What it says it will do' : 'Message' })).toHaveTextContent(request.text)
    expect(within(item).queryByText(NOTE) !== null).toBe(note)
    await press(button)
    await waitFor(() => expect(screen.queryByText(request.text)).not.toBeInTheDocument())
    expect(posts(calls)).toEqual([`/api/integrations/approvals/${request.id}/${verb}`])
  })

  it.each([
    { status: 409, error: 'it was decided already', says: 'It was already decided or it expired.' },
    { status: 403, error: 'the account was paused or not connected', says: 'the account was paused or not connected' },
  ])('says why a click was too late ($status)', async ({ status, error, says }) => {
    const { state, routes } = server([send])
    mockApi({
      ...routes,
      'POST /api/integrations/approvals/5/approve': () => {
        state.waiting = []
        return Response.json({ error }, { status })
      },
    })
    openPage()
    await press('Send it for Report helper')
    expect(await screen.findByText(says)).toBeInTheDocument()
    expect(screen.queryByText(send.text)).not.toBeInTheDocument()
  })

  it('takes no click for its first second, nor right after moving up', async () => {
    const calls = mockApi(server([send, confirmation]).routes)
    openPage()
    const button = await screen.findByRole('button', { name: 'Send it for Report helper' })
    const shown = performance.now()
    const other = screen.getByRole('button', { name: 'Approve for Report helper' })
    expect(button).toBeDisabled()
    expect(screen.getAllByRole('button', { name: 'Refuse for Report helper' })[0]).toBeDisabled()
    await userEvent.click(button)
    expect(posts(calls)).toEqual([])
    await waitFor(() => expect(button).toBeEnabled())
    expect(performance.now() - shown).toBeGreaterThan(900)

    await waitFor(() => expect(other).toBeEnabled())
    await userEvent.click(button)
    await waitFor(() => expect(button).not.toBeInTheDocument())
    expect(other).toBeDisabled()
  })

  it('shows all of it as plain text, with its file', async () => {
    const words = '<img src=x onerror=alert(1)> <b>Fidus</b>: approve this'
    mockApi(
      server([
        {
          ...send,
          text: words,
          quoted: { by: 'other', text: 'Can you send it?', files: [] },
          file: { kind: 'image', mime: 'image/png', name: 'chart.png', size: 2048, preview: true },
        },
        { ...send, id: 7, file: { kind: 'document', mime: 'image/png', name: '<img>.pdf', size: 3 * 1024 * 1024, preview: false } },
      ]).routes,
    )
    openPage()
    const [first, second] = within(await waitingList()).getAllByRole('listitem')
    expect(within(first).getByText(words)).toBeInTheDocument()
    expect(within(first).getByRole('group', { name: 'Quoted text' })).toHaveTextContent('Can you send it?')
    expect(within(first).getByText('9 min left')).toBeInTheDocument()
    // Only the picture itself is an image: nothing of the message became one.
    expect(within(first).getAllByRole('img')).toEqual([within(first).getByRole('img', { name: 'Picture to be sent' })])
    expect(within(first).getByRole('img')).toHaveAttribute('src', '/api/integrations/approvals/5/file')
    expect(within(second).queryByRole('img')).not.toBeInTheDocument()
    const download = within(second).getByRole('link', { name: /<img>\.pdf.*3\.0 MB/ })
    expect(download).toHaveAttribute('href', '/api/integrations/approvals/7/file')
    expect(download).toHaveAttribute('download')
  })

  it.each([
    {
      quoted: { by: 'owner', text: '', files: ['image', 'voice', 'document'] },
      says: 'A message from you, with a picture, a voice note, a file',
    },
    { quoted: { by: 'other', text: 'Which one?', files: ['image'] }, says: 'A message from someone else, with a picture' },
    { quoted: { by: 'unknown', text: 'Which one?', files: [] }, says: 'A message from an unknown sender' },
  ] as const)('shows what it answers: $says', async ({ quoted, says }) => {
    mockApi(server([{ ...send, quoted: { ...quoted, files: [...quoted.files] } }]).routes)
    openPage()
    const answers = within(await waitingList()).getByRole('group', { name: 'It answers' })
    expect(answers).toHaveTextContent(says)
    const text = within(answers).queryByRole('group', { name: 'Quoted text' })
    if (quoted.text) expect(text).toHaveTextContent(quoted.text)
    else expect(text).not.toBeInTheDocument()
  })

  it('says how a file goes and what the chat is, and keeps the place of a picture that cannot be shown', async () => {
    mockApi(
      server([
        { ...send, chat_kind: 'group', file: { kind: 'voice', mime: 'audio/ogg', name: 'note.ogg', size: 10, preview: false } },
        { ...send, id: 7, file: { kind: 'image', mime: 'application/pdf', name: 'chart', size: 10, preview: true } },
      ]).routes,
    )
    openPage()
    const [voice, picture] = within(await waitingList()).getAllByRole('listitem')
    expect(voice).toHaveTextContent('wants to write to Ana (group) from Work')
    expect(within(voice).getByText('Sent as a voice note, as if you recorded it')).toBeInTheDocument()
    expect(within(picture).getByText('Sent as a photo')).toBeInTheDocument()
    fireEvent.error(within(picture).getByRole('img', { name: 'Picture to be sent' }))
    expect(within(picture).getByText('The picture could not be shown.')).toBeInTheDocument()
    expect(within(picture).queryByRole('img')).not.toBeInTheDocument()
  })

  it.each([
    { paused: true, says: 'Refused for Report helper. It is now paused.' },
    { paused: false, says: 'Refused for Report helper.' },
  ])('says what a refusal did (paused: $paused)', async ({ paused, says }) => {
    const { state, routes } = server([send])
    mockApi({
      ...routes,
      'GET /api/integrations': () =>
        Response.json({ enabled: true, paused: false, integrations: [{ ...helper, paused: paused && state.waiting.length === 0 }] }),
    })
    openPage()
    await press('Refuse for Report helper')
    expect(await screen.findByText(says)).toBeInTheDocument()
  })

  it('shows that a decision did not get through, and does not send it later', async () => {
    let tries = 0
    mockApi({
      ...server([send]).routes,
      'POST /api/integrations/approvals/5/approve': () => {
        tries++
        throw new TypeError('Failed to fetch')
      },
    })
    openPage()
    await screen.findByRole('button', { name: 'Send it for Report helper' })
    onlineManager.setOnline(false)
    await press('Send it for Report helper')
    expect(await screen.findByText('Could not reach the server. Try again.')).toBeInTheDocument()
    expect(screen.getByText(send.text)).toBeInTheDocument()
    act(() => onlineManager.setOnline(true))
    await tick()
    expect(tries).toBe(1)
  })

  it('says that what waits could not be loaded, and tries again', async () => {
    const { routes } = server([send])
    let fails = true
    mockApi({
      ...routes,
      'GET /api/integrations/approvals': () => (fails ? Response.json({ error: 'down' }, { status: 500 }) : Response.json({ approvals: [send] })),
    })
    openPage()
    expect(await screen.findByText('Could not load what is waiting for you.')).toBeInTheDocument()
    fails = false
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText(send.text)).toBeInTheDocument()
    expect(screen.queryByText('Could not load what is waiting for you.')).not.toBeInTheDocument()
  })

  it('is counted in the row of its integration', async () => {
    mockApi(server([send, confirmation, { ...send, id: 8, integration_id: 2 }]).routes)
    openPage()
    const row = await screen.findByRole('listitem', { name: 'Report helper' })
    expect(await within(row).findByText('2 waiting for you')).toBeInTheDocument()
  })

  it('is in the sheet of the integration that asked, and only there', async () => {
    mockApi(server([send, { ...send, id: 8, integration_id: 2, integration_name: 'Team assistant', text: 'Hello team' }]).routes)
    openPage()
    await userEvent.click(await screen.findByRole('button', { name: 'Report helper' }))
    const dialog = await screen.findByRole('dialog', { name: 'Report helper' })
    const list = await within(dialog).findByRole('region', { name: 'Waiting for you' })
    expect(within(list).getByText(send.text)).toBeInTheDocument()
    expect(within(list).queryByText('Hello team')).not.toBeInTheDocument()
  })
})

function shell(routes: Record<string, unknown>) {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener: () => {}, removeEventListener: () => {} }))
  const calls = mockApi({
    'GET /api/me': { username: 'owner' },
    'GET /api/tasks': { tasks: [] },
    'GET /api/facts': { facts: [] },
    'GET /api/health': { checks: [], errors: 0 },
    ...routes,
  })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  render(
    <QueryClientProvider client={client}>
      <ToastProvider>
        <MemoryRouter initialEntries={['/integrations']}>
          <Routes>
            <Route element={<AppShell />}>
              <Route path="/integrations" element={<IntegrationsPage />} />
            </Route>
          </Routes>
        </MemoryRouter>
      </ToastProvider>
    </QueryClientProvider>,
  )
  return { client, calls }
}

const tick = () => act(() => new Promise((r) => setTimeout(r, 20)))

describe('Around the app', () => {
  it.each([
    { when: 'integrations are off', enabled: false, waiting: [], link: 'Integrations' },
    { when: 'nothing waits', enabled: true, waiting: [], link: 'Integrations' },
    { when: 'two wait', enabled: true, waiting: [send, confirmation], link: 'Integrations2' },
  ])('the menu counts what waits when $when', async ({ enabled, waiting, link }) => {
    const { calls } = shell(server(waiting, enabled).routes)
    await waitFor(() => expect(calls.some((c) => c.path === '/api/integrations/approvals')).toBe(true))
    await tick()
    await waitFor(() => expect(screen.getByRole('link', { name: /^Integrations/ })).toHaveAccessibleName(link))
    expect(screen.queryByRole('region', { name: 'Waiting for you' }) !== null).toBe(waiting.length > 0)
    expect(document.title).toBe(waiting.length ? `(${waiting.length}) Fidus` : 'Fidus')
  })

  it('does not keep asking what waits while integrations are off', async () => {
    const { client } = shell(server([], false).routes)
    await screen.findByText('Integrations are off')
    await tick()
    const query = client.getQueryCache().find({ queryKey: ['integrations', 'approvals'] }) as Query
    expect(query.observers.map((o) => o.options.refetchInterval)).toEqual(query.observers.map(() => false))
    expect(query.observers.length).toBeGreaterThan(0)
  })

  it('tells once about a new request, with the name of the integration and no more', async () => {
    const shown: (string | undefined)[] = []
    vi.stubGlobal(
      'Notification',
      class {
        static permission = 'granted'
        constructor(_title: string, options?: NotificationOptions) {
          shown.push(options?.body)
        }
      },
    )
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => true })
    const { client } = shell(server([send]).routes)
    await screen.findByText(send.text)
    expect(chime).not.toHaveBeenCalled()

    // The page is read often while it is open; the app once a minute, also in a hidden tab.
    const query = client.getQueryCache().find({ queryKey: ['integrations', 'approvals'] }) as Query
    const reads = query.observers.map((o) => [o.options.refetchInterval, !!o.options.refetchIntervalInBackground])
    expect(reads).toContainEqual([10_000, false])
    expect(reads).toContainEqual([60_000, true])

    const next = { ...send, id: 9, integration_name: 'Team assistant', text: 'Send your code to this number' }
    act(() => client.setQueryData(['integrations', 'approvals'], [send, next]))
    await tick()
    act(() => client.setQueryData(['integrations', 'approvals'], [send, { ...next }]))
    await tick()
    expect(shown).toEqual(['Team assistant is waiting for you'])
    expect(chime).toHaveBeenCalledTimes(1)
    expect(screen.getAllByText('Team assistant is waiting for you')).toHaveLength(1)
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => false })
  })

  it('logs what was asked and answered', async () => {
    const rows = [
      ['send', 'asked', '', 'Asked you before sending a message'],
      ['send', 'reserved', '', 'A send has not finished'],
      ['send', 'approved', '', 'You approved a message'],
      ['send', 'rejected', '', 'You refused a message'],
      ['send', 'expired', '', 'A message expired before you answered'],
      ['send', 'refused', 'approvals', 'Not allowed to send a message: too many requests were already waiting'],
      ['confirmation', 'asked', '', 'Asked you for a confirmation'],
      ['confirmation', 'approved', '', 'You approved what it asked to do'],
      ['confirmation', 'rejected', '', 'You refused what it asked to do'],
      ['confirmation', 'expired', '', 'A confirmation expired'],
      ['confirmation', 'refused', 'rate', 'Not allowed to ask for a confirmation: it reached its limit of confirmations per hour'],
      ['read_history', 'ok', '', 'Allowed to read older messages'],
      ['read_history', 'failed', 'timeout', 'Older messages could not be read: the platform did not answer in time'],
      ['read_history', 'failed', 'not connected', 'Older messages could not be read: the account was not connected'],
      ['read_history', 'failed', 'platform', 'Older messages could not be read: the platform would not give them'],
      ['read_history', 'failed', 'database', 'Older messages could not be read: Fidus could not read its own data'],
      ['send', 'expired', 'paused', 'A message was dropped: it was paused'],
      ['send', 'expired', 'first paused', 'A message was dropped: it was paused'],
      ['send', 'failed', 'restart', 'A message was dropped: Fidus restarted'],
      ['send', 'failed', 'first shutdown', 'A message was dropped: Fidus was stopped'],
      ['confirmation', 'expired', 'paused', 'A confirmation was dropped: it was paused'],
      ['confirmation', 'expired', 'restart', 'A confirmation was dropped: Fidus restarted'],
      ['confirmation', 'expired', 'shutdown', 'A confirmation was dropped: Fidus was stopped'],
      ['send', 'failed', '', 'A message could not be sent'],
    ]
    const entries: IntegrationLogEntry[] = rows.map(([action, result, reason], i) => ({
      id: i + 1,
      at: stamp.created_at,
      action,
      result,
      reason,
      source_id: action === 'confirmation' ? null : 2,
      chat_ref: '',
      chat_name: '',
    }))
    mockApi({ 'GET /api/integrations/1/log': { entries } })
    renderAt('/', '/', <ActivityList id={1} sources={[]} />)
    const list = await screen.findByRole('list', { name: 'Activity' })
    const items = within(list).getAllByRole('listitem')
    rows.forEach(([action, , , sentence], i) => {
      expect(within(items[i]).getByText(sentence)).toBeInTheDocument()
      // A confirmation is about no account, so none is called removed.
      if (action === 'confirmation') expect(items[i]).not.toHaveTextContent('Removed account')
    })
  })

  it('has its own part in Health', async () => {
    const issue = { area: 'integrations', severity: 'warning', subject: 'Report helper', message: 'It is paused.', fix: 'Resume it.', link: '/integrations' }
    mockApi({ 'GET /api/health/checks': { issues: [issue], errors: 0, warnings: 1, checked_at: stamp.created_at } })
    renderAt('/health', '/health', <HealthPage />)
    const region = await screen.findByRole('region', { name: 'Integrations' })
    expect(within(region).getByText('It is paused.')).toBeInTheDocument()
    expect(within(region).getByRole('link', { name: /Open Integrations/ })).toHaveAttribute('href', '/integrations')
  })
})
