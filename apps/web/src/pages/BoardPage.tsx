import { move } from '@dnd-kit/helpers'
import { KeyboardSensor, PointerActivationConstraints, PointerSensor } from '@dnd-kit/dom'
import { DragDropProvider } from '@dnd-kit/react'
import {
  CalendarDays,
  CalendarRange,
  Check,
  Circle,
  CircleCheck,
  CircleDashed,
  Clock,
  Hourglass,
  Moon,
  Plus,
  Search,
  SquareArrowOutUpRight,
  SquareKanban,
  Tag,
  Undo2,
  X,
  type LucideIcon,
} from 'lucide-react'
import { useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { useAcceptTask, useAreas, useDiscardTask, useMoveTask, useReopenTask, useSnoozeTask, useSources, useTasks } from '@/api/queries'
import { PageHeader } from '@/components/layout/PageHeader'
import { Column } from '@/components/tasks/Column'
import { FilterMenu } from '@/components/tasks/FilterMenu'
import { NewTaskDialog } from '@/components/tasks/NewTaskDialog'
import { TaskCard } from '@/components/tasks/TaskCard'
import { ExplainDiscardDialog } from '@/components/tasks/ExplainDiscardDialog'
import { TaskSheet } from '@/components/tasks/TaskSheet'
import { Button } from '@/components/ui/Button'
import { ContextMenu, type MenuItem } from '@/components/ui/ContextMenu'
import { Empty, Skeleton } from '@/components/ui/Empty'
import { PriorityIcon } from '@/components/ui/Icons'
import { Select } from '@/components/ui/Select'
import { AreaTag, Count } from '@/components/ui/Tag'
import { useToast } from '@/components/ui/toast-context'
import { afterId, blocksDrag, dropPosition, groupByStatus, STATUS_LABELS, STATUSES, type Sort, type Status, type Task } from '@/lib/board'
import { dueLabel } from '@/lib/dates'
import { areasOf, filterTasks, overdueCount, type View } from '@/lib/views'
import { isSnoozed, snoozeOptions } from '@/lib/snooze'
import { cn } from '@/lib/utils'

type Columns = Record<Status, number[]>

const MOVE_ICON: Partial<Record<Status, LucideIcon>> = { todo: Circle, doing: CircleDashed, waiting: Hourglass, done: CircleCheck }

const VIEWS: { id: View; label: string; icon: LucideIcon }[] = [
  { id: 'board', label: 'Board', icon: SquareKanban },
  { id: 'today', label: 'Today', icon: CalendarDays },
  { id: 'week', label: 'This week', icon: CalendarRange },
  { id: 'overdue', label: 'Overdue', icon: Clock },
  { id: 'waiting', label: 'Waiting on others', icon: Hourglass },
  { id: 'area', label: 'By area', icon: Tag },
  { id: 'snoozed', label: 'Snoozed', icon: Moon },
]

const PRIORITY_LABEL: Record<string, string> = { high: 'High', medium: 'Medium', low: 'Low', '': 'No priority' }

const SORTS: { value: Sort; label: string }[] = [
  { value: 'manual', label: 'Manual' },
  { value: 'due', label: 'Due date' },
  { value: 'priority', label: 'Priority' },
  { value: 'newest', label: 'Newest' },
]

const HAND = 'hand'

// A mouse drags after moving 5px, so a plain click still opens the task; touch waits a moment so the board can scroll.
// A focused card is moved with Space or Enter and the arrow keys.
const sensors = [
  PointerSensor.configure({
    activationConstraints: (event) =>
      event.pointerType === 'touch'
        ? [new PointerActivationConstraints.Delay({ value: 250, tolerance: 5 })]
        : [new PointerActivationConstraints.Distance({ value: 5 })],
    preventActivation: (event) => event.target instanceof Element && blocksDrag(event.target),
  }),
  KeyboardSensor,
]

// NONE stands for "no area" or "no priority" in the URL, where an empty value would drop the filter.
const NONE = '-'
const list = (raw: string | null) => (raw === null ? null : raw.split(',').map((v) => (v === NONE ? '' : v)))
const join = (values: string[] | null) => values && values.map((v) => v || NONE).join(',')

export default function BoardPage() {
  const tasks = useTasks()
  const sources = useSources()
  const knownAreas = useAreas()
  const moveTask = useMoveTask()
  const accept = useAcceptTask()
  const discard = useDiscardTask()
  const reopen = useReopenTask()
  const snooze = useSnoozeTask()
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
  const sourceParam = params.get('source')
  const areaFilter = useMemo(() => list(areasParam), [areasParam])
  const priorityFilter = useMemo(() => list(priorityParam), [priorityParam])
  const sourceFilter = useMemo(() => list(sourceParam), [sourceParam])
  const sort = (SORTS.find((x) => x.value === params.get('sort'))?.value ?? 'manual') as Sort
  const dropped = useRef(0)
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
    return filterTasks(all, { view, query, areas: areaFilter ?? undefined }, now)
      .filter((t) => !priorityFilter || priorityFilter.includes(t.priority))
      .filter((t) => !sourceFilter || sourceFilter.includes(t.source_id ? String(t.source_id) : HAND))
  }, [all, view, query, areaFilter, priorityFilter, sourceFilter, now])
  const byId = useMemo(() => new Map(all.map((t) => [t.id, t])), [all])
  const sourceById = useMemo(() => new Map((sources.data ?? []).map((s) => [s.id, s])), [sources.data])
  const columns = useMemo<Columns>(() => {
    const grouped = groupByStatus(visible, sort)
    return Object.fromEntries(STATUSES.map((s) => [s, grouped[s].map((t) => t.id)])) as Columns
  }, [visible, sort])
  const shown = dragging ?? columns
  const draggable = view === 'board' && sort === 'manual'

  const failed = useCallback(() => toast.show('Could not save the change.', { tone: 'error' }), [toast])
  const open = useCallback(
    (id: number) => {
      if (Date.now() - dropped.current < 300) return
      setParam({ task: String(id) })
    },
    [setParam],
  )
  const onAccept = useCallback(
    (id: number) => accept.mutate(id, { onSuccess: () => toast.show('Accepted into To do'), onError: failed }),
    [accept, toast, failed],
  )
  const [askWhy, setAskWhy] = useState<number | null>(null)
  const dismissed = useCallback((id: number) => toast.show('Suggestion dismissed', { action: { label: 'Say why', run: () => setAskWhy(id) } }), [toast])
  const onDiscard = useCallback((id: number) => discard.mutate(id, { onSuccess: () => dismissed(id), onError: failed }), [discard, dismissed, failed])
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
  const onMove = useCallback(
    (id: number, status: Status) => {
      const top = Math.min(0, ...all.filter((t) => t.status === status).map((t) => t.position)) - 1
      moveTask.mutate({ id, body: { status }, position: top }, { onSuccess: () => toast.show(`Moved to ${STATUS_LABELS[status]}`), onError: failed })
    },
    [all, moveTask, toast, failed],
  )
  const onSnooze = useCallback(
    (id: number, until: Date) =>
      snooze.mutate(
        { id, until: until.toISOString() },
        { onSuccess: () => toast.show(`Snoozed until ${dueLabel(until.toISOString(), new Date())}`), onError: failed },
      ),
    [snooze, toast, failed],
  )
  const [menu, setMenu] = useState<{ id: number; at: { x: number; y: number }; opener: HTMLElement | null } | null>(null)
  const onMenu = useCallback((id: number, at: { x: number; y: number }, opener: HTMLElement | null) => setMenu({ id, at, opener }), [])
  const closeMenu = useCallback(() => setMenu(null), [])
  const menuTask = menu ? byId.get(menu.id) : undefined

  function menuGroups(t: Task): MenuItem[][] {
    const moves: Status[] = t.status === 'done' ? ['todo', 'doing', 'waiting'] : ['todo', 'doing', 'waiting', 'done']
    const settle: MenuItem[] =
      t.status === 'review'
        ? [
            { label: 'Accept', icon: Check, run: () => onAccept(t.id) },
            { label: 'Dismiss', icon: X, danger: true, run: () => onDiscard(t.id) },
          ]
        : t.status === 'likely_done'
          ? [
              { label: 'Mark as done', icon: Check, run: () => onClose(t.id) },
              { label: 'Not done yet', icon: Undo2, run: () => onReopen(t.id) },
            ]
          : moves.filter((s) => s !== t.status).map((s) => ({ label: `Move to ${STATUS_LABELS[s]}`, icon: MOVE_ICON[s], run: () => onMove(t.id, s) }))
    const later =
      t.status === 'done'
        ? []
        : snoozeOptions(new Date()).map((o) => ({
            label: `Snooze: ${o.label}`,
            icon: Moon,
            hint: dueLabel(o.at.toISOString(), new Date()),
            run: () => onSnooze(t.id, o.at),
          }))
    return [[{ label: 'Open', icon: SquareArrowOutUpRight, run: () => open(t.id) }], settle, later]
  }

  const filtersActive = !!(areaFilter || priorityFilter || sourceFilter || query)
  const count = (keep: (t: Task) => boolean) => all.filter(keep).length
  const sourceOptions = [
    { value: HAND, label: 'Added by hand', count: count((t) => !t.source_id) },
    ...(sources.data ?? [])
      .filter((src) => all.some((t) => t.source_id === src.id))
      .map((src) => ({ value: String(src.id), label: src.name, count: count((t) => t.source_id === src.id) })),
  ].filter((o) => o.count > 0)

  return (
    <div className="flex h-[calc(100svh-3.5rem)] flex-col gap-3.5 overflow-hidden p-4 md:h-svh md:p-7 md:pb-6">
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
            const snoozed = v.id === 'snoozed' ? all.filter((t) => isSnoozed(t, now)).length : 0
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
                {snoozed > 0 && <Count value={snoozed} />}
              </button>
            )
          })}
        </nav>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <FilterMenu
          id="filter-area"
          label="Area"
          options={areas.map(({ area, count: n }) => ({
            value: area,
            label: area || 'No area',
            display: area ? <AreaTag area={area} /> : <span className="text-muted">No area</span>,
            count: n,
          }))}
          selected={areaFilter}
          onChange={(next) => setParam({ areas: join(next) })}
        />
        <FilterMenu
          id="filter-priority"
          label="Priority"
          options={['high', 'medium', 'low', ''].map((p) => ({
            value: p,
            label: PRIORITY_LABEL[p],
            display: (
              <>
                <PriorityIcon priority={p} />
                {PRIORITY_LABEL[p]}
              </>
            ),
            count: count((t) => t.priority === p),
          }))}
          selected={priorityFilter}
          onChange={(next) => setParam({ priority: join(next) })}
        />
        <FilterMenu id="filter-source" label="Source" options={sourceOptions} selected={sourceFilter} onChange={(next) => setParam({ source: join(next) })} />
        {filtersActive && (
          <button
            type="button"
            onClick={() => {
              setSearch('')
              setParam({ areas: null, priority: null, source: null, q: null })
            }}
            className="h-8 px-2 text-[13px] font-medium text-muted hover:text-ink"
          >
            Clear filters
          </button>
        )}
        <span className="flex-1" />
        {view === 'board' && sort !== 'manual' && (
          <span className="text-xs text-muted">Sorted by {SORTS.find((x) => x.value === sort)?.label.toLowerCase()}: switch to Manual to drag.</span>
        )}
        <Select
          label="Sort"
          value={sort}
          onChange={(v) => setParam({ sort: v === 'manual' ? null : v })}
          options={SORTS.map((x) => ({ value: x.value, label: x.label }))}
          className="w-40"
        />
      </div>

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
        <div className="min-h-0 flex-1 overflow-y-auto">
          <AreaView tasks={visible} onOpen={open} />
        </div>
      ) : (
        <DragDropProvider
          sensors={sensors}
          onDragStart={() => {
            snapshot.current = columns
            setDragging(columns)
          }}
          onDragOver={(event) => setDragging((current) => move(current ?? columns, event))}
          onDragEnd={(event) => {
            dropped.current = Date.now()
            const final = dragging
            const initial = snapshot.current
            const id = Number(event.operation.source?.id)
            const status = final && STATUSES.find((s) => final[s].includes(id))
            if (event.canceled || !final || !initial || !status) return setDragging(null)
            const after = afterId(final[status], id)
            const before = STATUSES.find((s) => initial[s].includes(id))
            if (before === status && afterId(initial[status], id) === after) return setDragging(null)
            const position = dropPosition(all, status, id, after)
            if (status === 'review' && before !== 'review') {
              toast.show('Only Fidus suggests tasks in To review.', { tone: 'error' })
              return setDragging(null)
            }
            moveTask.mutate({ id, body: after === null ? { status } : { status, after_id: after }, position }, { onError: failed })
            setDragging(null)
          }}
        >
          <div className="min-h-0 flex-1 overflow-x-auto overflow-y-hidden pb-1">
            <div className="grid h-full min-w-[1330px] grid-cols-6 grid-rows-[100%] items-start gap-3">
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
                          onMenu={onMenu}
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

      {menu && menuTask && <ContextMenu label={menuTask.title} at={menu.at} groups={menuGroups(menuTask)} onClose={closeMenu} returnFocus={menu.opener} />}

      {openId && (
        <TaskSheet key={openId} id={openId} sources={sources.data ?? []} areas={knownAreas} onClose={() => setParam({ task: null })} onDismissed={dismissed} />
      )}
      {askWhy && <ExplainDiscardDialog key={askWhy} id={askWhy} onClose={() => setAskWhy(null)} />}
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
