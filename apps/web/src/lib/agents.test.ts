import { describe, expect, it } from 'vitest'
import type { Provider } from '@/api/types/providers'
import { agentBrand } from './agents'

const p = (over: Partial<Provider>): Provider => ({
  id: 1,
  name: 'x',
  kind: 'openai',
  base_url: 'https://api.example.com/v1',
  model: 'm',
  has_api_key: false,
  areas: [],
  created_at: '',
  updated_at: '',
  ...over,
})

describe('agentBrand', () => {
  it('recognizes each kind of agent', () => {
    expect(agentBrand(p({ kind: 'claude_code', base_url: 'http://claude:8080' }))).toBe('claude')
    expect(agentBrand(p({ base_url: 'https://openrouter.ai/api/v1' }))).toBe('openrouter')
    expect(agentBrand(p({ base_url: 'http://localhost:11434/v1' }))).toBe('ollama')
    expect(agentBrand(p({ base_url: 'http://ollama:11434/v1' }))).toBe('ollama')
    expect(agentBrand(p({}))).toBe('generic')
  })
})
