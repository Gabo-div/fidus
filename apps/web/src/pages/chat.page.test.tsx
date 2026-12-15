import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Provider } from '@/api/client'
import type { Message } from '@/api/types/chat'
import { mockApi, renderAt, stamp } from '@/test/render'
import ChatPage from './ChatPage'

afterEach(() => vi.unstubAllGlobals())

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
const home: Provider = { ...work, id: 5, name: 'Home', kind: 'openai', base_url: 'https://openrouter.ai/api/v1' }
const conv = { id: 9, provider_id: 4, title: 'Sprint plan', ...stamp }
const owner: Message = { id: 1, role: 'owner', text: 'What is due?', created_at: stamp.created_at }
const looked: Message = { id: 2, role: 'tool', text: 'list_tasks {}:\n- id=3 "Send report" (todo)', created_at: stamp.created_at }
const answer: Message = {
  id: 3,
  role: 'agent',
  text: 'You have **one** task.',
  actions: [{ id: 7, tool: 'move_task', args: { id: 3, status: 'done' }, summary: 'Close “Send report”', status: 'pending' }],
  created_at: stamp.created_at,
}

const context = {
  agent: { id: 4, name: 'Work', kind: 'claude_code', model: 'sonnet', has_instructions: true, custom_prompt: false },
  areas: ['work', 'uni'],
  sources: [
    { id: 1, name: 'Work Slack', kind: 'slack', enabled: true, status: 'connected' },
    { id: 2, name: 'Jira', kind: 'jira', enabled: false, status: 'error' },
  ],
  modes: ['On call this week'],
  lane: { open: 12, review: 3, likely_done: 1, proposed_dates: 2, facts: 40, proposed_facts: 5, messages: 180 },
  talk: { messages: 2, pending: 1, applied: 0, dismissed: 0 },
}

function sse(...events: [string, unknown][]) {
  return () =>
    new Response(events.map(([e, d]) => `event: ${e}\ndata: ${JSON.stringify(d)}\n\n`).join(''), { headers: { 'Content-Type': 'text/event-stream' } })
}

function routes(extra: Record<string, unknown> = {}) {
  return {
    'GET /api/providers': { providers: [work, home] },
    'GET /api/chats': { conversations: [conv] },
    'GET /api/chats/9': { conversation: conv, messages: [owner, looked, answer] },
    'GET /api/chats/9/context': context,
    ...extra,
  }
}

