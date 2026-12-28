import { fireEvent, screen, waitFor, within } from '@testing-library/react'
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
const conv = { id: 9, provider_id: 4, title: 'Receipts', ...stamp }
const bytes = '\x89PNG\r\n\x1a\nfake'
const png = (name = 'receipt.png') => new File([Uint8Array.from(bytes, (c) => c.charCodeAt(0))], name, { type: 'image/png' })
const reply: Message = { id: 21, role: 'agent', text: 'A receipt.', created_at: stamp.created_at }

function routes(messages: Message[] = [], extra: Record<string, unknown> = {}) {
  return {
    'GET /api/providers': { providers: [work] },
    'GET /api/chats': { conversations: [conv] },
    'GET /api/chats/9': { conversation: conv, messages },
    'GET /api/chats/9/context': {
      agent: { id: 4, name: 'Work', kind: 'claude_code', model: 'sonnet', has_instructions: false, custom_prompt: false },
      areas: [],
      sources: [],
      modes: [],
      lane: { open: 0, review: 0, likely_done: 0, proposed_dates: 0, facts: 0, proposed_facts: 0, messages: 0 },
      talk: { messages: 0, pending: 0, applied: 0, dismissed: 0 },
    },
    ...extra,
  }
}

const open = () => renderAt('/chat/9', '/chat/:id', <ChatPage />)

describe('pictures in a chat', () => {
  it('attaches a picture, shows it, and sends it with the message', async () => {
    const sent: Message = { id: 20, role: 'owner', text: 'What is this?', images: [{ id: 5, mime: 'image/png' }], created_at: stamp.created_at }
    const calls = mockApi(routes([], { 'POST /api/chats/9/messages': { messages: [sent, reply] } }))
    open()
    const user = userEvent.setup()
    await user.upload(await screen.findByLabelText('Attach pictures'), png())
    expect(await screen.findByRole('img', { name: 'Picture 1' })).toBeInTheDocument()
    await user.type(screen.getByRole('textbox', { name: 'Message Work' }), 'What is this?{Enter}')
    await waitFor(() =>
      expect(calls).toContainEqual(
        expect.objectContaining({ method: 'POST', path: '/api/chats/9/messages', body: { text: 'What is this?', images: [btoa(bytes)] } }),
      ),
    )
    expect(await screen.findByText('A receipt.')).toBeInTheDocument()
    expect(screen.queryByRole('img', { name: 'Picture 1' })).not.toBeInTheDocument()
  })

  it('takes a pasted picture and sends a picture alone', async () => {
    const calls = mockApi(routes([], { 'POST /api/chats/9/messages': { messages: [reply] } }))
    open()
    const box = await screen.findByRole('textbox', { name: 'Message Work' })
    fireEvent.paste(box, { clipboardData: { files: [png()], getData: () => '' } })
    expect(await screen.findByRole('img', { name: 'Picture 1' })).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Send' }))
    await waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: 'POST', body: { text: '', images: [btoa(bytes)] } })))
  })

  it('removes a picture before sending and refuses what is not one', async () => {
    mockApi(routes())
    open()
    const user = userEvent.setup({ applyAccept: false })
    const input = await screen.findByLabelText('Attach pictures')
    await user.upload(input, png())
    await user.click(await screen.findByRole('button', { name: 'Remove picture 1' }))
    expect(screen.queryByRole('img', { name: 'Picture 1' })).not.toBeInTheDocument()
    await user.upload(input, new File(['%PDF'], 'notes.pdf', { type: 'application/pdf' }))
    expect(await screen.findByText('Only PNG, JPEG, GIF or WebP pictures can be attached.')).toBeInTheDocument()
    await user.upload(
      input,
      [1, 2, 3, 4, 5].map((n) => png(`p${n}.png`)),
    )
    expect(await screen.findByText('Attach up to 4 pictures.')).toBeInTheDocument()
    expect(await screen.findAllByRole('img', { name: /^Picture \d$/ })).toHaveLength(4)
  })

  it('shows the pictures of a message and opens one larger', async () => {
    const owner: Message = { id: 1, role: 'owner', text: 'Look', images: [{ id: 5, mime: 'image/png' }], created_at: stamp.created_at }
    mockApi(routes([owner]))
    open()
    const thumb = await screen.findByRole('button', { name: 'Open picture 1' })
    expect(within(thumb).getByRole('img')).toHaveAttribute('src', '/api/chats/9/images/5')
    await userEvent.click(thumb)
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByRole('img')).toHaveAttribute('src', '/api/chats/9/images/5')
  })
})
