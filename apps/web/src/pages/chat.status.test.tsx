import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Provider } from '@/api/client'
import type { Conversation } from '@/api/types/chat'
import { mockApi, renderAt, stamp } from '@/test/render'
import ChatPage from './ChatPage'

afterEach(() => {
  localStorage.clear()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

const work: Provider = {
  id: 4,
  name: 'Work',
  kind: 'claude_code',
  base_url: 'http://claude:8080',
  model: 'sonnet',
  has_api_key: true,
  areas: ['work'],
  ...stamp,
}
const base = { provider_id: 4, settled: false, unread: false, ...stamp }
const idle: Conversation = { ...base, id: 1, title: 'Sprint plan' }
const answered: Conversation = { ...base, id: 2, title: 'Invoices', unread: true }
const busy: Conversation = { ...base, id: 3, title: 'Customize home', working_since: new Date(Date.now() - (60 + 37) * 60_000).toISOString() }
const old: Conversation = { ...base, id: 4, title: 'Last trip', settled: true }

const context = {
  agent: { id: 4, name: 'Work', kind: 'claude_code', model: 'sonnet', has_instructions: false, custom_prompt: false },
  areas: [],
  sources: [],
  modes: [],
  lane: { open: 0, review: 0, likely_done: 0, proposed_dates: 0, facts: 0, proposed_facts: 0, messages: 0 },
  talk: { messages: 0, pending: 0, applied: 0, dismissed: 0 },
}

function routes(extra: Record<string, unknown> = {}) {
  return {
    'GET /api/providers': { providers: [work] },
    'GET /api/chats': { conversations: [idle, answered, busy, old] },
    ...Object.fromEntries(
      [idle, answered, busy, old].flatMap((c) => [
        [`GET /api/chats/${c.id}`, { conversation: c, messages: [] }],
        [`GET /api/chats/${c.id}/context`, context],
        [`PUT /api/chats/${c.id}/seen`, () => new Response(null, { status: 204 })],
      ]),
    ),
    ...extra,
  }
}

describe('the conversation list', () => {
  it('groups conversations into the main list, Working and a collapsed Settled', async () => {
    mockApi(routes())
    renderAt('/chat', '/chat/:id?', <ChatPage />)
    const nav = await screen.findByRole('navigation', { name: 'Conversations' })
    await within(nav).findByRole('link', { name: /Sprint plan/ })
    const working = within(nav).getByRole('button', { name: /Working/ })
    expect(working).toHaveAttribute('aria-expanded', 'true')
    const busyLink = within(nav).getByRole('link', { name: /Customize home/ })
    expect(busyLink).toHaveTextContent('Working 1h 37m')
    expect(within(nav).getByRole('link', { name: /Invoices/ })).toHaveTextContent('Done')
    const settled = within(nav).getByRole('button', { name: /Settled/ })
    expect(settled).toHaveAttribute('aria-expanded', 'false')
    expect(within(nav).queryByRole('link', { name: /Last trip/ })).not.toBeInTheDocument()
    await userEvent.click(settled)
    expect(within(nav).getByRole('link', { name: /Last trip/ })).toBeInTheDocument()
    await userEvent.click(working)
    expect(within(nav).queryByRole('link', { name: /Customize home/ })).not.toBeInTheDocument()
  })

  it('marks an unread answer as seen when the conversation is opened', async () => {
    const calls = mockApi(routes())
    renderAt('/chat/2', '/chat/:id?', <ChatPage />)
    await waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'PUT', path: '/api/chats/2/seen' })))
  })

  it('shows that the agent is still answering after coming back to the conversation', async () => {
    mockApi(routes())
    renderAt('/chat/3', '/chat/:id?', <ChatPage />)
    expect(await screen.findByRole('status', { name: 'Work is writing' })).toBeInTheDocument()
    await userEvent.type(screen.getByRole('textbox', { name: 'Message Work' }), 'Hello')
    expect(screen.getByRole('button', { name: 'Send' })).toBeDisabled()
  })

  it('settles a conversation and brings it back', async () => {
    const calls = mockApi(routes({ 'PUT /api/chats/1/settled': (body: unknown) => Response.json({ ...idle, ...(body as object) }) }))
    renderAt('/chat/1', '/chat/:id?', <ChatPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Settle' }))
    await waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'PUT', path: '/api/chats/1/settled', body: { settled: true } })))
  })

  it('shows a conversation as working the moment a message is sent, also after leaving it and coming back', async () => {
    mockApi(routes({ 'POST /api/chats/1/messages': () => new Promise<Response>(() => {}) }))
    renderAt('/chat/1', '/chat/:id?', <ChatPage />)
    const user = userEvent.setup()
    await user.type(await screen.findByRole('textbox', { name: 'Message Work' }), 'Plan my week{Enter}')
    const nav = screen.getByRole('navigation', { name: 'Conversations' })
    await waitFor(() => expect(within(nav).getByRole('link', { name: /Sprint plan/ })).toHaveTextContent(/Working \d+s/))
    await user.click(within(nav).getByRole('link', { name: /Invoices/ }))
    await screen.findByRole('heading', { level: 1 })
    await user.click(within(nav).getByRole('link', { name: /Sprint plan/ }))
    expect(await screen.findByRole('status', { name: 'Work is writing' })).toBeInTheDocument()
  })
})