describe('Chat', () => {
  it('lists the conversations and starts one with the chosen agent', async () => {
    const calls = mockApi(
      routes({
        'POST /api/chats': { ...conv, id: 10, provider_id: 5, title: '' },
        'GET /api/chats/10': { conversation: { ...conv, id: 10, provider_id: 5, title: '' }, messages: [] },
      }),
    )
    renderAt('/chat', '/chat/:id?', <ChatPage />)
    expect(await screen.findByRole('link', { name: /Sprint plan/ })).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'New chat with Home' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/chats', body: { provider_id: 5 } }))
    expect(await screen.findByRole('textbox', { name: 'Message Home' })).toBeInTheDocument()
  })

  it('shows the answer as markdown, what the agent looked up, and an action waiting for the owner', async () => {
    const calls = mockApi(routes({ 'POST /api/chats/9/actions/7/apply': { ...answer.actions![0], status: 'applied' } }))
    renderAt('/chat/9', '/chat/:id?', <ChatPage />)
    expect(await screen.findByText('one')).toHaveProperty('tagName', 'STRONG')
    expect(screen.getByText(/Looked up/)).toBeInTheDocument()
    const card = screen.getByRole('group', { name: 'Close “Send report”' })
    expect(within(card).getByText(/Waiting for you/)).toBeInTheDocument()
    await userEvent.click(within(card).getByRole('button', { name: 'Apply' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/chats/9/actions/7/apply' }))
    expect(await within(card).findByText('Applied')).toBeInTheDocument()
    expect(within(card).queryByRole('button', { name: 'Apply' })).not.toBeInTheDocument()
  })

  it('dismisses an action', async () => {
    const calls = mockApi(routes({ 'POST /api/chats/9/actions/7/dismiss': { ...answer.actions![0], status: 'dismissed' } }))
    renderAt('/chat/9', '/chat/:id?', <ChatPage />)
    const card = await screen.findByRole('group', { name: 'Close “Send report”' })
    await userEvent.click(within(card).getByRole('button', { name: 'Dismiss' }))
    expect(calls).toContainEqual(expect.objectContaining({ path: '/api/chats/9/actions/7/dismiss' }))
    expect(await within(card).findByText('Dismissed')).toBeInTheDocument()
  })

  it('sends with Enter, shows the message right away and then the reply', async () => {
    const reply: Message = { id: 5, role: 'agent', text: 'Done thinking.', created_at: stamp.created_at }
    const sent: Message = { id: 4, role: 'owner', text: 'Plan my week', created_at: stamp.created_at }
    const calls = mockApi(routes({ 'POST /api/chats/9/messages': { messages: [sent, reply] } }))
    renderAt('/chat/9', '/chat/:id?', <ChatPage />)
    const box = await screen.findByRole('textbox', { name: 'Message Work' })
    await userEvent.type(box, 'Plan my week{Shift>}{Enter}{/Shift}please')
    expect(box).toHaveValue('Plan my week\nplease')
    await userEvent.clear(box)
    await userEvent.type(box, 'Plan my week{Enter}')
    expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', path: '/api/chats/9/messages', body: { text: 'Plan my week' } }))
    expect(await screen.findByText('Done thinking.')).toBeInTheDocument()
    expect(box).toHaveValue('')
  })

  it('keeps what was written when the agent does not answer', async () => {
    mockApi(routes({ 'POST /api/chats/9/messages': () => Response.json({ error: 'the agent did not answer; try again' }, { status: 502 }) }))
    renderAt('/chat/9', '/chat/:id?', <ChatPage />)
    const box = await screen.findByRole('textbox', { name: 'Message Work' })
    await userEvent.type(box, 'Hello{Enter}')
    expect(await screen.findByRole('alert')).toHaveTextContent('the agent did not answer; try again')
    await waitFor(() => expect(box).toHaveValue('Hello'))
  })

  it('renames and deletes a conversation', async () => {
    const calls = mockApi(routes({ 'PATCH /api/chats/9': { ...conv, title: 'Week' }, 'DELETE /api/chats/9': null }))
    renderAt('/chat/9', '/chat/:id?', <ChatPage />)
    const title = await screen.findByRole('textbox', { name: 'Conversation title' })
    await userEvent.clear(title)
    await userEvent.type(title, 'Week{Enter}')
    expect(calls).toContainEqual(expect.objectContaining({ method: 'PATCH', path: '/api/chats/9', body: { title: 'Week' } }))
    await userEvent.click(screen.getByRole('button', { name: 'Delete conversation' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete' }))
    expect(calls).toContainEqual(expect.objectContaining({ method: 'DELETE', path: '/api/chats/9' }))
  })

  it('streams the reply as the agent writes it', async () => {
    const sent: Message = { id: 4, role: 'owner', text: 'Hola', created_at: stamp.created_at }
    const final: Message = { id: 6, role: 'agent', text: 'Hola, **Ana**', created_at: stamp.created_at }
    mockApi(
      routes({
        'POST /api/chats/9/messages': sse(
          ['message', { type: 'message', message: sent }],
          ['delta', { type: 'delta', text: 'Hola, ' }],
          ['delta', { type: 'delta', text: 'Ana' }],
          ['message', { type: 'message', message: final }],
          ['done', {}],
        ),
      }),
    )
    renderAt('/chat/9', '/chat/:id?', <ChatPage />)
    await userEvent.type(await screen.findByRole('textbox', { name: 'Message Work' }), 'Hola{Enter}')
    expect(await screen.findByText('Ana')).toHaveProperty('tagName', 'STRONG')
    expect(screen.getAllByText('Hola')).toHaveLength(1)
  })

  it('shows an error the stream sends and keeps the message', async () => {
    mockApi(routes({ 'POST /api/chats/9/messages': sse(['error', { error: 'the agent did not answer; try again' }]) }))
    renderAt('/chat/9', '/chat/:id?', <ChatPage />)
    const box = await screen.findByRole('textbox', { name: 'Message Work' })
    await userEvent.type(box, 'Hola{Enter}')
    expect(await screen.findByRole('alert')).toHaveTextContent('the agent did not answer; try again')
    await waitFor(() => expect(box).toHaveValue('Hola'))
  })

  it('shows three moving dots while the agent has not written yet', async () => {
    mockApi(routes({ 'POST /api/chats/9/messages': () => new Promise<Response>(() => {}) }))
    renderAt('/chat/9', '/chat/:id?', <ChatPage />)
    await userEvent.type(await screen.findByRole('textbox', { name: 'Message Work' }), 'Hola{Enter}')
    const dots = await screen.findByRole('status', { name: 'Work is writing' })
    expect(dots.querySelectorAll('[data-dot]')).toHaveLength(3)
    expect(screen.queryByText(/is thinking/)).not.toBeInTheDocument()
  })

  it('shows what the agent works with beside the conversation', async () => {
    mockApi(routes())
    renderAt('/chat/9', '/chat/:id?', <ChatPage />)
    const panel = await screen.findByRole('complementary', { name: 'About this conversation' })
    for (const text of ['Work Slack', 'Jira', 'work', 'uni', 'On call this week', 'sonnet']) {
      expect(await within(panel).findByText(text)).toBeInTheDocument()
    }
    expect(within(panel).getByText('Own instructions')).toBeInTheDocument()
    expect(within(panel).getByRole('link', { name: /3 to review/ })).toHaveAttribute('href', '/board')
    expect(within(panel).getByText(/1 waiting for you/)).toBeInTheDocument()
    expect(within(panel).getByText('180 messages it can search')).toBeInTheDocument()
  })

  it('fills the space with a start screen when no conversation is open', async () => {
    mockApi(routes())
    renderAt('/chat', '/chat/:id?', <ChatPage />)
    const start = await screen.findByRole('region', { name: 'Start a conversation' })
    expect(await within(start).findByRole('button', { name: /Work/ })).toBeInTheDocument()
    expect(within(start).getByRole('button', { name: /Home/ })).toBeInTheDocument()
  })
})
