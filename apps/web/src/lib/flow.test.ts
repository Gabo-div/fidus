import { describe, expect, it } from 'vitest'
import type { Provider } from '@/api/types/providers'
import type { Source } from '@/api/types/sources'
import { layoutFlow } from './flow'

const stamp = { created_at: '', updated_at: '' }
const provider = (id: number, name: string): Provider => ({
  id,
  name,
  kind: 'openai',
  base_url: 'https://x/v1',
  model: 'm',
  has_api_key: true,
  areas: [],
  ...stamp,
})
const source = (id: number, name: string, provider_id: number | null, enabled = true): Source => ({
  id,
  name,
  kind: 'gmail',
  enabled,
  provider_id,
  instructions: '',
  sync_minutes: null,
  filter_mode: 'all',
  selected_chats: 0,
  status: 'connected',
  account: '',
  last_error: '',
  ...stamp,
})

describe('layoutFlow', () => {
  const graph = layoutFlow(
    [source(1, 'Gmail personal', 2), source(2, 'Gmail trabajo', 1), source(3, 'Telegram', 2), source(4, 'WhatsApp', null, false)],
    [provider(1, 'Claude'), provider(2, 'OpenRouter')],
  )
  const node = (id: string) => graph.nodes.find((n) => n.id === id)!

  it('puts sources, agents, review and destinations in four columns', () => {
    const xs = ['source:1', 'agent:1', 'review', 'board'].map((id) => node(id).x)
    expect(xs).toEqual([...xs].sort((a, b) => a - b))
    expect(new Set(xs).size).toBe(4)
  })

  it('groups the sources of each agent so lines do not cross', () => {
    const order = graph.nodes
      .filter((n) => n.kind === 'source')
      .sort((a, b) => a.y - b.y)
      .map((n) => n.id)
    expect(order).toEqual(['source:2', 'source:1', 'source:3', 'source:4'])
  })

  it('centers each agent on its sources', () => {
    const centers = ['source:1', 'source:3'].map((id) => node(id).y + node(id).h / 2)
    expect(node('agent:2').y + node('agent:2').h / 2).toBeCloseTo((centers[0] + centers[1]) / 2)
  })

  it('sends a source without an agent to the assign placeholder, dashed', () => {
    const edge = graph.edges.find((e) => e.from === 'source:4')!
    expect(edge.to).toBe('unassigned')
    expect(edge.active).toBe(false)
  })

  it('joins every agent to review and review to both destinations', () => {
    expect(
      graph.edges
        .filter((e) => e.to === 'review')
        .map((e) => e.from)
        .sort(),
    ).toEqual(['agent:1', 'agent:2'])
    expect(
      graph.edges
        .filter((e) => e.from === 'review')
        .map((e) => e.to)
        .sort(),
    ).toEqual(['board', 'memory'])
  })

  it('fits the canvas around the nodes', () => {
    for (const n of graph.nodes) {
      expect(n.x + n.w).toBeLessThanOrEqual(graph.width)
      expect(n.y + n.h).toBeLessThanOrEqual(graph.height)
    }
  })
})
