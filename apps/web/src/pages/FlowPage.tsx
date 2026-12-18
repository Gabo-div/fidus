import { BookMarked, Maximize, Minus, Plus, ShieldCheck, SquareKanban, X } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react'
import { Link } from 'react-router'
import { useProviders, useReviewSettings, useSetReviewSettings, useSources, useStats, useUpdateSource } from '@/api/queries'
import { BrandIcon, BrandTile } from '@/components/brand/Brand'
import { LogoMark } from '@/components/brand/Logo'
import { Button } from '@/components/ui/Button'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { Select } from '@/components/ui/Select'
import { Switch } from '@/components/ui/Switch'
import { useToast } from '@/components/ui/toast-context'
import { agentBrand } from '@/lib/agents'
import { timeAgo } from '@/lib/dates'
import { sourceItems } from '@/components/tasks/sourceMeta'
import { layoutFlow, type FlowGraph, type FlowNode } from '@/lib/flow'
import { cn } from '@/lib/utils'

const ZOOMS = [0.6, 0.75, 0.9, 1, 1.15, 1.3]
const ACTUAL = 3
const STEP = 40
const ARROWS: Record<string, [number, number]> = { ArrowLeft: [STEP, 0], ArrowRight: [-STEP, 0], ArrowUp: [0, STEP], ArrowDown: [0, -STEP] }

function edgePath(a: FlowNode, b: FlowNode) {
  const x1 = a.x + a.w
  const y1 = a.y + a.h / 2
  const x2 = b.x
  const y2 = b.y + b.h / 2
  const mid = (x1 + x2) / 2
  return `M${x1} ${y1} C${mid} ${y1}, ${mid} ${y2}, ${x2 - 4} ${y2}`
}

function NodeBody({ node }: { node: FlowNode }) {
  switch (node.kind) {
    case 'source': {
      const s = node.source!
      return (
        <>
          <BrandTile brand={s.kind} size={36} />
          <span className="flex min-w-0 flex-col text-left">
            <b className="truncate font-semibold">{s.name}</b>
            <span className="truncate text-xs text-muted">{!s.enabled ? 'Off' : s.status === 'connected' ? 'Connected' : 'Not connected'}</span>
          </span>
        </>
      )
    }
    case 'agent': {
      const a = node.agent!
      return (
        <>
          <BrandTile brand={agentBrand(a)} size={36} />
          <span className="flex min-w-0 flex-col text-left">
            <b className="truncate font-semibold">{a.name}</b>
            <span className="truncate font-mono text-xs text-ink-3">{a.model}</span>
          </span>
        </>
      )
    }
    case 'placeholder':
      return (
        <>
          <span className="flex size-9 items-center justify-center rounded-[10px] bg-hover text-ink-3">
            <Plus aria-hidden className="size-4" />
          </span>
          <span className="flex flex-col text-left">
            <b className="font-semibold text-ink-3">Assign an agent</b>
            <span className="text-xs text-muted">Nothing runs without one</span>
          </span>
        </>
      )
    case 'review':
      return (
        <>
          <span className="flex size-9 shrink-0 items-center justify-center rounded-[10px] bg-accent text-white">
            <ShieldCheck aria-hidden className="size-[18px]" />
          </span>
          <span className="flex flex-col text-left">
            <b className="font-semibold">Review</b>
            <ReviewRule />
          </span>
        </>
      )
    case 'board':
      return (
        <>
          <span className="flex size-9 items-center justify-center rounded-[10px] bg-hover">
            <SquareKanban aria-hidden className="size-[18px]" />
          </span>
          <span className="flex flex-col text-left">
            <b className="font-semibold">Board</b>
            <span className="text-xs text-accent-ink">To review</span>
          </span>
        </>
      )
    case 'memory':
      return (
        <>
          <span className="flex size-9 items-center justify-center rounded-[10px] bg-hover">
            <BookMarked aria-hidden className="size-[18px]" />
          </span>
          <span className="flex flex-col text-left">
            <b className="font-semibold">Memory</b>
            <span className="text-xs text-accent-ink">To confirm</span>
          </span>
        </>
      )
  }
}

