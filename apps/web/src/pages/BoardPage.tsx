import { move } from '@dnd-kit/helpers'
import { DragDropProvider } from '@dnd-kit/react'
import { CalendarDays, CalendarRange, Clock, Hourglass, ListFilter, Plus, Search, SquareKanban, Tag, X, type LucideIcon } from 'lucide-react'
import { useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { useAcceptTask, useAreas, useDiscardTask, useMoveTask, useReopenTask, useSources, useTasks } from '@/api/queries'
import { PageHeader } from '@/components/layout/PageHeader'
import { Column } from '@/components/tasks/Column'
import { NewTaskDialog } from '@/components/tasks/NewTaskDialog'
import { TaskCard } from '@/components/tasks/TaskCard'
import { TaskSheet } from '@/components/tasks/TaskSheet'
import { Button } from '@/components/ui/Button'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { PriorityIcon } from '@/components/ui/Icons'
import { Popover } from '@/components/ui/Popover'
import { AreaTag, Count } from '@/components/ui/Tag'
import { useToast } from '@/components/ui/toast-context'
import { afterId, groupByStatus, STATUSES, type Status, type Task } from '@/lib/board'
import { areasOf, filterTasks, overdueCount, type View } from '@/lib/views'
import { cn } from '@/lib/utils'

type Columns = Record<Status, number[]>

const VIEWS: { id: View; label: string; icon: LucideIcon }[] = [
  { id: 'board', label: 'Board', icon: SquareKanban },
  { id: 'today', label: 'Today', icon: CalendarDays },
  { id: 'week', label: 'This week', icon: CalendarRange },
  { id: 'overdue', label: 'Overdue', icon: Clock },
  { id: 'waiting', label: 'Waiting on others', icon: Hourglass },
  { id: 'area', label: 'By area', icon: Tag },
]

const PRIORITY_LABEL: Record<string, string> = { high: 'High', medium: 'Medium', low: 'Low', '': 'No priority' }

export default function BoardPage() {
  const tasks = useTasks()
  const sources = useSources()
  const knownAreas = useAreas()
  const moveTask = useMoveTask()
  const accept = useAcceptTask()
  const discard = useDiscardTask()
  const reopen = useReopenTask()
  const toast = useToast()
  const [params, setParams] = useSearchParams()
  const [dragging, setDragging] = useState<Columns | null>(null)
  const snapshot = useRef<Columns | null>(null)
  const now = useMemo(() => new Date(tasks.dataUpdatedAt), [tasks.dataUpdatedAt])

  const view = (VIEWS.find((v) => v.id === params.get('view'))?.id ?? 'board') as View
  const [search, setSearch] = useState(() => params.get('q') ?? '')
  const query = useDeferredValue(search)
  const areasParam = params.get('areas')
  const priorityParam = params.get('priority')
  const areaFilter = useMemo(() => areasParam?.split(',') ?? null, [areasParam])
  const priorityFilter = useMemo(() => priorityParam?.split(',') ?? null, [priorityParam])
  const openId = Number(params.get('task')) || null
  const creating = params.get('new') ? ((params.get('status') as Status) ?? 'todo') : null

  const setParam = useCallback(
    (changes: Record<string, string | null>) =>
      setParams(
        (p) => {
          const next = new URLSearchParams(p)
          for (const [k, v] of Object.entries(changes)) {
            if (v === null || v === '') next.delete(k)
            else next.set(k, v)
          }
          return next
        },
        { replace: true },
      ),
    [setParams],
  )

  useEffect(() => {
    if ((params.get('q') ?? '') === search) return
    const timer = window.setTimeout(() => setParam({ q: search }), 300)
    return () => window.clearTimeout(timer)
  }, [search, params, setParam])

  const all = useMemo(() => tasks.data ?? [], [tasks.data])
  const areas = useMemo(() => areasOf(all), [all])
  const visible = useMemo(() => {
    const filtered = filterTasks(all, { view, query, areas: areaFilter ?? undefined }, now)
    return priorityFilter ? filtered.filter((t) => priorityFilter.includes(t.priority)) : filtered
  }, [all, view, query, areaFilter, priorityFilter, now])
  const byId = useMemo(() => new Map(all.map((t) => [t.id, t])), [all])
  const sourceById = useMemo(() => new Map((sources.data ?? []).map((s) => [s.id, s])), [sources.data])
  const columns = useMemo<Columns>(() => {
    const grouped = groupByStatus(visible)
    return Object.fromEntries(STATUSES.map((s) => [s, grouped[s].map((t) => t.id)])) as Columns
  }, [visible])
  const shown = dragging ?? columns
  const draggable = view === 'board' && !query && !areaFilter && !priorityFilter

  const failed = useCallback(() => toast.show('Could not save the change.', { tone: 'error' }), [toast])
  const open = useCallback((id: number) => setParam({ task: String(id) }), [setParam])
  const onAccept = useCallback(
    (id: number) => accept.mutate(id, { onSuccess: () => toast.show('Accepted into To do'), onError: failed }),
    [accept, toast, failed],
  )
  const onDiscard = useCallback(
    (id: number) => discard.mutate(id, { onSuccess: () => toast.show('Suggestion dismissed'), onError: failed }),
    [discard, toast, failed],
  )
  const onClose = useCallback(
    (id: number) => {
      const top = Math.min(0, ...all.filter((t) => t.status === 'done').map((t) => t.position)) - 1
      moveTask.mutate({ id, body: { status: 'done' }, position: top }, { onSuccess: () => toast.show('Marked as done'), onError: failed })
    },
    [all, moveTask, toast, failed],
  )
  const onReopen = useCallback(
    (id: number) => reopen.mutate(id, { onSuccess: () => toast.show('Back on the board'), onError: failed }),
    [reopen, toast, failed],
  )

  const filtersActive = !!(areaFilter || priorityFilter || query)
  const toggle = (list: string[] | null, value: string, every: string[]) => {
    const base = list ?? every
    const next = base.includes(value) ? base.filter((v) => v !== value) : [...base, value]
    return next.length === every.length ? null : next.join(',')
  }

  return (
    <div className="flex min-h-svh flex-col gap-3.5 p-7 pb-6">
      <PageHeader
        title="Board"
        subtitle={tasks.data ? `${all.length} tasks` : undefined}
        actions={
          <>
            <label className="flex h-[38px] w-60 items-center gap-2 rounded-full bg-card px-3.5 text-muted focus-within:ring-2 focus-within:ring-white/15">
              <Search aria-hidden className="size-[15px] text-ink-2" />
              <span className="sr-only">Search tasks</span>
              <input
                type="search"
                name="q"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Search tasks"
                className="min-w-0 flex-1 bg-transparent text-[13.5px] text-ink outline-none placeholder:text-muted"
              />
            </label>
            <Button variant="primary" onClick={() => setParam({ new: '1', status: 'todo' })}>
              <Plus aria-hidden className="size-4" strokeWidth={2.2} /> New task
            </Button>
          </>
        }
      />

      <div className="flex flex-wrap items-center justify-between gap-2.5 border-b border-line pb-3">
        <nav aria-label="Views" className="flex flex-wrap gap-1">
          {VIEWS.map((v) => {
            const Icon = v.icon
            const overdue = v.id === 'overdue' ? overdueCount(all, now) : 0
            return (
              <button
                key={v.id}
                type="button"
                aria-pressed={view === v.id}
                onClick={() => setParam({ view: v.id === 'board' ? null : v.id })}
                className={cn(
                  'inline-flex h-[34px] items-center gap-2 rounded-[10px] px-3 text-[13.5px] font-medium',
                  view === v.id ? 'bg-hover text-ink' : 'text-[#B8B8B8] hover:text-ink',
                )}
              >
                <Icon aria-hidden className="size-[15px]" strokeWidth={1.8} />
                {v.label}
                {overdue > 0 && <Count value={overdue} tone="accent" />}
              </button>
            )
          })}
        </nav>
        <Popover
          id="board-filters"
          label="Filter tasks"
          align="end"
          trigger={({ open, toggle: t, id }) => (
            <button
              type="button"
              aria-expanded={open}
              aria-controls={id}
              onClick={t}
              className={cn(
                'inline-flex h-[34px] items-center gap-2 rounded-[10px] px-3 text-[13px] font-medium',
                filtersActive ? 'bg-hover text-ink' : 'text-[#B8B8B8] hover:text-ink',
              )}
            >
              <ListFilter aria-hidden className="size-[15px]" />
              Filter
              {filtersActive && <Count value={(areaFilter ? 1 : 0) + (priorityFilter ? 1 : 0) + (query ? 1 : 0)} />}
            </button>
          )}
        >
          {() => (
            <>
              <p className="px-2 pt-1 pb-1 text-xs font-medium text-muted">Area</p>
              {areas.map(({ area, count }) => (
                <label key={area || 'none'} className="flex h-[34px] cursor-pointer items-center gap-2.5 rounded-lg px-2 text-[13px] hover:bg-hover">
                  <input
                    type="checkbox"
                    className="size-[15px] accent-ink"
                    checked={!areaFilter || areaFilter.includes(area)}
                    onChange={() =>
                      setParam({
                        areas: toggle(
                          areaFilter,
                          area,
                          areas.map((a) => a.area),
                        ),
                      })
                    }
                  />
                  {area ? <AreaTag area={area} /> : <span className="text-muted">No area</span>}
                  <span className="ml-auto text-xs text-muted">{count}</span>
                </label>
              ))}
              <p className="px-2 pt-2 pb-1 text-xs font-medium text-muted">Priority</p>
              {['high', 'medium', 'low', ''].map((p) => (
                <label key={p || 'none'} className="flex h-[34px] cursor-pointer items-center gap-2.5 rounded-lg px-2 text-[13px] hover:bg-hover">
                  <input
                    type="checkbox"
                    className="size-[15px] accent-ink"
                    checked={!priorityFilter || priorityFilter.includes(p)}
                    onChange={() => setParam({ priority: toggle(priorityFilter, p, ['high', 'medium', 'low', '']) })}
                  />
                  <PriorityIcon priority={p} />
                  {PRIORITY_LABEL[p]}
                </label>
              ))}
            </>
          )}
        </Popover>
      </div>

      {filtersActive && (
        <div className="flex flex-wrap items-center gap-2">
          {areaFilter && (
            <span className="inline-flex h-[30px] items-center gap-1.5 rounded-full border border-[#3A3A3A] bg-[#1F1F1F] pr-1.5 pl-3 text-[13px] text-ink-2">
              <span className="text-muted">Area:</span> {areaFilter.map((a) => a || 'no area').join(', ') || 'none'}
              <button
                type="button"
                aria-label="Remove the area filter"
                onClick={() => setParam({ areas: null })}
                className="flex size-[22px] items-center justify-center rounded-full bg-line-2"
              >
                <X aria-hidden className="size-3" />
              </button>
            </span>
          )}
          {priorityFilter && (
            <span className="inline-flex h-[30px] items-center gap-1.5 rounded-full border border-[#3A3A3A] bg-[#1F1F1F] pr-1.5 pl-3 text-[13px] text-ink-2">
              <span className="text-muted">Priority:</span> {priorityFilter.map((p) => PRIORITY_LABEL[p].toLowerCase()).join(', ') || 'none'}
              <button
                type="button"
                aria-label="Remove the priority filter"
                onClick={() => setParam({ priority: null })}
                className="flex size-[22px] items-center justify-center rounded-full bg-line-2"
              >
                <X aria-hidden className="size-3" />
              </button>
            </span>
          )}
          <button
            type="button"
            onClick={() => {
              setSearch('')
              setParam({ areas: null, priority: null, q: null })
            }}
            className="h-[30px] px-2 text-[13px] font-medium text-muted hover:text-ink"
          >
            Clear
          </button>
        </div>
      )}

      {tasks.isPending ? (
        <div className="grid grid-cols-6 gap-3">
          {STATUSES.map((s) => (
            <Skeleton key={s} className="h-72" />
          ))}
        </div>
      ) : tasks.isError ? (
        <Empty title="Could not load the tasks" action={<Button onClick={() => tasks.refetch()}>Retry</Button>}>
          Check the connection to the server.
        </Empty>
      ) : view === 'area' ? (
        <AreaView tasks={visible} onOpen={open} />
      ) : (
        <DragDropProvider
          onDragStart={() => {
            snapshot.current = columns
            setDragging(columns)
          }}
          onDragOver={(event) => setDragging((current) => move(current ?? columns, event))}
          onDragEnd={(event) => {
            const final = dragging
            const initial = snapshot.current
            const id = Number(event.operation.source?.id)
            const status = final && STATUSES.find((s) => final[s].includes(id))
            if (event.canceled || !final || !initial || !status) return setDragging(null)
            const after = afterId(final[status], id)
            const before = STATUSES.find((s) => initial[s].includes(id))
            if (before === status && afterId(initial[status], id) === after) return setDragging(null)
            const neighbours = final[status].map((i) => byId.get(i)!.position)
            const index = final[status].indexOf(id)
            const prev = neighbours[index - 1]
            const next = neighbours[index + 1]
            const position = prev === undefined ? (next ?? 1) - 1 : next === undefined ? prev + 1 : (prev + next) / 2
            if (status === 'review' && before !== 'review') {
              toast.show('Only Fidus suggests tasks in To review.', { tone: 'error' })
              return setDragging(null)
            }
            moveTask.mutate({ id, body: after === null ? { status } : { status, after_id: after }, position }, { onError: failed })
            setDragging(null)
          }}
        >
          <div className="min-h-0 flex-1 overflow-x-auto pb-1">
            <div className="grid min-w-[1330px] grid-cols-6 items-start gap-3">
              {STATUSES.map((status) => (
                <Column
                  key={status}
                  status={status}
                  count={shown[status].length}
                  onAdd={status === 'review' || status === 'likely_done' ? undefined : () => setParam({ new: '1', status: status })}
                >
                  {shown[status].map((id, index) => {
                    const task = byId.get(id)
                    return (
                      task && (
                        <TaskCard
                          key={id}
                          task={task}
                          index={index}
                          status={status}
                          source={task.source_id ? sourceById.get(task.source_id) : undefined}
                          now={now}
                          draggable={draggable}
                          onOpen={open}
                          onAccept={onAccept}
                          onDiscard={onDiscard}
                          onClose={onClose}
                          onReopen={onReopen}
                        />
                      )
                    )
                  })}
                </Column>
              ))}
            </div>
          </div>
        </DragDropProvider>
      )}

      {openId && <TaskSheet key={openId} id={openId} sources={sources.data ?? []} areas={knownAreas} onClose={() => setParam({ task: null })} />}
      {creating && <NewTaskDialog status={creating} areas={knownAreas} onClose={() => setParam({ new: null, status: null })} />}
    </div>
  )
}

function AreaView({ tasks, onOpen }: { tasks: Task[]; onOpen: (id: number) => void }) {
  const groups = areasOf(tasks)
  if (!groups.length) return <Empty title="No tasks match these filters" />
  return (
    <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
      {groups.map(({ area, count }) => (
        <section key={area || 'none'} aria-label={area || 'No area'} className="flex flex-col gap-2 rounded-2xl bg-card p-3">
          <div className="flex items-center gap-2 px-1 py-1">
            {area ? <AreaTag area={area} /> : <span className="text-[13px] text-muted">No area</span>}
            <span className="text-[13px] text-muted">{count}</span>
          </div>
          {tasks
            .filter((t) => t.area === area)
            .map((t) => (
              <button
                key={t.id}
                type="button"
                onClick={() => onOpen(t.id)}
                className="flex items-center gap-2 rounded-xl bg-hover px-3 py-2.5 text-left text-sm hover:bg-[#2E2E2E]"
              >
                <span className="flex-1">{t.title}</span>
                <PriorityIcon priority={t.priority} />
              </button>
            ))}
        </section>
      ))}
    </div>
  )
}
