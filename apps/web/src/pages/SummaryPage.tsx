import { ArrowRight, Check, Plus } from 'lucide-react'
import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import type { ActivityEntry, Source } from '@/api/client'
import { useActivity, useFacts, useSources, useStats, useTasks } from '@/api/queries'
import { BrandIcon } from '@/components/brand/Brand'
import { PageHeader } from '@/components/layout/PageHeader'
import { Button } from '@/components/ui/Button'
import { Skeleton } from '@/components/ui/Empty'
import { Segmented } from '@/components/ui/Segmented'
import { STATUS_LABELS, type Status } from '@/lib/board'
import { timeAgo, todayLabel } from '@/lib/dates'

function Stat({
  to,
  label,
  value,
  note,
  tone,
  extra,
}: {
  to: string
  label: string
  value: React.ReactNode
  note: string
  tone?: 'accent'
  extra?: React.ReactNode
}) {
  return (
    <Link to={to} className="flex flex-col gap-[22px] rounded-[20px] bg-card p-[22px] text-ink no-underline transition-colors hover:bg-[#202020]">
      <span className="flex items-center justify-between text-sm text-ink-3">
        {label}
        {extra}
      </span>
      <span className="flex items-baseline gap-2">
        <span className="text-[32px] leading-9 font-semibold tracking-[-0.02em]">{value}</span>
        <span className={tone === 'accent' ? 'text-[13px] text-accent-ink' : 'text-[13px] text-muted'}>{note}</span>
      </span>
    </Link>
  )
}

const dayLabel = new Intl.DateTimeFormat('en-US', { day: 'numeric', month: 'short' })
const longDay = new Intl.DateTimeFormat('en-US', { weekday: 'long', day: 'numeric', month: 'short' })