function Graph({ graph, selected, onSelect, zoom }: { graph: FlowGraph; selected: string | null; onSelect: (id: string) => void; zoom: number }) {
  const byId = new Map(graph.nodes.map((n) => [n.id, n]))
  return (
    <div className="relative shrink-0" style={{ width: graph.width * zoom, height: graph.height * zoom }}>
      <div className="absolute top-0 left-0 origin-top-left" style={{ width: graph.width, height: graph.height, scale: String(zoom) }}>
        <svg aria-hidden width={graph.width} height={graph.height} className="absolute inset-0 overflow-visible">
          <defs>
            <marker id="arrow" viewBox="0 0 8 8" refX="4" refY="4" markerWidth="8" markerHeight="8" orient="auto">
              <path d="M0 0 L8 4 L0 8 Z" fill="context-stroke" />
            </marker>
          </defs>
          {graph.edges.map((e) => {
            const a = byId.get(e.from)!
            const b = byId.get(e.to)!
            const hot = selected === e.from || selected === e.to
            return (
              <path
                key={`${e.from}-${e.to}`}
                d={edgePath(a, b)}
                fill="none"
                stroke={hot ? '#F2F2F2' : e.active ? '#5C5C5C' : '#3A3A3A'}
                strokeWidth={hot ? 2.4 : 2}
                strokeDasharray={e.active ? undefined : '6 6'}
                markerEnd="url(#arrow)"
              />
            )
          })}
        </svg>
        {graph.nodes.map((n) => {
          const clickable = n.kind === 'source' || n.kind === 'agent' || n.kind === 'review'
          const Tag = clickable ? 'button' : 'div'
          return (
            <Tag
              key={n.id}
              {...(clickable ? { type: 'button' as const, onClick: () => onSelect(n.id), 'aria-pressed': selected === n.id } : {})}
              className={cn(
                'absolute flex items-center gap-2.5 rounded-[18px] border px-3.5 text-sm shadow-[0_1px_2px_rgba(0,0,0,0.3)] transition-[border-color,box-shadow]',
                n.kind === 'review'
                  ? 'border-accent/60 bg-card shadow-[0_0_0_4px_rgba(229,56,59,0.10)]'
                  : n.kind === 'placeholder'
                    ? 'border-dashed border-[#3A3A3A] bg-transparent'
                    : 'border-line-2 bg-card',
                n.kind === 'source' && !n.source?.enabled && 'border-dashed bg-[#131313] text-muted',
                clickable && 'cursor-pointer hover:border-[#4A4A4A]',
                selected === n.id && 'border-ink shadow-[0_0_0_6px_rgba(242,242,242,0.08)]',
              )}
              style={{ left: n.x, top: n.y, width: n.w, height: n.h }}
            >
              <NodeBody node={n} />
            </Tag>
          )
        })}
      </div>
    </div>
  )
}

function ReviewRule() {
  const settings = useReviewSettings()
  const at = settings.data?.auto_accept
  return <span className="text-xs text-muted">{at ? `To do from ${at}% sure` : 'Nothing changes without you'}</span>
}

const DEFAULT_THRESHOLD = 85

