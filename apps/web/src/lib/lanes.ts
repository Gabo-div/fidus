type LaneSource = { id: number; provider_id?: number | null }
type LaneAgent = { id: number; areas: string[] }

// agentsThatSee mirrors the server's lane rule: a fact from a source goes only to that source's agent, also once the
// source is deleted (agent_id); a hand-made
// fact goes to the agents that own its area, and to none when no agent does; one with no area goes to every agent
// that reads a source.
export function agentsThatSee(fact: { source_id?: number | null; agent_id?: number; area: string }, sources: LaneSource[], agents: LaneAgent[]): number[] {
  if (fact.source_id != null) {
    const from = sources.find((s) => s.id === fact.source_id)
    return from?.provider_id != null ? [from.provider_id] : []
  }
  if (fact.agent_id != null) return agents.some((a) => a.id === fact.agent_id) ? [fact.agent_id] : []
  const area = fact.area.trim().toLowerCase()
  if (!area) return agents.filter((a) => sources.some((s) => s.provider_id === a.id)).map((a) => a.id)
  return agents.filter((a) => a.areas.some((x) => x.toLowerCase() === area)).map((a) => a.id)
}

export function seenBy(fact: { source_id?: number | null; agent_id?: number; area: string }, sources: LaneSource[], agents: (LaneAgent & { name: string })[]) {
  const names = agentsThatSee(fact, sources, agents).map((id) => agents.find((a) => a.id === id)?.name ?? `Agent ${id}`)
  if (names.length === 0) return 'Seen by no agent'
  return `Seen by ${names.length === 1 ? names[0] : `${names.slice(0, -1).join(', ')} and ${names.at(-1)}`}`
}
