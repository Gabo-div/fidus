import { screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Provider } from '@/api/client'
import { mockApi, renderAt, stamp } from '@/test/render'
import AgentsPage from './AgentsPage'

afterEach(() => vi.unstubAllGlobals())

const agent: Provider = {
  id: 2,
  name: 'OpenRouter',
  kind: 'openai',
  base_url: 'https://openrouter.ai/api/v1',
  model: 'm',
  has_api_key: true,
  areas: [],
  ...stamp,
}

describe('An agent that failed', () => {
  it('shows why on its card until it answers again', async () => {
    mockApi({
      'GET /api/providers': {
        providers: [
          { ...agent, last_error: 'Insufficient credits', last_error_status: 402, last_error_at: '2026-12-17T17:42:00Z' },
          { ...agent, id: 3, name: 'Claude' },
        ],
      },
      'GET /api/sources': { sources: [] },
    })
    renderAt('/agents', '/agents', <AgentsPage />)
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Refused (402): Insufficient credits')
    expect(screen.getAllByRole('alert')).toHaveLength(1)
  })

  it('says when the answer could not be used', async () => {
    mockApi({
      'GET /api/providers': { providers: [{ ...agent, last_error: 'agent did not answer with the expected JSON', last_error_at: '2026-12-17T17:42:00Z' }] },
      'GET /api/sources': { sources: [] },
    })
    renderAt('/agents', '/agents', <AgentsPage />)
    expect(await screen.findByRole('alert')).toHaveTextContent('Failing: agent did not answer with the expected JSON')
  })
})