function Chart({ days }: { days: { date: string; count: number }[] }) {
  const [hover, setHover] = useState<number | null>(null)
  const max = Math.max(4, ...days.map((d) => d.count))
  const top = Math.ceil(max / 4) * 4
  const n = days.length
  const x = (i: number) => (n === 1 ? 500 : (i / (n - 1)) * 1000)
  const y = (v: number) => 210 - (v / top) * 200
  const line = days.map((d, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)} ${y(d.count).toFixed(1)}`).join(' ')
  const peak = days.reduce((best, d, i) => (d.count > days[best].count ? i : best), 0)
  const focus = hover ?? peak
  const at = (i: number) => new Date(`${days[i].date}T12:00:00`)
  const ticks = [0, Math.round((n - 1) / 4), Math.round((n - 1) / 2), Math.round((3 * (n - 1)) / 4), n - 1]
  return (
    <div className="grid grid-cols-[28px_minmax(0,1fr)] gap-x-3">
      <div className="relative h-[220px] text-xs text-muted" aria-hidden>
        {[top, (top * 3) / 4, top / 2, top / 4, 0].map((v, i) => (
          <span key={i} className="absolute right-0" style={{ top: 2 + i * 50 }}>
            {Math.round(v)}
          </span>
        ))}
      </div>
      <div
        className="relative h-[220px]"
        onMouseLeave={() => setHover(null)}
        onMouseMove={(e) => {
          const r = e.currentTarget.getBoundingClientRect()
          setHover(Math.round(((e.clientX - r.left) / r.width) * (n - 1)))
        }}
      >
        <svg
          role="img"
          aria-label={`Suggestions per day: ${days.map((d) => `${dayLabel.format(at(days.indexOf(d)))} ${d.count}`).join(', ')}`}
          viewBox="0 0 1000 220"
          preserveAspectRatio="none"
          className="absolute inset-0 size-full overflow-visible"
        >
          <defs>
            <linearGradient id="area" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0" stopColor="#F2F2F2" stopOpacity="0.22" />
              <stop offset="1" stopColor="#F2F2F2" stopOpacity="0" />
            </linearGradient>
          </defs>
          <path d="M0 10H1000M0 60H1000M0 110H1000M0 160H1000" stroke="#2A2A2A" strokeDasharray="4 6" vectorEffect="non-scaling-stroke" />
          <path d="M0 210H1000" stroke="#2C2C2C" vectorEffect="non-scaling-stroke" />
          <path d={`${line} L1000 210 L0 210 Z`} fill="url(#area)" />
          <path d={line} fill="none" stroke="#D6D6D6" strokeWidth="2" strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
        </svg>
        <div aria-hidden className="absolute top-0 bottom-2.5 w-px bg-[#8A8A8A]" style={{ left: `${x(focus) / 10}%` }} />
        <div
          aria-hidden
          className="absolute size-3 rounded-full border-2 border-ink bg-surface"
          style={{ left: `calc(${x(focus) / 10}% - 6px)`, top: `calc(${(y(days[focus].count) / 220) * 100}% - 6px)` }}
        />
        <div
          aria-hidden
          className="pointer-events-none absolute top-[18px] flex flex-col gap-1.5 rounded-[14px] bg-hover px-3.5 py-2.5 shadow-[0_12px_32px_rgba(0,0,0,0.45)]"
          style={focus > n * 0.65 ? { right: `calc(${100 - x(focus) / 10}% + 14px)` } : { left: `calc(${x(focus) / 10}% + 14px)` }}
        >
          <span className="text-xs whitespace-nowrap text-muted capitalize">{longDay.format(at(focus))}</span>
          <span className="flex items-center gap-2 text-sm whitespace-nowrap">
            <span className="size-2 rounded-full bg-ink" />
            Suggestions <b className="ml-2.5 font-semibold">{days[focus].count}</b>
          </span>
        </div>
      </div>
      <div />
      <div className="relative mt-2 h-8 text-[12.5px] text-muted" aria-hidden>
        {ticks.map((i, k) => (
          <span
            key={k}
            className="absolute top-1.5 whitespace-nowrap"
            style={k === 0 ? { left: 0 } : k === 4 ? { right: 0 } : { left: `${x(i) / 10}%`, translate: '-50% 0' }}
          >
            {dayLabel.format(at(i))}
          </span>
        ))}
      </div>
    </div>
  )
}

function activityText(e: ActivityEntry): React.ReactNode {
  const s = <span className="text-ink">“{e.subject}”</span>
  switch (e.kind) {
    case 'task_proposed':
      return <>suggested {s}</>
    case 'fact_proposed':
      return <>suggested a fact: {s}</>
    case 'task_updated':
      return <>added news to {s}</>
    case 'task_created':
      return <>You created {s}</>
    case 'task_accepted':
      return <>You accepted {s}</>
    case 'task_auto_accepted':
      return (
        <>
          put {s} in To do{e.detail && `, ${e.detail}`}
        </>
      )
    case 'task_discarded':
      return <>You dismissed {s}</>
    case 'fact_confirmed':
      return <>You confirmed {s}</>
    case 'mcp_message_sent':
      return <>MCP sent a message to {s}</>
    case 'task_moved':
      return (
        <>
          You moved {s} to <b className="font-medium text-ink">{STATUS_LABELS[e.detail as Status] ?? e.detail}</b>
        </>
      )
    default:
      return s
  }
}

function ActivityRow({ entry, source }: { entry: ActivityEntry; source?: Source }) {
  const fromSource = entry.kind.endsWith('proposed') || entry.kind === 'task_updated' || entry.kind === 'task_auto_accepted'
  return (
    <li className="flex items-center gap-3 border-b border-[#242424] py-2.5 last:border-0">
      <span className="flex size-8 shrink-0 items-center justify-center rounded-[10px] bg-hover">
        {source ? (
          <BrandIcon brand={source.kind} size={15} />
        ) : entry.kind === 'task_moved' ? (
          <ArrowRight aria-hidden className="size-[15px]" />
        ) : (
          <Check aria-hidden className="size-[15px]" />
        )}
      </span>
      <span className="min-w-0 flex-1 text-sm leading-5 text-ink-2">
        {fromSource && <b className="font-medium text-ink">{source?.name ?? 'A source'} </b>}
        {activityText(entry)}
      </span>
      <span className="shrink-0 text-[12.5px] text-muted">{timeAgo(entry.at)}</span>
    </li>
  )
}

export default function SummaryPage() {
  const navigate = useNavigate()
  const [days, setDays] = useState<'7' | '14' | '30'>('14')
  const tasks = useTasks()
  const facts = useFacts()
  const sources = useSources()
  const stats = useStats(Number(days))
  const activity = useActivity(6)
  const [now] = useState(() => new Date())

  const all = tasks.data ?? []
  const review = all.filter((t) => t.status === 'review').length
  const todo = all.filter((t) => t.status === 'todo')
  const soon = todo.filter((t) => t.due && new Date(t.due) < new Date(now.getFullYear(), now.getMonth(), now.getDate() + 2)).length
  const active = (sources.data ?? []).filter((s) => s.enabled).length
  const total = sources.data?.length ?? 0
  const proposedFacts = (facts.data ?? []).filter((f) => f.status === 'proposed').length
  const sourceById = new Map((sources.data ?? []).map((s) => [s.id, s]))
  const bySource = stats.data?.sources ?? []
  const maxBySource = Math.max(1, ...bySource.map((s) => s.tasks))
  const totalProposals = stats.data?.days.reduce((a, d) => a + d.count, 0) ?? 0

  return (
    <div className="flex flex-col gap-4 p-4 md:p-7">
      <PageHeader
        title="Overview"
        subtitle={todayLabel(now)}
        actions={
          <Button variant="primary" onClick={() => navigate('/board?new=1')}>
            <Plus aria-hidden className="size-4" strokeWidth={2.2} /> New task
          </Button>
        }
      />

      <div className="grid grid-cols-[repeat(auto-fit,minmax(200px,1fr))] gap-4">
        <Stat
          to="/board"
          label="To review"
          value={tasks.isPending ? '–' : review}
          note="suggested by your sources"
          extra={
            review > 0 && (
              <span className="flex items-center gap-1.5 text-[12.5px] text-accent-ink">
                <span className="size-2 rounded-full bg-accent" />
                Waiting on you
              </span>
            )
          }
        />
        <Stat
          to="/board?view=today"
          label="To do"
          value={tasks.isPending ? '–' : soon}
          note={soon ? 'due soon' : 'nothing due soon'}
          tone={soon ? 'accent' : undefined}
          extra={<span className="text-[12.5px] text-muted">{todo.length} in total</span>}
        />
        <Stat
          to="/sources"
          label="Active sources"
          value={
            <>
              {active}
              <span className="text-faint">/{total}</span>
            </>
          }
          note={total - active ? `${total - active} off` : 'all on'}
        />
        <Stat to="/memory" label="To confirm" value={facts.isPending ? '–' : proposedFacts} note={proposedFacts === 1 ? 'suggested fact' : 'suggested facts'} />
      </div>

      <section aria-labelledby="chart-title" className="flex flex-col gap-5 rounded-[20px] bg-card p-6">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex flex-col gap-1.5">
            <h2 id="chart-title" className="text-sm font-medium text-ink-3">
              Suggestions per day
            </h2>
            <span className="text-[28px] leading-8 font-semibold tracking-[-0.02em]">
              {totalProposals} <span className="text-sm font-normal text-muted">in {days} days</span>
            </span>
          </div>
          <Segmented
            label="Period"
            value={days}
            onChange={setDays}
            options={[
              { value: '7', label: '7 days' },
              { value: '14', label: '14 days' },
              { value: '30', label: '30 days' },
            ]}
          />
        </div>
        {stats.data ? <Chart days={stats.data.days} /> : <Skeleton className="h-[260px]" />}
      </section>

      <div className="grid grid-cols-[repeat(auto-fit,minmax(320px,1fr))] gap-4">
        <section aria-labelledby="activity-title" className="flex flex-col gap-3.5 rounded-[20px] bg-card p-6">
          <h2 id="activity-title" className="text-sm font-medium text-ink-3">
            Recent activity
          </h2>
          {activity.data?.length === 0 && (
            <p className="text-sm text-muted">No activity yet. It shows up when your sources suggest something or you move tasks.</p>
          )}
          <ul className="flex flex-col">
            {activity.data?.map((e) => (
              <ActivityRow key={e.id} entry={e} source={e.source_id ? sourceById.get(e.source_id) : undefined} />
            ))}
          </ul>
        </section>
        <section aria-labelledby="by-source" className="flex flex-col gap-[18px] rounded-[20px] bg-card p-6">
          <h2 id="by-source" className="text-sm font-medium text-ink-3">
            Tasks suggested per source
          </h2>
          {(sources.data ?? []).length === 0 && (
            <p className="text-sm text-muted">
              Add a source to start.{' '}
              <Link to="/sources" className="text-ink">
                Go to Sources
              </Link>
            </p>
          )}
          <ul className="flex flex-col gap-3.5">
            {(sources.data ?? []).map((s) => {
              const count = bySource.find((b) => b.source_id === s.id)?.tasks ?? 0
              return (
                <li key={s.id} className="flex flex-col gap-2">
                  <span className="flex items-center justify-between text-[13.5px]">
                    <span className="flex items-center gap-2">
                      <BrandIcon brand={s.kind} size={14} />
                      {s.name}
                    </span>
                    <span className="text-muted">{s.status === 'connected' ? count : 'not connected'}</span>
                  </span>
                  <span className="flex h-2 rounded bg-hover" aria-hidden>
                    <span className="rounded bg-ink-2" style={{ width: `${(count / maxBySource) * 100}%` }} />
                  </span>
                </li>
              )
            })}
          </ul>
        </section>
      </div>
    </div>
  )
}
