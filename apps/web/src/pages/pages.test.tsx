import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, onTestFinished, vi } from 'vitest'
import type { Provider, Source, Task } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import AgentsPage from './AgentsPage'
import BoardPage from './BoardPage'
import FlowPage from './FlowPage'
import LoginPage from './LoginPage'
import SourcesPage from './SourcesPage'
import SummaryPage from './SummaryPage'

afterEach(() => vi.unstubAllGlobals())

const gmail: Source = {
  id: 1,
  name: 'Gmail trabajo',
  kind: 'gmail',
  enabled: true,
  provider_id: 1,
  sync_minutes: null,
  instructions: '',
  filter_mode: 'all',
  selected_chats: 0,
  status: 'connected',
  account: '',
  last_error: '',
  ...stamp,
}
const whatsapp: Source = {
  id: 2,
  name: 'WhatsApp',
  kind: 'whatsapp',
  enabled: false,
  provider_id: null,
  sync_minutes: null,
  instructions: '',
  filter_mode: 'allow',
  selected_chats: 1,
  status: 'disconnected',
  account: '',
  last_error: '',
  ...stamp,
}
const claude: Provider = { id: 1, name: 'Claude', kind: 'claude_code', base_url: 'http://claude:8080', model: 'haiku', has_api_key: false, areas: [], ...stamp }
const openrouter: Provider = {
  id: 2,
  name: 'OpenRouter',
  kind: 'openai',
  base_url: 'https://openrouter.ai/api/v1',
  model: 'x/y',
  has_api_key: true,
  areas: [],
  ...stamp,
}
const task = (over: Partial<Task>): Task => ({
  id: 1,
  title: 'Tarea',
  notes: '',
  area: '',
  status: 'todo',
  priority: '',
  position: 1,
  source_id: null,
  ...stamp,
  ...over,
})

