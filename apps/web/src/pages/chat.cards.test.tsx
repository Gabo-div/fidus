import { screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Provider } from '@/api/client'
import type { Message } from '@/api/types/chat'
import { mockApi, renderAt, stamp } from '@/test/render'
import ChatPage from './ChatPage'

afterEach(() => vi.unstubAllGlobals())

const work: Provider = { id: 4, name: 'Work', kind: 'openai', base_url: 'https://x/v1', model: 'm', has_api_key: true, areas: [], ...stamp }
const conv = { id: 9, provider_id: 4, title: 'Demo', ...stamp }
const reply: Message = {
  id: 3,
  role: 'agent',
  text: 'Ana said it moved to Friday [m12], and Luis agreed [m40]. Something else [m99].',
  cards: [
    {
      ref: 'm12',
      source: 'Work Slack',
      source_kind: 'slack',
      chat: 'general',
      author: 'Ana',
      body: 'The demo moved to Friday',
      link: 'https://slack.example/archives/C1/p1',
      sent_at: '2026-12-16T13:29:00Z',
    },
    {
      ref: 'm40',
      source: 'Gmail',
      source_kind: 'gmail',
      chat: 'Inbox',
      author: 'Luis',
      subject: 'Re: demo',
      body: 'Friday works',
      link: 'javascript:alert(1)',
      sent_at: '2026-12-16T15:00:00Z',
    },
  ],
  created_at: stamp.created_at,
}

const withTask: Message = {
  id: 5,
  role: 'agent',
  text: 'Start with [t3], the only one due [t8].',
  tasks: [{ ref: 't3', id: 3, title: 'Send the workbook', status: 'doing', area: 'University', priority: 'high', due: '2026-12-19T03:59:00Z' }],
  created_at: stamp.created_at,
}

function open(messages: Message[] = [reply]) {
  mockApi({
    'GET /api/providers': { providers: [work] },
    'GET /api/chats': { conversations: [conv] },
    'GET /api/chats/9': { conversation: conv, messages },
    'GET /api/chats/9/context': {
      agent: { id: 4, name: 'Work', kind: 'openai', model: 'm', has_instructions: false, custom_prompt: false },
      areas: [],
      sources: [],
      modes: [],
      lane: { open: 0, review: 0, likely_done: 0, proposed_dates: 0, facts: 0, proposed_facts: 0, messages: 0 },
      talk: { messages: 1, pending: 0, applied: 0, dismissed: 0 },
    },
  })
  renderAt('/chat/9', '/chat/:id', <ChatPage />)
}

describe('Messages an agent cites', () => {
  it('shows each one as a card under the reply, numbered where it is cited', async () => {
    open()
    const cards = await screen.findAllByRole('article')
    expect(cards).toHaveLength(2)
    const first = within(cards[0])
    expect(first.getByText('Work Slack')).toBeInTheDocument()
    expect(first.getByText('general')).toBeInTheDocument()
    expect(first.getByText('Ana')).toBeInTheDocument()
    expect(first.getByText('The demo moved to Friday')).toBeInTheDocument()
    expect(first.getByRole('link', { name: 'Open original' })).toHaveAttribute('href', 'https://slack.example/archives/C1/p1')
    expect(within(cards[1]).getByText('Re: demo')).toBeInTheDocument()

    const cite = screen.getByRole('link', { name: 'Message 1' })
    expect(cite).toHaveAttribute('href', `#${cards[0].id}`)
    expect(screen.getByRole('link', { name: 'Message 2' })).toHaveAttribute('href', `#${cards[1].id}`)
  })

  it('never links a card to anything but the web, and drops refs it has no card for', async () => {
    open()
    const cards = await screen.findAllByRole('article')
    expect(within(cards[1]).queryByRole('link', { name: 'Open original' })).toBeNull()
    expect(screen.queryByText(/\[m99\]/)).toBeNull()
    expect(screen.queryByText(/\[m12\]/)).toBeNull()
  })

  it('shows a cited task as a card that opens it on the board', async () => {
    open([withTask])
    const card = await screen.findByRole('link', { name: /Send the workbook/ })
    expect(card).toHaveAttribute('href', '/board?task=3')
    expect(card).toHaveTextContent('#3')
    expect(card).toHaveTextContent('In progress')
    expect(card).toHaveTextContent('University')
    expect(screen.getByRole('link', { name: 'Task #3' })).toBeInTheDocument()
    expect(screen.queryByText(/\[t8\]/)).toBeNull()
  })

  it('keeps the markdown around a ref', async () => {
    open([{ ...withTask, text: 'Pending: **[t3] Send the workbook**, and nothing else.' }])
    await waitFor(() => expect(screen.getByRole('link', { name: 'Task #3' }).closest('strong')).toHaveTextContent('#3 Send the workbook'))
    expect(screen.queryByText(/\*\*/)).toBeNull()
  })
})
