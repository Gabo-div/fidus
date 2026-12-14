import { describe, expect, it } from 'vitest'
import { agentsThatSee } from './lanes'

const sources = [
  { id: 1, provider_id: 10 },
  { id: 2, provider_id: 20 },
  { id: 3, provider_id: null },
]
const agents = [
  { id: 10, areas: ['Hyros'] },
  { id: 20, areas: ['Personal', 'University'] },
  { id: 30, areas: ['Shared', 'University'] },
]

describe('agentsThatSee', () => {
  it('gives a fact from a source only to that source agent, whatever its area', () => {
    expect(agentsThatSee({ source_id: 2, area: 'Hyros' }, sources, agents)).toEqual([20])
    expect(agentsThatSee({ source_id: 3, area: 'Hyros' }, sources, agents)).toEqual([])
  })

  it('gives a hand-made fact to the agents that own its area, ignoring case', () => {
    expect(agentsThatSee({ source_id: null, area: 'hyros' }, sources, agents)).toEqual([10])
    expect(agentsThatSee({ source_id: null, area: 'University' }, sources, agents)).toEqual([20, 30])
  })

  it('gives a hand-made fact in an area no agent owns to nobody', () => {
    expect(agentsThatSee({ source_id: null, area: 'Dolita' }, sources, agents)).toEqual([])
  })

  it('keeps a fact of a deleted source with the agent of that source, and with nobody once that agent is gone', () => {
    expect(agentsThatSee({ source_id: null, agent_id: 20, area: '' }, sources, agents)).toEqual([20])
    expect(agentsThatSee({ source_id: null, agent_id: 0, area: 'Hyros' }, sources, agents)).toEqual([])
  })

  it('gives a hand-made fact with no area to every agent that reads a source', () => {
    expect(agentsThatSee({ source_id: null, area: ' ' }, sources, agents)).toEqual([10, 20])
  })
})