describe('LoginPage', () => {
  it('sends the six digits as one code', async () => {
    const calls = mockApi({ 'POST /api/auth/login': () => new Response(null, { status: 204 }) })
    renderAt('/login', '/login', <LoginPage />)
    await userEvent.type(screen.getByLabelText('Username'), 'owner')
    await userEvent.type(screen.getByLabelText('Password'), 'correct horse')
    const entrar = screen.getByRole('button', { name: 'Sign in' })
    expect(entrar).toBeDisabled()
    await userEvent.click(screen.getByLabelText('Digit 1'))
    await userEvent.paste('123456')
    await userEvent.click(entrar)
    expect(calls).toContainEqual(expect.objectContaining({ path: '/api/auth/login', body: { username: 'owner', password: 'correct horse', code: '123456' } }))
  })

  it('shows and hides the password', async () => {
    renderAt('/login', '/login', <LoginPage />)
    const field = screen.getByLabelText('Password')
    await userEvent.type(field, 'correct horse')
    expect(field).toHaveAttribute('type', 'password')
    await userEvent.click(screen.getByRole('button', { name: 'Show password' }))
    expect(field).toHaveAttribute('type', 'text')
    expect(field).toHaveValue('correct horse')
    expect(screen.getByRole('button', { name: 'Hide password' })).toHaveAttribute('aria-pressed', 'true')
    await userEvent.click(screen.getByRole('button', { name: 'Hide password' }))
    expect(field).toHaveAttribute('type', 'password')
  })

  it('clears the code and explains a wrong login', async () => {
    mockApi({ 'POST /api/auth/login': () => Response.json({ error: 'nope' }, { status: 401 }) })
    renderAt('/login', '/login', <LoginPage />)
    await userEvent.type(screen.getByLabelText('Username'), 'owner')
    await userEvent.type(screen.getByLabelText('Password'), 'x')
    await userEvent.click(screen.getByLabelText('Digit 1'))
    await userEvent.paste('111111')
    await userEvent.click(screen.getByRole('button', { name: 'Sign in' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Wrong username, password or code')
    expect(screen.getByLabelText('Digit 1')).toHaveValue('')
  })
})

describe('BoardPage', () => {
  const tasks = [
    task({ id: 1, title: 'Revisar presupuesto', status: 'review', source_id: 1, area: 'trabajo', priority: 'high' }),
    task({ id: 2, title: 'Pagar factura', status: 'todo', area: 'personal' }),
    task({ id: 3, title: 'Contador', status: 'waiting', area: 'personal' }),
  ]
  const routes = { 'GET /api/tasks': { tasks }, 'GET /api/sources': { sources: [gmail] } }

  it('shows where a proposal came from and accepts it', async () => {
    let list = tasks
    const calls = mockApi({
      ...routes,
      'GET /api/tasks': () => Response.json({ tasks: list }),
      'POST /api/tasks/1/accept': () => {
        list = list.map((t) => (t.id === 1 ? { ...t, status: 'todo' as const, position: 0 } : t))
        return Response.json(list[0])
      },
    })
    renderAt('/board', '/board', <BoardPage />)
    const card = await screen.findByRole('article', { name: 'Revisar presupuesto' })
    expect(within(card).getByText(/Gmail trabajo · suggestion/)).toBeInTheDocument()
    await userEvent.click(within(card).getByRole('button', { name: /Accept/ }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/tasks/1/accept' }))
    const pending = screen.getByRole('region', { name: 'To do' })
    await waitFor(() => expect(within(pending).getByRole('article', { name: 'Revisar presupuesto' })).toBeInTheDocument())
  })

  it('discards a proposal', async () => {
    let list = tasks
    const calls = mockApi({
      ...routes,
      'GET /api/tasks': () => Response.json({ tasks: list }),
      'POST /api/tasks/1/discard': () => {
        list = list.filter((t) => t.id !== 1)
        return new Response(null, { status: 204 })
      },
    })
    renderAt('/board', '/board', <BoardPage />)
    const card = await screen.findByRole('article', { name: 'Revisar presupuesto' })
    await userEvent.click(within(card).getByRole('button', { name: /Dismiss/ }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/tasks/1/discard' }))
    await waitFor(() => expect(screen.queryByRole('article', { name: 'Revisar presupuesto' })).not.toBeInTheDocument())
  })

  it('filters with views and search kept in the address', async () => {
    mockApi(routes)
    renderAt('/board?view=waiting', '/board', <BoardPage />)
    expect(await screen.findByRole('article', { name: 'Contador' })).toBeInTheDocument()
    expect(screen.queryByRole('article', { name: 'Pagar factura' })).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Board' }))
    await userEvent.type(screen.getByRole('searchbox'), 'factura')
    expect(await screen.findByRole('article', { name: 'Pagar factura' })).toBeInTheDocument()
    expect(screen.queryByRole('article', { name: 'Contador' })).not.toBeInTheDocument()
  })

  it('opens a task by clicking anywhere on its card, but not from its buttons', async () => {
    const calls = mockApi({
      ...routes,
      'GET /api/tasks/2': { task: tasks[1], context: [], updates: [] },
      'GET /api/tasks/1': { task: tasks[0], context: [], updates: [] },
      'POST /api/tasks/1/accept': tasks[0],
    })
    renderAt('/board', '/board', <BoardPage />)
    const card = await screen.findByRole('article', { name: 'Pagar factura' })
    expect(card).toHaveClass('cursor-pointer')
    await userEvent.click(within(card).getByText('personal'))
    expect(await screen.findByRole('dialog', { name: 'Pagar factura' })).toBeInTheDocument()
    await userEvent.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())

    const proposal = screen.getByRole('article', { name: 'Revisar presupuesto' })
    await userEvent.click(within(proposal).getByRole('button', { name: /Accept/ }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/tasks/1/accept' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('opens the detail with the original context', async () => {
    mockApi({
      ...routes,
      'GET /api/tasks/1': {
        task: tasks[0],
        context: [
          {
            id: 9,
            kind: 'email',
            author: 'Laura',
            subject: 'Presupuesto Q1',
            body: 'antes del viernes',
            link: 'https://mail.google.com/mail/u/0/#all/abc',
            sent_at: '2026-12-11T13:14:00Z',
            source_id: 1,
          },
        ],
      },
    })
    renderAt('/board?task=1', '/board', <BoardPage />)
    const dialog = await screen.findByRole('dialog', { name: 'Revisar presupuesto' })
    expect(await within(dialog).findByText('Presupuesto Q1')).toBeInTheDocument()
    expect(within(dialog).getByRole('link', { name: /Open original/ })).toHaveAttribute('href', 'https://mail.google.com/mail/u/0/#all/abc')
    expect(within(dialog).getByRole('link', { name: /Open original/ })).toHaveAttribute('rel', 'noopener noreferrer')
  })

  it('puts the original context last, so the fields stay at the top however long it is', async () => {
    mockApi({
      ...routes,
      'GET /api/tasks/1': {
        task: tasks[0],
        context: [{ id: 9, kind: 'message', author: 'Laura', subject: '', body: 'antes del viernes', link: '', sent_at: '2026-12-11T13:14:00Z', source_id: 1 }],
        updates: [{ id: 3, detail: 'Laura confirmó el monto', at: '2026-12-12T10:00:00Z', source_id: 1 }],
      },
    })
    renderAt('/board?task=1', '/board', <BoardPage />)
    const dialog = await screen.findByRole('dialog', { name: 'Revisar presupuesto' })
    const context = await within(dialog).findByRole('heading', { name: 'Original context' })
    const follows = (a: Node, b: Node) => (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0
    expect(follows(within(dialog).getByLabelText('Title'), context)).toBe(true)
    expect(follows(within(dialog).getByText('Created'), context)).toBe(true)
    expect(follows(within(dialog).getByRole('heading', { name: 'Updates' }), context)).toBe(true)
  })

  it('folds the updates and the context, the context closed at first with how many messages it holds', async () => {
    mockApi({
      ...routes,
      'GET /api/tasks/1': {
        task: tasks[0],
        context: [
          { id: 9, kind: 'message', author: 'Laura', subject: '', body: 'antes del viernes', link: '', sent_at: '2026-12-11T13:14:00Z', source_id: 1 },
          { id: 10, kind: 'message', author: 'Laura', subject: '', body: 'gracias', link: '', sent_at: '2026-12-11T13:15:00Z', source_id: 1 },
        ],
        updates: [{ id: 3, detail: 'Laura confirmó el monto', at: '2026-12-12T10:00:00Z', source_id: 1 }],
      },
    })
    renderAt('/board?task=1', '/board', <BoardPage />)
    const dialog = await screen.findByRole('dialog', { name: 'Revisar presupuesto' })
    const context = (await within(dialog).findByText('Original context')).closest('details')!
    const updates = within(dialog).getByText('Updates').closest('details')!
    expect(context).not.toHaveAttribute('open')
    expect(within(context).getByText('2')).toBeInTheDocument()
    expect(updates).toHaveAttribute('open')
    await userEvent.click(within(context).getByText('Original context'))
    expect(context).toHaveAttribute('open')
    await userEvent.click(within(updates).getByText('Updates'))
    expect(updates).not.toHaveAttribute('open')
  })

  it('wraps long links inside a context card and folds a long one behind Read more', async () => {
    const long = [
      'New comment on pull request:',
      'https://bitbucket.org/team/services/pull-requests/24567?link_source=email#comment-925673478',
      ...Array.from({ length: 20 }, (_, i) => `line ${i}`),
    ].join('\n')
    mockApi({
      ...routes,
      'GET /api/tasks/1': {
        task: tasks[0],
        context: [
          {
            id: 9,
            kind: 'email',
            author: 'Miguel',
            subject: 'Re: [Bitbucket] Pull request #24567',
            body: long,
            link: '',
            sent_at: '2026-12-14T15:32:00Z',
            source_id: 1,
          },
          { id: 10, kind: 'message', author: 'Laura', subject: '', body: 'gracias', link: '', sent_at: '2026-12-14T15:33:00Z', source_id: 1 },
        ],
        updates: [],
      },
    })
    renderAt('/board?task=1', '/board', <BoardPage />)
    const dialog = await screen.findByRole('dialog', { name: 'Revisar presupuesto' })
    await userEvent.click(await within(dialog).findByText('Original context'))
    const [email, chat] = within(dialog).getAllByRole('article')
    const body = within(email)
      .getByText(/New comment on pull request/)
      .closest('[data-body]')!
    expect(body).toHaveClass('[overflow-wrap:anywhere]')
    expect(body).toHaveClass('line-clamp-[8]')
    const more = within(email).getByRole('button', { name: 'Read more' })
    expect(more).toHaveAttribute('aria-expanded', 'false')
    await userEvent.click(more)
    expect(body).not.toHaveClass('line-clamp-[8]')
    expect(within(email).getByRole('button', { name: 'Show less' })).toHaveAttribute('aria-expanded', 'true')
    expect(within(chat).queryByRole('button', { name: 'Read more' })).not.toBeInTheDocument()
    expect(within(chat).getByText('gracias').closest('[data-body]')).toHaveClass('[overflow-wrap:anywhere]')
  })

  it('renders the context as markdown without running or loading anything from it', async () => {
    const body = [
      '**bold** and `code` and [docs](https://example.com/docs)',
      'second line',
      '<script>alert(1)</script><b>raw</b>',
      '![pixel](https://tracker.example.com/p.png)',
      '[bad](javascript:alert(1)) [local](/settings)',
      '- one',
      '- two',
    ].join('\n')
    mockApi({
      ...routes,
      'GET /api/tasks/1': {
        task: tasks[0],
        context: [{ id: 9, kind: 'message', author: 'Ana', subject: '', body, link: '', sent_at: '2026-12-14T15:32:00Z', source_id: 1 }],
        updates: [],
      },
    })
    renderAt('/board?task=1', '/board', <BoardPage />)
    const dialog = await screen.findByRole('dialog', { name: 'Revisar presupuesto' })
    await userEvent.click(await within(dialog).findByText('Original context'))
    const card = within(dialog).getByRole('article')
    expect(within(card).getByText('bold').tagName).toBe('STRONG')
    expect(within(card).getByText('code').tagName).toBe('CODE')
    const docs = within(card).getByRole('link', { name: 'docs' })
    expect(docs).toHaveAttribute('href', 'https://example.com/docs')
    expect(docs).toHaveAttribute('target', '_blank')
    expect(docs).toHaveAttribute('rel', 'noopener noreferrer')
    expect(card.querySelector('br')).not.toBeNull()
    expect(card.querySelector('script, img')).toBeNull()
    expect(within(card).queryByText('raw')).toBeNull()
    expect(within(card).getByRole('link', { name: /pixel/ })).toHaveAttribute('href', 'https://tracker.example.com/p.png')
    expect(within(card).queryByRole('link', { name: 'bad' })).toBeNull()
    expect(within(card).queryByRole('link', { name: 'local' })).toBeNull()
    expect(within(card).getAllByRole('listitem')).toHaveLength(2)
  })

  it('lets a long title wrap, keeps it one line of text, and still saves with Enter', async () => {
    const long = 'Address Miguel review comments on PR #24567 (HMA-8985: show setup guide links for every integration)'
    const calls = mockApi({
      ...routes,
      'GET /api/tasks/2': { task: tasks[1], context: [], updates: [] },
      'PATCH /api/tasks/2': tasks[1],
    })
    renderAt('/board?task=2', '/board', <BoardPage />)
    const dialog = await screen.findByRole('dialog', { name: 'Pagar factura' })
    const title = within(dialog).getByLabelText('Title')
    expect(title.tagName).toBe('TEXTAREA')
    expect(title).toHaveClass('field-sizing-content')
    await userEvent.clear(title)
    await userEvent.click(title)
    await userEvent.paste(long + '\nsecond')
    expect(title).toHaveValue(long + ' second')
    await userEvent.keyboard('{Enter}')
    await waitFor(() =>
      expect(calls).toContainEqual(
        expect.objectContaining({ method: 'PATCH', path: '/api/tasks/2', body: expect.objectContaining({ title: long + ' second' }) }),
      ),
    )
  })

  it('offers a date an agent proposed, and only the owner moves the task to it', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-12-01T12:00:00Z'))
    onTestFinished(() => {
      vi.useRealTimers()
    })
    const proposed = { ...tasks[1], due: '2026-12-18T17:00:00Z', proposed_due: '2026-12-23T17:00:00Z' }
    const calls = mockApi({
      ...routes,
      'GET /api/tasks': { tasks: [tasks[0], proposed, tasks[2]] },
      'GET /api/tasks/2': { task: proposed, context: [], updates: [] },
      'POST /api/tasks/2/due/accept': { ...proposed, due: proposed.proposed_due, proposed_due: undefined },
      'POST /api/tasks/2/due/dismiss': { ...proposed, proposed_due: undefined },
    })
    renderAt('/board?task=2', '/board', <BoardPage />)
    const card = await screen.findByRole('article', { name: 'Pagar factura' })
    expect(within(card).getByText(/New date\?/)).toBeInTheDocument()
    const dialog = await screen.findByRole('dialog', { name: 'Pagar factura' })
    const banner = within(dialog).getByRole('region', { name: /New date proposed/ })
    expect(banner).toHaveTextContent(/Dec 23/)
    expect(banner).toHaveTextContent(/Dec 18/)
    await userEvent.click(within(banner).getByRole('button', { name: 'Use this date' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/tasks/2/due/accept' }))
    await userEvent.click(within(banner).getByRole('button', { name: 'Keep current' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/tasks/2/due/dismiss' }))
  })

  it('creates a task from the dialog', async () => {
    const calls = mockApi({ ...routes, 'POST /api/tasks': task({ id: 9, title: 'Nueva' }) })
    renderAt('/board?new=1&status=doing', '/board', <BoardPage />)
    const dialog = await screen.findByRole('dialog', { name: 'New task' })
    await userEvent.type(within(dialog).getByLabelText('Title'), 'Enviar el informe')
    await userEvent.click(within(dialog).getByRole('button', { name: /Create task/ }))
    expect(calls).toContainEqual(
      expect.objectContaining({ method: 'POST', path: '/api/tasks', body: expect.objectContaining({ title: 'Enviar el informe', status: 'doing' }) }),
    )
  })
})

describe('SummaryPage', () => {
  it('counts what needs attention and shows activity', async () => {
    mockApi({
      'GET /api/tasks': { tasks: [task({ id: 1, status: 'review' }), task({ id: 2, status: 'review' })] },
      'GET /api/memory': { facts: [{ id: 1, text: 'x', area: '', status: 'proposed', source: 'Telegram', source_id: null, ...stamp }] },
      'GET /api/sources': { sources: [gmail, whatsapp] },
      'GET /api/stats': {
        days: Array.from({ length: 14 }, (_, i) => ({ date: new Date(Date.UTC(2026, 10, 28 + i)).toISOString().slice(0, 10), count: i === 13 ? 2 : 0 })),
        sources: [{ source_id: 1, tasks: 2, facts: 0 }],
      },
      'GET /api/activity': {
        activity: [
          { id: 1, at: '2026-12-11T10:00:00Z', kind: 'task_proposed', subject: 'Revisar presupuesto', detail: '', task_id: 1, fact_id: null, source_id: 1 },
        ],
      },
    })
    renderAt('/', '/', <SummaryPage />)
    const review = await screen.findByRole('link', { name: /To review/ })
    await waitFor(() => expect(review).toHaveTextContent('2'))
    expect(screen.getByRole('link', { name: /Active sources/ })).toHaveTextContent('1/2')
    expect(await screen.findByText(/“Revisar presupuesto”/)).toBeInTheDocument()
    expect(screen.getByRole('img', { name: /Suggestions per day/ })).toBeInTheDocument()
  })
})

describe('SourcesPage', () => {
  it('routes a source to an agent and cannot enable one without an agent', async () => {
    const calls = mockApi({
      'GET /api/sources': { sources: [gmail, whatsapp] },
      'GET /api/providers': { providers: [claude, openrouter] },
      'PATCH /api/sources/1': gmail,
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    expect(await screen.findByRole('switch', { name: 'WhatsApp on' })).toBeDisabled()
    await userEvent.click(screen.getByRole('switch', { name: 'Gmail trabajo on' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', path: '/api/sources/1', body: { enabled: false } }))
    await userEvent.click(screen.getByRole('button', { name: 'Edit Gmail trabajo' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit Gmail trabajo' })
    await userEvent.click(within(dialog).getByRole('combobox', { name: 'Agent' }))
    await userEvent.click(screen.getByRole('option', { name: 'OpenRouter' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await vi.waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', path: '/api/sources/1', body: { provider_id: 2 } })))
  })

  it('chooses the chats a source may read', async () => {
    const calls = mockApi({
      'GET /api/sources': { sources: [gmail, whatsapp] },
      'GET /api/providers': { providers: [claude] },
      'GET /api/sources/2/chats': {
        chats: [
          { ref: 'a', name: 'Mamá', kind: 'person', selected: true },
          { ref: 'b', name: 'Equipo', kind: 'group', selected: false },
        ],
      },
      'PUT /api/sources/2/filter': whatsapp,
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Only 1' }))
    const dialog = await screen.findByRole('dialog', { name: 'Choose chats' })
    await userEvent.click(await within(dialog).findByRole('checkbox', { name: /Equipo/ }))
    await userEvent.click(within(dialog).getByRole('radio', { name: /All but these/ }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'PUT', path: '/api/sources/2/filter', body: { mode: 'block', chats: ['a', 'b'] } }))
  })
})

describe('SourcesPage read-only pill', () => {
  const helper = (capabilities: string[]) => ({
    id: 1,
    manifest: { description: '', commands: [], capabilities },
    grants: [{ source_id: 1, capabilities }],
  })
  it.each([
    { when: 'no integration can send', list: { enabled: true, integrations: [helper(['events.messages'])] }, pill: true },
    { when: 'one can send', list: { enabled: true, integrations: [helper(['send.reply'])] }, pill: false },
    { when: 'it cannot tell', list: () => Response.json({ error: 'internal error' }, { status: 500 }), pill: false },
  ])('is shown only when nothing but Fidus can write: $when', async ({ list, pill }) => {
    mockApi({ 'GET /api/sources': { sources: [gmail] }, 'GET /api/providers': { providers: [claude] }, 'GET /api/integrations': list })
    renderAt('/sources', '/sources', <SourcesPage />)
    await screen.findByRole('list', { name: 'Sources' })
    await waitFor(() => expect(screen.queryByText('Read-only') !== null).toBe(pill))
  })
})

describe('AgentsPage', () => {
  it('never shows a key and tests the connection', async () => {
    const calls = mockApi({
      'GET /api/providers': { providers: [openrouter] },
      'GET /api/sources': { sources: [] },
      'POST /api/providers/2/check': { ok: false, status: 401, latency_ms: 80 },
    })
    renderAt('/agents', '/agents', <AgentsPage />)
    const card = await screen.findByRole('article', { name: 'OpenRouter' })
    expect(within(card).getByText(/encrypted/)).toBeInTheDocument()
    await userEvent.click(within(card).getByRole('button', { name: 'Edit OpenRouter' }))
    const sheet = await screen.findByRole('dialog', { name: 'OpenRouter' })
    expect(within(sheet).getByLabelText('API key')).toHaveValue('')
    expect(within(sheet).getByLabelText('API key')).toHaveAttribute('type', 'password')
    await userEvent.click(within(sheet).getByRole('button', { name: 'Test connection' }))
    expect(await within(sheet).findByText('The key is not valid or lacks permission.')).toBeInTheDocument()
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/providers/2/check' }))
  })

  it('creates an agent from a preset', async () => {
    const calls = mockApi({ 'GET /api/providers': { providers: [] }, 'GET /api/sources': { sources: [] }, 'POST /api/providers': { ...openrouter, id: 7 } })
    renderAt('/agents', '/agents', <AgentsPage />)
    await userEvent.click((await screen.findAllByRole('button', { name: /Add agent/ }))[0])
    const dialog = await screen.findByRole('dialog', { name: 'New agent' })
    await userEvent.click(within(dialog).getByRole('radio', { name: /Ollama/ }))
    expect(within(dialog).getByLabelText('Base URL')).toHaveValue('http://localhost:11434/v1')
    await userEvent.type(within(dialog).getByLabelText('Model'), 'llama3.2')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save agent' }))
    expect(calls).toContainEqual(
      expect.objectContaining({
        method: 'POST',
        path: '/api/providers',
        body: { name: 'Ollama', kind: 'openai', base_url: 'http://localhost:11434/v1', model: 'llama3.2' },
      }),
    )
  })
})

describe('FlowPage', () => {
  it('draws sources and agents and opens a node to reroute it', async () => {
    const calls = mockApi({
      'GET /api/sources': { sources: [gmail, whatsapp] },
      'GET /api/providers': { providers: [claude, openrouter] },
      'GET /api/stats': { days: [], sources: [] },
      'PATCH /api/sources/1': gmail,
    })
    renderAt('/flow', '/flow', <FlowPage />)
    await userEvent.click(await screen.findByRole('button', { name: /Gmail trabajo/ }))
    const panel = screen.getByRole('complementary', { name: 'Source Gmail trabajo' })
    await userEvent.click(within(panel).getByRole('combobox', { name: 'Agent' }))
    await userEvent.click(screen.getByRole('option', { name: 'OpenRouter' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', path: '/api/sources/1', body: { provider_id: 2 } }))
    expect(screen.getByText('Assign an agent')).toBeInTheDocument()
  })

  it('moves the graph inside a fixed canvas instead of scrolling the page', async () => {
    mockApi({
      'GET /api/sources': { sources: [gmail, whatsapp] },
      'GET /api/providers': { providers: [claude, openrouter] },
    })
    renderAt('/flow', '/flow', <FlowPage />)
    await screen.findByRole('button', { name: /Gmail trabajo/ })
    const canvas = screen.getByRole('region', { name: 'Canvas' })
    const layer = screen.getByTestId('flow-layer')
    expect(canvas).toHaveClass('overflow-hidden')
    expect(layer).toHaveStyle({ transform: 'translate(0px, 0px)' })

    fireEvent.pointerDown(canvas, { button: 0, pointerId: 1, clientX: 100, clientY: 100 })
    fireEvent.pointerMove(canvas, { pointerId: 1, clientX: 160, clientY: 70 })
    fireEvent.pointerUp(canvas, { pointerId: 1 })
    expect(layer).toHaveStyle({ transform: 'translate(60px, -30px)' })

    fireEvent.wheel(canvas, { deltaX: 10, deltaY: 20 })
    expect(layer).toHaveStyle({ transform: 'translate(50px, -50px)' })

    canvas.focus()
    await userEvent.keyboard('{ArrowLeft}')
    expect(layer).toHaveStyle({ transform: 'translate(90px, -50px)' })

    fireEvent.wheel(canvas, { deltaY: -100, ctrlKey: true })
    expect(screen.getByText('115%')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Actual size' }))
    expect(layer).toHaveStyle({ transform: 'translate(0px, 0px)' })
    expect(screen.getByText('100%')).toBeInTheDocument()
  })
})

vi.mock('@/lib/redirect', () => ({ redirect: vi.fn() }))

describe('SourcesPage connections', () => {
  it('sends Gmail to Google to connect', async () => {
    const { redirect } = await import('@/lib/redirect')
    const gmailOff: Source = { ...gmail, status: 'disconnected', account: '', last_error: '' }
    const calls = mockApi({
      'GET /api/sources': { sources: [gmailOff] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/1/connect': { auth_url: 'https://accounts.example/auth?state=s' },
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect Gmail trabajo' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/sources/1/connect' }))
    await waitFor(() => expect(redirect).toHaveBeenCalledWith('https://accounts.example/auth?state=s'))
  })

  it('explains when Google sign-in is not set up', async () => {
    const gmailOff: Source = { ...gmail, status: 'disconnected', account: '', last_error: '' }
    mockApi({
      'GET /api/sources': { sources: [gmailOff] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/1/connect': () => Response.json({ error: 'google sign-in is not configured' }, { status: 503 }),
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect Gmail trabajo' }))
    expect(await screen.findByText(/GOOGLE_CLIENT_ID/)).toBeInTheDocument()
  })

  it('shows the account, syncs on demand and reports errors', async () => {
    const connected: Source = { ...gmail, account: 'owner@example.com', last_error: '' }
    const broken: Source = { ...gmail, id: 3, name: 'Gmail personal', status: 'error', account: 'me@example.com', last_error: 'gmail answered 401' }
    const calls = mockApi({
      'GET /api/sources': { sources: [connected, broken] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/1/sync': { new: 4, tasks: 2, facts: 1, source: connected },
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    expect(await screen.findByText('owner@example.com')).toBeInTheDocument()
    expect(screen.getByText('gmail answered 401')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Sync Gmail trabajo now' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/sources/1/sync' }))
    expect(await screen.findByText('4 new messages · 2 tasks · 1 fact suggested')).toBeInTheDocument()
  })

  it('confirms a connection when Google sends the owner back', async () => {
    mockApi({ 'GET /api/sources': { sources: [{ ...gmail, account: 'owner@example.com', last_error: '' }] }, 'GET /api/providers': { providers: [claude] } })
    renderAt('/sources?connected=1', '/sources', <SourcesPage />)
    expect(await screen.findByText('Gmail trabajo is connected')).toBeInTheDocument()
  })
})

describe('SourcesPage live connections', () => {
  const telegram: Source = { ...whatsapp, id: 4, name: 'Telegram', kind: 'telegram', filter_mode: 'all', selected_chats: 0 }

  it('shows the WhatsApp QR code to scan', async () => {
    const calls = mockApi({
      'GET /api/sources': { sources: [whatsapp] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/2/connect': { step: 'qr' },
      'GET /api/sources/2/link': { step: 'qr', qr: 'data:image/png;base64,AAAA' },
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect WhatsApp' }))
    const dialog = await screen.findByRole('dialog', { name: 'Link WhatsApp' })
    expect(await within(dialog).findByRole('img', { name: 'WhatsApp QR code' })).toHaveAttribute('src', 'data:image/png;base64,AAAA')
    expect(within(dialog).getByText(/Linked devices/)).toBeInTheDocument()
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/sources/2/connect' }))
  })

  it('closes and confirms once WhatsApp is linked', async () => {
    mockApi({
      'GET /api/sources': { sources: [whatsapp] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/2/connect': { step: 'qr' },
      'GET /api/sources/2/link': { step: 'connected' },
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect WhatsApp' }))
    expect(await screen.findByText('WhatsApp is connected')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('offers a new code when the QR expires', async () => {
    const calls = mockApi({
      'GET /api/sources': { sources: [whatsapp] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/2/connect': { step: 'qr' },
      'GET /api/sources/2/link': { step: 'expired' },
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect WhatsApp' }))
    const dialog = await screen.findByRole('dialog', { name: 'Link WhatsApp' })
    expect(await within(dialog).findByText('The code expired before it was scanned.')).toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('button', { name: 'New code' }))
    expect(calls.filter((c) => c.path === '/api/sources/2/connect')).toHaveLength(2)
  })

  it('signs in to Telegram with the phone, the code and the password', async () => {
    const answers = [
      Response.json({ step: 'code' }),
      Response.json({ error: 'That code is not right' }, { status: 422 }),
      Response.json({ step: 'password', hint: 'pet name' }),
      Response.json({ step: 'connected' }),
    ]
    const calls = mockApi({
      'GET /api/sources': { sources: [telegram] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/4/connect': { step: 'phone' },
      'POST /api/sources/4/link': () => answers.shift()!,
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect Telegram' }))
    const dialog = await screen.findByRole('dialog', { name: 'Sign in to Telegram' })

    await userEvent.type(within(dialog).getByLabelText('Phone number'), '+5491100000000')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Send code' }))
    const code = await within(dialog).findByLabelText('Code')
    await userEvent.type(code, '11111')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Continue' }))
    expect(await within(dialog).findByText('That code is not right')).toBeInTheDocument()

    await userEvent.clear(within(dialog).getByLabelText('Code'))
    await userEvent.type(within(dialog).getByLabelText('Code'), '22222')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Continue' }))
    const pass = await within(dialog).findByLabelText('Two-step password')
    expect(within(dialog).getByText('Hint: pet name')).toBeInTheDocument()
    await userEvent.type(pass, 'secret')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Continue' }))

    expect(await screen.findByText('Telegram is connected')).toBeInTheDocument()
    expect(calls.filter((c) => c.path === '/api/sources/4/link').map((c) => c.body)).toEqual([
      { value: '+5491100000000' },
      { value: '11111' },
      { value: '22222' },
      { value: 'secret' },
    ])
  })

  it('signs in to Telegram with a QR code when the code does not come', async () => {
    const polls = [Response.json({ step: 'qr', qr: 'data:image/png;base64,NEXT' }), Response.json({ step: 'password', hint: 'pet name' })]
    const calls = mockApi({
      'GET /api/sources': { sources: [telegram] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/4/connect': { step: 'phone' },
      'POST /api/sources/4/link': (body: unknown) =>
        Response.json((body as { value: string }).value === 'secret' ? { step: 'connected' } : { step: 'code', hint: 'Telegram sent the code by SMS.' }),
      'POST /api/sources/4/link/qr': { step: 'qr', qr: 'data:image/png;base64,FIRST' },
      'GET /api/sources/4/link': () => polls.shift() ?? Response.json({ step: 'password', hint: 'pet name' }),
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect Telegram' }))
    const dialog = await screen.findByRole('dialog', { name: 'Sign in to Telegram' })
    await userEvent.type(within(dialog).getByLabelText('Phone number'), '+5491100000000')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Send code' }))
    expect(await within(dialog).findByText('Telegram sent the code by SMS.')).toBeInTheDocument()

    await userEvent.click(within(dialog).getByRole('button', { name: 'Use a QR code instead' }))
    expect(await within(dialog).findByRole('img', { name: 'Telegram QR code' })).toBeInTheDocument()
    expect(within(dialog).getByText('Go to Settings › Devices › Link Desktop Device.')).toBeInTheDocument()

    const pass = await within(dialog).findByLabelText('Two-step password', {}, { timeout: 5000 })
    expect(within(dialog).getByText('Hint: pet name')).toBeInTheDocument()
    await userEvent.type(pass, 'secret')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Continue' }))
    expect(await screen.findByText('Telegram is connected')).toBeInTheDocument()
    expect(calls.filter((c) => c.path === '/api/sources/4/link/qr')).toHaveLength(1)
  })

  it('explains when Telegram is not set up', async () => {
    mockApi({
      'GET /api/sources': { sources: [telegram] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/4/connect': () => Response.json({ error: 'telegram sign-in is not configured' }, { status: 503 }),
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect Telegram' }))
    expect(await screen.findByText(/TELEGRAM_APP_ID/)).toBeInTheDocument()
  })
})

describe('SourcesPage connection label', () => {
  it('does not call a broken source connected', async () => {
    const broken: Source = { ...gmail, status: 'error', account: '', last_error: 'session gone' }
    mockApi({ 'GET /api/sources': { sources: [broken] }, 'GET /api/providers': { providers: [claude] } })
    renderAt('/sources', '/sources', <SourcesPage />)
    expect(await screen.findByText('Not working')).toBeInTheDocument()
    expect(screen.queryByText('Connected')).not.toBeInTheDocument()
  })
})

describe('SourcesPage link recovery', () => {
  const telegram: Source = { ...whatsapp, id: 4, name: 'Telegram', kind: 'telegram', filter_mode: 'all', selected_chats: 0 }

  it('shows a fresh QR code after asking for a new one', async () => {
    let linked = 0
    mockApi({
      'GET /api/sources': { sources: [whatsapp] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/2/connect': () => {
        linked++
        return Response.json({ step: 'qr' })
      },
      'GET /api/sources/2/link': () => Response.json(linked > 1 ? { step: 'qr', qr: 'data:image/png;base64,NEW' } : { step: 'expired' }),
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect WhatsApp' }))
    const dialog = await screen.findByRole('dialog', { name: 'Link WhatsApp' })
    await userEvent.click(await within(dialog).findByRole('button', { name: 'New code' }))
    expect(await within(dialog).findByRole('img', { name: 'WhatsApp QR code' })).toHaveAttribute('src', 'data:image/png;base64,NEW')
  })

  it('goes back to the phone step when the code expired', async () => {
    const answers = [Response.json({ step: 'code' }), Response.json({ error: 'The code expired; start again', step: 'phone' }, { status: 422 })]
    mockApi({
      'GET /api/sources': { sources: [telegram] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/4/connect': { step: 'phone' },
      'POST /api/sources/4/link': () => answers.shift()!,
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect Telegram' }))
    const dialog = await screen.findByRole('dialog', { name: 'Sign in to Telegram' })
    await userEvent.type(within(dialog).getByLabelText('Phone number'), '+5491100000000')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Send code' }))
    await userEvent.type(await within(dialog).findByLabelText('Code'), '11111')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Continue' }))
    expect(await within(dialog).findByText('The code expired; start again')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('Phone number')).toBeInTheDocument()
  })

  it('starts over cleanly after a failed sign-in', async () => {
    const answers = [
      Response.json({ step: 'code' }),
      Response.json({ error: 'This Telegram account is already linked to another source', step: 'failed' }, { status: 422 }),
    ]
    const calls = mockApi({
      'GET /api/sources': { sources: [telegram] },
      'GET /api/providers': { providers: [claude] },
      'POST /api/sources/4/connect': { step: 'phone' },
      'POST /api/sources/4/link': () => answers.shift()!,
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Connect Telegram' }))
    const dialog = await screen.findByRole('dialog', { name: 'Sign in to Telegram' })
    await userEvent.type(within(dialog).getByLabelText('Phone number'), '+5491100000000')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Send code' }))
    await userEvent.type(await within(dialog).findByLabelText('Code'), '11111')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Continue' }))
    expect(await within(dialog).findByText('This Telegram account is already linked to another source')).toBeInTheDocument()

    await userEvent.click(within(dialog).getByRole('button', { name: 'Start again' }))
    expect(await within(dialog).findByLabelText('Phone number')).toHaveValue('')
    expect(within(dialog).queryByText('This Telegram account is already linked to another source')).not.toBeInTheDocument()
    expect(calls.filter((c) => c.path === '/api/sources/4/connect')).toHaveLength(2)
  })
})

describe('SourcesPage sync interval', () => {
  it('sets how often each source is read', async () => {
    let current: Source = gmail
    const calls = mockApi({
      'GET /api/sources': () => Response.json({ sources: [current], default_sync_minutes: 10 }),
      'GET /api/providers': { providers: [claude] },
      'PATCH /api/sources/1': (body: unknown) => {
        const b = body as { sync_minutes?: number; clear_sync_minutes?: boolean }
        current = { ...current, sync_minutes: b.clear_sync_minutes ? null : (b.sync_minutes ?? current.sync_minutes) }
        return Response.json(current)
      },
    })
    renderAt('/sources', '/sources', <SourcesPage />)
    const choose = async (current: string, option: string) => {
      await userEvent.click(await screen.findByRole('button', { name: 'Edit Gmail trabajo' }))
      const dialog = await screen.findByRole('dialog', { name: 'Edit Gmail trabajo' })
      const every = within(dialog).getByRole('combobox', { name: 'Read every' })
      expect(every).toHaveTextContent(current)
      await userEvent.click(every)
      await userEvent.click(screen.getByRole('option', { name: option }))
      await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
      await vi.waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    }
    await choose('Default (10 min)', '30 min')
    expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', path: '/api/sources/1', body: { sync_minutes: 30 } }))
    await choose('30 min', 'Default (10 min)')
    expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', path: '/api/sources/1', body: { clear_sync_minutes: true } }))
  })
})

describe('SourcesPage instructions', () => {
  it('saves notes for the source agent', async () => {
    const calls = mockApi({ 'GET /api/sources': { sources: [gmail] }, 'GET /api/providers': { providers: [claude] }, 'PATCH /api/sources/1': gmail })
    renderAt('/sources', '/sources', <SourcesPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Edit Gmail trabajo' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit Gmail trabajo' })
    await userEvent.type(within(dialog).getByLabelText('Instructions'), 'Support week: HPC tickets first.')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await vi.waitFor(() =>
      expect(calls).toContainEqual(
        expect.objectContaining({ method: 'PATCH', path: '/api/sources/1', body: { instructions: 'Support week: HPC tickets first.' } }),
      ),
    )
  })
})