function ReviewPanel({ onClose }: { onClose: () => void }) {
  const settings = useReviewSettings()
  const save = useSetReviewSettings()
  const toast = useToast()
  const [draft, setDraft] = useState<{ on: boolean; at: number } | null>(null)
  const saved = settings.data?.auto_accept ?? null
  const value = draft ?? { on: saved !== null, at: saved ?? DEFAULT_THRESHOLD }
  const changed = value.on !== (saved !== null) || (value.on && value.at !== saved)

  return (
    <aside
      aria-label="Review"
      className="absolute top-20 right-4 bottom-4 z-10 flex w-[360px] max-w-[calc(100%-32px)] flex-col overflow-hidden rounded-[22px] border border-[#2A2A2A] bg-[#1A1A1A]/95 shadow-[0_30px_80px_rgba(0,0,0,0.6)] backdrop-blur animate-[slide_160ms_ease-out]"
    >
      <div className="flex items-start gap-3 border-b border-[#262626] px-[18px] pt-[18px] pb-4">
        <span className="flex size-11 shrink-0 items-center justify-center rounded-xl bg-accent text-white">
          <ShieldCheck aria-hidden className="size-5" />
        </span>
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="text-xs text-muted">Step</span>
          <h2 className="text-lg leading-6 font-semibold">Review</h2>
        </div>
        <Button size="icon-sm" aria-label="Close" onClick={onClose}>
          <X aria-hidden className="size-4" />
        </Button>
      </div>
      <div className="flex flex-1 flex-col gap-[18px] overflow-auto px-[18px] py-4 text-sm">
        <p className="text-[13.5px] leading-5 text-ink-3">
          Every agent rates how sure it is of each task. By default all of them wait in To review; facts, updates and new dates always do.
        </p>
        <label className="flex items-center justify-between gap-3 rounded-xl bg-surface px-3.5 py-3">
          <span className="flex flex-col gap-0.5">
            <span className="font-medium">Skip review for sure tasks</span>
            <span className="text-[12.5px] text-muted">They start in To do, marked as added automatically.</span>
          </span>
          <Switch label="Send sure tasks straight to To do" checked={value.on} disabled={!settings.isSuccess} onChange={(on) => setDraft({ ...value, on })} />
        </label>
        {value.on && (
          <div className="flex flex-col gap-2.5">
            <span className="flex items-baseline justify-between">
              <label htmlFor="auto-accept" className="text-[13px] font-medium text-ink-3">
                Minimum confidence
              </label>
              <span className="text-[15px] font-semibold tabular-nums">{value.at}%</span>
            </span>
            <input
              id="auto-accept"
              type="range"
              min={50}
              max={100}
              step={5}
              value={value.at}
              onChange={(e) => setDraft({ ...value, at: Number(e.target.value) })}
              className="accent-accent"
            />
            <p className="rounded-xl border border-warn/30 bg-warn-soft px-3 py-2.5 text-[12.5px] leading-[18px] text-warn">
              The confidence is the agent's own guess, and anyone who writes to you can try to talk it up. You can still dismiss a task that skipped review
              until you move or edit it, and the agent learns from it.
            </p>
          </div>
        )}
      </div>
      <div className="flex gap-2 border-t border-[#262626] px-[18px] py-3.5">
        <Button className="flex-1 justify-center" onClick={onClose}>
          Close
        </Button>
        <Button
          variant="primary"
          className="flex-1 justify-center"
          disabled={!changed || save.isPending}
          onClick={() =>
            save.mutate(
              { auto_accept: value.on ? value.at : null },
              {
                onSuccess: () => {
                  setDraft(null)
                  toast.show(value.on ? `Tasks from ${value.at}% sure go to To do` : 'Every task waits for review')
                },
                onError: () => toast.show('Could not save the change.', { tone: 'error' }),
              },
            )
          }
        >
          Save
        </Button>
      </div>
    </aside>
  )
}

