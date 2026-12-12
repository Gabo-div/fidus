import type { Provider } from '@/api/types/providers'

export type AgentBrand = 'claude' | 'openrouter' | 'ollama' | 'generic'

export function agentBrand(p: Pick<Provider, 'kind' | 'base_url'>): AgentBrand {
  if (p.kind === 'claude_code') return 'claude'
  const url = p.base_url.toLowerCase()
  if (url.includes('openrouter.ai')) return 'openrouter'
  if (url.includes(':11434') || url.includes('ollama')) return 'ollama'
  return 'generic'
}

export const AGENT_PRESETS = {
  openai: { label: 'OpenAI-compatible', hint: 'OpenRouter, OpenAI, Groq…', kind: 'openai', baseURL: 'https://openrouter.ai/api/v1', brand: 'openrouter' },
  claude: { label: 'Claude Code', hint: 'Your local Claude service', kind: 'claude_code', baseURL: 'http://claude:8080', brand: 'claude' },
  ollama: { label: 'Ollama', hint: 'A model on your machine', kind: 'openai', baseURL: 'http://localhost:11434/v1', brand: 'ollama' },
} as const

export type AgentPreset = keyof typeof AGENT_PRESETS
