import type { Provider } from '@/api/types/providers'
import type { Source } from '@/api/types/sources'

export type FlowNodeKind = 'source' | 'agent' | 'placeholder' | 'review' | 'board' | 'memory'

export type FlowNode = { id: string; kind: FlowNodeKind; x: number; y: number; w: number; h: number; source?: Source; agent?: Provider }
export type FlowEdge = { from: string; to: string; active: boolean }
export type FlowGraph = { nodes: FlowNode[]; edges: FlowEdge[]; width: number; height: number }

const PAD = 40
const COLUMNS = { source: PAD, agent: PAD + 320, review: PAD + 640, dest: PAD + 900 }
const SIZE = { source: [220, 64], agent: [220, 88], review: [180, 120], dest: [180, 88] } as const
const ROW = 112
const GAP = 24

const center = (n: FlowNode) => n.y + n.h / 2
const avg = (xs: number[]) => xs.reduce((a, b) => a + b, 0) / xs.length

// layoutFlow places sources grouped by their agent so that no two lines cross.
export function layoutFlow(sources: Source[], agents: Provider[]): FlowGraph {
  const nodes: FlowNode[] = []
  const edges: FlowEdge[] = []
  const known = new Set(agents.map((a) => a.id))
  const ordered = [
    ...agents.flatMap((a) => sources.filter((s) => s.provider_id === a.id)),
    ...sources.filter((s) => s.provider_id === null || s.provider_id === undefined || !known.has(s.provider_id)),
  ]
  ordered.forEach((s, i) => {
    nodes.push({ id: `source:${s.id}`, kind: 'source', x: COLUMNS.source, y: PAD + 24 + i * ROW, w: SIZE.source[0], h: SIZE.source[1], source: s })
  })
  const sourceNode = (id: number) => nodes.find((n) => n.id === `source:${id}`)!

  let floor = PAD + 12
  const place = (id: string, kind: FlowNodeKind, wantCenter: number, extra: Partial<FlowNode>) => {
    const [w, h] = SIZE.agent
    const y = Math.max(floor, wantCenter - h / 2)
    floor = y + h + GAP
    const n: FlowNode = { id, kind, x: COLUMNS.agent, y, w, h, ...extra }
    nodes.push(n)
    return n
  }
  for (const a of agents) {
    const own = sources.filter((s) => s.provider_id === a.id)
    const want = own.length ? avg(own.map((s) => center(sourceNode(s.id)))) : floor + SIZE.agent[1] / 2
    place(`agent:${a.id}`, 'agent', want, { agent: a })
    for (const s of own) edges.push({ from: `source:${s.id}`, to: `agent:${a.id}`, active: s.enabled })
  }
  const orphans = ordered.filter((s) => s.provider_id === null || s.provider_id === undefined || !known.has(s.provider_id))
  if (orphans.length) {
    place('unassigned', 'placeholder', avg(orphans.map((s) => center(sourceNode(s.id)))), {})
    for (const s of orphans) edges.push({ from: `source:${s.id}`, to: 'unassigned', active: false })
  }

  const agentNodes = nodes.filter((n) => n.kind === 'agent')
  const reviewCenter = agentNodes.length ? avg(agentNodes.map(center)) : nodes.length ? avg(nodes.map(center)) : PAD + 140
  const [rw, rh] = SIZE.review
  const [dw, dh] = SIZE.dest
  const review: FlowNode = { id: 'review', kind: 'review', x: COLUMNS.review, y: Math.max(PAD + 12, reviewCenter - rh / 2), w: rw, h: rh }
  nodes.push(review)
  const rc = center(review)
  nodes.push({ id: 'board', kind: 'board', x: COLUMNS.dest, y: Math.max(PAD + 12, rc - dh - 12), w: dw, h: dh })
  nodes.push({ id: 'memory', kind: 'memory', x: COLUMNS.dest, y: Math.max(PAD + 12, rc - dh - 12) + dh + 24, w: dw, h: dh })
  for (const a of agentNodes) edges.push({ from: a.id, to: 'review', active: true })
  edges.push({ from: 'review', to: 'board', active: true }, { from: 'review', to: 'memory', active: true })

  const width = COLUMNS.dest + dw + PAD
  const height = Math.max(...nodes.map((n) => n.y + n.h)) + PAD
  return { nodes, edges, width, height }
}
