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