function Inspector({ id, onClose }: { id: string; onClose: () => void }) {
  const sources = useSources()
  const providers = useProviders()
  const stats = useStats(7)
  const update = useUpdateSource()
  const toast = useToast()
  const [kind, raw] = id.split(':')
  const num = Number(raw)
  const source = kind === 'source' ? sources.data?.find((s) => s.id === num) : undefined
  const agent = kind === 'agent' ? providers.data?.find((p) => p.id === num) : undefined
  if (!source && !agent) return null
  const failed = () => toast.show('Could not save the change.', { tone: 'error' })
  const today = stats.data?.sources.find((s) => s.source_id === source?.id)

  return (
    <aside
      aria-label={source ? `Source ${source.name}` : `Agent ${agent!.name}`}
      className="absolute top-20 right-4 bottom-4 z-10 flex w-[360px] max-w-[calc(100%-32px)] flex-col overflow-hidden rounded-[22px] border border-[#2A2A2A] bg-[#1A1A1A]/95 shadow-[0_30px_80px_rgba(0,0,0,0.6)] backdrop-blur animate-[slide_160ms_ease-out]"
    >
      <div className="flex items-start gap-3 border-b border-[#262626] px-[18px] pt-[18px] pb-4">
        <BrandTile brand={source ? source.kind : agentBrand(agent!)} size={44} />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="text-xs text-muted">{source ? 'Source' : 'Agent'}</span>
          <h2 className="truncate text-lg leading-6 font-semibold">{source?.name ?? agent!.name}</h2>
        </div>
        <Button size="icon-sm" aria-label="Close" onClick={onClose}>
          <X aria-hidden className="size-4" />
        </Button>
      </div>
      <div className="flex flex-1 flex-col gap-[18px] overflow-auto px-[18px] py-4 text-sm">
        {source && (
          <>
            <dl className="grid grid-cols-[110px_1fr] gap-y-2.5">
              <dt className="text-muted">Connection</dt>
              <dd>{source.status === 'connected' ? 'Connected' : source.status === 'error' ? 'Error' : 'Not connected'}</dd>
              <dt className="text-muted">Last read</dt>
              <dd>{source.last_read_at ? timeAgo(source.last_read_at) : 'Never'}</dd>
              <dt className="text-muted">Reads</dt>
              <dd>
                {source.filter_mode === 'all'
                  ? `All ${sourceItems(source.kind).many}`
                  : `${source.filter_mode === 'allow' ? 'Only' : 'All but'} ${source.selected_chats}`}
              </dd>
            </dl>
            <div className="flex flex-col gap-2">
              <span className="text-[13px] font-medium text-ink-3">Agent</span>
              <Select
                label="Agent"
                value={source.provider_id ? String(source.provider_id) : 'none'}
                onChange={(v) =>
                  update.mutate(
                    { id: source.id, body: v === 'none' ? { clear_provider: true, enabled: false } : { provider_id: Number(v) } },
                    { onError: failed },
                  )
                }
                options={[
                  { value: 'none', label: 'No agent' },
                  ...(providers.data ?? []).map((p) => ({ value: String(p.id), label: p.name, icon: <BrandIcon brand={agentBrand(p)} size={16} /> })),
                ]}
              />
              <span className="text-[12.5px] text-muted">Changing it here moves the line in the graph.</span>
            </div>
            <div className="grid grid-cols-2 gap-2">
              <div className="flex flex-col gap-1 rounded-xl bg-surface p-3">
                <span className="text-[22px] font-semibold">{today?.tasks ?? 0}</span>
                <span className="text-[12.5px] text-muted">tasks in 7 days</span>
              </div>
              <div className="flex flex-col gap-1 rounded-xl bg-surface p-3">
                <span className="text-[22px] font-semibold">{today?.facts ?? 0}</span>
                <span className="text-[12.5px] text-muted">facts in 7 days</span>
              </div>
            </div>
          </>
        )}
        {agent && (
          <>
            <dl className="grid grid-cols-[90px_1fr] gap-y-2.5">
              <dt className="text-muted">Model</dt>
              <dd className="font-mono text-[13px]">{agent.model}</dd>
              <dt className="text-muted">Address</dt>
              <dd className="font-mono text-[13px] break-all">{agent.base_url}</dd>
              <dt className="text-muted">Key</dt>
              <dd>{agent.kind === 'claude_code' ? 'Not needed' : agent.has_api_key ? 'Saved and encrypted' : 'No key'}</dd>
            </dl>
            <div className="flex flex-col gap-2">
              <span className="text-[13px] font-medium text-ink-3">Sources it reads</span>
              {(sources.data ?? [])
                .filter((s) => s.provider_id === agent.id)
                .map((s) => (
                  <span key={s.id} className="flex items-center gap-2.5 rounded-xl bg-surface px-3 py-2">
                    <BrandIcon brand={s.kind} size={15} />
                    {s.name}
                  </span>
                ))}
            </div>
          </>
        )}
      </div>
      <div className="flex gap-2 border-t border-[#262626] px-[18px] py-3.5">
        {source && (
          <Button
            className="flex-1 justify-center"
            disabled={!source.provider_id}
            onClick={() => update.mutate({ id: source.id, body: { enabled: !source.enabled } }, { onError: failed })}
          >
            {source.enabled ? 'Turn off' : 'Turn on'}
          </Button>
        )}
        <Link
          to={source ? '/sources' : '/agents'}
          className="flex h-10 flex-1 items-center justify-center rounded-full bg-ink text-sm font-semibold text-canvas no-underline"
        >
          Open in {source ? 'Sources' : 'Agents'}
        </Link>
      </div>
    </aside>
  )
}

