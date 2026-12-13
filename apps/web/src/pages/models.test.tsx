import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Provider } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import AgentsPage from './AgentsPage'

afterEach(() => vi.unstubAllGlobals())

const models = {
  ok: true,
  models: [
    { id: 'anthropic/claude-y', name: 'Claude Y' },
    { id: 'openai/gpt-x', name: 'GPT X' },
  ],
}
const saved: Provider = {
  id: 2,
  name: 'OpenRouter',
  kind: 'openai',
  base_url: 'https://openrouter.ai/api/v1',
  model: 'openai/gpt-x',
  has_api_key: true,
  areas: [],
  ...stamp,
}

async function newAgent(answer: unknown) {
  const calls = mockApi({ 'GET /api/providers': { providers: [] }, 'GET /api/sources': { sources: [] }, 'POST /api/providers/models': answer })
  renderAt('/agents', '/agents', <AgentsPage />)
  await userEvent.click((await screen.findAllByRole('button', { name: /Add agent/ }))[0])
  return { calls, dialog: await screen.findByRole('dialog', { name: 'New agent' }) }
}

describe('Choosing a model', () => {
  it('lists the models once the key is typed and lets you search and pick one', async () => {
    const { calls, dialog } = await newAgent(models)
    await userEvent.type(within(dialog).getByLabelText('API key'), 'sk-test')
    expect(await within(dialog).findByText('2 models available')).toBeInTheDocument()
    expect(calls).toContainEqual(
      expect.objectContaining({ path: '/api/providers/models', body: { kind: 'openai', base_url: 'https://openrouter.ai/api/v1', api_key: 'sk-test' } }),
    )
    const field = within(dialog).getByRole('combobox', { name: 'Model' })
    await userEvent.type(field, 'claude')
    const option = await screen.findByRole('option', { name: /anthropic\/claude-y/ })
    expect(screen.queryByRole('option', { name: /gpt-x/ })).not.toBeInTheDocument()
    await userEvent.click(option)
    expect(field).toHaveValue('anthropic/claude-y')
  })

  it('says why the models cannot be listed', async () => {
    const { dialog } = await newAgent({ ok: false, error: 'The API key was rejected.', models: [] })
    await userEvent.type(within(dialog).getByLabelText('API key'), 'bad')
    expect(await within(dialog).findByText('The API key was rejected.')).toBeInTheDocument()
  })

  it('uses the saved key when editing an agent', async () => {
    const calls = mockApi({ 'GET /api/providers': { providers: [saved] }, 'GET /api/sources': { sources: [] }, 'POST /api/providers/models': models })
    renderAt('/agents', '/agents', <AgentsPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Edit OpenRouter' }))
    const sheet = await screen.findByRole('dialog', { name: 'OpenRouter' })
    expect(await within(sheet).findByText('2 models available')).toBeInTheDocument()
    expect(calls).toContainEqual(
      expect.objectContaining({ path: '/api/providers/models', body: { kind: 'openai', base_url: 'https://openrouter.ai/api/v1', provider_id: 2 } }),
    )
  })
})

describe('A Claude Code agent', () => {
  const claude: Provider = {
    id: 3,
    name: 'Claude',
    kind: 'claude_code',
    base_url: 'http://claude:8080',
    model: 'haiku',
    has_api_key: false,
    areas: [],
    ...stamp,
  }

  it('takes its token in the form, like any other key', async () => {
    const calls = mockApi({
      'GET /api/providers': { providers: [] },
      'GET /api/sources': { sources: [] },
      'POST /api/providers/models': models,
      'POST /api/providers': { ...claude, has_api_key: true },
    })
    renderAt('/agents', '/agents', <AgentsPage />)
    await userEvent.click((await screen.findAllByRole('button', { name: /Add agent/ }))[0])
    const dialog = await screen.findByRole('dialog', { name: 'New agent' })
    await userEvent.click(within(dialog).getByRole('radio', { name: /Claude Code/ }))
    expect(within(dialog).getByText(/claude setup-token/)).toBeInTheDocument()
    await userEvent.type(within(dialog).getByLabelText('Claude Code token'), 'sk-ant-oat-1')
    await userEvent.type(within(dialog).getByRole('combobox', { name: 'Model' }), 'haiku')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save agent' }))
    await vi.waitFor(() =>
      expect(calls).toContainEqual(
        expect.objectContaining({ method: 'POST', path: '/api/providers', body: expect.objectContaining({ kind: 'claude_code', api_key: 'sk-ant-oat-1' }) }),
      ),
    )
  })

  it('lists the models with the typed token', async () => {
    const calls = mockApi({ 'GET /api/providers': { providers: [] }, 'GET /api/sources': { sources: [] }, 'POST /api/providers/models': models })
    renderAt('/agents', '/agents', <AgentsPage />)
    await userEvent.click((await screen.findAllByRole('button', { name: /Add agent/ }))[0])
    const dialog = await screen.findByRole('dialog', { name: 'New agent' })
    await userEvent.click(within(dialog).getByRole('radio', { name: /Claude Code/ }))
    await userEvent.type(within(dialog).getByLabelText('Claude Code token'), 'sk-ant-oat-1')
    await vi.waitFor(() =>
      expect(calls).toContainEqual(
        expect.objectContaining({ path: '/api/providers/models', body: { kind: 'claude_code', base_url: 'http://claude:8080', api_key: 'sk-ant-oat-1' } }),
      ),
    )
  })

  it('shows whether it has a token', async () => {
    mockApi({ 'GET /api/providers': { providers: [{ ...claude, has_api_key: true }] }, 'GET /api/sources': { sources: [] } })
    renderAt('/agents', '/agents', <AgentsPage />)
    const card = await screen.findByRole('article', { name: 'Claude' })
    expect(within(card).getByText('encrypted', { exact: false })).toBeInTheDocument()
    expect(within(card).queryByText('Not needed')).not.toBeInTheDocument()
  })
})

describe('The areas of an agent', () => {
  const deepseek: Provider = { ...saved, name: 'DeepSeek', areas: ['Personal', 'University'] }

  it('are chosen when the agent is created', async () => {
    const calls = mockApi({
      'GET /api/providers': { providers: [] },
      'GET /api/sources': { sources: [] },
      'GET /api/tasks': { tasks: [] },
      'GET /api/memory': { facts: [] },
      'POST /api/providers/models': models,
      'POST /api/providers': deepseek,
    })
    renderAt('/agents', '/agents', <AgentsPage />)
    await userEvent.click((await screen.findAllByRole('button', { name: /Add agent/ }))[0])
    const dialog = await screen.findByRole('dialog', { name: 'New agent' })
    await userEvent.type(within(dialog).getByLabelText('Name'), 'DeepSeek')
    await userEvent.type(within(dialog).getByLabelText('API key'), 'sk-test')
    await userEvent.type(within(dialog).getByRole('combobox', { name: 'Model' }), 'x/y')
    const add = within(dialog).getByRole('combobox', { name: 'Add an area' })
    await userEvent.type(add, 'University{Enter}')
    await userEvent.type(add, 'Dolita{Enter}')
    expect(within(dialog).getByRole('button', { name: 'Remove Dolita' })).toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save agent' }))
    await vi.waitFor(() =>
      expect(calls).toContainEqual(
        expect.objectContaining({ method: 'POST', path: '/api/providers', body: expect.objectContaining({ areas: ['University', 'Dolita'] }) }),
      ),
    )
  })

  it('are shown on its card and changed in its sheet', async () => {
    const calls = mockApi({
      'GET /api/providers': { providers: [deepseek] },
      'GET /api/sources': { sources: [] },
      'GET /api/tasks': { tasks: [] },
      'GET /api/memory': { facts: [] },
      'POST /api/providers/models': models,
      'PATCH /api/providers/2': deepseek,
    })
    renderAt('/agents', '/agents', <AgentsPage />)
    const card = await screen.findByRole('article', { name: 'DeepSeek' })
    expect(within(card).getByText('Personal')).toBeInTheDocument()
    expect(within(card).getByText('University')).toBeInTheDocument()
    await userEvent.click(within(card).getByRole('button', { name: 'Edit DeepSeek' }))
    const sheet = await screen.findByRole('dialog', { name: 'DeepSeek' })
    await userEvent.click(within(sheet).getByRole('button', { name: 'Remove Personal' }))
    await userEvent.click(within(sheet).getByRole('button', { name: 'Save changes' }))
    await vi.waitFor(() =>
      expect(calls).toContainEqual(
        expect.objectContaining({ method: 'PATCH', path: '/api/providers/2', body: expect.objectContaining({ areas: ['University'] }) }),
      ),
    )
  })
})
