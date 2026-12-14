import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Provider } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import AgentsPage from './AgentsPage'

afterEach(() => vi.unstubAllGlobals())

const agent: Provider = { id: 4, name: 'Work', kind: 'openai', base_url: 'https://api.example.com/v1', model: 'm', has_api_key: true, areas: [], ...stamp }
const defaults = {
  system: 'You help one person keep track of what they need to do.',
  context: 'Today is {{today}}.\n{{messages}}',
  answer_format: '- Answer with JSON only.',
  placeholders: [
    { name: 'today', description: 'The date and time of the read.' },
    { name: 'messages', description: 'The messages, fenced. Required once.' },
  ],
}

async function openPrompts(routes: Record<string, unknown>, a: Provider = agent) {
  const calls = mockApi({ 'GET /api/providers': { providers: [a] }, 'GET /api/sources': { sources: [] }, 'GET /api/providers/prompts': defaults, ...routes })
  renderAt('/agents', '/agents', <AgentsPage />)
  await userEvent.click(await screen.findByRole('button', { name: 'Edit Work' }))
  const sheet = await screen.findByRole('dialog', { name: 'Work' })
  await userEvent.click(within(sheet).getByRole('button', { name: 'Edit prompts' }))
  return { calls, dialog: await screen.findByRole('dialog', { name: 'Prompts for Work' }) }
}

async function replace(field: HTMLElement, text: string) {
  await userEvent.clear(field)
  await userEvent.click(field)
  await userEvent.paste(text)
}

describe('Agent prompts', () => {
  it('starts from the defaults and lists what the templates can use', async () => {
    const { dialog } = await openPrompts({})
    expect(await within(dialog).findByLabelText('System prompt')).toHaveValue(defaults.system)
    expect(within(dialog).getByLabelText('Context template')).toHaveValue(defaults.context)
    expect(within(dialog).getByLabelText('Instructions for this agent')).toHaveValue('')
    expect(within(dialog).getByText('{{messages}}')).toBeInTheDocument()
    expect(within(dialog).getByText('The messages, fenced. Required once.')).toBeInTheDocument()
    expect(within(dialog).getByText(defaults.answer_format)).toBeInTheDocument()
  })

  it('saves the instructions and only the templates that differ from the default', async () => {
    const { calls, dialog } = await openPrompts({ 'PATCH /api/providers/4': agent })
    await replace(within(dialog).getByLabelText('Instructions for this agent'), 'Titles in English')
    await replace(await within(dialog).findByLabelText('Context template'), '{{messages}}\nToday: {{today}}')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save prompts' }))
    expect(calls).toContainEqual(
      expect.objectContaining({
        method: 'PATCH',
        path: '/api/providers/4',
        body: { instructions: 'Titles in English', system_prompt: '', context_template: '{{messages}}\nToday: {{today}}' },
      }),
    )
    expect(await screen.findByText('Prompts saved')).toBeInTheDocument()
  })

  it('shows a custom prompt and restores the default', async () => {
    const { calls, dialog } = await openPrompts(
      { 'PATCH /api/providers/4': agent },
      { ...agent, instructions: 'Be brief', system_prompt: 'You track invoices.', context_template: '{{messages}}' },
    )
    const system = await within(dialog).findByLabelText('System prompt')
    expect(system).toHaveValue('You track invoices.')
    expect(within(dialog).getByLabelText('Instructions for this agent')).toHaveValue('Be brief')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Restore the default system prompt' }))
    expect(system).toHaveValue(defaults.system)
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save prompts' }))
    expect(calls).toContainEqual(
      expect.objectContaining({ path: '/api/providers/4', body: { instructions: 'Be brief', system_prompt: '', context_template: '{{messages}}' } }),
    )
  })

  it('says why a template was refused', async () => {
    const { dialog } = await openPrompts({
      'PATCH /api/providers/4': () => Response.json({ error: 'the context template must use {{messages}} exactly once' }, { status: 422 }),
    })
    await replace(await within(dialog).findByLabelText('Context template'), '{{today}}')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save prompts' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('the context template must use {{messages}} exactly once')
  })
})