export default function FlowPage() {
  const sources = useSources()
  const providers = useProviders()
  const [selected, setSelected] = useState<string | null>(null)
  const [zoom, setZoom] = useState(ACTUAL)
  const [pan, setPan] = useState({ x: 0, y: 0 })
  const [drag, setDrag] = useState<{ id: number; x: number; y: number } | null>(null)
  const canvas = useRef<HTMLDivElement>(null)
  const graph = useMemo(() => layoutFlow(sources.data ?? [], providers.data ?? []), [sources.data, providers.data])
  const empty = sources.data?.length === 0 && providers.data?.length === 0

  useEffect(() => {
    const el = canvas.current
    if (!el) return
    // Wheel is bound natively because React's listener is passive and could not stop the browser's own ctrl+wheel zoom.
    const onWheel = (e: WheelEvent) => {
      e.preventDefault()
      if (e.ctrlKey || e.metaKey) {
        if (e.deltaY) setZoom((z) => Math.min(ZOOMS.length - 1, Math.max(0, z - Math.sign(e.deltaY))))
        return
      }
      setPan((p) => ({ x: p.x - e.deltaX, y: p.y - e.deltaY }))
    }
    el.addEventListener('wheel', onWheel, { passive: false })
    return () => el.removeEventListener('wheel', onWheel)
  }, [])

  const startDrag = (e: PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0 || (e.target as Element).closest('button, a')) return
    e.currentTarget.setPointerCapture?.(e.pointerId)
    setDrag({ id: e.pointerId, x: e.clientX - pan.x, y: e.clientY - pan.y })
  }
  const moveDrag = (e: PointerEvent<HTMLDivElement>) => {
    if (drag?.id === e.pointerId) setPan({ x: e.clientX - drag.x, y: e.clientY - drag.y })
  }
  const endDrag = () => setDrag(null)
  const panWithKeys = (e: KeyboardEvent<HTMLDivElement>) => {
    const step = e.target === e.currentTarget ? ARROWS[e.key] : undefined
    if (!step) return
    e.preventDefault()
    setPan((p) => ({ x: p.x + step[0], y: p.y + step[1] }))
  }

  return (
    <div className="relative flex h-[calc(100svh-3.5rem)] flex-col overflow-hidden md:h-svh bg-[#131313] bg-[radial-gradient(#2A2A2A_1px,transparent_1px)] [background-size:22px_22px]">
      <h1 className="sr-only">Flow</h1>
      <div className="absolute top-4 right-4 z-20 flex rounded-2xl border border-[#242424] bg-[#1C1C1C]/95 p-1.5 shadow-[0_12px_32px_rgba(0,0,0,0.35)]">
        <div role="group" aria-label="Zoom" className="flex items-center gap-0.5 rounded-[10px] border border-line bg-canvas p-1">
          <Button size="icon" variant="ghost" aria-label="Zoom out" disabled={zoom === 0} onClick={() => setZoom((z) => z - 1)}>
            <Minus aria-hidden className="size-[18px]" />
          </Button>
          <span className="w-12 text-center text-[13px] font-medium text-[#B8B8B8] tabular-nums">{Math.round(ZOOMS[zoom] * 100)}%</span>
          <Button size="icon" variant="ghost" aria-label="Zoom in" disabled={zoom === ZOOMS.length - 1} onClick={() => setZoom((z) => z + 1)}>
            <Plus aria-hidden className="size-[18px]" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            aria-label="Actual size"
            onClick={() => {
              setZoom(ACTUAL)
              setPan({ x: 0, y: 0 })
            }}
          >
            <Maximize aria-hidden className="size-[18px]" />
          </Button>
        </div>
      </div>
      <div
        ref={canvas}
        role="region"
        aria-label="Canvas"
        aria-roledescription="canvas"
        tabIndex={0}
        onPointerDown={startDrag}
        onPointerMove={moveDrag}
        onPointerUp={endDrag}
        onPointerCancel={endDrag}
        onKeyDown={panWithKeys}
        className={cn(
          'flex min-h-0 flex-1 touch-none items-center justify-center overflow-hidden px-8 pt-[88px] pb-12 outline-none select-none focus-visible:ring-2 focus-visible:ring-ink/30 focus-visible:ring-inset',
          drag ? 'cursor-grabbing' : 'cursor-grab',
        )}
      >
        <div data-testid="flow-layer" className="flex shrink-0" style={{ transform: `translate(${pan.x}px, ${pan.y}px)` }}>
          {sources.isPending || providers.isPending ? (
            <Skeleton className="h-[420px] w-[900px]" />
          ) : empty ? (
            <Empty
              icon={<LogoMark size={22} ink="#F2F2F2" tile="#1C1C1C" />}
              title="Nothing to connect yet"
              action={
                <Link to="/sources" className="rounded-full bg-ink px-4 py-2 text-sm font-semibold text-canvas no-underline">
                  Add a source
                </Link>
              }
            >
              Once you add sources and agents, you will see here how your messages reach the board.
            </Empty>
          ) : (
            <Graph graph={graph} selected={selected} onSelect={(id) => setSelected((s) => (s === id ? null : id))} zoom={ZOOMS[zoom]} />
          )}
        </div>
      </div>
      {selected === 'review' && <ReviewPanel onClose={() => setSelected(null)} />}
      {selected && selected !== 'review' && <Inspector key={selected} id={selected} onClose={() => setSelected(null)} />}
    </div>
  )
}
